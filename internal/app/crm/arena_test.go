package crm

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestRoleplayArenaLifecycleAndLeaderboard(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	desk := rest{t: t, h: h, persona: telco.AgentL1, user: "lea"}

	// List all 6 seeded scenarios.
	var scenarios api.Page[omni.RoleplayScenario]
	desk.ok(http.MethodGet, "/v1/roleplay/scenarios", "", &scenarios)
	if len(scenarios.Items) != 6 {
		t.Fatalf("got %d scenarios, want 6", len(scenarios.Items))
	}

	// Subscribe to SSE to verify EdgeQueueAgent and EdgeCRMAudit emissions.
	events, cancel := s.eng.Hub().Subscribe(16)
	defer cancel()

	// Start Lugano fiber outage scenario -> 201 Created.
	rec := desk.do(http.MethodPost, "/v1/roleplay/sessions",
		`{"scenario_id":"lugano_fiber_outage","agent_id":"lea-l1","agent_name":"Lea Muster","mode":"text","language":"de"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("start session = %d %s", rec.Code, rec.Body)
	}
	var sess omni.RoleplaySession
	if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	if sess.ID == "" || sess.Status != omni.SessionRinging || sess.CustomerID != "C-1007" {
		t.Fatalf("unexpected session: %+v", sess)
	}

	select {
	case ev := <-events:
		if ev.Edge != api.EdgeQueueAgent || ev.CustomerID != "C-1007" {
			t.Errorf("start event = %+v, want edge %s", ev, api.EdgeQueueAgent)
		}
	case <-time.After(time.Second):
		t.Fatal("expected EdgeQueueAgent SSE event on session start")
	}

	// Fetch session by ID.
	var fetched omni.RoleplaySession
	desk.ok(http.MethodGet, "/v1/roleplay/sessions/"+sess.ID, "", &fetched)
	if fetched.ID != sess.ID {
		t.Fatalf("fetched = %q, want %q", fetched.ID, sess.ID)
	}

	// Play a complete high-scoring conversation with real CRM actions tracked.
	turns := []string{
		`{"message":"Guten Tag, mein Name ist Lea. Es tut mir sehr leid wegen der abendlichen Ausfälle. Darf ich zur Verifizierung Ihre Postleitzahl und Ihr Geburtsdatum haben?","crm_context":{}}`,
		`{"message":"Vielen Dank für die Bestätigung. Ich starte jetzt die Ferndiagnose auf Ihrem Router D-3001 und prüfe auch den Neustart.","crm_context":{"verified":true,"diagnostics_run":true,"remote_action_run":true}}`,
		`{"message":"Das optische Signal der Glasfaser ist zu schwach, der Neustart löst das leider nicht. Ich eskaliere das an den 2nd Level für einen Techniker vor Ort und Sie erhalten eine Terminbestätigung innert 24 Stunden.","crm_context":{"verified":true,"diagnostics_run":true,"remote_action_run":true,"escalated_case_id":"L2-0004"}}`,
		`{"message":"Kann ich sonst noch etwas für Sie tun? Ich wünsche Ihnen einen schönen Tag und auf Wiederhören.","crm_context":{"verified":true,"diagnostics_run":true,"remote_action_run":true,"escalated_case_id":"L2-0004"}}`,
	}
	for _, body := range turns {
		desk.ok(http.MethodPost, "/v1/roleplay/sessions/"+sess.ID+"/turn", body, &sess)
	}
	if sess.Status != omni.SessionActive {
		t.Fatalf("status = %s, want active", sess.Status)
	}

	// Wrap up and grade.
	var card omni.QAScorecard
	desk.ok(http.MethodPost, "/v1/roleplay/sessions/"+sess.ID+"/wrapup",
		`{"wrap_up_code":"tech_dispatch_l2","notes":"Caller verified, ran diagnostics on D-3001, OPTICAL_LOW_RX found, escalated to L2-0004.","duration_secs":240,"crm_context":{"verified":true,"diagnostics_run":true,"remote_action_run":true,"escalated_case_id":"L2-0004"}}`,
		&card)
	if card.Grade != omni.GradeGold || card.TotalScore < 85 || card.AutoFail {
		t.Errorf("expected Gold scorecard >= 85, got %+v", card)
	}

	select {
	case ev := <-events:
		if ev.Edge != api.EdgeCRMAudit || ev.CustomerID != "C-1007" {
			t.Errorf("wrapup event = %+v, want edge %s", ev, api.EdgeCRMAudit)
		}
	case <-time.After(time.Second):
		t.Fatal("expected EdgeCRMAudit SSE event on wrapup")
	}

	// Scorecards + leaderboard list includes our graded call.
	var board struct {
		Items       []omni.QAScorecard      `json:"items"`
		Leaderboard []omni.LeaderboardEntry `json:"leaderboard"`
	}
	desk.ok(http.MethodGet, "/v1/roleplay/scorecards", "", &board)
	if len(board.Items) != 1 || len(board.Leaderboard) != 1 || board.Leaderboard[0].AgentID != "lea-l1" {
		t.Fatalf("scorecards/leaderboard = %+v", board)
	}

	// Simulated FinOps entry recorded without touching live budget spend.
	var finSum omni.FinOpsSummary
	desk.ok(http.MethodGet, "/v1/finops/summary", "", &finSum)
	if finSum.Gate.DailySpentRappen != 0 || finSum.Gate.LiveCallsToday != 0 {
		t.Errorf("roleplay telemetry must not consume live budget: %+v", finSum.Gate)
	}
	if finSum.TotalCalls < 9 {
		t.Errorf("expected roleplay simulated call added to FinOps ledger, total_calls = %d", finSum.TotalCalls)
	}

	// Unknown session returns 404.
	desk.code(http.MethodGet, "/v1/roleplay/sessions/RP-9999", "", http.StatusNotFound, api.ErrNotFound)
}

func TestVoiceSimulateTurnLiveCRMAndWarmTransfer(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	srv := httptest.NewServer(s.APIHandler())
	defer srv.Close()

	// Subscribe to real SSE events to verify ai_l1->mcp / mcp->crm / crm->l2 traffic.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/events", nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	lines := bufio.NewScanner(resp.Body)
	lines.Scan()
	lines.Scan()

	desk := rest{t: t, h: s.APIHandler(), user: "admin"}

	// Flow 1: Luca Beispiel router outage -> verify -> diagnostics + reboot + optical_dispatch -> warm transfer to Alexander L2.
	var t1 voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-luca","agent_level":"l1","message":"Hi, I am Luca Beispiel from Lugano, my router and TV keep dropping every evening."}`,
		&t1)
	if t1.DetectedCustomerID != "C-1007" || t1.VerificationID != "" || len(t1.ToolCalls) == 0 || t1.ToolCalls[0].Tool != api.ToolFindCustomer {
		t.Fatalf("turn 1 unexpected: %+v", t1)
	}

	// Wrong verification must fail cleanly without leaking data.
	var tWrong voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-luca","agent_level":"l1","customer_id":"C-1007","message":"Postcode 6900, birth date 1999-01-01"}`,
		&tWrong)
	if tWrong.VerificationID != "" {
		t.Fatalf("wrong birthdate should not verify: %+v", tWrong)
	}

	// Real verification triggers overview, diagnostics, reboot, optical_dispatch escalation and warm handoff to L2.
	var t2 voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-luca","agent_level":"l1","customer_id":"C-1007","message":"Sorry, my postcode is 6900 and birth date 1985-10-04."}`,
		&t2)
	if t2.VerificationID == "" || !t2.TransferredToL2 || t2.AgentLevel != "l2" {
		t.Fatalf("turn 2 should verify and warm-transfer to L2: %+v", t2)
	}
	if len(t2.ToolCalls) < 4 {
		t.Fatalf("expected verify + overview + diagnostics + action + request_change tool calls, got %d", len(t2.ToolCalls))
	}

	// Flow 2: Anna Muster small credit -> draft -> confirm receipt.
	var a1 voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-anna","agent_level":"l1","message":"Hello, Anna Muster here. My postcode is 3011 and birth date 1984-03-12. I have a wrong CHF 23.50 roaming charge on my bill."}`,
		&a1)
	if a1.DetectedCustomerID != "C-1001" || a1.VerificationID == "" || a1.TransferredToL2 {
		t.Fatalf("anna turn 1 unexpected: %+v", a1)
	}
	var a2 voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-anna","agent_level":"l1","customer_id":"C-1001","verification_id":"`+a1.VerificationID+`","message":"Yes, please confirm that credit now."}`,
		&a2)
	if !strings.Contains(a2.Reply, "CNF-") {
		t.Fatalf("expected confirmed receipt CNF- in reply, got: %s", a2.Reply)
	}

	// Flow 3: Muster Schreinerei GmbH CHF 180 double bill -> escalated to L2.
	var m1 voiceTurnResponse
	desk.ok(http.MethodPost, "/v1/voice/simulate-turn",
		`{"session_id":"sess-kmu","agent_level":"l1","message":"I am Muster Schreinerei GmbH, postcode 1700, birth date 1968-06-15. You double-billed us CHF 180!"}`,
		&m1)
	if m1.DetectedCustomerID != "C-1012" || !m1.TransferredToL2 || m1.AgentLevel != "l2" {
		t.Fatalf("kmu double bill should escalate to L2: %+v", m1)
	}

	// Verify real SSE event arrived from simulate-turn tool calls.
	gotSSE := false
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "data: ") {
			gotSSE = true
			break
		}
	}
	if !gotSSE {
		t.Error("expected live SSE events from voice simulate-turn")
	}
}

