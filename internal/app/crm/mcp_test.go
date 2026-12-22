package crm

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// mcpFixture is a service with one runtime-generated token per voice agent.
type mcpFixture struct {
	t      *testing.T
	s      *Service
	h      http.Handler
	l1, l2 string
	file   string
}

func newMCP(t *testing.T) *mcpFixture {
	t.Helper()
	f := &mcpFixture{t: t, l1: randomToken(t), l2: randomToken(t), file: filepath.Join(t.TempDir(), "tokens")}
	f.writeTokens(HashToken(telco.AgentAIL1, f.l1), HashToken(telco.AgentAIL2, f.l2))
	f.s = newService(t, Config{MCPTokensFile: f.file, MCPAllowedOrigins: []string{"https://hotline.example.com"}})
	f.h = f.s.MCPHandler()
	return f
}

func (f *mcpFixture) writeTokens(lines ...string) {
	f.t.Helper()
	body := "# agent-id:sha256-hex\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(f.file, []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *mcpFixture) post(token, body string, header ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

type rpcAnswer struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func (f *mcpFixture) rpc(token, method string, params any) rpcAnswer {
	f.t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	rec := f.post(token, string(b))
	if rec.Code != http.StatusOK {
		f.t.Fatalf("%s = %d %s", method, rec.Code, rec.Body)
	}
	var a rpcAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		f.t.Fatal(err)
	}
	return a
}

type toolAnswer struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

func (f *mcpFixture) tool(token, name string, args map[string]any) toolAnswer {
	f.t.Helper()
	a := f.rpc(token, "tools/call", map[string]any{"name": name, "arguments": args})
	if a.Error != nil {
		f.t.Fatalf("%s: rpc error %+v", name, a.Error)
	}
	var t toolAnswer
	if err := json.Unmarshal(a.Result, &t); err != nil {
		f.t.Fatal(err)
	}
	if len(t.Content) != 1 || t.Content[0].Type != "text" || !strings.Contains(t.Content[0].Text, "\nDATA: {") {
		f.t.Errorf("%s content: %+v", name, t.Content)
	}
	return t
}

func TestMCPAuth(t *testing.T) {
	f := newMCP(t)
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	rec := f.post("", init)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != `Bearer realm="hotline-mcp"` {
		t.Fatalf("no token: %d %v", rec.Code, rec.Header())
	}
	if strings.Contains(rec.Body.String(), "oauth") || rec.Header().Get("Mcp-Session-Id") != "" {
		t.Errorf("401 body %s", rec.Body)
	}
	if rec := f.post(randomToken(t), init); rec.Code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d", rec.Code)
	}
	if rec := f.post(f.l1, init); rec.Code != http.StatusOK || rec.Header().Get("Mcp-Session-Id") != "" {
		t.Errorf("valid token: %d %v", rec.Code, rec.Header())
	}
	if got := testutil.ToFloat64(f.s.metrics.MCPAuthFailures); got != 2 {
		t.Errorf("auth failures = %v", got)
	}

	// Rotation: the new token works next to the old one, then the old one
	// stops working, without a restart.
	next := randomToken(t)
	f.writeTokens(HashToken(telco.AgentAIL1, f.l1), HashToken(telco.AgentAIL1, next), HashToken(telco.AgentAIL2, f.l2))
	f.s.tokens.reload(f.s.eng)
	for _, tok := range []string{f.l1, next} {
		if rec := f.post(tok, init); rec.Code != http.StatusOK {
			t.Errorf("during rotation: %d", rec.Code)
		}
	}
	f.writeTokens(HashToken(telco.AgentAIL1, next), HashToken(telco.AgentAIL2, f.l2))
	f.s.tokens.reload(f.s.eng)
	if rec := f.post(f.l1, init); rec.Code != http.StatusUnauthorized {
		t.Errorf("old token after rotation: %d", rec.Code)
	}

	// Ten failures from one address, then the address is refused outright.
	for range 10 {
		f.post("x", init)
	}
	if rec := f.post(next, init); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after ten failures: %d", rec.Code)
	}
}

