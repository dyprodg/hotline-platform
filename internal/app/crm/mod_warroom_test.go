package crm

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/acd"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestWarRoomSLAPenaltyTicker(t *testing.T) {
	s, at := liveService(t, 10)
	sup := rest{t: t, h: s.APIHandler(), user: "sam", role: string(api.PlatformRoleSupervisor)}

	var calm warroomSnapshot
	decodeLoose(t, sup.do(http.MethodGet, "/v1/warroom/snapshot", ""), &calm)
	if !calm.Synthetic || len(calm.Contracts) != len(b2bContracts) || len(calm.Sites) != 4 || len(calm.Briefing.Sentences) != 3 {
		t.Fatalf("snapshot shape: %+v", calm)
	}

	// Starve the fiber and business queues: everyone off but two agents.
	var off []string
	for _, a := range s.v4.acd.eng.Agents() {
		if a.ID != "a-zh-01" && a.ID != "a-ge-01" {
			off = append(off, a.ID)
		}
	}
	s.v4.acd.eng.Apply(opsapi.Command{Type: opsapi.CmdAgentSetPresence, AgentIDs: off, Args: map[string]any{"presence": string(opsapi.PresenceBreak)}, Reason: "test"})
	s.v4.acd.mu.Lock()
	s.v4.acd.surge["VQ_FIBER_TECH_DE"], s.v4.acd.surge["VQ_BUSINESS_VIP"] = 4, 4
	s.v4.acd.mu.Unlock()

	prev := calm.PenaltyCHF
	var last warroomSnapshot
	for i := 0; i < 40; i++ {
		at = at.Add(30 * time.Second)
		s.tickV4(at)
		if i%4 != 3 {
			continue
		}
		decodeLoose(t, sup.do(http.MethodGet, "/v1/warroom/snapshot", ""), &last)
		if last.PenaltyCHF < prev {
			t.Fatalf("ticker fell from %.2f to %.2f", prev, last.PenaltyCHF)
		}
		prev = last.PenaltyCHF
	}
	if last.PenaltyCHF <= calm.PenaltyCHF || len(last.Ticks) == 0 {
		t.Fatalf("ticker did not rise: %.2f -> %.2f, %d ticks", calm.PenaltyCHF, last.PenaltyCHF, len(last.Ticks))
	}
	// The ticker is the sum of the contract highs and each high matches the ladder.
	var sum float64
	for _, c := range last.Contracts {
		sum += c.CreditCHF
	}
	if diff := sum - last.PenaltyCHF; diff > 0.01 || diff < -0.01 {
		t.Fatalf("contracts sum %.2f, ticker %.2f", sum, last.PenaltyCHF)
	}
	for _, c := range b2bContracts {
		var max int64
		for _, k := range s.v4.acd.eng.QueueKPIs() {
			if k.VQID == c.VQID {
				max = acd.Accrue(c, acd.Measurement{SLPct: k.SLPct, AbandonPct: k.AbandonRatePct, Contacts: k.Answered + k.Abandoned}).CreditRappen
			}
		}
		for _, got := range last.Contracts {
			if got.ContractID == c.ID && got.CreditRappen < max {
				t.Fatalf("%s: ticker %d below live accrual %d", c.ID, got.CreditRappen, max)
			}
		}
	}
	if !strings.HasPrefix(last.PenaltyText, "CHF ") || !strings.Contains(last.Briefing.Sentences[1], "breaching") {
		t.Fatalf("briefing %q, text %q", last.Briefing.Sentences, last.PenaltyText)
	}
	if got := chfText(4380); got != "CHF 4'380" {
		t.Fatalf("chfText = %q", got)
	}
	if got := chfText(1234567.4); got != "CHF 1'234'567" {
		t.Fatalf("chfText = %q", got)
	}
}

