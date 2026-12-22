package crm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func newService(t *testing.T, cfg Config) *Service {
	t.Helper()
	if cfg.Clock == nil {
		cfg.Clock = telco.NewStepClock(telco.SeedTime, time.Second)
	}
	if cfg.Tokens == nil {
		cfg.Tokens = telco.NewSequentialTokens("TEST")
	}
	s, err := New(cfg, quiet, prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// strict decodes exactly one JSON value and refuses unknown fields, as the
// contract tests do.
func strict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the JSON value")
	}
	return nil
}

type rest struct {
	t       *testing.T
	h       http.Handler
	persona string
	user    string
	// role is sent as X-Hotline-Effective-Role, as wallboard-api's proxy
	// does; empty leaves the header out (trusted tooling).
	role string
	// bootstrap is sent as X-Hotline-Bootstrap-Users.
	bootstrap string
}

func (c rest) do(method, path, body string) *httptest.ResponseRecorder {
	c.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.persona != "" {
		req.Header.Set(personaHeader, c.persona)
	}
	if c.user != "" {
		req.Header.Set(userHeader, c.user)
	}
	if c.role != "" {
		req.Header.Set(effectiveRoleHeader, c.role)
	}
	if c.bootstrap != "" {
		req.Header.Set(bootstrapHeader, c.bootstrap)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// created is ok for a route that answers 201.
func (c rest) created(path, body string, v any) {
	c.t.Helper()
	rec := c.do(http.MethodPost, path, body)
	if rec.Code != http.StatusCreated {
		c.t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body)
	}
	if err := strict(rec.Body.Bytes(), v); err != nil {
		c.t.Fatalf("POST %s does not decode strictly: %v\n%s", path, err, rec.Body)
	}
}

func (c rest) ok(method, path, body string, v any) {
	c.t.Helper()
	rec := c.do(method, path, body)
	if rec.Code != http.StatusOK {
		c.t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		c.t.Errorf("%s %s content type %q", method, path, ct)
	}
	if v != nil {
		if err := strict(rec.Body.Bytes(), v); err != nil {
			c.t.Fatalf("%s %s does not decode strictly: %v\n%s", method, path, err, rec.Body)
		}
	}
}

func (c rest) code(method, path, body string, want int, code api.ErrorCode) {
	c.t.Helper()
	rec := c.do(method, path, body)
	var e api.Error
	if rec.Code != want || strict(rec.Body.Bytes(), &e) != nil || e.Code != code || e.Error == "" {
		c.t.Errorf("%s %s = %d %s, want %d %s", method, path, rec.Code, rec.Body, want, code)
	}
}

// Every route of the contract answers with JSON that decodes strictly into
// the contract type.
func TestEveryContractRouteAnswers(t *testing.T) {
	s := newService(t, Config{})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "admin"}
	l2 := rest{t: t, h: s.APIHandler(), persona: telco.AgentL2, user: "admin"}
	sup := rest{t: t, h: s.APIHandler(), persona: telco.AgentSupervisor, user: "admin"}

	desk.ok("GET", "/v1/customers?q=zürich&limit=3", "", &api.Page[api.Customer]{})
	var all api.Page[api.Customer]
	desk.ok("GET", "/v1/customers?limit=999", "", &all)
	if len(all.Items) != 30 {
		t.Errorf("%d customers", len(all.Items))
	}
	var ov api.CustomerOverview
	desk.ok("GET", "/v1/customers/C-1007", "", &ov)
	if ov.Bundle == nil || ov.Bundle.Name != "Kombi Trio" || ov.Devices[0].ID != "D-3001" {
		t.Errorf("overview: %+v", ov)
	}
	desk.ok("GET", "/v1/customers/C-1007/invoices?limit=2", "", &api.Page[api.Invoice]{})
	var diag api.DiagnosticsResult
	desk.ok("POST", "/v1/customers/C-1007/devices/D-3001/diagnostics", "{}", &diag)
	if diag.Fault != telco.FaultOpticalLowRX || diag.RecommendedAction != string(api.ChangeOpticalDispatch) {
		t.Errorf("diagnostics: %+v", diag)
	}
	desk.ok("POST", "/v1/customers/C-1007/devices/D-3001/actions", `{"action":"reboot_router"}`, &api.RemoteActionResult{})
	var q api.QuoteResult
	desk.ok("POST", "/v1/quotes", `{"customer_id":"C-1007","bundle":"Kombi Quattro","options":["landline","tv_replay"]}`, &q)
	if q.Bundle != "Kombi Quattro" {
		t.Errorf("quote: %+v", q)
	}
	var d api.ChangeDraft
	desk.ok("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":2000,"reason":"roaming"}`, &d)
	desk.ok("POST", "/v1/changes/"+d.ID+"/confirm", "", &api.Receipt{})
	desk.ok("GET", "/v1/cases?status=pending_l2", "", &api.Page[api.SecondLevelCase]{})
	desk.ok("GET", "/v1/cases/L2-0001", "", &api.SecondLevelCase{})
	l2.ok("POST", "/v1/cases/L2-0001/decision", `{"decision":"approve","reason":"confirmed"}`, &api.SecondLevelCase{})
	desk.ok("GET", "/v1/agents", "", &api.Page[api.AgentProfile]{})
	sup.ok("PATCH", "/v1/agents/ai-voice-l1/policy", `{"max_credit_rappen":2000,"suspended":false}`, &api.AgentProfile{})
	var audit api.Page[api.AuditEntry]
	desk.ok("GET", "/v1/audit?after=0&limit=2", "", &audit)
	if len(audit.Items) != 2 || audit.Next == "" {
		t.Errorf("audit page: %+v", audit)
	}
	var v api.AuditVerifyResult
	desk.ok("GET", "/v1/audit/verify", "", &v)
	if !v.OK || v.Entries < 5 {
		t.Errorf("verify: %+v", v)
	}
	var run api.CallLabRunResult
	desk.ok("POST", "/v1/calllab/runs", `{"scenario":"router_fault"}`, &run)
	desk.ok("GET", "/v1/catalog", "", nil)
	sup.ok("POST", "/v1/demo/reset", "{}", &api.AuditEntry{})
	desk.code("GET", "/v1/nope", "", http.StatusNotFound, api.ErrNotFound)
	desk.code("GET", "/v1/customers/C-9999", "", http.StatusNotFound, api.ErrNotFound)
}

func TestWriteGuards(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	anon := rest{t: t, h: h}
	anon.ok("GET", "/v1/customers/C-1001", "", &api.CustomerOverview{})
	anon.code("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":100,"reason":"x"}`, http.StatusForbidden, api.ErrReadOnly)
	anon.ok("POST", "/v1/calllab/runs", `{"scenario":"billing_dispute_small"}`, &api.CallLabRunResult{})

	signed := rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}
	signed.code("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":100,"reason":"x","extra":1}`, http.StatusBadRequest, api.ErrBadRequest)
	rest{t: t, h: h, persona: "nobody", user: "admin"}.code("POST", "/v1/changes", `{}`, http.StatusBadRequest, api.ErrBadRequest)

	req := httptest.NewRequest(http.MethodPost, "/v1/changes", strings.NewReader(`{}`))
	req.Header.Set(userHeader, "admin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("without JSON content type: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/changes", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "cross-origin") {
		t.Errorf("cross-site request: %d %s", rec.Code, rec.Body)
	}

	s.writes = newBucket(2, 0.0001)
	for range 2 {
		signed.do("POST", "/v1/customers/C-1002/devices/D-3001/diagnostics", "{}")
	}
	signed.code("POST", "/v1/quotes", `{"customer_id":"C-1001","bundle":"none"}`, http.StatusTooManyRequests, api.ErrRateLimited)
}

func TestFourEyesOverREST(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	marco := rest{t: t, h: h, persona: telco.AgentL2, user: "marco"}
	var d api.ChangeDraft
	marco.ok("POST", "/v1/changes", `{"customer_id":"C-1017","kind":"sim_swap","reason":"lost phone"}`, &d)
	if d.Outcome != api.OutcomeEscalated || d.CaseID != "L2-0004" {
		t.Fatalf("sim swap by a specialist still needs a second person: %+v", d)
	}
	marco.code("POST", "/v1/cases/L2-0004/decision", `{"decision":"approve","reason":"mine"}`, http.StatusForbidden, api.ErrFourEyes)
	rest{t: t, h: h, persona: telco.AgentAIL2}.code("POST", "/v1/cases/L2-0004/decision", `{"decision":"approve","reason":"x"}`, http.StatusForbidden, api.ErrFourEyes)
	rest{t: t, h: h, persona: telco.AgentL1}.code("POST", "/v1/cases/L2-0004/decision", `{"decision":"approve","reason":"x"}`, http.StatusForbidden, api.ErrForbidden)
	var cs api.SecondLevelCase
	rest{t: t, h: h, persona: telco.AgentSupervisor}.ok("POST", "/v1/cases/L2-0004/decision", `{"decision":"approve","reason":"ok"}`, &cs)
	if cs.Status != api.CaseStatusApproved || cs.DecidedBy != telco.AgentSupervisor {
		t.Errorf("case: %+v", cs)
	}
	rest{t: t, h: h, persona: telco.AgentL1}.code("PATCH", "/v1/agents/ai-voice-l1/policy", `{"max_credit_rappen":1}`, http.StatusForbidden, api.ErrForbidden)
	rest{t: t, h: h, persona: telco.AgentSupervisor}.code("PATCH", "/v1/agents/ai-voice-l2/policy", `{"max_credit_rappen":20000}`, http.StatusBadRequest, api.ErrBadRequest)
	rest{t: t, h: h, persona: telco.AgentL1}.code("POST", "/v1/demo/reset", `{}`, http.StatusForbidden, api.ErrForbidden)
	// The voice AI persona on the desk still needs a verification.
	rest{t: t, h: h, persona: telco.AgentAIL1}.code("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":100,"reason":"x"}`,
		http.StatusForbidden, api.ErrVerificationRequired)
	var vr telco.VerifyResult
	rest{t: t, h: h, persona: telco.AgentAIL1}.ok("POST", "/v1/customers/C-1001/verify", `{"postal_code":"3011","birth_date":"1984-03-12"}`, &vr)
	rest{t: t, h: h, persona: telco.AgentAIL1}.ok("POST", "/v1/changes",
		`{"customer_id":"C-1001","kind":"credit","amount_rappen":100,"reason":"x","verification_id":"`+vr.VerificationID+`"}`, &d)
	if d.Outcome != api.OutcomeDraft {
		t.Errorf("verified voice persona: %+v", d)
	}
}

