package wallboard

// The customer realm (v5): the public storefront of the fictional
// HelvetiaTel AG at /helvetiatel and the customer login at /portal/login.
// It is strictly separate from the staff login (auth.go):
//
//   - its own cookie (hotline_customer_session), its own HMAC key and its
//     own audience; the staff realm never reads it and this realm never
//     reads the staff cookie
//   - a customer session carries no platform role, so no staff page or API
//     opens with it: those stay behind Auth.Wrap
//   - the customer id comes from the verified session only. The proxy to
//     crm-service is an allowlist of fixed upstream paths; it drops the
//     query (except the postcode of the coverage check), every inbound
//     header and sets X-Hotline-Customer itself
//
// The existing /portal stays the staff tool behind the staff login; only
// /portal/login and /portal/konto belong to the customer realm.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	customerSessionPrefix = "hotline-customer-session-v1."
	customerAudience      = "customer"
	// customerIdle is how long a session lives without a request; every
	// request in the second half of it extends it. customerAbsolute ends a
	// session however active it is.
	customerIdle      = 30 * time.Minute
	customerAbsolute  = 8 * time.Hour
	customerMaxBody   = 16 << 10
	customerMaxAnswer = 1 << 20
	customerTimeout   = 10 * time.Second
	// customerHeader and clientHeader are crm-service's trust headers
	// (internal/app/crm/mod_storefront.go).
	customerHeader = "X-Hotline-Customer"
	clientHeader   = "X-Hotline-Client"
)

// storefrontCSP is the policy of the storefront and customer pages: no
// WebAssembly, no third-party connection, nothing inline.
const storefrontCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; manifest-src 'self'"

var customerID = regexp.MustCompile(`^C-\d{4,6}$`)

// shopRoutes and customerRoutes are the whole allowlist: method and public
// path to crm-service's path.
var shopRoutes = map[string]string{
	"GET /api/v1/shop/catalog":  "/v1/shop/catalog",
	"POST /api/v1/shop/quote":   "/v1/shop/quote",
	"GET /api/v1/shop/coverage": "/v1/shop/coverage",
	"GET /api/v1/shop/status":   "/v1/shop/status",
	"POST /api/v1/shop/triage":  "/v1/shop/triage",
	"POST /api/v1/shop/orders":  "/v1/shop/orders",
	"POST /api/v1/shop/contact": "/v1/shop/contact",
}

var customerRoutes = map[string]string{
	"GET /api/v1/customer/overview":    "/v1/customer-portal/overview",
	"POST /api/v1/customer/pay":        "/v1/customer-portal/pay",
	"POST /api/v1/customer/upgrade":    "/v1/customer-portal/upgrade",
	"POST /api/v1/customer/cancel":     "/v1/customer-portal/cancel",
	"POST /api/v1/customer/tickets":    "/v1/customer-portal/tickets",
	"POST /api/v1/customer/voice-turn": "/v1/customer-portal/voice-turn",
}

// storefrontPage reports the page paths of the customer realm.
func storefrontPage(p string) bool {
	return p == "/helvetiatel" || strings.HasPrefix(p, "/helvetiatel/") ||
		p == "/portal/login" || p == "/portal/konto" || strings.HasPrefix(p, "/portal/konto/")
}

// customerRealm signs customer sessions and proxies the shop and customer
// APIs to crm-service.
type customerRealm struct {
	log       *slog.Logger
	keys      [][]byte // current first
	secure    bool
	proxyHops int
	now       func() time.Time
	base      string // crm-service; empty: the APIs answer 503
	client    *http.Client
	csrf      *http.CrossOriginProtection
	logins    *limiter // login attempts per client address
	writes    *limiter // shop and customer writes per client address
	results   *prometheus.CounterVec
}

type customerSession struct {
	Audience string `json:"aud"`
	Subject  string `json:"sub"`
	Name     string `json:"n"`
	Tag      string `json:"h"`
	Demo     bool   `json:"d,omitempty"`
	Issued   int64  `json:"iat"`
	Expires  int64  `json:"exp"` // idle end
	Absolute int64  `json:"abs"`
}