func TestChaosZurichFiberCutSteps(t *testing.T) {
	s, at := liveService(t, 5)
	h := s.APIHandler()
	sup := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	agent := rest{t: t, h: h, user: "lea", role: string(api.PlatformRoleAgentL1)}
	if rec := agent.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"trigger"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("agent may trigger chaos: %d", rec.Code)
	}
	if rec := sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"explode"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad action = %d", rec.Code)
	}

	type resp struct {
		Chaos chaosState `json:"chaos"`
		Sites []acd.Site `json:"sites"`
	}
	var r resp
	decodeLoose(t, sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"trigger","scenario":"fiber_cut_zh"}`), &r)
	if r.Chaos.Step != 1 || r.Chaos.Total != 7 || !r.Chaos.Active || r.Chaos.Title != "Glasfaserschnitt Zürich-Altstetten" || !r.Chaos.Steps[0].Done || r.Chaos.Steps[1].Done {
		t.Fatalf("after trigger: %+v", r.Chaos)
	}
	if s.v4.acd.surgeFactor("VQ_FIBER_TECH_DE") != 3 {
		t.Fatal("step 1 did not triple Fiber DE")
	}
	siteUp := func(id string) bool {
		for _, st := range s.v4.acd.eng.Sites() {
			if st.ID == id {
				return st.Up
			}
		}
		return false
	}
	wantAction := []string{"incident.start", "arrivals.burst", "flow.emergency", "integration.fault", "site.down", "narrate", "twin.fork"}
	for step := 2; step <= 7; step++ {
		decodeLoose(t, sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"step"}`), &r)
		if r.Chaos.Step != step || r.Chaos.Steps[step-1].Action != wantAction[step-1] || !r.Chaos.Steps[step-1].Done {
			t.Fatalf("step %d: %+v", step, r.Chaos)
		}
		at = at.Add(20 * time.Second)
		s.tickV4(at)
		switch step {
		case 3:
			if !s.v4.acd.eng.QueueEmergency("VQ_FIBER_TECH_DE") {
				t.Fatal("step 3 did not switch on the outage announcement")
			}
		case 5:
			if siteUp("site_zh") {
				t.Fatal("step 5 did not take Zürich down")
			}
			var wr warroomSnapshot
			decodeLoose(t, sup.do(http.MethodGet, "/v1/warroom/snapshot", ""), &wr)
			if wr.Briefing.RootCause != "fiber_cut_zh" || !strings.Contains(wr.Briefing.Sentences[0], "fiber cut Zürich-Altstetten") ||
				wr.Briefing.Recommendation.Strategy != acd.StrategyOverflow {
				t.Fatalf("briefing during the cut: %+v", wr.Briefing)
			}
			for _, st := range wr.Sites {
				if st.ID == "site_zh" && (st.Up || st.Status != "down") {
					t.Fatalf("zh status %+v", st)
				}
			}
		}
	}
	if r.Chaos.TwinLink == "" {
		t.Fatal("step 7 has no twin link")
	}
	if rec := sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"step"}`); rec.Code != http.StatusConflict {
		t.Fatalf("step 8 = %d", rec.Code)
	}
	decodeLoose(t, sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"reset"}`), &r)
	if r.Chaos.Step != 0 || r.Chaos.Active || !siteUp("site_zh") || s.v4.acd.surgeFactor("VQ_FIBER_TECH_DE") != 1 || s.v4.acd.eng.QueueEmergency("VQ_FIBER_TECH_DE") {
		t.Fatalf("reset left traces: %+v", r.Chaos)
	}
	// Triggering again restarts at step 1.
	decodeLoose(t, sup.do(http.MethodPost, "/v1/chaos/scenario", `{"action":"trigger"}`), &r)
	if r.Chaos.Step != 1 {
		t.Fatalf("re-trigger at step %d", r.Chaos.Step)
	}
}