func TestFinOpsRoutesBudgetCircuitBreakerAndReset(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	anon := rest{t: t, h: h}
	admin := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}

	// Read-only summary, calls, and estimate work anonymously.
	var sum omni.FinOpsSummary
	anon.ok(http.MethodGet, "/v1/finops/summary", "", &sum)
	if sum.TotalCalls != 8 || !sum.Gate.Allowed {
		t.Fatalf("initial summary = %+v", sum)
	}
	var calls api.Page[omni.CallCostRecord]
	anon.ok(http.MethodGet, "/v1/finops/calls?limit=10", "", &calls)
	if len(calls.Items) != 8 {
		t.Fatalf("initial calls = %d", len(calls.Items))
	}
	var est omni.CostBreakdown
	anon.ok(http.MethodPost, "/v1/finops/estimate",
		`{"duration_secs":180,"silence_secs":30,"model":"gemini-3.5-flash","input_tokens":15000,"output_tokens":1500}`,
		&est)
	if est.TotalMicroCHF <= 0 || est.SilenceSavingsMicroCHF <= 0 || est.SavingsVsHumanRappen <= 0 {
		t.Fatalf("unexpected estimate: %+v", est)
	}

	// Budget patch requires auth when PublicWrites is false.
	anon.code(http.MethodPatch, "/v1/finops/budget", `{"voice_enabled":false}`, http.StatusForbidden, api.ErrReadOnly)

	// Admin patches budget and pricing.
	var budget omni.BudgetConfig
	admin.ok(http.MethodPatch, "/v1/finops/budget", `{"daily_cap_rappen":150,"monthly_cap_rappen":400,"max_daily_live_calls":5,"voice_enabled":true,"auto_fallback_text":true}`, &budget)
	if budget.DailyCapRappen != 150 || budget.MaxDailyLiveCalls != 5 {
		t.Fatalf("patched budget = %+v", budget)
	}

	var pricing omni.PricingConfig
	admin.ok(http.MethodPatch, "/v1/finops/pricing", `{"silence_discount_percent":90,"human_agent_rappen_per_min":150}`, &pricing)
	if pricing.SilenceDiscountPercent != 90 || pricing.HumanAgentRappenPerMin != 150 {
		t.Fatalf("patched pricing = %+v", pricing)
	}

	// Record a zero-cost simulated call -> 201 and does NOT consume live budget.
	rec := admin.do(http.MethodPost, "/v1/finops/calls/simulated",
		`{"agent_id":"ai-voice-l1","customer_id":"C-1007","label":"Live Studio test","duration_secs":95,"silence_secs":20,"input_tokens":8400,"output_tokens":950,"deflected":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("record simulated = %d %s", rec.Code, rec.Body)
	}
	var simRec omni.CallCostRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &simRec); err != nil {
		t.Fatal(err)
	}
	if simRec.Source != omni.SourceSimulated || simRec.CountsAgainstBudget {
		t.Fatalf("simulated record should not count against budget: %+v", simRec)
	}

	// Simulate post-call webhook (empty body -> realistic sample, zero live spend).
	wrec := admin.do(http.MethodPost, "/v1/finops/webhook/simulate", `{}`)
	if wrec.Code != http.StatusCreated {
		t.Fatalf("webhook simulate = %d %s", wrec.Code, wrec.Body)
	}
	var whSim omni.CallCostRecord
	if err := json.Unmarshal(wrec.Body.Bytes(), &whSim); err != nil {
		t.Fatal(err)
	}
	if whSim.Source != omni.SourceSimulated || whSim.CountsAgainstBudget {
		t.Fatalf("simulated webhook must never count against live budget: %+v", whSim)
	}

	// Internal voice gate reserves a live call slot.
	var gate omni.VoiceGateResult
	admin.ok(http.MethodPost, "/v1/internal/voice/gate", `{}`, &gate)
	if !gate.Allowed || gate.LiveCallsToday != 1 {
		t.Fatalf("internal gate = %+v", gate)
	}

	// Internal live webhook DOES record SourceElevenLabsLive and burns live budget.
	livePayload := `{
		"type": "post_call_transcription",
		"event_timestamp": 1797847200,
		"data": {
			"agent_id": "agent_3501maez09pzfnkbzdp0rganpv8g",
			"conversation_id": "conv_live_001",
			"transcript": [{"role":"user"},{"role":"agent"}],
			"metadata": {
				"call_duration_secs": 120,
				"cost": 728,
				"charging": {
					"call_charge": 728,
					"llm_price": 0.012,
					"llm_usage": {
						"initiated_generation": {
							"model_usage": {
								"gemini-3.5-flash": {"input":{"tokens":12000},"output_total":{"tokens":1200}}
							}
						}
					}
				}
			},
			"analysis": {
				"call_successful": "success",
				"transcript_summary": "Live voice billing check completed.",
				"evaluation_criteria_results": {
					"identity_verified": {"criteria_id":"identity_verified","result":"success","rationale":"Verified."}
				}
			}
		}
	}`
	var liveRec omni.CallCostRecord
	admin.ok(http.MethodPost, "/v1/internal/voice/webhook", livePayload, &liveRec)
	if liveRec.Source != omni.SourceElevenLabsLive || !liveRec.CountsAgainstBudget || liveRec.Cost.TotalMicroCHF <= 0 {
		t.Fatalf("live webhook record = %+v", liveRec)
	}

	// Demo reset restores both RoleplayStore and FinOpsStore.
	admin.ok(http.MethodPost, "/v1/demo/reset", `{}`, &api.AuditEntry{})
	admin.ok(http.MethodGet, "/v1/finops/summary", "", &sum)
	if sum.TotalCalls != 8 || sum.Budget.DailyCapRappen != 200 || sum.Gate.DailySpentRappen != 0 {
		t.Fatalf("after demo reset summary = %+v", sum)
	}
}
