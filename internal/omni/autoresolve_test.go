package omni

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// billingTicket is a duplicate-charge ticket asking for amount Rappen.
func billingTicket(segment, customerID, lang string, amount int64) Ticket {
	return Ticket{
		ID: "TKT-9001", CustomerID: customerID, CustomerName: "Anna Muster", Segment: segment, Channel: ChannelEmail,
		Language: lang, Subject: "Doppelte Belastung", Category: CategoryBilling, Status: StatusNew,
		SLATargetHours: 24, SLADueAt: SeedTime.Add(24 * time.Hour), CreatedAt: SeedTime, UpdatedAt: SeedTime,
		Messages: []TicketMessage{{ID: "TKT-9001-M1", Sender: SenderCustomer, Body: "Bitte Gutschrift."}},
		Triage: AITriage{
			DetectedIntent: IntentDuplicateCharge, DetectedLanguage: lang, Sentiment: SentimentNeutral, Confidence: 95,
			Category: CategoryBilling, SuggestedAction: SuggestedAction{Kind: ActionCreditDraft,
				Params: map[string]string{"amount_rappen": strconv.FormatInt(amount, 10)}},
		},
	}
}

func TestAutoResolveTieredPolicyLimits(t *testing.T) {
	tiers := []struct {
		segment, customer string
		tier              SegmentTier
		capRappen         int64
		temper, label     string
	}{
		{SegmentPrivate, "C-1001", TierPrivate, 2000, TemperCalmStandard, "Privat CHF 20"},
		{SegmentBusiness, "C-1012", TierBusiness, 10000, TemperSLAFocused, "Business CHF 100"},
		{SegmentVIP, "C-1003", TierVIP, 25000, TemperProactiveWarm, "VIP CHF 250"},
		{SegmentBusiness, "C-1006", TierVIP, 25000, TemperProactiveWarm, "VIP CHF 250"}, // VIP roster
	}
	for _, tc := range tiers {
		t.Run(string(tc.tier)+"/"+tc.customer, func(t *testing.T) {
			if got := TierFor(tc.segment, tc.customer); got != tc.tier {
				t.Fatalf("TierFor(%s, %s) = %s, want %s", tc.segment, tc.customer, got, tc.tier)
			}
			pol := PolicyFor(tc.tier)
			if pol.MaxCreditRappen != tc.capRappen || pol.Temper != tc.temper || pol.Label != tc.label {
				t.Fatalf("policy = %+v", pol)
			}
			atCap := AssessAutoResolve(billingTicket(tc.segment, tc.customer, "de", tc.capRappen), SeedTime)
			if atCap.Action != AutoActionCreditAndResolve || atCap.Verdict != VerdictAutoResolveL1 ||
				atCap.ProposedCreditRappen != tc.capRappen || atCap.TierCapRappen != tc.capRappen ||
				atCap.Temper != tc.temper || atCap.TierLabel != tc.label {
				t.Fatalf("credit at the cap: %+v", atCap)
			}
			if !strings.Contains(atCap.ProposedReply, CHF(tc.capRappen)) {
				t.Errorf("reply does not name the credit %s:\n%s", CHF(tc.capRappen), atCap.ProposedReply)
			}
			over := AssessAutoResolve(billingTicket(tc.segment, tc.customer, "de", tc.capRappen+1), SeedTime)
			if over.Action != AutoActionEscalateL2 || over.Verdict != VerdictEscalateL2 || over.ProposedCreditRappen != 0 ||
				over.RequestedCreditRappen != tc.capRappen+1 || over.Risk != RiskHigh {
				t.Fatalf("one Rappen over the cap: %+v", over)
			}
		})
	}
	if PolicyFor("unknown").Tier != TierPrivate {
		t.Error("an unknown tier must fall back to the conservative Private policy")
	}
	// Conservative Private: same ticket, lower confidence, Private escalates
	// where VIP still resolves.
	low := billingTicket(SegmentPrivate, "C-1001", "de", 1000)
	low.Triage.Confidence = 80
	if p := AssessAutoResolve(low, SeedTime); p.Verdict != VerdictEscalateL2 || p.MinConfidence != 85 {
		t.Errorf("private at 80%% confidence: %+v", p)
	}
	low.Segment = SegmentVIP
	if p := AssessAutoResolve(low, SeedTime); p.Verdict != VerdictAutoResolveL1 {
		t.Errorf("vip at 80%% confidence: %+v", p)
	}
	// Business is SLA-focused: an outage escalates at once.
	outage := billingTicket(SegmentBusiness, "C-1012", "fr", 0)
	outage.Category, outage.Triage.Category, outage.Triage.DetectedIntent = CategoryTechnical, CategoryTechnical, IntentInternetOutage
	outage.Triage.SuggestedAction = SuggestedAction{Kind: ActionRunDiagnostics, Params: map[string]string{}}
	if p := AssessAutoResolve(outage, SeedTime); p.Verdict != VerdictEscalateL2 {
		t.Errorf("business outage: %+v", p)
	}
	// VIP fast-tracks medium risk to level 2.
	frustrated := billingTicket(SegmentVIP, "C-1003", "it", 1000)
	frustrated.Triage.Sentiment = SentimentFrustrated
	if p := AssessAutoResolve(frustrated, SeedTime); p.Verdict != VerdictEscalateL2 || p.Risk != RiskMedium {
		t.Errorf("frustrated vip: %+v", p)
	}
}