func TestEventStream(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	srv := httptest.NewServer(s.APIHandler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/events", nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Scan() // retry
	lines.Scan() // : connected
	if got := testutil.ToFloat64(s.metrics.EventStreamClients); got != 1 {
		t.Errorf("stream clients = %v", got)
	}
	post, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/customers/C-1007/devices/D-3001/diagnostics", strings.NewReader("{}"))
	post.Header.Set("Content-Type", "application/json")
	if r, err := srv.Client().Do(post); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("diagnostics: %v %v", r, err)
	} else {
		_ = r.Body.Close()
	}
	for lines.Scan() {
		line := lines.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev api.CRMEvent
		if err := strict([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Kind != api.EventDiagnosticsRun || ev.Edge != api.EdgeAgentCRM || ev.Severity != api.SeverityAnomaly || ev.CustomerID != "C-1007" || ev.Seq == 0 {
			t.Errorf("event %+v", ev)
		}
		return
	}
	t.Fatal("no event arrived")
}

func TestMetricsFollowTheDomain(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "admin"}
	if got := testutil.ToFloat64(s.metrics.CasesPending); got != 3 {
		t.Errorf("pending at start = %v", got)
	}
	var d api.ChangeDraft
	desk.ok("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":9000,"reason":"outage"}`, &d)
	desk.ok("POST", "/v1/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":1000,"reason":"outage"}`, &d)
	desk.ok("POST", "/v1/changes/"+d.ID+"/confirm", "", nil)
	if got := testutil.ToFloat64(s.metrics.CasesPending); got != 4 {
		t.Errorf("pending = %v", got)
	}
	for outcome, want := range map[api.Outcome]float64{api.OutcomeEscalated: 1, api.OutcomeDraft: 1, api.OutcomeConfirmed: 1} {
		if got := testutil.ToFloat64(s.metrics.Changes.WithLabelValues("credit", string(outcome))); got != want {
			t.Errorf("changes credit/%s = %v", outcome, got)
		}
	}
	if got := testutil.ToFloat64(s.metrics.AuditEntries); got != 3 {
		t.Errorf("audit entries = %v", got)
	}
	if got := testutil.ToFloat64(s.metrics.AuditChainValid); got != 1 {
		t.Errorf("chain valid = %v", got)
	}
	if got := testutil.ToFloat64(s.metrics.HTTPResponses.WithLabelValues("api", "2xx")); got != 3 {
		t.Errorf("2xx = %v", got)
	}
}

