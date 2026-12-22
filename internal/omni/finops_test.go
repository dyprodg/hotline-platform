package omni

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newFinOps() (*FinOpsStore, *ManualClock) {
	clock := NewManualClock(SeedTime)
	return NewFinOpsStore(clock), clock
}

func TestMoneyHelpers(t *testing.T) {
	for _, tc := range []struct {
		num, den []int64
		want     int64
	}{
		{[]int64{7}, []int64{2}, 4},
		{[]int64{-7}, []int64{2}, -4},
		{[]int64{5}, []int64{-2}, -3},
		{[]int64{1}, []int64{3}, 0},
		{[]int64{2}, []int64{3}, 1},
		{[]int64{10}, []int64{0}, 0},
		{[]int64{1 << 62, 1 << 62}, []int64{1 << 62}, 1 << 62},                   // the product overflows int64, the result does not
		{[]int64{1 << 62, 1 << 62}, []int64{1}, 1<<63 - 1},                       // saturates
		{[]int64{-(1 << 62), 1 << 62}, []int64{1}, -1 << 63},                     // saturates
		{[]int64{80_000, 6000, 1000, 880}, []int64{60, 100, 1000, 1000}, 70_400}, // one minute of voice
	} {
		if got := ratio(tc.num, tc.den); got != tc.want {
			t.Errorf("ratio(%v, %v) = %d, want %d", tc.num, tc.den, got, tc.want)
		}
	}
	for micro, want := range map[int64]int64{0: 0, 4_999: 0, 5_000: 1, 14_999: 1, 15_000: 2, -5_000: -1, 70_400: 7} {
		if got := MicroCHFToRappen(micro); got != want {
			t.Errorf("MicroCHFToRappen(%d) = %d, want %d", micro, got, want)
		}
	}
	for micro, want := range map[int64]int64{-1: 0, 0: 0, 1: 1, 10_000: 1, 10_001: 2, 1_990_001: 200} {
		if got := ceilRappen(micro); got != want {
			t.Errorf("ceilRappen(%d) = %d, want %d", micro, got, want)
		}
	}
	for rappen, want := range map[int64]string{0: "CHF 0.00", 5: "CHF 0.05", 18000: "CHF 180.00", 2350: "CHF 23.50", -145: "-CHF 1.45"} {
		if got := CHF(rappen); got != want {
			t.Errorf("CHF(%d) = %q, want %q", rappen, got, want)
		}
	}
}

func TestDefaultPricingAndBudget(t *testing.T) {
	p := DefaultPricing()
	if p.PlanName != "ElevenLabs Creator" || p.IncludedMonthlyMinutes != 275 || p.VoiceOverageMicroUSDPerMin != 80_000 ||
		p.BurstEnabled || p.BurstMultiplierMilli != 2000 || p.SilenceThresholdSecs != 10 || p.SilenceDiscountPercent != 95 ||
		p.USDToCHFMilli != 880 || p.HumanAgentRappenPerMin != 145 {
		t.Errorf("pricing: %+v", p)
	}
	for model, want := range map[string]LLMPrice{
		"gemini-3.5-flash": {150_000, 600_000}, "gemini-2.5-flash": {150_000, 600_000},
		"claude-sonnet-4": {3_000_000, 15_000_000}, "gpt-4o-mini": {150_000, 600_000},
	} {
		if p.LLMModels[model] != want {
			t.Errorf("%s: %+v, want %+v", model, p.LLMModels[model], want)
		}
	}
	if _, ok := p.LLMModels[p.DefaultModel]; !ok || len(p.LLMModels) != 4 {
		t.Errorf("default model %q of %d models", p.DefaultModel, len(p.LLMModels))
	}
	if b := DefaultBudget(); b != (BudgetConfig{DailyCapRappen: 200, MonthlyCapRappen: 500, MaxDailyLiveCalls: 10, VoiceEnabled: true, AutoFallbackText: true}) {
		t.Errorf("budget: %+v", b)
	}
}

