package wallboard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// AuthConfig switches on the login. Secrets are read from files, never from
// the environment, and read again while the service runs, so a rotated
// Secret takes effect without a restart.
type AuthConfig struct {
	// UsersFile holds one "name:argon2id-hash" per line. Empty: no login.
	UsersFile string
	// SessionKeyFile signs new sessions. PreviousSessionKeyFile, optional,
	// still verifies sessions signed before a rotation (ADR 0004).
	SessionKeyFile         string
	PreviousSessionKeyFile string
	SessionTTL             time.Duration
	// SecureCookie marks the cookie Secure and names it __Host-...; turn it
	// off only for plain HTTP on localhost.
	SecureCookie bool
	// ProxyHops is the number of reverse proxies in front of the service
	// that append to X-Forwarded-For. 0 uses the peer address.
	ProxyHops int
	// LoginBurst attempts per client address, refilled at one per LoginEvery.
	LoginBurst int
	LoginEvery time.Duration
	// ReloadEvery is how often the files are read again.
	ReloadEvery time.Duration
	// CRMAddr is crm-service's internal address (host:port). When set, a
	// login the users file does not know is checked against the accounts
	// crm-service keeps. New fills it from Config.CRMAddr.
	CRMAddr string
}

// Enabled reports whether a login is required.
func (c AuthConfig) Enabled() bool { return c.UsersFile != "" }

func authFromEnv(c *platform.Config) AuthConfig {
	a := AuthConfig{
		UsersFile:              c.String("AUTH_USERS_FILE", ""),
		SessionKeyFile:         c.String("AUTH_SESSION_KEY_FILE", ""),
		PreviousSessionKeyFile: c.String("AUTH_PREVIOUS_SESSION_KEY_FILE", ""),
		SessionTTL:             c.Duration("AUTH_SESSION_TTL", 12*time.Hour),
		SecureCookie:           c.Bool("AUTH_COOKIE_SECURE", true),
		ProxyHops:              c.Int("AUTH_PROXY_HOPS", 0),
		LoginBurst:             c.Int("AUTH_LOGIN_BURST", 5),
		LoginEvery:             c.Duration("AUTH_LOGIN_EVERY", 12*time.Second),
		ReloadEvery:            c.Duration("AUTH_RELOAD_EVERY", 30*time.Second),
	}
	if a.Enabled() && a.SessionKeyFile == "" {
		c.Fail(errors.New("AUTH_SESSION_KEY_FILE is required when AUTH_USERS_FILE is set"))
	}
	return a
}

const (
	minKeyLen     = 32
	maxBodyBytes  = 4 << 10
	maxLimited    = 10_000 // client addresses tracked by the login limiter
	sessionPrefix = "hotline-session-v1."
)

var userName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// credentials are the parsed secret files.
type credentials struct {
	users map[string]argonHash
	tags  map[string]string // name -> fingerprint of the hash, revokes sessions on change
	keys  [][]byte          // current first
}

func loadCredentials(cfg AuthConfig) (*credentials, error) {
	c := &credentials{users: map[string]argonHash{}, tags: map[string]string{}}
	data, err := os.ReadFile(cfg.UsersFile)
	if err != nil {
		return nil, fmt.Errorf("users file: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, phc, ok := strings.Cut(line, ":")
		if !ok || !userName.MatchString(name) {
			return nil, fmt.Errorf("users file, line %d: want name:hash", n)
		}
		h, err := parseHash(phc)
		if err != nil {
			return nil, fmt.Errorf("users file, line %d: %w", n, err)
		}
		if _, dup := c.users[name]; dup {
			return nil, fmt.Errorf("users file, line %d: %s appears twice", n, name)
		}
		sum := sha256.Sum256([]byte(phc))
		c.users[name], c.tags[name] = h, base64.RawURLEncoding.EncodeToString(sum[:9])
	}
	if len(c.users) == 0 {
		return nil, errors.New("users file has no users")
	}
	key, err := readKey(cfg.SessionKeyFile)
	if err != nil {
		return nil, fmt.Errorf("session key: %w", err)
	}
	c.keys = append(c.keys, key)
	if cfg.PreviousSessionKeyFile != "" {
		prev, err := readKey(cfg.PreviousSessionKeyFile)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errEmptyKey):
			// No rotation under way.
		case err != nil:
			return nil, fmt.Errorf("previous session key: %w", err)
		default:
			c.keys = append(c.keys, prev)
		}
	}
	return c, nil
}