// The journal survives a restart: the same state, the same head, a valid
// chain; a flipped byte on disk makes verification fail and writes stop.
func TestJournalAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s := newService(t, Config{DataDir: dir, PublicWrites: true})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "admin"}
	var d api.ChangeDraft
	desk.ok("POST", "/v1/changes", `{"customer_id":"C-1008","kind":"add_option","target":"tv_basic","reason":"trio"}`, &d)
	desk.ok("POST", "/v1/changes/"+d.ID+"/confirm", "", nil)
	want, head := s.eng.Fingerprint(), func() string { _, h := s.eng.Head(); return h }()
	_ = s.journal.Close()

	s2 := newService(t, Config{DataDir: dir, PublicWrites: true})
	if s2.eng.Fingerprint() != want {
		t.Fatal("state differs after restart")
	}
	var v api.AuditVerifyResult
	rest{t: t, h: s2.APIHandler()}.ok("GET", "/v1/audit/verify", "", &v)
	if !v.OK || v.Head != head || v.Entries != 2 {
		t.Fatalf("verify after restart: %+v", v)
	}

	path := filepath.Join(dir, journalName)
	b, _ := os.ReadFile(path)
	i := bytes.Index(b, []byte(`"tv_basic"`))
	b[i+1] = 'X'
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	rest{t: t, h: s2.APIHandler()}.ok("GET", "/v1/audit/verify", "", &v)
	if v.OK || v.FailedAtSeq != 1 {
		t.Fatalf("verify after tampering: %+v", v)
	}
	if got := testutil.ToFloat64(s2.metrics.AuditChainValid); got != 0 {
		t.Errorf("chain valid gauge = %v", got)
	}
	rest{t: t, h: s2.APIHandler(), persona: telco.AgentL1, user: "admin"}.code("POST", "/v1/customers/C-1007/devices/D-3001/diagnostics", "{}",
		http.StatusServiceUnavailable, api.ErrUnavailable)
	_ = s2.journal.Close()
}