func TestEstimateCall(t *testing.T) {
	s, _ := newFinOps()
	for _, tc := range []struct {
		name string
		req  EstimateRequest
		want CostBreakdown
	}{
		{
			name: "one minute, no tokens, default model",
			req:  EstimateRequest{DurationSecs: 60},
			want: CostBreakdown{DurationSecs: 60, ActiveSecs: 60, VoiceMicroCHF: 70_400, TotalMicroCHF: 70_400, TotalRappen: 7,
				ElevenLabsCredits: 364, HumanBaselineRappen: 145, SavingsVsHumanRappen: 138, Model: "gemini-3.5-flash"},
		},
		{
			name: "five minutes with one long and one short silence",
			req: EstimateRequest{DurationSecs: 300, SilenceSpansSecs: []int64{40, 8}, Model: "gemini-3.5-flash",
				InputTokens: 40_000, OutputTokens: 3_000},
			want: CostBreakdown{DurationSecs: 300, ActiveSecs: 270, BillableSilenceSecs: 30, SilenceSavingsMicroCHF: 33_440,
				VoiceMicroCHF: 318_560, LLMMicroCHF: 6_864, TotalMicroCHF: 325_424, TotalRappen: 33, ElevenLabsCredits: 1647,
				HumanBaselineRappen: 725, SavingsVsHumanRappen: 692, Model: "gemini-3.5-flash"},
		},
		{
			name: "the same silence as a single number",
			req:  EstimateRequest{DurationSecs: 300, SilenceSecs: 40, SilenceSpansSecs: []int64{8}, Model: "gemini-3.5-flash", InputTokens: 40_000, OutputTokens: 3_000},
			want: CostBreakdown{DurationSecs: 300, ActiveSecs: 270, BillableSilenceSecs: 30, SilenceSavingsMicroCHF: 33_440,
				VoiceMicroCHF: 318_560, LLMMicroCHF: 6_864, TotalMicroCHF: 325_424, TotalRappen: 33, ElevenLabsCredits: 1647,
				HumanBaselineRappen: 725, SavingsVsHumanRappen: 692, Model: "gemini-3.5-flash"},
		},
		{
			name: "an expensive model costs more than a human minute",
			req:  EstimateRequest{DurationSecs: 60, Model: "claude-sonnet-4", InputTokens: 1_000_000, OutputTokens: 100_000},
			want: CostBreakdown{DurationSecs: 60, ActiveSecs: 60, VoiceMicroCHF: 70_400, LLMMicroCHF: 3_960_000, TotalMicroCHF: 4_030_400,
				TotalRappen: 403, ElevenLabsCredits: 364, HumanBaselineRappen: 145, SavingsVsHumanRappen: -258, Model: "claude-sonnet-4"},
		},
		{
			name: "a model without a price is flagged, not guessed",
			req:  EstimateRequest{DurationSecs: 60, Model: "gpt-9", InputTokens: 1000},
			want: CostBreakdown{DurationSecs: 60, ActiveSecs: 60, VoiceMicroCHF: 70_400, TotalMicroCHF: 70_400, TotalRappen: 7,
				ElevenLabsCredits: 364, HumanBaselineRappen: 145, SavingsVsHumanRappen: 138, Model: "gpt-9", UnknownModel: true},
		},
		{
			name: "silence cannot be longer than the call",
			req:  EstimateRequest{DurationSecs: 20, SilenceSecs: 100, Model: "gpt-4o-mini"},
			want: CostBreakdown{DurationSecs: 20, BillableSilenceSecs: 20, SilenceSavingsMicroCHF: 22_293, VoiceMicroCHF: 1_173,
				TotalMicroCHF: 1_173, ElevenLabsCredits: 6, HumanBaselineRappen: 48, SavingsVsHumanRappen: 48, Model: "gpt-4o-mini"},
		},
		{
			name: "nonsense is clamped",
			req:  EstimateRequest{DurationSecs: -5, SilenceSecs: -3, InputTokens: -1, OutputTokens: -1, Model: "gpt-4o-mini"},
			want: CostBreakdown{Model: "gpt-4o-mini"},
		},
	} {
		if got := s.EstimateCall(tc.req); got != tc.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
	}

	// Burst pricing doubles voice and credits, not the LLM.
	on := true
	if _, err := s.UpdatePricing(PricingPatch{BurstEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	got := s.EstimateCall(EstimateRequest{DurationSecs: 60, InputTokens: 40_000, OutputTokens: 3_000})
	if got.VoiceMicroCHF != 140_800 || got.ElevenLabsCredits != 728 || got.LLMMicroCHF != 6_864 || !got.BurstApplied {
		t.Errorf("burst: %+v", got)
	}
}

func TestGateIsAPureFunctionOfBudgetAndUsage(t *testing.T) {
	const minute = 70_400 // micro-CHF for a live minute
	b := DefaultBudget()
	for _, tc := range []struct {
		name    string
		budget  BudgetConfig
		usage   BudgetUsage
		allowed bool
		reason  string
		daily   int64 // remaining
		monthly int64
		calls   int
		maxSecs int64
	}{
		{"fresh", b, BudgetUsage{}, true, GateOK, 200, 500, 10, 1704},
		{"a started Rappen is spent", b, BudgetUsage{DailySpentMicroCHF: 1_990_001, MonthlySpentMicroCHF: 1_990_001}, false, GateDailyCapReached, 0, 300, 10, 0},
		{"one Rappen left", b, BudgetUsage{DailySpentMicroCHF: 1_990_000, MonthlySpentMicroCHF: 1_990_000}, true, GateOK, 1, 301, 10, 8},
		{"daily cap", b, BudgetUsage{DailySpentMicroCHF: 2_000_000, MonthlySpentMicroCHF: 2_000_000}, false, GateDailyCapReached, 0, 300, 10, 0},
		{"monthly cap comes first", b, BudgetUsage{DailySpentMicroCHF: 2_500_000, MonthlySpentMicroCHF: 5_000_000}, false, GateMonthlyCapReached, 0, 0, 10, 0},
		{"monthly cap alone", b, BudgetUsage{MonthlySpentMicroCHF: 6_000_000}, false, GateMonthlyCapReached, 200, 0, 10, 0},
		{"monthly budget bounds the call", b, BudgetUsage{MonthlySpentMicroCHF: 4_900_000}, true, GateOK, 200, 10, 10, 85},
		{"call limit", b, BudgetUsage{LiveCallsToday: 10}, false, GateDailyCallLimit, 200, 500, 0, 0},
		{"switched off", BudgetConfig{DailyCapRappen: 200, MonthlyCapRappen: 500, MaxDailyLiveCalls: 10}, BudgetUsage{}, false, GateVoiceDisabled, 200, 500, 10, 0},
		{"a cap of zero allows nothing", BudgetConfig{MonthlyCapRappen: 500, MaxDailyLiveCalls: 10, VoiceEnabled: true}, BudgetUsage{}, false, GateDailyCapReached, 0, 500, 10, 0},
	} {
		got := tc.budget.Gate(tc.usage, minute)
		if got.Allowed != tc.allowed || got.Reason != tc.reason || got.DailyRemainingRappen != tc.daily ||
			got.MonthlyRemainingRappen != tc.monthly || got.LiveCallsRemaining != tc.calls || got.MaxCallSecs != tc.maxSecs || got.Message == "" {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if got.DailySpentRappen+got.DailyRemainingRappen < tc.budget.DailyCapRappen {
			t.Errorf("%s: spent %d + remaining %d is less than the cap", tc.name, got.DailySpentRappen, got.DailyRemainingRappen)
		}
		wantFallback := FallbackNone
		if !tc.allowed && tc.budget.AutoFallbackText {
			wantFallback = FallbackText
		}
		if got.FallbackMode != wantFallback {
			t.Errorf("%s: fallback %s, want %s", tc.name, got.FallbackMode, wantFallback)
		}
	}
	if got := b.Gate(BudgetUsage{DailySpentMicroCHF: 2_000_000}, minute); !strings.Contains(got.Message, "CHF 2.00") || !strings.Contains(got.Message, "text simulation") {
		t.Errorf("message: %q", got.Message)
	}
	// A free voice minute does not divide by zero.
	if got := b.Gate(BudgetUsage{}, 0); got.MaxCallSecs != maxCallSecs {
		t.Errorf("free voice: max %d seconds", got.MaxCallSecs)
	}
}

// webhookBody builds a post_call_transcription payload the way ElevenLabs
// sends it.
func webhookBody(conversation string, credits, secs int64, start time.Time) []byte {
	return []byte(fmt.Sprintf(`{
  "type": "post_call_transcription",
  "event_timestamp": %d,
  "data": {
    "agent_id": "agent_live_l1",
    "conversation_id": %q,
    "status": "done",
    "transcript": [
      {"role": "agent", "message": "Grüezi, HelvetiaTel, was kann ich für Sie tun?", "time_in_call_secs": 0},
      {"role": "user", "message": "Mein Roaming ist gesperrt.", "time_in_call_secs": 4},
      {"role": "agent", "message": null, "tool_calls": [{"tool_name": "verify_customer"}], "time_in_call_secs": 9}
    ],
    "metadata": {
      "start_time_unix_secs": %d,
      "call_duration_secs": %d,
      "cost": %d,
      "termination_reason": "end_call tool was called",
      "charging": {
        "dev_discount": false,
        "is_burst": false,
        "tier": "creator",
        "call_charge": %d,
        "llm_price": 0.004215,
        "llm_charge": 12,
        "llm_usage": {
          "irreversible_generation": {"model_usage": {"gemini-2.5-flash": {
            "input": {"tokens": 20000, "price": 0.003}, "input_cache_read": {"tokens": 5000, "price": 0.0002},
            "output_total": {"tokens": 1500, "price": 0.0009}}}},
          "initiated_generation": {"model_usage": {"gemini-2.5-flash": {
            "input": {"tokens": 21000, "price": 0.0031}, "input_cache_read": {"tokens": 5000, "price": 0.0002},
            "output_total": {"tokens": 1600, "price": 0.00096}}}}
        }
      }
    },
    "analysis": {
      "call_successful": "success",
      "transcript_summary": "  Customer verified, roaming bar lifted.  ",
      "evaluation_criteria_results": {
        "issue_resolved": {"criteria_id": "issue_resolved", "result": "failure", "rationale": "Still open."},
        "identity_verified": {"criteria_id": "identity_verified", "result": "success", "rationale": "Postcode and date of birth matched."}
      },
      "data_collection_results": {
        "customer_id": {"data_collection_id": "customer_id", "value": "C-1003", "rationale": "Said by the caller."},
        "callback_wanted": {"data_collection_id": "callback_wanted", "value": false},
        "nothing": {"data_collection_id": "nothing", "value": null}
      }
    }
  }
}`, start.Unix()+secs, conversation, start.Unix(), secs, credits, credits))
}

func ingest(t *testing.T, s *FinOpsStore, clock *ManualClock, conversation string, credits, secs int64) CallCostRecord {
	t.Helper()
	rec, err := s.IngestPostCallWebhook(webhookBody(conversation, credits, secs, clock.Now().Add(-time.Duration(secs)*time.Second)))
	if err != nil {
		t.Fatalf("ingest %s: %v", conversation, err)
	}
	return rec
}

func TestVerifyElevenLabsWebhook(t *testing.T) {
	const secret = "wsec_test_only"
	body := webhookBody("conv_1", 1820, 300, SeedTime)
	now := SeedTime
	// The header is computed here on its own, not with the code under test.
	sign := func(key string, at time.Time, payload []byte) string {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(strconv.FormatInt(at.Unix(), 10) + "."))
		mac.Write(payload)
		return fmt.Sprintf("t=%d,v0=%s", at.Unix(), hex.EncodeToString(mac.Sum(nil)))
	}
	good := sign(secret, now, body)
	sum := strings.SplitN(good, "v0=", 2)[1]
	if got := SignElevenLabsWebhook(secret, body, now); got != good {
		t.Errorf("SignElevenLabsWebhook = %q, want %q", got, good)
	}
	for name, header := range map[string]string{
		"plain":            good,
		"with spaces":      strings.Replace(good, ",", " , ", 1),
		"rotated secret":   sign("old-secret", now, body) + ",v0=" + sum,
		"five minutes old": sign(secret, now.Add(-WebhookTolerance), body),
		"five minutes on":  sign(secret, now.Add(WebhookTolerance), body),
		"unknown scheme":   good + ",v1=abcdef",
	} {
		if err := VerifyElevenLabsWebhook(secret, header, body, now); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	tampered := append([]byte{}, body...)
	tampered[len(tampered)-5] ^= 1
	for name, tc := range map[string]struct {
		secret, header string
		body           []byte
	}{
		"wrong secret":     {"other", good, body},
		"empty secret":     {"", good, body},
		"empty secret mac": {"", sign("", now, body), body},
		"tampered body":    {secret, good, tampered},
		"empty header":     {secret, "", body},
		"no timestamp":     {secret, "v0=" + sum, body},
		"no signature":     {secret, fmt.Sprintf("t=%d", now.Unix()), body},
		"moved timestamp":  {secret, fmt.Sprintf("t=%d,v0=%s", now.Unix()+1, sum), body},
		"bad timestamp":    {secret, "t=12a,v0=" + sum, body},
		"signed timestamp": {secret, "t=-5,v0=" + sum, body},
		"huge timestamp":   {secret, "t=99999999999999999999,v0=" + sum, body},
		"not hex":          {secret, fmt.Sprintf("t=%d,v0=zz", now.Unix()), body},
		"short signature":  {secret, fmt.Sprintf("t=%d,v0=%s", now.Unix(), sum[:32]), body},
		"upper-case key":   {secret, strings.Replace(good, "v0=", "V0=", 1), body},
		"too old":          {secret, sign(secret, now.Add(-WebhookTolerance-time.Second), body), body},
		"from the future":  {secret, sign(secret, now.Add(WebhookTolerance+time.Second), body), body},
	} {
		if err := VerifyElevenLabsWebhook(tc.secret, tc.header, tc.body, now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v, want ErrSignature", name, err)
		} else if strings.Contains(err.Error(), sum) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error leaks the signature or the secret: %v", name, err)
		}
	}
}

func TestIngestPostCallWebhook(t *testing.T) {
	s, clock := newFinOps()
	start := clock.Now().Add(-5 * time.Minute)
	body := webhookBody("conv_live_0001", 1820, 300, start)
	rec, err := s.IngestPostCallWebhook(body)
	if err != nil {
		t.Fatal(err)
	}
	wantCost := CostBreakdown{
		DurationSecs: 300, ActiveSecs: 300,
		VoiceMicroCHF: 352_000, // 1820 credits are five minutes at USD 0.08 and CHF 0.88 to the dollar
		LLMMicroCHF:   3_709,   // USD 0.004215
		TotalMicroCHF: 355_709, TotalRappen: 36, ElevenLabsCredits: 1820,
		HumanBaselineRappen: 725, SavingsVsHumanRappen: 689, Model: "gemini-2.5-flash",
	}
	if rec.Cost != wantCost {
		t.Errorf("cost:\n got %+v\nwant %+v", rec.Cost, wantCost)
	}
	if rec.ID != "CALL-9009" || rec.Source != SourceElevenLabsLive || rec.ConversationID != "conv_live_0001" ||
		rec.AgentID != "agent_live_l1" || rec.Model != "gemini-2.5-flash" || rec.InputTokens != 26_000 || rec.OutputTokens != 1_600 ||
		rec.BilledCredits != 1820 || !rec.CountsAgainstBudget || !rec.Deflected || rec.CallSuccessful != EvalSuccess ||
		rec.TranscriptTurns != 3 || rec.Summary != "Customer verified, roaming bar lifted." ||
		!rec.StartedAt.Equal(start) || !rec.RecordedAt.Equal(clock.Now()) {
		t.Errorf("record: %+v", rec)
	}
	if len(rec.Evaluation) != 2 || rec.Evaluation[0] != (EvaluationResult{"identity_verified", EvalSuccess, "Postcode and date of birth matched."}) ||
		rec.Evaluation[1].Criterion != "issue_resolved" || rec.Evaluation[1].Result != EvalFailure || rec.EvaluationScore != 50 {
		t.Errorf("evaluation: %+v, score %d", rec.Evaluation, rec.EvaluationScore)
	}
	if len(rec.DataCollected) != 2 || rec.DataCollected["customer_id"] != "C-1003" || rec.DataCollected["callback_wanted"] != "false" {
		t.Errorf("data collected: %v", rec.DataCollected)
	}
	gate := s.CheckVoiceAllowed()
	if !gate.Allowed || gate.DailySpentRappen != 36 || gate.DailyRemainingRappen != 164 || gate.MonthlyRemainingRappen != 464 ||
		gate.LiveCallsToday != 1 || gate.LiveCallsRemaining != 9 {
		t.Errorf("gate after one live call: %+v", gate)
	}

	// ElevenLabs repeats a webhook that was not acknowledged: booked once.
	again, err := s.IngestPostCallWebhook(body)
	if err != nil || again.ID != rec.ID || s.Summary().TotalCalls != 9 || s.CheckVoiceAllowed().DailySpentRappen != 36 {
		t.Errorf("repeated webhook: %s, %v, %d calls", again.ID, err, s.Summary().TotalCalls)
	}

	for name, raw := range map[string]string{
		"empty":           "",
		"not json":        "{",
		"array":           "[]",
		"other event":     `{"type":"post_call_audio","data":{"conversation_id":"conv_2"}}`,
		"no conversation": `{"type":"post_call_transcription","data":{}}`,
		"bad id":          `{"type":"post_call_transcription","data":{"conversation_id":"conv 2"}}`,
		"bad agent":       `{"type":"post_call_transcription","data":{"conversation_id":"conv_2","agent_id":"<script>"}}`,
		"endless call":    `{"type":"post_call_transcription","data":{"conversation_id":"conv_2","metadata":{"call_duration_secs":999999}}}`,
		"wrong types":     `{"type":"post_call_transcription","data":{"conversation_id":"conv_2","metadata":"none"}}`,
		"huge":            `{"type":"post_call_transcription","pad":"` + strings.Repeat("x", maxWebhookBytes) + `"}`,
	} {
		if _, err := s.IngestPostCallWebhook([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if n := s.Summary().TotalCalls; n != 9 {
		t.Errorf("%d calls after rejected webhooks, want 9", n)
	}
}

func TestIngestFallsBackToTheEstimate(t *testing.T) {
	s, clock := newFinOps()
	// No bill in the payload: priced from duration and tokens.
	rec, err := s.IngestPostCallWebhook([]byte(`{"type":"post_call_transcription","event_timestamp":` +
		fmt.Sprint(clock.Now().Unix()) + `,"data":{"conversation_id":"conv_min","metadata":{"call_duration_secs":60.4,
		"charging":{"llm_usage":{"irreversible_generation":{"model_usage":{"claude-sonnet-4":{"input":{"tokens":1000},"output_total":{"tokens":100}}}}}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Cost.DurationSecs != 60 || rec.Cost.VoiceMicroCHF != 70_400 || rec.Cost.LLMMicroCHF != 3_960 || rec.Cost.ElevenLabsCredits != 364 ||
		rec.Model != "claude-sonnet-4" || rec.InputTokens != 1000 || rec.Deflected || rec.CallSuccessful != EvalUnknown ||
		!rec.StartedAt.Equal(clock.Now().Add(-time.Minute)) || len(rec.Evaluation) != 0 || rec.Evaluation == nil || rec.DataCollected == nil {
		t.Errorf("estimated record: %+v", rec)
	}
	// Only the total in credits, a model without a price, a broken usage section.
	rec, err = s.IngestPostCallWebhook([]byte(`{"type":"post_call_transcription","data":{"conversation_id":"conv_total",
		"metadata":{"call_duration_secs":120,"cost":"728","charging":{"llm_usage":"n/a"}}}}`))
	if err != nil || rec.Cost.VoiceMicroCHF != 140_800 || rec.Cost.LLMMicroCHF != 0 || rec.BilledCredits != 728 || rec.Model != "unknown" || rec.Cost.UnknownModel {
		t.Errorf("total only: %+v, %v", rec, err)
	}
	// A clock ahead of ours must not move spend into tomorrow.
	future := clock.Now().Add(26 * time.Hour)
	rec, err = s.IngestPostCallWebhook(webhookBody("conv_future", 364, 60, future))
	if err != nil || !rec.StartedAt.Equal(clock.Now()) || s.CheckVoiceAllowed().LiveCallsToday != 3 {
		t.Errorf("future start: %s, %v", rec.StartedAt, err)
	}
}

func TestCircuitBreaker(t *testing.T) {
	s, clock := newFinOps()
	check := func(step string, allowed bool, reason string, daily, monthly int64, callsToday int) VoiceGateResult {
		t.Helper()
		g := s.CheckVoiceAllowed()
		if g.Allowed != allowed || g.Reason != reason || g.DailyRemainingRappen != daily || g.MonthlyRemainingRappen != monthly ||
			g.LiveCallsToday != callsToday || !g.CheckedAt.Equal(clock.Now()) {
			t.Errorf("%s: %+v", step, g)
		}
		return g
	}
	// The demo history costs nothing.
	if g := check("start", true, GateOK, 200, 500, 0); g.MaxCallSecs != 1704 || g.FallbackMode != FallbackNone {
		t.Errorf("start: %+v", g)
	}
	// Simulations show a cost and never touch the budget.
	if _, err := s.RecordSimulatedCall(RecordCallRequest{DurationSecs: 3 * 60 * 60, InputTokens: 5_000_000, OutputTokens: 500_000, Model: "claude-sonnet-4"}); err != nil {
		t.Fatal(err)
	}
	check("after a three-hour simulation", true, GateOK, 200, 500, 0)

	// Day 1: three live calls of ten minutes, 70.77 Rappen each.
	ingest(t, s, clock, "d1-1", 3640, 600)
	check("one call", true, GateOK, 129, 429, 1)
	ingest(t, s, clock, "d1-2", 3640, 600)
	check("two calls", true, GateOK, 58, 358, 2)
	ingest(t, s, clock, "d1-3", 3640, 600)
	if g := check("three calls", false, GateDailyCapReached, 0, 287, 3); g.FallbackMode != FallbackText || g.MaxCallSecs != 0 || g.DailySpentRappen != 213 {
		t.Errorf("daily cap: %+v", g)
	}
	if g := s.AuthorizeLiveCall(); g.Allowed {
		t.Error("a call was authorized behind the daily cap")
	}

	// Day 2: the day starts fresh, the month does not.
	clock.Advance(24 * time.Hour)
	check("next morning", true, GateOK, 200, 287, 0)
	for i := range 3 {
		ingest(t, s, clock, fmt.Sprintf("d2-%d", i), 3640, 600)
	}
	check("second evening", false, GateDailyCapReached, 0, 75, 3)

	// Day 3: the month runs out before the day does.
	clock.Advance(24 * time.Hour)
	if g := check("third morning", true, GateOK, 200, 75, 0); g.MaxCallSecs != 639 {
		t.Errorf("the monthly budget must bound the call: %d seconds", g.MaxCallSecs)
	}
	ingest(t, s, clock, "d3-1", 3640, 600)
	if g := check("month nearly used up", true, GateOK, 129, 4, 1); g.MaxCallSecs != 34 {
		t.Errorf("four Rappen pay for %d seconds", g.MaxCallSecs)
	}
	ingest(t, s, clock, "d3-2", 3640, 600)
	g := check("monthly cap", false, GateMonthlyCapReached, 58, 0, 2)
	if !strings.Contains(g.Message, "CHF 5.00") || g.MonthlySpentRappen != 567 {
		t.Errorf("monthly cap: %+v", g)
	}
	sum := s.Summary()
	if sum.Gate.Reason != GateMonthlyCapReached || sum.LiveMinutesThisMonth != 80 || sum.IncludedMinutesRemaining != 195 {
		t.Errorf("summary: gate %s, %d live minutes, %d included left", sum.Gate.Reason, sum.LiveMinutesThisMonth, sum.IncludedMinutesRemaining)
	}

	// A new month.
	clock.Set(time.Date(2027, 1, 2, 9, 0, 0, 0, Zurich))
	check("January", true, GateOK, 200, 500, 0)
	if sum := s.Summary(); sum.LiveMinutesThisMonth != 0 || sum.IncludedMinutesRemaining != 275 {
		t.Errorf("January: %d live minutes", sum.LiveMinutesThisMonth)
	}

	// Switches.
	off, no := false, false
	if _, err := s.UpdateBudget(BudgetPatch{VoiceEnabled: &off, AutoFallbackText: &no}); err != nil {
		t.Fatal(err)
	}
	if g := check("switched off", false, GateVoiceDisabled, 200, 500, 0); g.FallbackMode != FallbackNone {
		t.Errorf("fallback without auto fallback: %s", g.FallbackMode)
	}
}

func TestBudgetDayIsTheZurichDay(t *testing.T) {
	s, clock := newFinOps()
	// 00:30 in Zurich on 22 December is still 21 December in UTC.
	clock.Set(time.Date(2026, 12, 22, 0, 45, 0, 0, Zurich))
	start := time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC)
	if _, err := s.IngestPostCallWebhook(webhookBody("conv_night", 364, 60, start)); err != nil {
		t.Fatal(err)
	}
	if g := s.CheckVoiceAllowed(); g.LiveCallsToday != 1 || g.DailySpentRappen != 8 {
		t.Errorf("a call after midnight in Zurich belongs to the new day: %+v", g)
	}
	// A call from late on the 21st in Zurich does not.
	late := time.Date(2026, 12, 21, 23, 30, 0, 0, Zurich)
	if _, err := s.IngestPostCallWebhook(webhookBody("conv_evening", 364, 60, late)); err != nil {
		t.Fatal(err)
	}
	if g := s.CheckVoiceAllowed(); g.LiveCallsToday != 1 || g.MonthlySpentRappen != 15 {
		t.Errorf("yesterday's call counts for the month only: %+v", g)
	}
}

func TestDailyCallLimitAndAuthorization(t *testing.T) {
	s, clock := newFinOps()
	three := 3
	if _, err := s.UpdateBudget(BudgetPatch{MaxDailyLiveCalls: &three}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		g := s.AuthorizeLiveCall()
		if !g.Allowed || g.LiveCallsToday != i || g.LiveCallsRemaining != 3-i {
			t.Errorf("authorization %d: %+v", i, g)
		}
	}
	if g := s.AuthorizeLiveCall(); g.Allowed || g.Reason != GateDailyCallLimit || g.FallbackMode != FallbackText {
		t.Errorf("fourth authorization: %+v", g)
	}
	if g := s.CheckVoiceAllowed(); g.Allowed || g.LiveCallsToday != 3 {
		t.Errorf("check after three authorizations: %+v", g)
	}
	// The bill of an authorized call does not count the call twice.
	ingest(t, s, clock, "auth-1", 100, 30)
	if g := s.CheckVoiceAllowed(); g.LiveCallsToday != 3 {
		t.Errorf("after the first bill: %d calls today", g.LiveCallsToday)
	}
	// Calls that were never authorized here still count.
	for i := range 3 {
		ingest(t, s, clock, fmt.Sprintf("phone-%d", i), 100, 30)
	}
	if g := s.CheckVoiceAllowed(); g.LiveCallsToday != 4 || g.Reason != GateDailyCallLimit {
		t.Errorf("after four bills: %+v", g)
	}
	clock.Advance(24 * time.Hour)
	if g := s.AuthorizeLiveCall(); !g.Allowed || g.LiveCallsToday != 1 {
		t.Errorf("next day: %+v", g)
	}

	// Many requests at once cannot share the last slots.
	fresh, _ := newFinOps()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if fresh.AuthorizeLiveCall().Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 10 {
		t.Errorf("%d calls authorized at once, want 10", allowed.Load())
	}
}

func TestDemoHistoryAndSummary(t *testing.T) {
	s, clock := newFinOps()
	calls := s.ListCalls(0)
	if len(calls) != 8 {
		t.Fatalf("%d demo calls, want 8", len(calls))
	}
	pricing := s.Pricing()
	seen := map[string]bool{}
	var total, voice, llm, human, secs, deflected, evalSum int64
	for i, c := range calls {
		if c.ID != fmt.Sprintf("CALL-%d", 9001+i) || c.Source != SourceDemoSeed || c.CountsAgainstBudget || c.BilledCredits != 0 {
			t.Errorf("demo call %d: %s/%s", i, c.ID, c.Source)
		}
		if _, ok := pricing.LLMModels[c.Model]; !ok || c.Cost.UnknownModel {
			t.Errorf("%s: model %s has no price", c.ID, c.Model)
		}
		if _, ok := LookupCustomer(c.CustomerID); !ok || seen[c.ConversationID] || c.Label == "" || c.Summary == "" || len(c.Evaluation) < 2 {
			t.Errorf("%s is incomplete: %+v", c.ID, c)
		}
		seen[c.ConversationID] = true
		if c.Cost.TotalMicroCHF != c.Cost.VoiceMicroCHF+c.Cost.LLMMicroCHF || c.Cost.TotalMicroCHF <= 0 || c.Cost.LLMMicroCHF <= 0 ||
			c.Cost.ActiveSecs+c.Cost.BillableSilenceSecs != c.Cost.DurationSecs || c.Cost.SavingsVsHumanRappen <= 0 {
			t.Errorf("%s: cost %+v", c.ID, c.Cost)
		}
		if i > 0 && c.StartedAt.After(calls[i-1].StartedAt) || c.StartedAt.After(clock.Now()) {
			t.Errorf("%s is out of order", c.ID)
		}
		total, voice, llm = total+c.Cost.TotalMicroCHF, voice+c.Cost.VoiceMicroCHF, llm+c.Cost.LLMMicroCHF
		human, secs, evalSum = human+c.Cost.HumanBaselineRappen, secs+c.Cost.DurationSecs, evalSum+int64(c.EvaluationScore)
		if c.Deflected {
			deflected++
		}
	}
	// The Lugano call, by hand: 312 s with one 24 s silence, 41,200 tokens in and 2,950 out.
	first := calls[0].Cost
	if first.ActiveSecs != 298 || first.BillableSilenceSecs != 14 || first.VoiceMicroCHF != 350_475 || first.LLMMicroCHF != 6_996 ||
		first.TotalRappen != 36 || first.HumanBaselineRappen != 754 || calls[0].EvaluationScore != 100 || calls[4].EvaluationScore != 67 {
		t.Errorf("first demo call: %+v", first)
	}

	sum := s.Summary()
	if sum.TotalCalls != 8 || sum.TotalMicroCHF != total || sum.VoiceMicroCHF != voice || sum.LLMMicroCHF != llm ||
		sum.TotalRappen != MicroCHFToRappen(total) || sum.HumanBaselineRappen != human || sum.TotalDurationSecs != secs ||
		sum.SavingsVsHumanRappen != human-MicroCHFToRappen(total) {
		t.Errorf("totals: %+v", sum)
	}
	if sum.DeflectedCalls != 5 || int64(sum.DeflectedCalls) != deflected || sum.DeflectionRatePercent != 63 || sum.DeflectionSavingsRappen <= 0 ||
		sum.EvaluatedCalls != 8 || sum.AvgEvaluationScore != 88 || int64(sum.AvgEvaluationScore) != ratio([]int64{evalSum}, []int64{8}) {
		t.Errorf("deflection and evaluation: %+v", sum)
	}
	if sum.SavingsPercent < 80 || sum.SavingsPercent > 99 || sum.AvgCostPerCallMicroCHF != ratio([]int64{total}, []int64{8}) ||
		sum.AvgCostPerMinMicroCHF != ratio([]int64{total, 60}, []int64{secs}) || sum.SilenceSavingsMicroCHF <= 0 {
		t.Errorf("ratios: %+v", sum)
	}
	if len(sum.BySource) != 1 || sum.BySource[0] != (SourceTotals{SourceDemoSeed, 8, secs, total, MicroCHFToRappen(total)}) {
		t.Errorf("by source: %+v", sum.BySource)
	}
	if len(sum.ByModel) != 4 || sum.ByModel[0].Model != "claude-sonnet-4" || sum.ByModel[0].Calls != 2 {
		t.Errorf("by model: %+v", sum.ByModel)
	}
	var modelCalls int
	for i, m := range sum.ByModel {
		modelCalls += m.Calls
		if i > 0 && m.TotalMicroCHF > sum.ByModel[i-1].TotalMicroCHF {
			t.Errorf("models are not sorted by cost: %+v", sum.ByModel)
		}
	}
	if modelCalls != 8 || !sum.Gate.Allowed || sum.LiveMinutesThisMonth != 0 || sum.IncludedMinutesRemaining != 275 || !sum.GeneratedAt.Equal(clock.Now()) {
		t.Errorf("summary: %+v", sum)
	}

	// Deterministic, and Reset brings it back.
	other, _ := newFinOps()
	ja, _ := json.Marshal(sum)
	jb, _ := json.Marshal(other.Summary())
	if string(ja) != string(jb) {
		t.Error("two stores with the same clock disagree")
	}
	ingest(t, s, clock, "conv_x", 364, 60)
	ten := int64(10)
	if _, err := s.UpdateBudget(BudgetPatch{DailyCapRappen: &ten}); err != nil {
		t.Fatal(err)
	}
	s.Reset()
	jc, _ := json.Marshal(s.Summary())
	if string(jc) != string(ja) {
		t.Error("Reset did not restore the start")
	}
}

func TestRecordSimulatedCall(t *testing.T) {
	s, clock := newFinOps()
	rec, err := s.RecordSimulatedCall(RecordCallRequest{
		AgentID: "lea-l1", ScenarioID: ScenarioRuralMove5G, CustomerID: "C-1008", Label: "  Roleplay: move to Chur  ",
		DurationSecs: 300, SilenceSpansSecs: []int64{40, 8}, InputTokens: 40_000, OutputTokens: 3_000, Deflected: true,
		Evaluation: []EvaluationResult{{"identity_verified", EvalSuccess, "ok"}, {"order_confirmed", EvalUnknown, ""}, {"upsell", EvalFailure, ""}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.ID != "CALL-9009" || rec.Source != SourceSimulated || rec.CountsAgainstBudget || rec.ConversationID != "sim-9009" ||
		rec.Model != "gemini-3.5-flash" || rec.Label != "Roleplay: move to Chur" || rec.Cost.TotalMicroCHF != 325_424 ||
		rec.Cost.TotalRappen != 33 || rec.EvaluationScore != 33 || !rec.Deflected ||
		!rec.StartedAt.Equal(clock.Now().Add(-5*time.Minute)) || !rec.RecordedAt.Equal(clock.Now()) {
		t.Errorf("simulated record: %+v", rec)
	}
	sum := s.Summary()
	if sum.TotalCalls != 9 || len(sum.BySource) != 2 || sum.BySource[1].Source != SourceSimulated || sum.BySource[1].TotalRappen != 33 ||
		sum.Gate.DailySpentRappen != 0 || sum.LiveMinutesThisMonth != 0 {
		t.Errorf("summary with a simulation: %+v", sum.BySource)
	}
	if _, err := s.RecordSimulatedCall(RecordCallRequest{ConversationID: "sim-9009", DurationSecs: 60}); !errors.Is(err, ErrConflict) {
		t.Errorf("same conversation twice: %v", err)
	}
	if rec, err := s.RecordSimulatedCall(RecordCallRequest{DurationSecs: 1}); err != nil || rec.Label != "Simulated call" || len(rec.Evaluation) != 0 || rec.Evaluation == nil {
		t.Errorf("minimal request: %+v, %v", rec, err)
	}
	for name, req := range map[string]RecordCallRequest{
		"no duration":     {},
		"too long":        {DurationSecs: maxCallSecs + 1},
		"negative pause":  {DurationSecs: 60, SilenceSecs: -1},
		"negative span":   {DurationSecs: 60, SilenceSpansSecs: []int64{5, -1}},
		"negative tokens": {DurationSecs: 60, InputTokens: -1},
		"too many tokens": {DurationSecs: 60, OutputTokens: maxTokens + 1},
		"unknown model":   {DurationSecs: 60, Model: "gpt-9"},
		"bad id":          {DurationSecs: 60, ConversationID: "a b"},
		"bad customer":    {DurationSecs: 60, CustomerID: "<C-1001>"},
		"long label":      {DurationSecs: 60, Label: strings.Repeat("l", maxNameLen+1)},
		"bad result":      {DurationSecs: 60, Evaluation: []EvaluationResult{{"x", "passed", ""}}},
		"bad criterion":   {DurationSecs: 60, Evaluation: []EvaluationResult{{"", EvalSuccess, ""}}},
	} {
		if _, err := s.RecordSimulatedCall(req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if n := s.Summary().TotalCalls; n != 10 {
		t.Errorf("%d calls after rejected requests, want 10", n)
	}
}

func TestListCalls(t *testing.T) {
	s, clock := newFinOps()
	ingest(t, s, clock, "conv_live", 364, 60)
	if _, err := s.RecordSimulatedCall(RecordCallRequest{DurationSecs: 30}); err != nil {
		t.Fatal(err)
	}
	all := s.ListCalls(-1)
	if len(all) != 10 || all[0].Source != SourceSimulated || all[1].Source != SourceElevenLabsLive || all[2].ID != "CALL-9001" {
		t.Errorf("order: %s, %s, %s", all[0].Source, all[1].Source, all[2].ID)
	}
	if top := s.ListCalls(3); len(top) != 3 || top[2].ID != "CALL-9001" {
		t.Errorf("limit 3: %d records", len(top))
	}
	if n := len(s.ListCalls(100_000)); n != 10 {
		t.Errorf("huge limit: %d records", n)
	}
	// Records are copies.
	all[2].Evaluation[0].Result = "changed"
	all[1].DataCollected["customer_id"] = "changed"
	again := s.ListCalls(0)
	if again[2].Evaluation[0].Result == "changed" || again[1].DataCollected["customer_id"] == "changed" {
		t.Error("the store handed out its own state")
	}
}

func TestUpdateBudget(t *testing.T) {
	s, _ := newFinOps()
	daily, calls := int64(1000), 25
	got, err := s.UpdateBudget(BudgetPatch{DailyCapRappen: &daily, MaxDailyLiveCalls: &calls})
	want := BudgetConfig{DailyCapRappen: 1000, MonthlyCapRappen: 500, MaxDailyLiveCalls: 25, VoiceEnabled: true, AutoFallbackText: true}
	if err != nil || got != want || s.Budget() != want {
		t.Errorf("patched budget: %+v, %v", got, err)
	}
	// The monthly cap still holds.
	if g := s.CheckVoiceAllowed(); g.DailyRemainingRappen != 1000 || g.MonthlyRemainingRappen != 500 || g.MaxCallSecs != 4261 {
		t.Errorf("gate: %+v", g)
	}
	neg, huge, manyCalls := int64(-1), maxCapRappen+1, maxDailyCalls+1
	for name, patch := range map[string]BudgetPatch{
		"negative daily":   {DailyCapRappen: &neg},
		"negative monthly": {MonthlyCapRappen: &neg},
		"huge cap":         {MonthlyCapRappen: &huge},
		"too many calls":   {MaxDailyLiveCalls: &manyCalls},
	} {
		if got, err := s.UpdateBudget(patch); !errors.Is(err, ErrInvalid) || got != want || s.Budget() != want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if got, err := s.UpdateBudget(BudgetPatch{}); err != nil || got != want {
		t.Errorf("empty patch: %+v, %v", got, err)
	}
}

func TestUpdatePricing(t *testing.T) {
	s, _ := newFinOps()
	before := s.ListCalls(1)[0]
	fx, plan, model := int64(900), "  ElevenLabs Pro  ", "mistral-small"
	got, err := s.UpdatePricing(PricingPatch{
		USDToCHFMilli: &fx, PlanName: &plan, DefaultModel: &model,
		LLMModels: map[string]LLMPrice{"mistral-small": {100_000, 300_000}, "gpt-4o-mini": {200_000, 800_000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.USDToCHFMilli != 900 || got.PlanName != "ElevenLabs Pro" || got.DefaultModel != "mistral-small" || len(got.LLMModels) != 5 ||
		got.LLMModels["gpt-4o-mini"] != (LLMPrice{200_000, 800_000}) || got.LLMModels["claude-sonnet-4"] != (LLMPrice{3_000_000, 15_000_000}) {
		t.Errorf("patched pricing: %+v", got)
	}
	est := s.EstimateCall(EstimateRequest{DurationSecs: 60, InputTokens: 1_000_000})
	if est.Model != "mistral-small" || est.VoiceMicroCHF != 72_000 || est.LLMMicroCHF != 90_000 {
		t.Errorf("estimate at the new prices: %+v", est)
	}
	// Calls that are booked keep their price.
	if after := s.ListCalls(1)[0]; after.Cost != before.Cost {
		t.Errorf("a booked call was priced again: %+v", after.Cost)
	}
	// The returned price list is a copy.
	got.LLMModels["mistral-small"] = LLMPrice{}
	delete(got.LLMModels, "claude-sonnet-4")
	if p := s.Pricing(); p.LLMModels["mistral-small"].InputMicroUSDPerMTok != 100_000 || len(p.LLMModels) != 5 {
		t.Error("the store handed out its own price list")
	}

	want, _ := json.Marshal(s.Pricing())
	i := func(v int64) *int64 { return &v }
	str := func(v string) *string { return &v }
	for name, patch := range map[string]PricingPatch{
		"no plan name":     {PlanName: str(" ")},
		"negative minutes": {IncludedMonthlyMinutes: i(-1)},
		"negative voice":   {VoiceOverageMicroUSDPerMin: i(-1)},
		"absurd voice":     {VoiceOverageMicroUSDPerMin: i(maxRateMicroUSD + 1)},
		"no credits":       {CreditsPerMinute: i(0)},
		"burst below one":  {BurstMultiplierMilli: i(999)},
		"burst too high":   {BurstMultiplierMilli: i(maxBurstMilli + 1)},
		"threshold":        {SilenceThresholdSecs: i(-1)},
		"discount":         {SilenceDiscountPercent: i(101)},
		"exchange rate":    {USDToCHFMilli: i(0)},
		"human baseline":   {HumanAgentRappenPerMin: i(-1)},
		"default model":    {DefaultModel: str("gpt-9")},
		"model name":       {LLMModels: map[string]LLMPrice{"Bad Name": {1, 1}}},
		"negative price":   {LLMModels: map[string]LLMPrice{"new-model": {-1, 1}}},
		"absurd price":     {LLMModels: map[string]LLMPrice{"new-model": {1, maxTokenPriceUSD + 1}}},
	} {
		_, err := s.UpdatePricing(patch)
		now, _ := json.Marshal(s.Pricing())
		if !errors.Is(err, ErrInvalid) || string(now) != string(want) {
			t.Errorf("%s: %v, pricing changed: %v", name, err, string(now) != string(want))
		}
	}
	many := map[string]LLMPrice{}
	for n := range maxModels {
		many[fmt.Sprintf("model-%d", n)] = LLMPrice{1, 1}
	}
	if _, err := s.UpdatePricing(PricingPatch{LLMModels: many}); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many models: %v", err)
	}
}

func TestLedgerStaysBounded(t *testing.T) {
	s, clock := newFinOps()
	ingest(t, s, clock, "conv_live", 364, 60)
	for range maxLedger {
		if _, err := s.RecordSimulatedCall(RecordCallRequest{DurationSecs: 10}); err != nil {
			t.Fatal(err)
		}
	}
	sum := s.Summary()
	bySource := map[string]int{}
	for _, src := range sum.BySource {
		bySource[src.Source] = src.Calls
	}
	// Simulations make room for simulations; the history and the bills stay.
	if sum.TotalCalls != maxLedger || bySource[SourceDemoSeed] != 8 || bySource[SourceElevenLabsLive] != 1 || bySource[SourceSimulated] != maxLedger-9 {
		t.Errorf("%d calls: %v", sum.TotalCalls, bySource)
	}
}

func TestRoleplayFeedsFinOps(t *testing.T) {
	arena, _ := newArena()
	finops, _ := newFinOps()
	sess, card := play(t, arena, idealCalls[4])
	rec, err := finops.RecordSimulatedCall(RecordCallRequest{
		ConversationID: sess.ID, AgentID: sess.AgentID, ScenarioID: sess.ScenarioID, CustomerID: sess.CustomerID,
		Label: sess.ScenarioTitle, Model: sess.Usage.Model, DurationSecs: int64(card.DurationSecs),
		InputTokens: sess.Usage.InputTokens, OutputTokens: sess.Usage.OutputTokens, Deflected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Source != SourceSimulated || rec.ConversationID != "RP-0001" || rec.Cost.LLMMicroCHF <= 0 || rec.Cost.TotalRappen <= 0 ||
		rec.Cost.SavingsVsHumanRappen <= 0 || finops.CheckVoiceAllowed().DailySpentRappen != 0 {
		t.Errorf("roleplay in the ledger: %+v", rec)
	}
}

func TestFinOpsConcurrency(t *testing.T) {
	s, clock := newFinOps()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 25 {
				conv := fmt.Sprintf("conv-%d-%d", i, j)
				start := clock.Now().Add(-time.Minute)
				if _, err := s.IngestPostCallWebhook(webhookBody(conv, 10, 5, start)); err != nil {
					t.Error(err)
				}
				// The retry of the same webhook, racing with everything else.
				if _, err := s.IngestPostCallWebhook(webhookBody(conv, 10, 5, start)); err != nil {
					t.Error(err)
				}
				if _, err := s.RecordSimulatedCall(RecordCallRequest{DurationSecs: 30}); err != nil {
					t.Error(err)
				}
				_ = s.CheckVoiceAllowed()
				_ = s.AuthorizeLiveCall()
				_ = s.EstimateCall(EstimateRequest{DurationSecs: 60})
				_ = s.Summary()
				_ = s.ListCalls(5)
				cap := int64(200 + j)
				_, _ = s.UpdateBudget(BudgetPatch{DailyCapRappen: &cap})
				fx := int64(880 + j)
				_, _ = s.UpdatePricing(PricingPatch{USDToCHFMilli: &fx})
			}
		}()
	}
	wg.Wait()
	sum := s.Summary()
	bySource := map[string]int{}
	for _, src := range sum.BySource {
		bySource[src.Source] = src.Calls
	}
	if bySource[SourceElevenLabsLive] != 300 || bySource[SourceSimulated] != 300 || sum.TotalCalls != 608 {
		t.Errorf("ledger after the race: %v", bySource)
	}
	ids := map[string]bool{}
	for _, c := range s.ListCalls(maxListLen) {
		if ids[c.ID] {
			t.Fatalf("id %s was given out twice", c.ID)
		}
		ids[c.ID] = true
	}
}