func TestMCPWire(t *testing.T) {
	f := newMCP(t)
	a := f.rpc(f.l1, "initialize", map[string]any{"protocolVersion": "2025-11-25"})
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	_ = json.Unmarshal(a.Result, &init)
	if init.ProtocolVersion != "2025-11-25" || init.ServerInfo.Name != api.MCPServerName {
		t.Errorf("initialize: %s", a.Result)
	}
	_ = json.Unmarshal(f.rpc(f.l1, "initialize", map[string]any{"protocolVersion": "1999-01-01"}).Result, &init)
	if init.ProtocolVersion != api.MCPDefaultProtocolVersion {
		t.Errorf("unknown version answered %s", init.ProtocolVersion)
	}
	if a := f.rpc(f.l1, "ping", nil); string(a.Result) != "{}" {
		t.Errorf("ping: %s", a.Result)
	}
	if a := f.rpc(f.l1, "resources/list", nil); a.Error == nil || a.Error.Code != api.RPCMethodNotFound {
		t.Errorf("unknown method: %+v", a)
	}
	if rec := f.post(f.l1, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Errorf("notification: %d %q", rec.Code, rec.Body)
	}
	if rec := f.post(f.l1, `{nope`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "-32700") {
		t.Errorf("parse error: %d %s", rec.Code, rec.Body)
	}
	if rec := f.post(f.l1, `{}`, "MCP-Protocol-Version", "2020-01-01"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown protocol header: %d", rec.Code)
	}
	if rec := f.post(f.l1, `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/x"},{"jsonrpc":"2.0","id":2,"method":"ping"}]`); rec.Code != http.StatusOK ||
		!strings.HasPrefix(rec.Body.String(), "[") || strings.Count(rec.Body.String(), `"id"`) != 2 {
		t.Errorf("batch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.post(f.l1, `{}`, "Origin", "https://evil.example.com"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign origin: %d", rec.Code)
	}
	if rec := f.post(f.l1, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Origin", "https://hotline.example.com"); rec.Code != http.StatusOK {
		t.Errorf("allowed origin: %d", rec.Code)
	}
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, httptest.NewRequest(m, "/mcp", nil))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s: %d", m, rec.Code)
		}
	}
}

