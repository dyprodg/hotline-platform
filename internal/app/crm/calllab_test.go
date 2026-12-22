package crm

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Each scenario ends as scripted, gives the same transcript on every run,
// leaves the shared state alone and matches its golden MCP transcript in
// testdata/mcp/<scenario>.jsonl (request and response of every tools/call).
func TestCallLabScenarios(t *testing.T) {
	want := map[string]api.Outcome{
		api.CallLabRouterFault:         api.OutcomeApproved,
		api.CallLabBillingDisputeSmall: api.OutcomeConfirmed,
		api.CallLabBillingDisputeLarge: api.OutcomeApproved,
		api.CallLabSIMSwap:             api.OutcomeApproved,
		api.CallLabPlanUpgrade:         api.OutcomeConfirmed,
		CallLabTVBoxFreeze:             api.OutcomeOK,
	}
	s := newService(t, Config{})
	before := s.eng.Fingerprint()
	events, cancel := s.eng.Hub().Subscribe(1024)
	defer cancel()
	for _, sc := range labScenarios {
		t.Run(sc, func(t *testing.T) {
			res, ex, err := s.runCallLab(sc)
			if err != nil {
				t.Fatal(err)
			}
			again, ex2, _ := s.runCallLab(sc)
			a, _ := json.Marshal(res)
			b, _ := json.Marshal(again)
			if !bytes.Equal(a, b) {
				t.Fatal("two runs gave different transcripts")
			}
			if res.Outcome != want[sc] {
				t.Errorf("outcome %s, want %s", res.Outcome, want[sc])
			}
			for i, st := range res.Steps {
				if st.Seq != i+1 || !slices.Contains(api.Edges, st.Edge) || (st.Tool != "" && !slices.Contains(api.AllTools, st.Tool)) {
					t.Errorf("step %+v", st)
				}
			}
			var lines bytes.Buffer
			for i, e := range ex {
				if !bytes.Equal(e.Response, ex2[i].Response) {
					t.Errorf("exchange %d differs between runs", i)
				}
				var resp struct {
					Result toolAnswer `json:"result"`
				}
				_ = json.Unmarshal(e.Response, &resp)
				if n := len(resp.Result.Content[0].Text); n > 1500 {
					t.Errorf("exchange %d: %d characters is too long for a voice turn", i, n)
				}
				b, _ := json.Marshal(e)
				lines.Write(append(b, '\n'))
			}
			golden(t, filepath.Join("testdata", "mcp", sc+".jsonl"), lines.Bytes())
		})
	}
	if s.eng.Fingerprint() != before {
		t.Error("Call Lab changed the shared state")
	}
	if seq, _ := s.eng.Head(); seq != 0 {
		t.Errorf("Call Lab wrote %d lines to the shared journal", seq)
	}
	if len(events) == 0 {
		t.Error("Call Lab events do not reach the live stream")
	}
	if _, _, err := s.runCallLab("free_text"); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Errorf("unknown scenario: %v", err)
	}
}

// The escalation scenarios carry the policy trace the inspector shows.
func TestCallLabShowsThePolicyTrace(t *testing.T) {
	s := newService(t, Config{})
	res, _, err := s.runCallLab(api.CallLabBillingDisputeLarge)
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, st := range res.Steps {
		for _, tr := range st.Trace {
			if tr.Result != api.TraceAllow {
				rules = append(rules, tr.Rule+"="+tr.Result)
			}
		}
	}
	for _, want := range []string{"credit.max_l1=escalate", "ai_l2.credit_cap=deny"} {
		if !slices.Contains(rules, want) {
			t.Errorf("trace lacks %s: %v", want, rules)
		}
	}
}