func TestRunMarksReady(t *testing.T) {
	ready := platform.NewReady("test")
	s, err := New(Config{}, quiet, prometheus.NewRegistry(), ready)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for ready.Err() != nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if ready.Err() != nil {
		t.Error("not ready")
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestNewRegistersTheFrozenMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	if _, err := New(Config{}, quiet, reg, platform.NewReady("test")); err != nil {
		t.Fatal(err)
	}
	families, _ := reg.Gather()
	got := map[string]bool{}
	for _, f := range families {
		got[f.GetName()] = true
	}
	for _, n := range api.MetricNames {
		if !got[n] {
			t.Errorf("%s not exported", n)
		}
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("CRM_DATA_DIR", "/data")
	t.Setenv("CRM_PUBLIC_WRITES", "true")
	t.Setenv("MCP_TOKENS_FILE", "/etc/hotline/mcp/tokens")
	t.Setenv("MCP_ALLOWED_ORIGINS", " https://a.example.com , ,https://b.example.com")
	cfg := FromEnv(&platform.Config{})
	if cfg.DataDir != "/data" || !cfg.PublicWrites || cfg.MCPTokensFile != "/etc/hotline/mcp/tokens" || len(cfg.MCPAllowedOrigins) != 2 {
		t.Errorf("%+v", cfg)
	}
}

// randomToken makes a bearer token at run time; no token is ever written
// into the repository.
func randomToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