func toolNames(t *testing.T, f *mcpFixture, token string) []string {
	t.Helper()
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(f.rpc(token, "tools/list", nil).Result, &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range list.Tools {
		names = append(names, tl.Name)
	}
	return names
}

func TestMCPToolsPerAgentAndGolden(t *testing.T) {
	f := newMCP(t)
	if got := toolNames(t, f, f.l1); !slices.Equal(got, api.L1Tools) {
		t.Errorf("level 1 sees %v", got)
	}
	if got := toolNames(t, f, f.l2); !slices.Equal(got, api.AllTools) {
		t.Errorf("level 2 sees %v", got)
	}
	for name, token := range map[string]string{"tools_list_l1.json": f.l1, "tools_list_l2.json": f.l2} {
		var pretty bytes.Buffer
		_ = json.Indent(&pretty, f.rpc(token, "tools/list", nil).Result, "", "  ")
		golden(t, filepath.Join("testdata", "mcp", name), append(pretty.Bytes(), '\n'))
	}
	// Level 1 cannot call a level-2 tool even when it knows the name.
	if a := f.rpc(f.l1, "tools/call", map[string]any{"name": api.ToolDecideCase, "arguments": map[string]any{
		"case_id": "L2-0001", "decision": "approve", "reason": "x"}}); a.Error == nil || a.Error.Code != api.RPCInvalidParams {
		t.Errorf("level 1 decide_case: %+v", a)
	}
}

// Schemas stay flat: primitive types, a description on every property, no
// constructs some LLM providers reject.
func TestMCPSchemasAreFlat(t *testing.T) {
	name := regexp.MustCompile(api.ToolNamePattern)
	if len(toolList) != len(api.AllTools) {
		t.Fatalf("%d tools registered", len(toolList))
	}
	for i, tl := range toolList {
		if tl.Name != api.AllTools[i] || !name.MatchString(tl.Name) || tl.Description == "" || tl.schema == nil {
			t.Errorf("tool %d: %+v", i, tl.Name)
		}
		b, _ := json.Marshal(tl.inputSchema())
		for _, banned := range []string{"$ref", "oneOf", "anyOf", "allOf", "format", "pattern", "additionalProperties", "items"} {
			if strings.Contains(string(b), `"`+banned+`"`) {
				t.Errorf("%s schema uses %s", tl.Name, banned)
			}
		}
		for _, p := range tl.Props {
			if !slices.Contains([]string{"string", "integer", "number", "boolean"}, p.Type) || p.Desc == "" {
				t.Errorf("%s.%s: type %s", tl.Name, p.Name, p.Type)
			}
		}
		for _, r := range tl.Required {
			if !slices.ContainsFunc(tl.Props, func(p prop) bool { return p.Name == r }) {
				t.Errorf("%s requires unknown %s", tl.Name, r)
			}
		}
	}
}

func TestMCPArgumentsAreValidated(t *testing.T) {
	f := newMCP(t)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"missing required", map[string]any{}},
		{"unknown property", map[string]any{"query": "Anna", "extra": 1}},
		{"wrong type", map[string]any{"query": 42}},
	} {
		a := f.rpc(f.l1, "tools/call", map[string]any{"name": api.ToolFindCustomer, "arguments": tc.args})
		if a.Error == nil || a.Error.Code != api.RPCInvalidParams || strings.Contains(a.Error.Message, "42") {
			t.Errorf("%s: %+v", tc.name, a)
		}
	}
	if a := f.rpc(f.l1, "tools/call", map[string]any{"name": "drop_database", "arguments": map[string]any{}}); a.Error == nil || a.Error.Code != api.RPCInvalidParams {
		t.Errorf("unknown tool: %+v", a)
	}
	a := f.rpc(f.l1, "tools/call", map[string]any{"name": api.ToolRunRemoteAction, "arguments": map[string]any{
		"customer_id": "C-1007", "device_id": "D-3001", "action": "format_disk", "verification_id": "x"}})
	if a.Error == nil {
		t.Error("enum not enforced")
	}
	if got := testutil.ToFloat64(f.s.metrics.MCPCalls.WithLabelValues(api.ToolFindCustomer, api.MCPCallError)); got != 3 {
		t.Errorf("error calls counted %v", got)
	}
}

func TestMCPBusinessOutcomes(t *testing.T) {
	f := newMCP(t)
	r := f.tool(f.l1, api.ToolGetCustomerOverview, map[string]any{"customer_id": "C-1007", "verification_id": "VER-guess"})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeVerificationRequired) {
		t.Errorf("unverified: %+v", r)
	}
	r = f.tool(f.l1, api.ToolVerifyCustomerIdentity, map[string]any{"customer_id": "C-9999", "postal_code": "1", "birth_date": "x"})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "not found") {
		t.Errorf("unknown customer is an input error: %+v", r)
	}
	r = f.tool(f.l1, api.ToolVerifyCustomerIdentity, map[string]any{"customer_id": "C-1012", "postal_code": "1700", "birth_date": "1968-06-15"})
	ver, _ := r.StructuredContent["verification_id"].(string)
	if r.IsError || ver == "" || !strings.Contains(r.Content[0].Text, ver) {
		t.Fatalf("verify: %+v", r)
	}
	r = f.tool(f.l1, api.ToolRequestChange, map[string]any{"customer_id": "C-1012", "kind": "credit", "amount_rappen": 18000,
		"reason": "duplicate fee", "verification_id": ver})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeEscalated) || !strings.Contains(r.Content[0].Text, "L2-0004") {
		t.Errorf("escalation is a normal answer: %+v", r)
	}
	r = f.tool(f.l2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": "approve", "reason": "ok"})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeDenied) || r.StructuredContent["trace"] == nil {
		t.Errorf("denied decision: %+v", r)
	}
	if got := testutil.ToFloat64(f.s.metrics.MCPCalls.WithLabelValues(api.ToolDecideCase, string(api.OutcomeDenied))); got != 1 {
		t.Errorf("denied decide_case counted %v", got)
	}
	if testutil.ToFloat64(f.s.metrics.MCPCalls.WithLabelValues(api.ToolRequestChange, string(api.OutcomeEscalated))) != 1 {
		t.Error("escalation not counted")
	}

	// A suspended voice agent can only read its own policy.
	sup := rest{t: t, h: f.s.APIHandler(), persona: telco.AgentSupervisor, user: "admin"}
	sup.ok("PATCH", "/v1/agents/ai-voice-l1/policy", `{"suspended":true}`, nil)
	r = f.tool(f.l1, api.ToolFindCustomer, map[string]any{"query": "Anna"})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeDenied) {
		t.Errorf("suspended agent: %+v", r)
	}
	r = f.tool(f.l1, api.ToolGetMyPolicy, map[string]any{})
	if r.StructuredContent["suspended"] != true {
		t.Errorf("policy of a suspended agent: %+v", r)
	}
}