func TestAutoResolveReplyLanguages(t *testing.T) {
	want := map[string]string{"de": "Kulanz", "fr": "geste commercial", "it": "gesto di cortesia", "en": "goodwill gesture"}
	for lang, phrase := range want {
		p := AssessAutoResolve(billingTicket(SegmentPrivate, "C-1001", lang, 1500), SeedTime)
		if p.Language != lang || !strings.Contains(p.ProposedReply, phrase) {
			t.Errorf("%s reply:\n%s", lang, p.ProposedReply)
		}
	}
}

func TestAutoResolvePreviewSimulatedFallback(t *testing.T) {
	clock := NewManualClock(SeedTime)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "must not be called", http.StatusTeapot)
	}))
	defer srv.Close()
	finops := NewFinOpsStore(clock)
	before := finops.Summary().Gate
	tk := billingTicket(SegmentPrivate, "C-1001", "de", 1500)

	// 1. No key mounted: simulated, zero cost, no request.
	r := AutoResolver{Store: NewAutoResolveStore(clock), FinOps: finops, Key: func() string { return "" }, Endpoint: srv.URL}
	p := r.Preview(context.Background(), tk, SeedTime)
	if p.Mode != ModeSimulated || p.CostMicroCHF != 0 || p.GateReason != GateLLMNoKey || p.ID == "" || p.Status != PreviewPending {
		t.Fatalf("no key: %+v", p)
	}
	if p.Action != AutoActionCreditAndResolve || p.ProposedCreditRappen != 1500 || p.ProposedReply == "" || p.Summary == "" {
		t.Fatalf("simulated analyzer gave no decision: %+v", p)
	}
	// A nil key function is the same as no key.
	if p := (AutoResolver{Store: r.Store, FinOps: finops}).Preview(context.Background(), tk, SeedTime); p.Mode != ModeSimulated {
		t.Fatalf("nil key: %+v", p)
	}

	// 2. Key mounted but the budget is used up: the gate stays closed.
	zero := int64(0)
	if _, err := finops.UpdateBudget(BudgetPatch{DailyCapRappen: &zero}); err != nil {
		t.Fatal(err)
	}
	r.Key = func() string { return "test-key" }
	p = r.Preview(context.Background(), tk, SeedTime)
	if p.Mode != ModeSimulated || p.CostMicroCHF != 0 || p.GateReason != GateDailyCapReached {
		t.Fatalf("closed gate: %+v", p)
	}
	if hits.Load() != 0 {
		t.Fatalf("the LLM endpoint was called %d times", hits.Load())
	}
	// 3. Key mounted, gate open, endpoint fails: simulated, reservation freed.
	daily := int64(200)
	if _, err := finops.UpdateBudget(BudgetPatch{DailyCapRappen: &daily}); err != nil {
		t.Fatal(err)
	}
	p = r.Preview(context.Background(), tk, SeedTime)
	if p.Mode != ModeSimulated || p.CostMicroCHF != 0 || p.GateReason != GateLLMError || hits.Load() != 1 {
		t.Fatalf("failing endpoint: %+v (hits %d)", p, hits.Load())
	}
	if g := finops.AuthorizeLLM("", 0, 0); g.DailyRemainingRappen != 200 {
		t.Errorf("a failed request still holds budget: %+v", g)
	}
	if after := finops.Summary().Gate; after.DailySpentRappen != before.DailySpentRappen || after.MonthlySpentRappen != before.MonthlySpentRappen {
		t.Errorf("simulated previews spent budget: %+v -> %+v", before, after)
	}
	// Every new preview supersedes the pending one before it.
	if old, _ := r.Store.Get(tk.ID, "ARP-000001"); old.Status != PreviewSuperseded {
		t.Errorf("first preview status %s", old.Status)
	}
}

