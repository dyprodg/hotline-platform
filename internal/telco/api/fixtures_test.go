package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// fixtureTypes maps every fixture to the type it must decode into.
var fixtureTypes = map[string]func() any{
	"customers.json":             func() any { return &Page[Customer]{} },
	"customer_overview.json":     func() any { return &CustomerOverview{} },
	"invoices.json":              func() any { return &Page[Invoice]{} },
	"diagnostics_result.json":    func() any { return &DiagnosticsResult{} },
	"remote_action_request.json": func() any { return &RemoteActionRequest{} },
	"remote_action_result.json":  func() any { return &RemoteActionResult{} },
	"quote_request.json":         func() any { return &QuoteRequest{} },
	"quote_result.json":          func() any { return &QuoteResult{} },
	"change_request.json":        func() any { return &ChangeRequest{} },
	"change_draft.json":          func() any { return &ChangeDraft{} },
	"receipt.json":               func() any { return &Receipt{} },
	"cases.json":                 func() any { return &Page[SecondLevelCase]{} },
	"decision_request.json":      func() any { return &DecisionRequest{} },
	"agents.json":                func() any { return &Page[AgentProfile]{} },
	"agent_policy_patch.json":    func() any { return &AgentPolicyPatch{} },
	"audit.json":                 func() any { return &Page[AuditEntry]{} },
	"audit_verify.json":          func() any { return &AuditVerifyResult{} },
	"event.json":                 func() any { return &CRMEvent{} },
	"calllab_run_request.json":   func() any { return &CallLabRunRequest{} },
	"calllab_run_result.json":    func() any { return &CallLabRunResult{} },
	"monitoring_status.json":     func() any { return &MonitoringStatus{} },
}

// strict decodes exactly one JSON value and refuses unknown fields.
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