func newCustomerRealm(cfg Config, log *slog.Logger, reg prometheus.Registerer) (*customerRealm, error) {
	c := &customerRealm{
		log: log, secure: cfg.Auth.SecureCookie, proxyHops: max(0, cfg.Auth.ProxyHops), now: time.Now,
		client:  &http.Client{Timeout: customerTimeout},
		csrf:    http.NewCrossOriginProtection(),
		logins:  newLimiter(5, 12*time.Second),
		writes:  newLimiter(30, 2*time.Second),
		results: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hotline_customer_logins_total", Help: "Customer logins, by result."}, []string{"result"}),
	}
	if cfg.CRMAddr != "" {
		c.base = (&url.URL{Scheme: "http", Host: cfg.CRMAddr}).String()
	}
	for _, r := range []string{"success", "failure", "rate_limited", "bad_request", "unavailable"} {
		c.results.WithLabelValues(r)
	}
	reg.MustRegister(c.results)
	for i, file := range []string{cfg.CustomerSessionKeyFile, cfg.CustomerPreviousSessionKeyFile} {
		if file == "" {
			continue
		}
		key, err := readKey(file)
		switch {
		case i == 1 && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyKey)):
			// No rotation under way.
		case err != nil:
			return nil, fmt.Errorf("customer session key: %w", err)
		default:
			c.keys = append(c.keys, key)
		}
	}
	if len(c.keys) == 0 {
		// Derive a domain-separated key from AUTH_SESSION_KEY_FILE when no
		// dedicated CUSTOMER_SESSION_KEY_FILE is mounted, so multiple replicas
		// share the same customer signing key without reusing the staff key.
		for i, file := range []string{cfg.Auth.SessionKeyFile, cfg.Auth.PreviousSessionKeyFile} {
			if file == "" {
				continue
			}
			staffKey, err := readKey(file)
			switch {
			case i == 1 && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyKey)):
			case err != nil:
				if i == 0 {
					log.Warn("AUTH_SESSION_KEY_FILE unreadable for customer key derivation", "err", err)
				}
			default:
				c.keys = append(c.keys, deriveCustomerKey(staffKey))
			}
		}
		if len(c.keys) > 0 {
			log.Info("CUSTOMER_SESSION_KEY_FILE not set: derived domain-separated customer session key from AUTH_SESSION_KEY_FILE")
		}
	}
	if len(c.keys) == 0 {
		// No key configured (local stack, CI): a random one for this
		// process. Customers sign in again after a restart; nothing breaks.
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		c.keys = [][]byte{key}
		log.Warn("CUSTOMER_SESSION_KEY_FILE not set: customer sessions use a random key of this process")
	}
	return c, nil
}

func deriveCustomerKey(staffKey []byte) []byte {
	m := hmac.New(sha256.New, staffKey)
	m.Write([]byte("hotline-customer-session-v1"))
	return m.Sum(nil)
}

func (c *customerRealm) cookieName() string {
	if c.secure {
		return "__Host-hotline_customer_session"
	}
	return "hotline_customer_session"
}

