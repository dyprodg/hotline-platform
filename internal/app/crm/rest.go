package crm

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Identity headers set by wallboard-api's proxy. They are trusted only on
// this port, which only the proxy reaches (NetworkPolicy).
const (
	userHeader    = "X-Hotline-User"
	personaHeader = "X-Hotline-Persona"
	// effectiveRoleHeader is the platform role the signed-in account acts
	// in (an administrator may view the dashboard as another role; the
	// account's own role travels in X-Hotline-Role). Without it the caller
	// is trusted tooling on the internal port and acts as an administrator.
	effectiveRoleHeader = "X-Hotline-Effective-Role"
	// bootstrapHeader lists the accounts of wallboard-api's users file.
	bootstrapHeader = "X-Hotline-Bootstrap-Users"
	anonymous       = "anonymous"
	defaultPersona  = telco.AgentL1
	maxStreams      = 200
	// internalPrefix marks routes for wallboard-api itself, never proxied.
	internalPrefix = "/v1/internal/"
)

// APIHandler returns the internal REST API (port 8080).
func (s *Service) APIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/customers", s.listCustomers)
	mux.HandleFunc("GET /v1/customers/{id}", s.overview)
	mux.HandleFunc("GET /v1/customers/{id}/invoices", s.invoices)
	mux.HandleFunc("POST /v1/customers/{id}/verify", s.verify)
	mux.HandleFunc("POST /v1/customers/{id}/devices/{dev}/diagnostics", s.diagnostics)
	mux.HandleFunc("POST /v1/customers/{id}/devices/{dev}/actions", s.action)
	mux.HandleFunc("GET /v1/catalog", s.catalog)
	mux.HandleFunc("POST /v1/quotes", s.quote)
	mux.HandleFunc("POST /v1/changes", s.change)
	mux.HandleFunc("POST /v1/changes/{id}/confirm", s.confirm)
	mux.HandleFunc("GET /v1/cases", s.cases)
	mux.HandleFunc("GET /v1/cases/{id}", s.getCase)
	mux.HandleFunc("POST /v1/cases/{id}/decision", s.decide)
	mux.HandleFunc("GET /v1/agents", s.agents)
	mux.HandleFunc("PATCH /v1/agents/{id}/policy", s.patchPolicy)
	mux.HandleFunc("GET /v1/audit", s.audit)
	mux.HandleFunc("GET /v1/audit/verify", s.auditVerify)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("POST /v1/calllab/runs", s.callLab)
	mux.HandleFunc("POST /v1/demo/reset", s.reset)
	s.routesV3(mux)
	s.routesWFM(mux)
	s.routesInbox(mux)
	s.routesArena(mux)
	s.routesV4(mux)
	s.routesStorefront(mux)
	s.routesWarRoom(mux)
	s.routesEdu(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
	})
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, api.ErrForbidden, "cross-origin request refused")
	}))
	return s.count("api", limitBody(cop.Handler(s.guardWrites(mux))))
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// guardWrites requires JSON on every unsafe request, bounds the write rate
// and keeps anonymous visitors read-only unless public writes are on.
// Call Lab runs on a throwaway fork and stays open to everyone.
func (s *Service) guardWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !unsafeMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		// A DELETE without a body has nothing to type, and a browser never
		// sends one across origins without a preflight.
		bodiless := r.Method == http.MethodDelete && r.ContentLength == 0
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); !bodiless && (err != nil || mt != "application/json") {
			writeError(w, http.StatusUnsupportedMediaType, api.ErrUnsupportedMediaType, "send Content-Type: application/json")
			return
		}
		// A login check changes nothing; its own limits apply (authVerify).
		if strings.HasPrefix(r.URL.Path, internalPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		if !s.writes.allow() {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "too many writes; try again in a second")
			return
		}
		if !allowAnonymousPost(r.URL.Path) && !publicPath(r.URL.Path) && r.URL.Path != "/v1/wfm/simulate-routing" && !s.cfg.PublicWrites && user(r) == anonymous {
			writeError(w, http.StatusForbidden, api.ErrReadOnly, "sign in to change the shared demo data; Call Lab works without")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func user(r *http.Request) string {
	u := r.Header.Get(userHeader)
	if u == "" {
		return anonymous
	}
	return u
}

// caller resolves the persona; unknown personas are refused.
func (s *Service) caller(w http.ResponseWriter, r *http.Request) (telco.Caller, bool) {
	persona := r.Header.Get(personaHeader)
	if persona == "" {
		persona = defaultPersona
	}
	if _, ok := s.eng.Agent(persona); !ok {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown persona")
		return telco.Caller{}, false
	}
	return telco.Caller{Agent: persona, Via: telco.ViaREST, User: user(r)}, true
}

// decode reads exactly one JSON object and refuses unknown fields. An
// empty body is an empty object.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, api.ErrBadRequest, "request body too large")
		return false
	}
	if len(bytes.TrimSpace(b)) == 0 {
		b = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "invalid JSON body")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "invalid JSON body")
		return false
	}
	return true
}