var errEmptyKey = errors.New("empty")

func readKey(file string) ([]byte, error) {
	b, err := os.ReadFile(file) //nolint:gosec // path from the operator's configuration
	if err != nil {
		return nil, err
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, errEmptyKey
	}
	if len(b) < minKeyLen {
		return nil, fmt.Errorf("shorter than %d bytes", minKeyLen)
	}
	return b, nil
}

// Auth guards every page and API with a signed session cookie.
type Auth struct {
	cfg     AuthConfig
	log     *slog.Logger
	now     func() time.Time
	creds   atomic.Pointer[credentials]
	limiter *limiter
	csrf    *http.CrossOriginProtection
	// Argon2 needs memory; at most two hashes run at once.
	slots             chan struct{}
	decoy             argonHash
	logins            *prometheus.CounterVec
	crm               *crmAuth // nil: only the users file
	allowVoiceWebhook bool
}

// NewAuth reads the secret files. It returns nil when cfg is not enabled.
func NewAuth(cfg AuthConfig, log *slog.Logger, reg prometheus.Registerer) (*Auth, error) {
	if !cfg.Enabled() {
		return nil, nil
	}
	if cfg.SessionTTL <= 0 || cfg.LoginBurst < 1 || cfg.LoginEvery <= 0 || cfg.ProxyHops < 0 {
		return nil, errors.New("auth: TTL, login burst and interval must be positive")
	}
	c, err := loadCredentials(cfg)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	decoy, err := HashPassword("decoy")
	if err != nil {
		return nil, err
	}
	a := &Auth{
		cfg: cfg, log: log, now: time.Now,
		limiter: newLimiter(cfg.LoginBurst, cfg.LoginEvery),
		csrf:    http.NewCrossOriginProtection(),
		slots:   make(chan struct{}, 2),
		crm:     newCRMAuth(cfg.CRMAddr),
		logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hotline_wallboard_logins_total", Help: "Login attempts, by result.",
		}, []string{"result"}),
	}
	a.decoy, _ = parseHash(decoy)
	for _, r := range []string{"success", "failure", "rate_limited", "cross_origin", "bad_request"} {
		a.logins.WithLabelValues(r)
	}
	reg.MustRegister(a.logins)
	a.creds.Store(c)
	log.Info("login enabled", "users", len(c.users), "session_keys", len(c.keys), "ttl", cfg.SessionTTL, "crm_accounts", a.crm != nil)
	return a, nil
}

// Reload reads the secret files again. On error the previous values stay.
func (a *Auth) Reload() error {
	c, err := loadCredentials(a.cfg)
	if err != nil {
		return err
	}
	a.creds.Store(c)
	return nil
}

// Run reloads the files until ctx ends.
func (a *Auth) Run(ctx context.Context) {
	if a.cfg.ReloadEvery <= 0 {
		return
	}
	t := time.NewTicker(a.cfg.ReloadEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.Reload(); err != nil {
				a.log.Error("auth reload failed, keeping the previous credentials", "err", err)
			}
		}
	}
}