func (c *customerRealm) sign(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(customerSessionPrefix + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (c *customerRealm) cookie(value string, maxAge int) *http.Cookie {
	// SameSite=Strict: a customer never needs to arrive signed in from
	// another site. Secure follows AUTH_COOKIE_SECURE, as the staff cookie.
	return &http.Cookie{ //nolint:gosec // HttpOnly and SameSite are fixed; Secure is AUTH_COOKIE_SECURE
		Name: c.cookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteStrictMode,
	}
}

func (c *customerRealm) issue(s customerSession) (*http.Cookie, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	return c.cookie(payload+"."+c.sign(c.keys[0], payload), int(customerIdle.Seconds())), nil
}

// session returns the verified customer session of a request.
func (c *customerRealm) session(r *http.Request) (customerSession, bool) {
	ck, err := r.Cookie(c.cookieName())
	if err != nil {
		return customerSession{}, false
	}
	payload, mac, ok := strings.Cut(ck.Value, ".")
	if !ok {
		return customerSession{}, false
	}
	valid := false
	for _, k := range c.keys {
		valid = hmac.Equal([]byte(c.sign(k, payload)), []byte(mac)) || valid
	}
	if !valid {
		return customerSession{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return customerSession{}, false
	}
	var s customerSession
	if json.Unmarshal(raw, &s) != nil {
		return customerSession{}, false
	}
	now := c.now().Unix()
	switch {
	case s.Audience != customerAudience, !customerID.MatchString(s.Subject),
		now >= s.Expires, now >= s.Absolute, s.Issued > now+60,
		s.Absolute-s.Issued > int64(customerAbsolute.Seconds()), s.Expires-now > int64(customerIdle.Seconds())+60:
		return customerSession{}, false
	}
	return s, true
}

// refresh extends a session that is in the second half of its idle time.
func (c *customerRealm) refresh(w http.ResponseWriter, s customerSession) {
	now := c.now()
	if time.Unix(s.Expires, 0).Sub(now) > customerIdle/2 {
		return
	}
	s.Expires = min(now.Add(customerIdle).Unix(), s.Absolute)
	if ck, err := c.issue(s); err == nil {
		http.SetCookie(w, ck)
	}
}

// clientIP is the address the limits count; the same rule as the staff
// login (Auth.clientIP).
func (c *customerRealm) clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	if c.proxyHops == 0 {
		return peer
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for h := range strings.SplitSeq(v, ",") {
			hops = append(hops, strings.TrimSpace(h))
		}
	}
	if len(hops) < c.proxyHops {
		return peer
	}
	ip, err := netip.ParseAddr(hops[len(hops)-c.proxyHops])
	if err != nil {
		return peer
	}
	return ip.String()
}

// Wrap serves the customer realm and hands everything else to next (the
// staff realm). The storefront pages answer with the front end under the
// storefront policy; the shop and customer APIs go to crm-service.
func (s *Service) wrapCustomer(next http.Handler) http.Handler {
	c := s.customer
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		page := storefrontPage(p)
		shop := strings.HasPrefix(p, "/api/v1/shop/")
		cust := strings.HasPrefix(p, "/api/v1/customer/")
		if !page && !shop && !cust {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "no-store")
		if err := c.csrf.Check(r); err != nil {
			jsonError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		switch {
		case page:
			s.storefrontPage(w, r)
		case p == "/api/v1/customer/login" && r.Method == http.MethodPost:
			c.login(w, r)
		case p == "/api/v1/customer/logout" && r.Method == http.MethodPost:
			http.SetCookie(w, c.cookie("", -1))
			// No Clear-Site-Data: it would end a staff session of the same
			// browser on this origin too.
			w.WriteHeader(http.StatusNoContent)
		case p == "/api/v1/customer/me" && r.Method == http.MethodGet:
			c.me(w, r)
		case shop:
			c.forward(w, r, shopRoutes, "")
		default:
			sess, ok := c.session(r)
			if !ok {
				jsonError(w, http.StatusUnauthorized, "customer login required")
				return
			}
			c.refresh(w, sess)
			c.forward(w, r, customerRoutes, sess.Subject)
		}
	})
}

// storefrontPage answers a storefront or customer page with the front end.
func (s *Service) storefrontPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a, ok := s.web["/"]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.web.serve(w, r, a, storefrontCSP)
}

type customerLoginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type customerVerifyAnswer struct {
	OK          bool   `json:"ok"`
	CustomerID  string `json:"customer_id"`
	DisplayName string `json:"display_name"`
	Tag         string `json:"tag"`
	Demo        bool   `json:"demo"`
}

type customerMe struct {
	CustomerID  string `json:"customer_id"`
	DisplayName string `json:"display_name"`
	Demo        bool   `json:"demo"`
	ExpiresAt   string `json:"expires_at"`
}

func meOf(s customerSession) customerMe {
	return customerMe{CustomerID: s.Subject, DisplayName: s.Name, Demo: s.Demo,
		ExpiresAt: time.Unix(s.Expires, 0).UTC().Format(time.RFC3339)}
}

