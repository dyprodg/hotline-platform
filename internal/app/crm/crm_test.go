package crm

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func newService(t *testing.T) *Service {
	t.Helper()
	s, err := New(Config{MCPAllowedOrigins: []string{"https://allowed.example.com"}},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func do(h http.Handler, method, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestEveryContractRouteAnswers(t *testing.T) {
	h := newService(t).APIHandler()
	for _, tc := range []struct {
		method, path string
		code         int
		into         any
	}{
		{"GET", "/v1/customers?q=muster&limit=10", 200, &api.Page[api.Customer]{}},
		{"GET", "/v1/customers/C-1007", 200, &api.CustomerOverview{}},
		{"GET", "/v1/customers/C-1007/invoices", 200, &api.Page[api.Invoice]{}},
		{"POST", "/v1/customers/C-1007/devices/D-3001/diagnostics", 200, &api.DiagnosticsResult{}},
		{"POST", "/v1/customers/C-1007/devices/D-3001/actions", 200, &api.RemoteActionResult{}},
		{"POST", "/v1/quotes", 200, &api.QuoteResult{}},
		{"POST", "/v1/changes", 200, &api.ChangeDraft{}},
		{"POST", "/v1/changes/CHG-000123/confirm", 200, &api.Receipt{}},
		{"GET", "/v1/cases?status=pending_l2", 200, &api.Page[api.SecondLevelCase]{}},
		{"GET", "/v1/cases/L2-0004", 200, &api.SecondLevelCase{}},
		{"POST", "/v1/cases/L2-0004/decision", 200, &api.SecondLevelCase{}},
		{"GET", "/v1/agents", 200, &api.Page[api.AgentProfile]{}},
		{"PATCH", "/v1/agents/ai-voice-l1/policy", 200, &api.AgentProfile{}},
		{"GET", "/v1/audit?after=0&limit=200", 200, &api.Page[api.AuditEntry]{}},
		{"GET", "/v1/audit/verify", 200, &api.AuditVerifyResult{}},
		{"POST", "/v1/calllab/runs", 200, &api.CallLabRunResult{}},
		{"POST", "/v1/demo/reset", 501, &api.Error{}},
		{"GET", "/v1/nope", 404, &api.Error{}},
	} {
		rec := do(h, tc.method, tc.path, "{}", "Content-Type", "application/json")
		if rec.Code != tc.code || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		dec := json.NewDecoder(rec.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(tc.into); err != nil {
			t.Errorf("%s %s: %v", tc.method, tc.path, err)
		}
	}
}

func TestEventStreamKeepsTheConnectionOpen(t *testing.T) {
	srv := httptest.NewServer(newService(t).APIHandler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	buf := make([]byte, 64)
	n, err := resp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), ": connected") {
		t.Fatalf("first bytes %q, %v", buf[:n], err)
	}
}

func rpc(t *testing.T, h http.Handler, body string, header ...string) (int, map[string]any) {
	t.Helper()
	rec := do(h, http.MethodPost, "/mcp", body, append([]string{"Content-Type", "application/json"}, header...)...)
	if rec.Body.Len() == 0 {
		return rec.Code, nil
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v: %s", body, err, rec.Body)
	}
	return rec.Code, out
}

func errorCode(out map[string]any) float64 {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(float64)
	return code
}

func TestMCPHandshake(t *testing.T) {
	h := newService(t).MCPHandler()

	code, out := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	res, _ := out["result"].(map[string]any)
	if code != 200 || res["protocolVersion"] != "2025-03-26" || res["serverInfo"].(map[string]any)["name"] != api.MCPServerName {
		t.Fatalf("initialize = %d %v", code, out)
	}
	if _, out = rpc(t, h, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`); out["result"].(map[string]any)["protocolVersion"] != api.MCPDefaultProtocolVersion {
		t.Errorf("unknown version answered with %v", out)
	}
	if code, out = rpc(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted || out != nil {
		t.Errorf("notification = %d %v", code, out)
	}
	if _, out = rpc(t, h, `{"jsonrpc":"2.0","id":"p","method":"ping"}`); out["id"] != "p" || out["result"] == nil {
		t.Errorf("ping = %v", out)
	}

	_, out = rpc(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, "MCP-Protocol-Version", "2025-06-18")
	tools, _ := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) != len(api.AllTools) {
		t.Fatalf("tools/list returned %d tools", len(tools))
	}
	for i, tool := range tools {
		if tool.(map[string]any)["name"] != api.AllTools[i] {
			t.Errorf("tool %d = %v", i, tool)
		}
	}
	if _, out = rpc(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"find_customer","arguments":{}}}`); errorCode(out) != api.RPCInternalError {
		t.Errorf("tools/call = %v", out)
	}
	if _, out = rpc(t, h, `{"jsonrpc":"2.0","id":5,"method":"resources/list"}`); errorCode(out) != api.RPCMethodNotFound {
		t.Errorf("unknown method = %v", out)
	}
}

func TestMCPRefusesBadRequests(t *testing.T) {
	h := newService(t).MCPHandler()
	if code, out := rpc(t, h, `{not json`); code != 400 || errorCode(out) != api.RPCParseError {
		t.Errorf("parse error = %d %v", code, out)
	}
	if _, out := rpc(t, h, `{"jsonrpc":"1.0","id":1,"method":"ping"}`); errorCode(out) != api.RPCInvalidRequest {
		t.Errorf("wrong version = %v", out)
	}
	if code, _ := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "MCP-Protocol-Version", "1999-01-01"); code != 400 {
		t.Errorf("unknown protocol header = %d", code)
	}
	if code, _ := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Origin", "https://evil.example.com"); code != 403 {
		t.Errorf("foreign origin = %d", code)
	}
	if code, _ := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Origin", "https://allowed.example.com"); code != 200 {
		t.Errorf("allowed origin = %d", code)
	}
	if code, _ := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"`+strings.Repeat("x", maxBody)+`"}}`); code != 413 {
		t.Errorf("oversized body = %d", code)
	}
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if rec := do(h, m, "/mcp", ""); rec.Code != 405 || rec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s /mcp = %d", m, rec.Code)
		}
	}
}

func TestMCPBatch(t *testing.T) {
	rec := do(newService(t).MCPHandler(), http.MethodPost, "/mcp",
		`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":2,"method":"ping"}]`)
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out) != 2 || out[0]["id"] != 1.0 || out[1]["id"] != 2.0 {
		t.Fatalf("batch = %d %s", rec.Code, rec.Body)
	}
}