func decodeFixture[T any](t *testing.T, name string) T {
	t.Helper()
	b, err := Fixtures.ReadFile("fixtures/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := strict(b, &v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func TestFixturesDecodeStrictly(t *testing.T) {
	files, err := fs.Glob(Fixtures, "fixtures/*.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		name := f[len("fixtures/"):]
		seen[name] = true
		newValue, ok := fixtureTypes[name]
		if !ok {
			t.Errorf("%s: no type listed in fixtureTypes", name)
			continue
		}
		b, err := Fixtures.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := strict(b, newValue()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name := range fixtureTypes {
		if !seen[name] {
			t.Errorf("%s is listed but missing", name)
		}
	}
}

func TestStrictDecodingRefusesDrift(t *testing.T) {
	for _, in := range []string{
		`{"scenario":"router_fault","extra":1}`,
		`{"scenario":"router_fault"} {}`,
		`{"scenario":1}`,
	} {
		if err := strict([]byte(in), &CallLabRunRequest{}); err == nil {
			t.Errorf("accepted %s", in)
		}
	}
}

func TestFixturesUseTheEnumerations(t *testing.T) {
	draft := decodeFixture[ChangeDraft](t, "change_draft.json")
	result := decodeFixture[CallLabRunResult](t, "calllab_run_result.json")
	action := decodeFixture[RemoteActionResult](t, "remote_action_result.json")
	for _, o := range []Outcome{draft.Outcome, result.Outcome, action.Outcome} {
		if !slices.Contains(Outcomes, o) {
			t.Errorf("unknown outcome %q", o)
		}
	}
	if !slices.Contains(CallLabScenarios, result.Scenario) {
		t.Errorf("unknown scenario %q", result.Scenario)
	}
	for _, s := range result.Steps {
		if !slices.Contains(Edges, s.Edge) {
			t.Errorf("step %d: unknown edge %q", s.Seq, s.Edge)
		}
		if s.Tool != "" && !slices.Contains(AllTools, s.Tool) {
			t.Errorf("step %d: unknown tool %q", s.Seq, s.Tool)
		}
	}
	event := decodeFixture[CRMEvent](t, "event.json")
	if !slices.Contains(Edges, event.Edge) || (event.Severity != SeverityNormal && event.Severity != SeverityAnomaly) {
		t.Errorf("event edge %q severity %q", event.Edge, event.Severity)
	}

	agents := decodeFixture[Page[AgentProfile]](t, "agents.json")
	roles := map[Role]AgentProfile{}
	for _, a := range agents.Items {
		roles[a.Role] = a
		for _, k := range a.Policy.AllowedChanges {
			if !slices.Contains(ChangeKinds, k) {
				t.Errorf("%s: unknown change kind %q", a.ID, k)
			}
		}
	}
	for _, r := range Roles {
		if _, ok := roles[r]; !ok {
			t.Errorf("no agent with role %s", r)
		}
	}
	if got := roles[RoleAIVoiceL1].Policy.Tools; !slices.Equal(got, L1Tools) {
		t.Errorf("level-1 voice agent tools = %v, want L1Tools", got)
	}
	if got := roles[RoleAIVoiceL2].Policy.Tools; !slices.Equal(got, L2Tools) {
		t.Errorf("level-2 voice agent tools = %v, want L2Tools", got)
	}
	// The four-eyes rule: the AI never handles these on its own.
	for _, r := range []Role{RoleAIVoiceL1, RoleAIVoiceL2} {
		for _, k := range []ChangeKind{ChangeSIMSwap, ChangeCancellation, ChangeOpticalDispatch} {
			if slices.Contains(roles[r].Policy.AllowedChanges, k) {
				t.Errorf("%s may %s", r, k)
			}
		}
	}
	if roles[RoleAIVoiceL2].Policy.MaxCreditRappen > 10000 {
		t.Errorf("level-2 voice agent may credit more than CHF 100")
	}

	audit := decodeFixture[Page[AuditEntry]](t, "audit.json")
	hex := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for i, e := range audit.Items {
		if !hex.MatchString(e.Prev) || !hex.MatchString(e.Hash) || e.Seq != int64(i+1) {
			t.Errorf("audit entry %d: seq %d prev %q hash %q", i, e.Seq, e.Prev, e.Hash)
		}
		if i > 0 && e.Prev != audit.Items[i-1].Hash {
			t.Errorf("audit entry %d does not chain to its predecessor", e.Seq)
		}
	}
}

func TestToolLists(t *testing.T) {
	name := regexp.MustCompile(ToolNamePattern)
	if len(AllTools) != 19 {
		t.Fatalf("%d tools, the contract has 19", len(AllTools))
	}
	// The 14 tools of v2 keep their names and their order.
	v2 := []string{"find_customer", "verify_customer_identity", "get_customer_overview", "list_invoices",
		"run_diagnostics", "run_remote_action", "quote_bundle", "request_change", "confirm_change",
		"escalate_case", "get_case", "list_l2_queue", "decide_case", "get_my_policy"}
	if !slices.Equal(AllTools[:len(v2)], v2) {
		t.Errorf("the v2 tools changed: %v", AllTools[:len(v2)])
	}
	seen := map[string]bool{}
	for _, n := range AllTools {
		if !name.MatchString(n) || seen[n] {
			t.Errorf("tool %q is invalid or listed twice", n)
		}
		seen[n] = true
	}
	for _, list := range [][]string{L1Tools, L2Tools, ReadOnlyTools} {
		for _, n := range list {
			if !seen[n] {
				t.Errorf("%q is not in AllTools", n)
			}
		}
	}
	for _, n := range []string{ToolListL2Queue, ToolDecideCase} {
		if slices.Contains(L1Tools, n) {
			t.Errorf("level 1 sees %s", n)
		}
	}
	if len(L1Tools) != 17 {
		t.Errorf("level 1 sees %d tools, want 17", len(L1Tools))
	}
	for _, n := range []string{ToolScheduleCancellation, ToolApplyRetentionOffer} {
		if slices.Contains(ReadOnlyTools, n) {
			t.Errorf("%s changes data but is listed as read-only", n)
		}
	}
}

func TestEdgesAreFrozen(t *testing.T) {
	want := []string{
		"caller->ivr", "ivr->queue", "queue->agent", "queue->abandon", "agent->crm",
		"ai_l1->mcp", "mcp->crm", "crm->l2", "l2->crm", "crm->audit",
	}
	got := make([]string, len(Edges))
	for i, e := range Edges {
		got[i] = string(e)
	}
	if !slices.Equal(got, want) {
		t.Errorf("edges = %v, want %v", got, want)
	}
}

func TestRegisterMetricsExportsEveryFrozenName(t *testing.T) {
	reg := prometheus.NewRegistry()
	if _, err := RegisterMetrics(reg); err != nil {
		t.Fatal(err)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range families {
		got = append(got, f.GetName())
	}
	want := slices.Clone(MetricNames)
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("exported %v, want %v", got, want)
	}
	if _, err := RegisterMetrics(reg); err == nil {
		t.Error("registering twice must fail, not panic")
	}
}

// Synthetic data only: IBANs with check digits 00 (never valid), phone
// numbers in +41 00 000 00 xx, example.com addresses.
func TestFixturesAreSynthetic(t *testing.T) {
	iban := regexp.MustCompile(`CH\d\d`)
	phone := regexp.MustCompile(`\+41[ 0-9]*`)
	email := regexp.MustCompile(`[a-z.]+@([a-z.]+)`)
	files, err := fs.Glob(Fixtures, "fixtures/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := Fixtures.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range iban.FindAll(b, -1) {
			if string(m) != "CH00" {
				t.Errorf("%s: IBAN with check digits %s", f, m)
			}
		}
		for _, m := range phone.FindAll(b, -1) {
			if !regexp.MustCompile(`^\+41 00 000 00 \d\d$`).Match(m) {
				t.Errorf("%s: phone number %q", f, m)
			}
		}
		for _, m := range email.FindAllSubmatch(b, -1) {
			if d := string(m[1]); d != "example.com" && !bytes.HasSuffix(m[1], []byte(".example.com")) {
				t.Errorf("%s: e-mail domain %q", f, d)
			}
		}
	}
}