func TestAutoResolvePreviewLiveLLMCannotRaiseCredit(t *testing.T) {
	clock := NewManualClock(SeedTime)
	var gotKey, gotPath string
	var gotBody []byte
	answer := func(conf int) string {
		inner, _ := json.Marshal(map[string]any{"summary": "LLM summary.", "reply": "Guten Tag, wir schenken Ihnen CHF 999.00.", "confidence": conf})
		out, _ := json.Marshal(map[string]any{
			"candidates":    []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": string(inner)}}}}},
			"usageMetadata": map[string]any{"promptTokenCount": 1200, "candidatesTokenCount": 300},
		})
		return string(out)
	}
	conf := 90
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotPath = r.Header.Get("x-goog-api-key"), r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(answer(conf)))
	}))
	defer srv.Close()
	finops := NewFinOpsStore(clock)
	r := AutoResolver{Store: NewAutoResolveStore(clock), FinOps: finops, Key: func() string { return " live-key\n" }, Endpoint: srv.URL}
	tk := billingTicket(SegmentPrivate, "C-1001", "de", 1500)
	p := r.Preview(context.Background(), tk, SeedTime)
	if p.Mode != ModeLiveLLM || p.CostMicroCHF <= 0 || p.Model != "gemini-3.5-flash" {
		t.Fatalf("live preview: %+v", p)
	}
	if gotKey != "live-key" || gotPath != "/models/gemini-3.5-flash:generateContent" {
		t.Errorf("request: key %q path %q", gotKey, gotPath)
	}
	if strings.Contains(string(gotBody), "Anna Muster") || strings.Contains(string(gotBody), "C-1001") {
		t.Error("the prompt carries the customer's name or id")
	}
	if p.Summary != "LLM summary." || p.ProposedCreditRappen != 1500 || p.Action != AutoActionCreditAndResolve {
		t.Fatalf("the model may only rewrite text: %+v", p)
	}
	// The model's confidence can only lower ours; below the tier threshold
	// the ticket escalates and the deterministic reply is used.
	conf = 40
	p = r.Preview(context.Background(), tk, SeedTime)
	if p.Verdict != VerdictEscalateL2 || p.Confidence != 40 || p.ProposedCreditRappen != 0 || strings.Contains(p.ProposedReply, "999") {
		t.Fatalf("low llm confidence: %+v", p)
	}
	conf = 100
	if p = r.Preview(context.Background(), tk, SeedTime); p.Confidence != 95 {
		t.Errorf("the model raised the confidence to %d", p.Confidence)
	}
}

func TestAutoResolveStoreClaim(t *testing.T) {
	clock := NewManualClock(SeedTime)
	s := NewAutoResolveStore(clock)
	tk := billingTicket(SegmentPrivate, "C-1001", "de", 1500)
	p := s.Put(AssessAutoResolve(tk, SeedTime))
	if _, err := s.Claim(tk.ID, p.ID, SeedTime.Add(time.Second)); err == nil {
		t.Fatal("a changed ticket was claimed")
	}
	if _, err := s.Claim(tk.ID, "", SeedTime); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(tk.ID, p.ID, SeedTime); err == nil {
		t.Fatal("a preview was claimed twice")
	}
	s.Release(p.ID)
	clock.Advance(PreviewTTL)
	if _, err := s.Claim(tk.ID, p.ID, SeedTime); err == nil {
		t.Fatal("an expired preview was claimed")
	}
	if _, err := CleanReason(strings.Repeat("x", MaxDecisionReasonLen+1)); err == nil {
		t.Fatal("an oversized reason passed")
	}
}