func TestTwinRunEndpoint(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	sup := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	if rec := (rest{t: t, h: h, user: "lea", role: string(api.PlatformRoleAgentL1)}).do(http.MethodPost, "/v1/twin/run", `{"strategy":"add_agents"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("agent may run the twin: %d", rec.Code)
	}
	for _, bad := range []string{`{"strategy":"baseline"}`, `{"strategy":"add_agents","rewind_min":100}`, `{"strategy":"add_agents","agents":50}`, `{"strategy":"add_agents","vq":"VQ_NOPE"}`} {
		if rec := sup.do(http.MethodPost, "/v1/twin/run", bad); rec.Code == http.StatusOK {
			t.Fatalf("%s accepted", bad)
		}
	}
	type twinResp struct {
		Result acd.TwinResult `json:"result"`
	}
	var a, b twinResp
	body := `{"strategy":"add_agents","rewind_min":42,"horizon_min":45,"agents":5}`
	decodeLoose(t, sup.do(http.MethodPost, "/v1/twin/run", body), &a)
	decodeLoose(t, sup.do(http.MethodPost, "/v1/twin/run", body), &b)
	if !reflect.DeepEqual(a.Result.Delta, b.Result.Delta) || a.Result.Checkpoint.Fingerprint != b.Result.Checkpoint.Fingerprint {
		t.Fatal("twin endpoint not deterministic")
	}
	if a.Result.Delta.SLPp <= 0 || a.Result.Delta.PenaltySavedCHF <= 0 || len(a.Result.WhatIf.Curve) != 45 {
		t.Fatalf("delta %+v, curve %d", a.Result.Delta, len(a.Result.WhatIf.Curve))
	}
	// The briefing quotes the twin once it ran.
	var wr warroomSnapshot
	s.warroom.mu.Lock()
	_, cached := s.warroom.lastTwin[acd.StrategyAddAgents]
	s.warroom.mu.Unlock()
	decodeLoose(t, sup.do(http.MethodGet, "/v1/warroom/snapshot", ""), &wr)
	if !cached {
		t.Fatal("twin result not cached for the briefing")
	}
	for _, st := range []string{"ring_expand", "overflow"} {
		var r twinResp
		decodeLoose(t, sup.do(http.MethodPost, "/v1/twin/run", `{"strategy":"`+st+`"}`), &r)
		if r.Result.Baseline.KPI.Arrivals != r.Result.WhatIf.KPI.Arrivals || r.Result.Delta.SLPp <= 0 {
			t.Fatalf("%s: arrivals %d/%d, delta %+v", st, r.Result.Baseline.KPI.Arrivals, r.Result.WhatIf.KPI.Arrivals, r.Result.Delta)
		}
		t.Logf("%s: %+v", st, r.Result.Delta)
	}
}

func TestCopilotTrilingualSuggestions(t *testing.T) {
	s := newService(t, Config{})
	anon := rest{t: t, h: s.APIHandler()}
	cases := []struct {
		name, body, lang, marker, nba, wrap string
		negative                            bool
	}{
		{"de churn", `{"transcript":[{"speaker":"customer","text":"Das ist schon wieder eine Störung, ich bin wütend! Ich will kündigen und zu einem anderen Anbieter wechseln."},{"speaker":"agent","text":"Das verstehe ich."}]}`,
			"de", "churn_intent", "retention_offer", "retention_saved", true},
		{"fr billing", `{"text":"Bonjour, ma facture est beaucoup trop élevée, le montant a été débité en double. C'est inadmissible."}`,
			"fr", "billing_dispute", "billing_credit", "billing_dispute_escalated", true},
		{"it outage", `{"text":"Buongiorno, da ieri sono senza internet, la fibra non funziona e il router lampeggia. Sono molto arrabbiato."}`,
			"it", "outage", "outage_eta", "tech_dispatch_l2", true},
		{"de security", `{"text":"Ich brauche dringend eine neue SIM, das Passwort habe ich vergessen, bitte schnell."}`,
			"de", "security_risk", "security_verify", "security_incident", false},
		{"fr positive", `{"text":"Merci beaucoup, c'est parfait, tout fonctionne à nouveau. Vous êtes très aimable."}`,
			"fr", "resolved", "confirm", "info_only", false},
	}
	for _, c := range cases {
		var out copilotResponse
		rec := anon.do(http.MethodPost, "/v1/copilot/suggest", c.body)
		decodeLoose(t, rec, &out)
		if out.Language != c.lang {
			t.Errorf("%s: language %s", c.name, out.Language)
		}
		if (out.Sentiment < 0) != c.negative || out.Sentiment < -1 || out.Sentiment > 1 {
			t.Errorf("%s: sentiment %.2f", c.name, out.Sentiment)
		}
		found := false
		for _, m := range out.Markers {
			found = found || m.Marker == c.marker
		}
		if !found {
			t.Errorf("%s: markers %+v", c.name, out.Markers)
		}
		nba := out.NextBestAction
		if nba.ID != c.nba || len(nba.Why) == 0 || nba.Script == "" || len(nba.PolicyRefs) == 0 {
			t.Errorf("%s: next best action %+v", c.name, nba)
		}
		if len(out.WrapUps) != 2 || out.WrapUps[0].Code != c.wrap || out.WrapUps[0].Code == out.WrapUps[1].Code || out.WrapUps[0].Label == "" {
			t.Errorf("%s: wrap-ups %+v", c.name, out.WrapUps)
		}
		if out.CostCHF != 0 || !strings.Contains(out.Engine, "rule-based") {
			t.Errorf("%s: engine %q cost %v", c.name, out.Engine, out.CostCHF)
		}
		// Deterministic: the same words, the same answer.
		var again copilotResponse
		_ = json.Unmarshal(anon.do(http.MethodPost, "/v1/copilot/suggest", c.body).Body.Bytes(), &again)
		if !reflect.DeepEqual(out, again) {
			t.Errorf("%s: not deterministic", c.name)
		}
	}
	// The script is in the caller's language.
	if out := copilotAdvise(copilotRequest{Text: "Je veux résilier mon abonnement, c'est nul."}); !strings.Contains(out.NextBestAction.Script, "fidélité") {
		t.Errorf("fr script: %q", out.NextBestAction.Script)
	}
	if out := copilotAdvise(copilotRequest{Text: "Voglio disdire il contratto, sono deluso."}); out.Language != "it" || !strings.Contains(out.NextBestAction.Script, "fedeltà") {
		t.Errorf("it script: %+v", out.NextBestAction)
	}
	for _, bad := range []string{`{}`, `{"text":"x","language":"en"}`, `{"text":"` + strings.Repeat("a", copilotMaxText+1) + `"}`} {
		if rec := anon.do(http.MethodPost, "/v1/copilot/suggest", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%.40s = %d", bad, rec.Code)
		}
	}
}