func TestRunMarksReady(t *testing.T) {
	ready := platform.NewReady("starting")
	s, err := New(Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), ready)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for i := 0; ready.Err() != nil; i++ {
		if i > 200 {
			t.Fatal("never ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestNewRegistersTheFrozenMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	if _, err := New(Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), reg, platform.NewReady("test")); err != nil {
		t.Fatal(err)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if len(families) != len(api.MetricNames) {
		t.Errorf("%d metric families, want %d", len(families), len(api.MetricNames))
	}
	if _, err := New(Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), reg, platform.NewReady("test")); err == nil {
		t.Error("a second service on the same registry must fail")
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("CRM_DATA_DIR", "/data")
	t.Setenv("CRM_PUBLIC_WRITES", "true")
	t.Setenv("MCP_TOKENS_FILE", "/etc/hotline/mcp/tokens")
	t.Setenv("MCP_ALLOWED_ORIGINS", "https://a.example.com, ,https://b.example.com")
	c := &platform.Config{}
	cfg := FromEnv(c)
	if c.Err() != nil || cfg.DataDir != "/data" || !cfg.PublicWrites || cfg.MCPTokensFile == "" || len(cfg.MCPAllowedOrigins) != 2 {
		t.Errorf("config = %+v, %v", cfg, c.Err())
	}
}