func (c *customerRealm) login(w http.ResponseWriter, r *http.Request) {
	if ok, wait := c.logins.allow(c.clientIP(r), c.now()); !ok {
		c.results.WithLabelValues("rate_limited").Inc()
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		jsonError(w, http.StatusTooManyRequests, "Zu viele Versuche. Bitte warten Sie eine Minute.")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		jsonError(w, http.StatusUnsupportedMediaType, "send Content-Type: application/json")
		return
	}
	var req customerLoginRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Login == "" || req.Password == "" || len(req.Password) > 1024 {
		c.results.WithLabelValues("bad_request").Inc()
		jsonError(w, http.StatusBadRequest, "Bitte Kundennummer und Passwort eingeben.")
		return
	}
	var ans customerVerifyAnswer
	code, _, err := c.call(r.Context(), http.MethodPost, "/v1/internal/customer-auth/verify", "", "", mustJSON(req), &ans)
	if err != nil || code != http.StatusOK {
		c.results.WithLabelValues("unavailable").Inc()
		jsonError(w, http.StatusServiceUnavailable, "Das Kundenportal ist gerade nicht erreichbar.")
		return
	}
	if !ans.OK || !customerID.MatchString(ans.CustomerID) {
		c.results.WithLabelValues("failure").Inc()
		jsonError(w, http.StatusUnauthorized, "Kundennummer oder Passwort falsch.")
		return
	}
	now := c.now()
	sess := customerSession{Audience: customerAudience, Subject: ans.CustomerID, Name: ans.DisplayName, Tag: ans.Tag, Demo: ans.Demo,
		Issued: now.Unix(), Expires: now.Add(customerIdle).Unix(), Absolute: now.Add(customerAbsolute).Unix()}
	ck, err := c.issue(sess)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "cannot start a session")
		return
	}
	c.results.WithLabelValues("success").Inc()
	http.SetCookie(w, ck)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meOf(sess))
}

func (c *customerRealm) me(w http.ResponseWriter, r *http.Request) {
	sess, ok := c.session(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "customer login required")
		return
	}
	c.refresh(w, sess)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meOf(sess))
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// forward sends one allowlisted request to crm-service. Only the body, the
// postcode of a coverage check, the client address and the session's
// customer id travel; the answer's body, type and Retry-After come back.
func (c *customerRealm) forward(w http.ResponseWriter, r *http.Request, routes map[string]string, customer string) {
	upstream, ok := routes[r.Method+" "+r.URL.Path]
	if !ok {
		jsonError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodGet {
		if ok, wait := c.writes.allow(c.clientIP(r), c.now()); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			jsonError(w, http.StatusTooManyRequests, "too many requests; try again shortly")
			return
		}
	}
	query := ""
	if upstream == "/v1/shop/coverage" {
		query = url.Values{"plz": {r.URL.Query().Get("plz")}}.Encode()
	}
	var body []byte
	if r.Method != http.MethodGet {
		if r.ContentLength > customerMaxBody {
			jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, customerMaxBody)); err != nil {
			jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			jsonError(w, http.StatusUnsupportedMediaType, "send Content-Type: application/json")
			return
		}
	}
	code, resp, err := c.call(r.Context(), r.Method, upstream, query, customer, body, nil, c.clientIP(r))
	if err != nil {
		c.log.Warn("crm service unreachable", "err", err)
		jsonError(w, http.StatusBadGateway, "service unavailable")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if ra := resp.Get("Retry-After"); ra != "" {
		h.Set("Retry-After", ra)
	}
	w.WriteHeader(code)
	_, _ = w.Write(resp.body)
}

type upstreamAnswer struct {
	http.Header
	body []byte
}

// call sends one request to crm-service. With out, a 200 answer is decoded
// into it; otherwise the body is returned.
func (c *customerRealm) call(ctx context.Context, method, path, query, customer string, body []byte, out any, clientAddr ...string) (int, upstreamAnswer, error) {
	if c.base == "" {
		return 0, upstreamAnswer{}, errors.New("crm service not configured")
	}
	u := c.base + path
	if query != "" {
		u += "?" + query
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, upstreamAnswer{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if customer != "" {
		req.Header.Set(customerHeader, customer)
	}
	if len(clientAddr) > 0 && clientAddr[0] != "" {
		req.Header.Set(clientHeader, clientAddr[0])
	}
	resp, err := c.client.Do(req) //nolint:gosec // CRMAddr is operator-configured internal service address
	if err != nil {
		return 0, upstreamAnswer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, customerMaxAnswer))
	if err != nil {
		return 0, upstreamAnswer{}, err
	}
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(b, out); err != nil {
			return 0, upstreamAnswer{}, err
		}
	}
	return resp.StatusCode, upstreamAnswer{Header: resp.Header, body: b}, nil
}