func golden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -run %s -update)", err, t.Name())
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file; run with -update after checking the change", path)
	}
}

// The five tools of v3 through the wire: the catalog and the coverage check
// need no customer, the timeline and both lifecycle tools a verification.
func TestMCPToolsOfV3(t *testing.T) {
	f := newMCP(t)
	r := f.tool(f.l1, api.ToolListCatalog, map[string]any{})
	if r.IsError || len(r.StructuredContent["products"].([]any)) != 15 || len(r.StructuredContent["retention_offers"].([]any)) != 4 ||
		len(r.Content[0].Text) > 2200 {
		t.Errorf("catalog: %d characters, %+v", len(r.Content[0].Text), r.StructuredContent)
	}
	r = f.tool(f.l1, api.ToolListCatalog, map[string]any{"kind": "internet"})
	if got := r.StructuredContent["products"].([]any); len(got) != 3 || len(r.Content[0].Text) > 1500 {
		t.Errorf("internet products: %+v", got)
	}
	if got := f.tool(f.l1, api.ToolListCatalog, map[string]any{"kind": "hardware"}).StructuredContent["products"].([]any); len(got) != 5 {
		t.Errorf("hardware: %+v", got)
	}
	if a := f.rpc(f.l1, "tools/call", map[string]any{"name": api.ToolListCatalog, "arguments": map[string]any{"kind": "satellite"}}); a.Error == nil {
		t.Error("the kind enum is not enforced")
	}
	r = f.tool(f.l1, api.ToolCheckFiberAvailability, map[string]any{"postal_code": "7000"})
	if r.IsError || r.StructuredContent["recommended_product"] != telco.Product5GHome || r.StructuredContent["fiber_1g"] != false ||
		!strings.Contains(r.Content[0].Text, "Chur") {
		t.Errorf("coverage: %+v", r)
	}
	if r = f.tool(f.l1, api.ToolCheckFiberAvailability, map[string]any{"postal_code": "70"}); !r.IsError {
		t.Errorf("a bad postcode is an input error: %+v", r)
	}

	// Petra's fibre is under notice. Unverified, nothing is told or done.
	const c = "C-1023"
	fiber := telco.Seed().Customers[22].Contracts[0].ID
	tv := telco.Seed().Customers[22].Contracts[1].ID
	for tool, args := range map[string]map[string]any{
		api.ToolGetCustomerTimeline:  {"customer_id": c, "verification_id": "VER-guess"},
		api.ToolScheduleCancellation: {"customer_id": c, "contract_id": tv, "mode": "ordinary", "reason": "x", "verification_id": "VER-guess"},
		api.ToolApplyRetentionOffer:  {"customer_id": c, "contract_id": fiber, "offer_code": "ret_loyalty_50chf", "reason": "x", "verification_id": "VER-guess"},
	} {
		if r = f.tool(f.l1, tool, args); r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeVerificationRequired) {
			t.Errorf("%s unverified: %+v", tool, r)
		}
	}
	r = f.tool(f.l1, api.ToolVerifyCustomerIdentity, map[string]any{"customer_id": c, "postal_code": "8400", "birth_date": "1986-01-09"})
	ver, _ := r.StructuredContent["verification_id"].(string)
	if ver == "" {
		t.Fatalf("verify: %+v", r)
	}
	r = f.tool(f.l1, api.ToolGetCustomerTimeline, map[string]any{"customer_id": c, "verification_id": ver, "limit": 3})
	events, _ := r.StructuredContent["events"].([]any)
	if r.IsError || len(events) != 3 || events[0].(map[string]any)["kind"] != string(api.EventIdentityVerified) || len(r.Content[0].Text) > 1500 {
		t.Errorf("timeline: %+v", r)
	}
	// The level-1 voice AI has no discount: 20 % is denied with the trace, a
	// loyalty credit is its to give.
	r = f.tool(f.l1, api.ToolApplyRetentionOffer, map[string]any{"customer_id": c, "contract_id": fiber, "offer_code": "ret_20_12m",
		"reason": "competitor offer", "verification_id": ver})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeDenied) || r.StructuredContent["trace"] == nil || r.StructuredContent["status"] != api.ContractStatusPendingCancellation {
		t.Errorf("20 %% by level 1: %+v", r)
	}
	r = f.tool(f.l1, api.ToolApplyRetentionOffer, map[string]any{"customer_id": c, "contract_id": fiber, "offer_code": "ret_loyalty_50chf",
		"reason": "stays for the credit", "verification_id": ver})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeOK) || r.StructuredContent["status"] != api.ContractStatusActive ||
		r.StructuredContent["retention_offer_code"] != "ret_loyalty_50chf" {
		t.Errorf("loyalty credit by level 1: %+v", r)
	}
	r = f.tool(f.l1, api.ToolApplyRetentionOffer, map[string]any{"customer_id": c, "contract_id": fiber, "offer_code": "ret_loyalty_50chf",
		"reason": "again", "verification_id": ver})
	if !r.IsError {
		t.Errorf("retaining an active contract is a conflict: %+v", r)
	}
	// Notice on TV Basic: past its minimum term, so 60 days to the month's end.
	r = f.tool(f.l1, api.ToolScheduleCancellation, map[string]any{"customer_id": c, "contract_id": tv, "mode": "ordinary",
		"reason": "watches less TV", "verification_id": ver})
	if r.IsError || r.StructuredContent["outcome"] != string(api.OutcomeOK) || r.StructuredContent["effective_date"] != "2027-02-28" ||
		r.StructuredContent["early_termination_fee_rappen"] != float64(0) || !strings.Contains(r.Content[0].Text, "2027-02-28") {
		t.Errorf("cancellation: %+v", r)
	}
	// The provider's modes are not the voice agent's to use.
	if a := f.rpc(f.l2, "tools/call", map[string]any{"name": api.ToolScheduleCancellation, "arguments": map[string]any{
		"customer_id": c, "contract_id": tv, "mode": "provider_fraud", "reason": "x", "verification_id": ver}}); a.Error == nil || a.Error.Code != api.RPCInvalidParams {
		t.Errorf("provider mode over MCP: %+v", a)
	}
	if got := testutil.ToFloat64(f.s.metrics.MCPCalls.WithLabelValues(api.ToolApplyRetentionOffer, string(api.OutcomeDenied))); got != 1 {
		t.Errorf("denied retention counted %v", got)
	}
	// The invoice tool keeps its v2 shape: the head of each invoice only.
	r = f.tool(f.l1, api.ToolListInvoices, map[string]any{"customer_id": c, "verification_id": ver, "limit": 1})
	inv := r.StructuredContent["invoices"].([]any)[0].(map[string]any)
	if len(inv) != 6 || inv["line_items"] != nil || inv["amount_rappen"] != float64(5900+1500+2900-2500-5000) {
		t.Errorf("invoice over MCP: %+v", inv)
	}
}