var statusOf = map[api.ErrorCode]int{
	api.ErrBadRequest:           http.StatusBadRequest,
	api.ErrUnsupportedMediaType: http.StatusUnsupportedMediaType,
	api.ErrNotFound:             http.StatusNotFound,
	api.ErrForbidden:            http.StatusForbidden,
	api.ErrReadOnly:             http.StatusForbidden,
	api.ErrFourEyes:             http.StatusForbidden,
	api.ErrVerificationRequired: http.StatusForbidden,
	api.ErrConflict:             http.StatusConflict,
	api.ErrRateLimited:          http.StatusTooManyRequests,
	api.ErrNotImplemented:       http.StatusNotImplemented,
	api.ErrUnavailable:          http.StatusServiceUnavailable,
	api.ErrInternal:             http.StatusInternalServerError,
}

// fail answers a domain error. Messages are the domain's fixed sentences;
// foreign errors never leak.
func (s *Service) fail(w http.ResponseWriter, err error) {
	code := telco.CodeOf(err)
	msg := err.Error()
	if code == api.ErrInternal {
		s.log.Error("crm request failed", "err", logSafe(err.Error()))
		msg = "internal error"
	}
	writeError(w, statusOf[code], code, msg)
}

// limit reads ?limit=, clamped to [1, max].
func limit(r *http.Request, def, maxLimit int) int {
	n, err := strconv.ParseInt(r.URL.Query().Get("limit"), 10, 32)
	if err != nil || n < 1 {
		return def
	}
	return int(min(n, int64(maxLimit)))
}

func (s *Service) listCustomers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 100 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "query too long")
		return
	}
	writeJSON(w, http.StatusOK, api.Page[api.Customer]{Items: s.eng.Customers(q, limit(r, api.MaxPageLimit, api.MaxPageLimit))})
}