// bootstrapUsers lists the names of the users file, sorted.
func (a *Auth) bootstrapUsers() []string {
	c := a.creds.Load()
	names := make([]string, 0, len(c.users))
	for n := range c.users {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func (a *Auth) cookieName() string {
	if a.cfg.SecureCookie {
		return "__Host-hotline_session" // the browser enforces Secure, Path=/ and no Domain
	}
	return "hotline_session"
}

// Session sources: where the account of a session lives.
const (
	sourceFile = "file" // the users file (AUTH_USERS_FILE): bootstrap administrators
	sourceCRM  = "crm"  // an account kept by crm-service
)

type session struct {
	User    string `json:"u"`
	Issued  int64  `json:"iat"`
	Expires int64  `json:"exp"`
	Tag     string `json:"h"`
	// Role and Source came with v3. A session without them was issued for
	// an account of the users file.
	Role   string `json:"r,omitempty"`
	Source string `json:"s,omitempty"`
}

// principal is the signed-in account of a request.
type principal struct {
	User        string
	Role        api.PlatformRole
	Source      string
	DisplayName string
}

func sign(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(sessionPrefix + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// issue signs a session with the current key.
func (a *Auth) issue(p principal, tag string) (*http.Cookie, error) {
	c := a.creds.Load()
	now := a.now()
	b, err := json.Marshal(session{User: p.User, Issued: now.Unix(), Expires: now.Add(a.cfg.SessionTTL).Unix(), Tag: tag,
		Role: string(p.Role), Source: p.Source})
	if err != nil {
		return nil, err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	return a.cookie(payload+"."+sign(c.keys[0], payload), int(a.cfg.SessionTTL.Seconds())), nil
}

func (a *Auth) cookie(value string, maxAge int) *http.Cookie {
	// Secure is on unless the operator runs plain HTTP on localhost.
	return &http.Cookie{ //nolint:gosec // HttpOnly and SameSite are fixed; Secure is AUTH_COOKIE_SECURE
		Name: a.cookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.cfg.SecureCookie, SameSite: http.SameSiteLaxMode,
	}
}

// user returns the signed-in user, or "" for none.
func (a *Auth) user(r *http.Request) string {
	p, _ := a.principal(r)
	return p.User
}

// principal returns the account a request's session belongs to. A session
// of the users file is good while the file lists the user with the same
// password hash and always is an administrator; a session of a CRM account
// is good while crm-service says the account is active with the same
// password, and takes its role from there, so a changed role applies at
// once.
func (a *Auth) principal(r *http.Request) (principal, bool) {
	ck, err := r.Cookie(a.cookieName())
	if err != nil {
		return principal{}, false
	}
	payload, mac, ok := strings.Cut(ck.Value, ".")
	if !ok {
		return principal{}, false
	}
	c := a.creds.Load()
	valid := false
	for _, k := range c.keys {
		// Every key is tried, so the time does not tell which one matched.
		valid = hmac.Equal([]byte(sign(k, payload)), []byte(mac)) || valid
	}
	if !valid {
		return principal{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return principal{}, false
	}
	var s session
	if json.Unmarshal(raw, &s) != nil {
		return principal{}, false
	}
	now := a.now().Unix()
	if now >= s.Expires || s.Issued > now+60 || s.Expires-s.Issued > int64(a.cfg.SessionTTL.Seconds()) {
		return principal{}, false
	}
	if s.Source == sourceCRM {
		return a.crmPrincipal(r.Context(), c, s)
	}
	// A removed user, or a changed password, ends the session.
	if tag, ok := c.tags[s.User]; !ok || !hmac.Equal([]byte(tag), []byte(s.Tag)) {
		return principal{}, false
	}
	return principal{User: s.User, Role: api.PlatformRoleAdmin, Source: sourceFile, DisplayName: s.User}, true
}

// crmPrincipal checks a session of a CRM account against crm-service.
func (a *Auth) crmPrincipal(ctx context.Context, c *credentials, s session) (principal, bool) {
	// A name of the users file belongs to the file, whatever a cookie says.
	if _, bootstrap := c.users[s.User]; bootstrap || a.crm == nil || s.Tag == "" {
		return principal{}, false
	}
	st, ok := a.crm.status(ctx, s.User)
	if !ok || !st.Exists || !st.Active || !hmac.Equal([]byte(st.Tag), []byte(s.Tag)) || !api.ValidPlatformRole(string(st.Role)) {
		return principal{}, false
	}
	return principal{User: s.User, Role: st.Role, Source: sourceCRM, DisplayName: st.DisplayName}, true
}

type principalKey struct{}

// principalFrom returns the signed-in account of a request, if any.
func principalFrom(ctx context.Context) principal {
	p, _ := ctx.Value(principalKey{}).(principal)
	return p
}

// UserFrom returns the signed-in user of a request, or "".
func UserFrom(ctx context.Context) string { return principalFrom(ctx).User }

// RoleFrom returns the platform role of the signed-in user of a request,
// or "" without a session.
func RoleFrom(ctx context.Context) api.PlatformRole { return principalFrom(ctx).Role }

// public paths need no session.
var public = map[string]bool{"/login": true, "/login.css": true, "/favicon.svg": true, "/robots.txt": true}

// publicAsset reports the built code and icons the public storefront needs
// (customer_auth.go). They hold no data: the source is public anyway.
func publicAsset(p string) bool {
	return strings.HasPrefix(p, "/assets/") || p == "/icons.svg"
}

// Wrap requires a session for everything next serves, except the login
// itself and the few files the login page needs.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("GET /login.css", serveLoginCSS)
	mux.HandleFunc("POST /api/v1/login", a.login)
	mux.HandleFunc("POST /api/v1/logout", a.logout)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.allowVoiceWebhook && r.Method == http.MethodPost && r.URL.Path == "/api/v1/voice/webhook" {
			next.ServeHTTP(w, r)
			return
		}
		// The deploy board is public; its webhook is signed (deploy.go).
		if deployPublicRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if err := a.csrf.Check(r); err != nil {
			if r.URL.Path == "/api/v1/login" {
				a.logins.WithLabelValues("cross_origin").Inc()
			}
			jsonError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		switch p := r.URL.Path; {
		case p == "/api/v1/login" || p == "/api/v1/logout" || p == "/login" || p == "/login.css":
			mux.ServeHTTP(w, r)
			return
		case (public[p] || publicAsset(p)) && (r.Method == http.MethodGet || r.Method == http.MethodHead):
			next.ServeHTTP(w, r)
			return
		}
		p, ok := a.principal(r)
		if !ok {
			a.deny(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

// deny answers an API call with 401 and sends a browser to the login page.
func (a *Auth) deny(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(r.URL.Path, "/api/") || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		jsonError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if slices.Contains(pages, r.URL.Path) || strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	http.Error(w, "authentication required", http.StatusUnauthorized)
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// safeNext keeps a redirect on one of this site's dashboard pages.
func safeNext(next string) string {
	if next == "" || len(next) > 512 || next[0] != '/' {
		return "/"
	}
	if len(next) > 1 && (next[1] == '/' || next[1] == '\\') {
		return "/"
	}
	if strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Host != "" || u.Scheme != "" || u.Opaque != "" || u.User != nil {
		return "/"
	}
	for _, p := range pages {
		if u.Path == p {
			if u.RawQuery == "" {
				return p
			}
			return p + "?" + u.Query().Encode()
		}
	}
	return "/"
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Next     string `json:"-"`
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	isJSON := false
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && mt == "application/json" {
		isJSON = true
	}
	fail := func(code int, msg string, req loginRequest) {
		if isJSON {
			jsonError(w, code, msg)
			return
		}
		a.renderLogin(w, code, loginView{Error: msg, Next: safeNext(req.Next), Username: req.Username})
	}

	if ok, wait := a.limiter.allow(a.clientIP(r), a.now()); !ok {
		a.logins.WithLabelValues("rate_limited").Inc()
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		fail(http.StatusTooManyRequests, "Too many attempts. Wait a minute, then try again.", loginRequest{Next: r.URL.Query().Get("next")})
		return
	}

	var req loginRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var err error
	if isJSON {
		err = json.NewDecoder(r.Body).Decode(&req)
	} else if err = r.ParseForm(); err == nil {
		req = loginRequest{Username: r.PostForm.Get("username"), Password: r.PostForm.Get("password"), Next: r.PostForm.Get("next")}
	}
	if err != nil || req.Username == "" || req.Password == "" || len(req.Password) > 1024 {
		a.logins.WithLabelValues("bad_request").Inc()
		fail(http.StatusBadRequest, "Enter a username and a password.", req)
		return
	}

	who, tag, ok := a.authenticate(r.Context(), req.Username, req.Password)
	if !ok {
		a.logins.WithLabelValues("failure").Inc()
		a.log.Warn("login failed", "client", a.clientIP(r))
		req.Password = ""
		fail(http.StatusUnauthorized, "Wrong username or password.", req)
		return
	}
	ck, err := a.issue(who, tag)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "cannot start a session")
		return
	}
	a.logins.WithLabelValues("success").Inc()
	http.SetCookie(w, ck)
	w.Header().Set("Cache-Control", "no-store")
	if isJSON {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, safeNext(req.Next), http.StatusSeeOther)
}

// authenticate checks a login: the users file first, then the accounts of
// crm-service. Every failed check of the file is followed by one question
// to crm-service, whether or not the file knows the name, and crm-service
// hashes once whether or not it knows the name, so the answer time tells
// neither which names exist nor where an account lives. A name of the users
// file never signs in with a CRM password.
func (a *Auth) authenticate(ctx context.Context, user, password string) (principal, string, bool) {
	c := a.creds.Load()
	if a.check(ctx, user, password) {
		return principal{User: user, Role: api.PlatformRoleAdmin, Source: sourceFile, DisplayName: user}, c.tags[user], true
	}
	if a.crm == nil {
		return principal{}, "", false
	}
	res, answered := a.crm.verify(ctx, user, password)
	_, bootstrap := c.users[user]
	if !answered || !res.OK || bootstrap || res.Tag == "" || !userName.MatchString(res.Username) || !api.ValidPlatformRole(string(res.Role)) {
		return principal{}, "", false
	}
	if _, bootstrap := c.users[res.Username]; bootstrap {
		return principal{}, "", false
	}
	return principal{User: res.Username, Role: res.Role, Source: sourceCRM, DisplayName: res.DisplayName}, res.Tag, true
}

// check verifies a password against the users file. An unknown user costs
// as much time as a known one, so the answer time does not reveal which
// names exist.
func (a *Auth) check(ctx context.Context, user, password string) bool {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	case <-ctx.Done():
		return false
	}
	h, known := a.creds.Load().users[user]
	if !known {
		h = a.decoy
	}
	return h.matches(password) && known
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, a.cookie("", -1))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Clear-Site-Data", `"cookies"`)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "application/json" || r.Header.Get("Accept") == "application/json" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// clientIP is the address the login limiter counts. Behind ProxyHops
// proxies it is the entry that the outermost proxy appended to
// X-Forwarded-For; anything further left could be forged by the client.
func (a *Auth) clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	if a.cfg.ProxyHops == 0 {
		return peer
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for h := range strings.SplitSeq(v, ",") {
			hops = append(hops, strings.TrimSpace(h))
		}
	}
	if len(hops) < a.cfg.ProxyHops {
		return peer
	}
	ip, err := netip.ParseAddr(hops[len(hops)-a.cfg.ProxyHops])
	if err != nil {
		return peer
	}
	return ip.String()
}

// limiter is a token bucket per client address.
type limiter struct {
	mu      sync.Mutex
	burst   float64
	every   time.Duration
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(burst int, every time.Duration) *limiter {
	return &limiter{burst: float64(burst), every: every, buckets: map[string]*bucket{}}
}

// allow takes a token, or says how long until the next one.
func (l *limiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= maxLimited {
			l.prune(now)
		}
		if len(l.buckets) >= maxLimited {
			return false, l.every // under a flood of addresses, fail closed
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+float64(now.Sub(b.last))/float64(l.every))
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) * float64(l.every))
}

// prune forgets addresses whose bucket is full again.
func (l *limiter) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.tokens+float64(now.Sub(b.last))/float64(l.every) >= l.burst {
			delete(l.buckets, k)
		}
	}
}

//go:embed login.html
var loginHTML string

//go:embed login.css
var loginCSS []byte

var loginTemplate = template.Must(template.New("login").Parse(loginHTML))

// loginCSP allows the page's own stylesheet and a form that posts here.
const loginCSP = "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

type loginView struct {
	Error, Next, Username string
}

func (a *Auth) loginPage(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	if a.user(r) != "" {
		http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // next went through safeNext: a path on this site only
		return
	}
	a.renderLogin(w, http.StatusOK, loginView{Next: next})
}

func (a *Auth) renderLogin(w http.ResponseWriter, code int, v loginView) {
	var buf bytes.Buffer
	if err := loginTemplate.Execute(&buf, v); err != nil {
		http.Error(w, "login page unavailable", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", loginCSP)
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("X-Robots-Tag", "noindex")
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}

func serveLoginCSS(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(loginCSS)
}