func (s *Service) overview(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	ov, err := s.eng.Overview(c, r.PathValue("id"), r.URL.Query().Get("verification_id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Service) invoices(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	inv, err := s.eng.Invoices(c, r.PathValue("id"), r.URL.Query().Get("verification_id"), limit(r, 12, api.MaxPageLimit))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.Page[api.Invoice]{Items: inv})
}

func (s *Service) verify(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		PostalCode string `json:"postal_code"`
		BirthDate  string `json:"birth_date"`
	}
	if !decode(w, r, &body) {
		return
	}
	res, err := s.eng.Verify(c, r.PathValue("id"), body.PostalCode, body.BirthDate)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) diagnostics(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		VerificationID string `json:"verification_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	res, err := s.eng.Diagnostics(c, r.PathValue("id"), r.PathValue("dev"), body.VerificationID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) action(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req api.RemoteActionRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.eng.RemoteAction(c, r.PathValue("id"), r.PathValue("dev"), req)
	if err != nil {
		s.fail(w, err)
		return
	}
	if res.Outcome == api.OutcomeVerificationRequired {
		writeError(w, http.StatusForbidden, api.ErrVerificationRequired, "verify the caller first")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// catalog answers the live catalog: products (archived ones with active
// false), Kombi bundles, the Family Advantage, retention offers and price
// announcements.
func (s *Service) catalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Catalog())
}

func (s *Service) quote(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req api.QuoteRequest
	if !decode(w, r, &req) {
		return
	}
	q, err := s.eng.Quote(c, req, r.URL.Query().Get("verification_id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func (s *Service) change(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req api.ChangeRequest
	if !decode(w, r, &req) {
		return
	}
	d, err := s.eng.RequestChange(c, req, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	if d.Outcome == api.OutcomeVerificationRequired {
		writeError(w, http.StatusForbidden, api.ErrVerificationRequired, "verify the caller first")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Service) confirm(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct{}
	if !decode(w, r, &body) {
		return
	}
	rc, err := s.eng.Confirm(c, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rc)
}

func (s *Service) cases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", api.CaseStatusPendingL2, api.CaseStatusApproved, api.CaseStatusRejected:
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "status must be pending_l2, approved or rejected")
		return
	}
	writeJSON(w, http.StatusOK, api.Page[api.SecondLevelCase]{Items: s.eng.Cases(status, q.Get("customer_id"), limit(r, api.MaxPageLimit, api.MaxPageLimit))})
}

func (s *Service) getCase(w http.ResponseWriter, r *http.Request) {
	cs, err := s.eng.Case(r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Service) decide(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req api.DecisionRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.eng.Decide(c, r.PathValue("id"), req)
	if err != nil {
		s.fail(w, err)
		return
	}
	if res.Outcome == api.OutcomeDenied {
		writeError(w, http.StatusForbidden, res.Code, res.Reason)
		return
	}
	writeJSON(w, http.StatusOK, res.Case)
}

func (s *Service) agents(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, api.Page[api.AgentProfile]{Items: s.eng.Agents()})
}

func (s *Service) patchPolicy(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var p api.AgentPolicyPatch
	if !decode(w, r, &p) {
		return
	}
	a, dec, err := s.eng.PatchPolicy(c, r.PathValue("id"), p)
	if err != nil {
		s.fail(w, err)
		return
	}
	if dec.Outcome == api.OutcomeDenied {
		writeError(w, statusOf[dec.Code], dec.Code, dec.Reason)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Service) audit(w http.ResponseWriter, r *http.Request) {
	after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if err != nil || after < 0 {
		after = 0
	}
	writeJSON(w, http.StatusOK, s.eng.Audit(after, limit(r, api.MaxAuditPageLimit, api.MaxAuditPageLimit)))
}

func (s *Service) auditVerify(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.VerifyAudit())
}

func (s *Service) reset(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	en, err := s.eng.Reset(c)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.wfm.Reset()
	s.inbox.Reset()
	s.autoRes.Reset()
	s.roleplay.Reset()
	s.finops.Reset()
	s.voice.reset()
	s.shop.reset()
	s.edu.reset()
	s.chaosReset()
	s.log.Info("demo reset", "seq", en.Seq)
	writeJSON(w, http.StatusOK, en)
}

// events streams CRM events as server-sent events (event: crm).
func (s *Service) events(w http.ResponseWriter, r *http.Request) {
	if s.eng.Hub().Subscribers() >= maxStreams {
		writeError(w, http.StatusServiceUnavailable, api.ErrUnavailable, "too many event streams")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	events, cancel := s.eng.Hub().Subscribe(64)
	defer cancel()
	s.metrics.EventStreamClients.Inc()
	defer s.metrics.EventStreamClients.Dec()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "retry: 3000\n: connected\n\n"); err != nil {
		return
	}
	_ = rc.Flush()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		var chunk []byte
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			chunk = []byte(": keep-alive\n\n")
		case ev, ok := <-events:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			chunk = append(append([]byte("event: crm\ndata: "), b...), '\n', '\n')
		}
		if _, err := w.Write(chunk); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
