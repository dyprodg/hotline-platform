package omni

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Sources of a call cost record. Only SourceElevenLabsLive spends money and
// counts against the budget caps.
const (
	// SourceDemoSeed marks the history the dashboard starts with.
	SourceDemoSeed = "demo_seed"
	// SourceSimulated marks a zero-cost simulation priced as if it were live.
	SourceSimulated = "simulated"
	// SourceElevenLabsLive marks a call ElevenLabs billed.
	SourceElevenLabsLive = "elevenlabs_live"
)

// Reasons of a VoiceGateResult.
const (
	GateOK                = "ok"
	GateVoiceDisabled     = "voice_disabled"
	GateDailyCapReached   = "daily_cap_reached"
	GateMonthlyCapReached = "monthly_cap_reached"
	GateDailyCallLimit    = "daily_call_limit_reached"
)

// Fallback modes of a closed gate.
const (
	FallbackText = "text"
	FallbackNone = "none"
)

const (
	firstCallNo          = 9001
	maxCallSecs    int64 = 4 * 60 * 60
	maxTokens      int64 = 100_000_000
	maxLedger            = 5000
	maxModels            = 50
	maxEvaluations       = 50
	defaultListLen       = 50
	maxListLen           = 500
)

// LLMPrice is the price of a model in micro-USD per million tokens:
// 150_000 is USD 0.15 per million.
type LLMPrice struct {
	InputMicroUSDPerMTok  int64 `json:"input_micro_usd_per_mtok"`
	OutputMicroUSDPerMTok int64 `json:"output_micro_usd_per_mtok"`
}

// PricingConfig is the price list the cost engine works with. All money is
// integer: micro-USD for what the providers charge, thousandths for the
// exchange rate and the burst multiplier, Rappen for the human baseline.
type PricingConfig struct {
	PlanName               string `json:"plan_name"`
	IncludedMonthlyMinutes int64  `json:"included_monthly_minutes"`
	// VoiceOverageMicroUSDPerMin is the price of a voice minute: 80_000 is
	// USD 0.08. Every call is priced at it, so a simulated call shows what
	// it would cost once the included minutes are used up.
	VoiceOverageMicroUSDPerMin int64 `json:"voice_overage_micro_usd_per_min"`
	// CreditsPerMinute converts ElevenLabs credits to minutes: the plan's
	// monthly credits divided by its included minutes.
	CreditsPerMinute int64 `json:"credits_per_minute"`
	// BurstMultiplierMilli is the surcharge for calls above the plan's
	// concurrency (2000 is 2.0x). It applies only when BurstEnabled.
	BurstEnabled         bool  `json:"burst_enabled"`
	BurstMultiplierMilli int64 `json:"burst_multiplier_milli"`
	// A silence longer than SilenceThresholdSecs is billed with
	// SilenceDiscountPercent off from the threshold on.
	SilenceThresholdSecs   int64 `json:"silence_threshold_secs"`
	SilenceDiscountPercent int64 `json:"silence_discount_percent"`
	// USDToCHFMilli is the exchange rate: 880 is CHF 0.880 for one dollar.
	USDToCHFMilli int64 `json:"usd_to_chf_milli"`
	// HumanAgentRappenPerMin is what a minute of a human agent costs, the
	// baseline of the comparison (145 is CHF 1.45).
	HumanAgentRappenPerMin int64               `json:"human_agent_rappen_per_min"`
	DefaultModel           string              `json:"default_model"`
	LLMModels              map[string]LLMPrice `json:"llm_models"`
}

// DefaultPricing returns the price list of the demo: the ElevenLabs Creator
// plan and four LLMs.
func DefaultPricing() PricingConfig {
	return PricingConfig{
		PlanName:                   "ElevenLabs Creator",
		IncludedMonthlyMinutes:     275,
		VoiceOverageMicroUSDPerMin: 80_000,
		CreditsPerMinute:           364, // 100,000 credits a month for 275 minutes
		BurstEnabled:               false,
		BurstMultiplierMilli:       2000,
		SilenceThresholdSecs:       10,
		SilenceDiscountPercent:     95,
		USDToCHFMilli:              880,
		HumanAgentRappenPerMin:     145,
		DefaultModel:               "gemini-3.5-flash",
		LLMModels: map[string]LLMPrice{
			"gemini-3.5-flash": {InputMicroUSDPerMTok: 150_000, OutputMicroUSDPerMTok: 600_000},
			"gemini-2.5-flash": {InputMicroUSDPerMTok: 150_000, OutputMicroUSDPerMTok: 600_000},
			"claude-sonnet-4":  {InputMicroUSDPerMTok: 3_000_000, OutputMicroUSDPerMTok: 15_000_000},
			"gpt-4o-mini":      {InputMicroUSDPerMTok: 150_000, OutputMicroUSDPerMTok: 600_000},
		},
	}
}

func (p PricingConfig) clone() PricingConfig {
	models := make(map[string]LLMPrice, len(p.LLMModels))
	for k, v := range p.LLMModels {
		models[k] = v
	}
	p.LLMModels = models
	return p
}

// burstMilli is the multiplier in force.
func (p PricingConfig) burstMilli() int64 {
	if p.BurstEnabled {
		return p.BurstMultiplierMilli
	}
	return 1000
}

// PricingPatch changes parts of the price list. Nil fields stay as they
// are; LLMModels adds models or replaces their prices.
type PricingPatch struct {
	PlanName                   *string             `json:"plan_name"`
	IncludedMonthlyMinutes     *int64              `json:"included_monthly_minutes"`
	VoiceOverageMicroUSDPerMin *int64              `json:"voice_overage_micro_usd_per_min"`
	CreditsPerMinute           *int64              `json:"credits_per_minute"`
	BurstEnabled               *bool               `json:"burst_enabled"`
	BurstMultiplierMilli       *int64              `json:"burst_multiplier_milli"`
	SilenceThresholdSecs       *int64              `json:"silence_threshold_secs"`
	SilenceDiscountPercent     *int64              `json:"silence_discount_percent"`
	USDToCHFMilli              *int64              `json:"usd_to_chf_milli"`
	HumanAgentRappenPerMin     *int64              `json:"human_agent_rappen_per_min"`
	DefaultModel               *string             `json:"default_model"`
	LLMModels                  map[string]LLMPrice `json:"llm_models"`
}

// BudgetConfig is the hard budget for live voice. A cap of zero allows no
// live spend at all; it does not mean "unlimited".
type BudgetConfig struct {
	DailyCapRappen    int64 `json:"daily_cap_rappen"`
	MonthlyCapRappen  int64 `json:"monthly_cap_rappen"`
	MaxDailyLiveCalls int   `json:"max_daily_live_calls"`
	VoiceEnabled      bool  `json:"voice_enabled"`
	// AutoFallbackText sends a blocked caller to the zero-cost text
	// simulation instead of an error.
	AutoFallbackText bool `json:"auto_fallback_text"`
}

// DefaultBudget returns the budget of the demo: CHF 2.00 a day, CHF 5.00 a
// month and ten live calls a day.
func DefaultBudget() BudgetConfig {
	return BudgetConfig{DailyCapRappen: 200, MonthlyCapRappen: 500, MaxDailyLiveCalls: 10, VoiceEnabled: true, AutoFallbackText: true}
}

// BudgetPatch changes parts of the budget. Nil fields stay as they are.
type BudgetPatch struct {
	DailyCapRappen    *int64 `json:"daily_cap_rappen"`
	MonthlyCapRappen  *int64 `json:"monthly_cap_rappen"`
	MaxDailyLiveCalls *int   `json:"max_daily_live_calls"`
	VoiceEnabled      *bool  `json:"voice_enabled"`
	AutoFallbackText  *bool  `json:"auto_fallback_text"`
}

// BudgetUsage is what live voice has used up: the spend of the day and of
// the month in micro-CHF and the live calls of the day.
type BudgetUsage struct {
	DailySpentMicroCHF   int64 `json:"daily_spent_micro_chf"`
	MonthlySpentMicroCHF int64 `json:"monthly_spent_micro_chf"`
	LiveCallsToday       int   `json:"live_calls_today"`
}

// VoiceGateResult is the answer of the circuit breaker. Spend is rounded up
// to whole Rappen (a started Rappen is spent), so spent plus remaining is
// always the cap and the gate closes no later than the cap.
type VoiceGateResult struct {
	Allowed                bool   `json:"allowed"`
	Reason                 string `json:"reason"`
	Message                string `json:"message"`
	FallbackMode           string `json:"fallback_mode"`
	DailyCapRappen         int64  `json:"daily_cap_rappen"`
	DailySpentRappen       int64  `json:"daily_spent_rappen"`
	DailyRemainingRappen   int64  `json:"daily_remaining_rappen"`
	MonthlyCapRappen       int64  `json:"monthly_cap_rappen"`
	MonthlySpentRappen     int64  `json:"monthly_spent_rappen"`
	MonthlyRemainingRappen int64  `json:"monthly_remaining_rappen"`
	MaxDailyLiveCalls      int    `json:"max_daily_live_calls"`
	LiveCallsToday         int    `json:"live_calls_today"`
	LiveCallsRemaining     int    `json:"live_calls_remaining"`
	// MaxCallSecs is the longest call the remaining budget pays for at the
	// current voice price. Whoever starts the call must end it by then;
	// that is what makes the cap hard. Zero when the gate is closed.
	MaxCallSecs int64     `json:"max_call_secs"`
	CheckedAt   time.Time `json:"checked_at"`
}

// ceilRappen rounds micro-CHF up to whole Rappen.
func ceilRappen(micro int64) int64 {
	if micro <= 0 {
		return 0
	}
	return (micro + MicroPerRappen - 1) / MicroPerRappen
}

// Gate decides whether a live voice call may start. It is a pure function
// of the budget and the usage: voice switched off, the monthly cap, the
// daily cap and the daily number of calls close the gate, in that order.
// voiceMicroCHFPerMin is the price of a live minute; it bounds MaxCallSecs.
func (b BudgetConfig) Gate(u BudgetUsage, voiceMicroCHFPerMin int64) VoiceGateResult {
	r := VoiceGateResult{
		DailyCapRappen: b.DailyCapRappen, MonthlyCapRappen: b.MonthlyCapRappen, MaxDailyLiveCalls: b.MaxDailyLiveCalls,
		DailySpentRappen: ceilRappen(u.DailySpentMicroCHF), MonthlySpentRappen: ceilRappen(u.MonthlySpentMicroCHF),
		LiveCallsToday: u.LiveCallsToday, FallbackMode: FallbackNone,
	}
	r.DailyRemainingRappen = max(0, b.DailyCapRappen-r.DailySpentRappen)
	r.MonthlyRemainingRappen = max(0, b.MonthlyCapRappen-r.MonthlySpentRappen)
	r.LiveCallsRemaining = max(0, b.MaxDailyLiveCalls-u.LiveCallsToday)
	switch {
	case !b.VoiceEnabled:
		r.Reason, r.Message = GateVoiceDisabled, "Live voice is switched off."
	case r.MonthlyRemainingRappen == 0:
		r.Reason = GateMonthlyCapReached
		r.Message = fmt.Sprintf("The monthly budget of %s is used up.", CHF(b.MonthlyCapRappen))
	case r.DailyRemainingRappen == 0:
		r.Reason = GateDailyCapReached
		r.Message = fmt.Sprintf("The daily budget of %s is used up.", CHF(b.DailyCapRappen))
	case r.LiveCallsRemaining == 0:
		r.Reason = GateDailyCallLimit
		r.Message = fmt.Sprintf("The limit of %d live calls a day is reached.", b.MaxDailyLiveCalls)
	default:
		r.Allowed, r.Reason = true, GateOK
		left := min(r.DailyRemainingRappen, r.MonthlyRemainingRappen)
		r.Message = fmt.Sprintf("Live voice is available: %s left.", CHF(left))
		r.MaxCallSecs = maxCallSecs
		if voiceMicroCHFPerMin > 0 {
			r.MaxCallSecs = min(maxCallSecs, left*MicroPerRappen*60/voiceMicroCHFPerMin)
		}
		return r
	}
	if b.AutoFallbackText {
		r.FallbackMode = FallbackText
		r.Message += " The call continues as a zero-cost text simulation."
	}
	return r
}

// EstimateRequest describes a call to price. SilenceSpansSecs are the
// stretches nobody spoke in; SilenceSecs is one more such stretch, for
// callers that know only the total.
type EstimateRequest struct {
	DurationSecs     int64   `json:"duration_secs"`
	SilenceSecs      int64   `json:"silence_secs"`
	SilenceSpansSecs []int64 `json:"silence_spans_secs"`
	Model            string  `json:"model"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
}

// CostBreakdown is the price of one call. ActiveSecs are billed in full,
// BillableSilenceSecs at the silence discount; SilenceSavingsMicroCHF is
// what the discount saved. HumanBaselineRappen is the same call taken by a
// human agent.
type CostBreakdown struct {
	DurationSecs           int64  `json:"duration_secs"`
	ActiveSecs             int64  `json:"active_secs"`
	BillableSilenceSecs    int64  `json:"billable_silence_secs"`
	SilenceSavingsMicroCHF int64  `json:"silence_savings_micro_chf"`
	VoiceMicroCHF          int64  `json:"voice_micro_chf"`
	LLMMicroCHF            int64  `json:"llm_micro_chf"`
	TotalMicroCHF          int64  `json:"total_micro_chf"`
	TotalRappen            int64  `json:"total_rappen"`
	ElevenLabsCredits      int64  `json:"elevenlabs_credits"`
	HumanBaselineRappen    int64  `json:"human_baseline_rappen"`
	SavingsVsHumanRappen   int64  `json:"savings_vs_human_rappen"`
	Model                  string `json:"model"`
	// UnknownModel is set when the model has no price: the LLM part is 0.
	UnknownModel bool `json:"unknown_model,omitempty"`
	BurstApplied bool `json:"burst_applied"`
}

// bounded forces v into 0..hi.
func bounded(v, hi int64) int64 { return max(0, min(v, hi)) }

// estimate prices a call. Out-of-range input is clamped, never refused, so
// a slider in a dashboard cannot produce an error.
func (p PricingConfig) estimate(req EstimateRequest) CostBreakdown {
	duration := bounded(req.DurationSecs, maxCallSecs)
	var discounted int64
	for _, span := range append(slices.Clone(req.SilenceSpansSecs), req.SilenceSecs) {
		if span > p.SilenceThresholdSecs {
			discounted += min(span, maxCallSecs) - p.SilenceThresholdSecs
		}
	}
	discounted = min(discounted, duration)
	active := duration - discounted
	burst, fx := p.burstMilli(), p.USDToCHFMilli

	// Seconds in hundredths of a full-price second.
	weighted := active*100 + discounted*(100-p.SilenceDiscountPercent)
	voiceDen := []int64{60, 100, 1000, 1000}
	rate := p.VoiceOverageMicroUSDPerMin
	c := CostBreakdown{
		DurationSecs: duration, ActiveSecs: active, BillableSilenceSecs: discounted,
		VoiceMicroCHF:          ratio([]int64{rate, weighted, burst, fx}, voiceDen),
		SilenceSavingsMicroCHF: ratio([]int64{rate, discounted * p.SilenceDiscountPercent, burst, fx}, voiceDen),
		ElevenLabsCredits:      ratio([]int64{p.CreditsPerMinute, weighted, burst}, []int64{60, 100, 1000}),
		HumanBaselineRappen:    ratio([]int64{duration, p.HumanAgentRappenPerMin}, []int64{60}),
		Model:                  req.Model, BurstApplied: p.BurstEnabled,
	}
	in, out := bounded(req.InputTokens, maxTokens), bounded(req.OutputTokens, maxTokens)
	if price, ok := p.LLMModels[req.Model]; ok {
		microUSDTimesMTok := in*price.InputMicroUSDPerMTok + out*price.OutputMicroUSDPerMTok
		c.LLMMicroCHF = ratio([]int64{microUSDTimesMTok, fx}, []int64{1_000_000, 1000})
	} else {
		c.UnknownModel = in+out > 0 || req.Model != ""
	}
	c.TotalMicroCHF = c.VoiceMicroCHF + c.LLMMicroCHF
	c.TotalRappen = MicroCHFToRappen(c.TotalMicroCHF)
	c.SavingsVsHumanRappen = c.HumanBaselineRappen - c.TotalRappen
	return c
}

// voiceMicroCHFPerMin is the price of one live minute in micro-CHF.
func (p PricingConfig) voiceMicroCHFPerMin() int64 {
	return ratio([]int64{p.VoiceOverageMicroUSDPerMin, p.burstMilli(), p.USDToCHFMilli}, []int64{1000, 1000})
}

// EvaluationResult is the verdict on one success criterion of a call.
type EvaluationResult struct {
	Criterion string `json:"criterion"`
	Result    string `json:"result"` // success | failure | unknown
	Rationale string `json:"rationale"`
}

// Evaluation results.
const (
	EvalSuccess = "success"
	EvalFailure = "failure"
	EvalUnknown = "unknown"
)

// CallCostRecord is one call in the ledger.
type CallCostRecord struct {
	ID             string        `json:"id"`
	Source         string        `json:"source"`
	ConversationID string        `json:"conversation_id"`
	AgentID        string        `json:"agent_id"`
	ScenarioID     string        `json:"scenario_id,omitempty"`
	CustomerID     string        `json:"customer_id,omitempty"`
	Label          string        `json:"label"`
	Model          string        `json:"model"`
	StartedAt      time.Time     `json:"started_at"`
	RecordedAt     time.Time     `json:"recorded_at"`
	InputTokens    int64         `json:"input_tokens"`
	OutputTokens   int64         `json:"output_tokens"`
	Cost           CostBreakdown `json:"cost"`
	// BilledCredits is what ElevenLabs reported for a live call.
	BilledCredits int64 `json:"billed_credits"`
	// CountsAgainstBudget is true for live calls only.
	CountsAgainstBudget bool `json:"counts_against_budget"`
	// Deflected says the AI closed the call without a human agent.
	Deflected      bool   `json:"deflected"`
	CallSuccessful string `json:"call_successful"`
	// EvaluationScore is the share of criteria met in percent; it means
	// something only when Evaluation is not empty.
	Evaluation      []EvaluationResult `json:"evaluation"`
	EvaluationScore int                `json:"evaluation_score"`
	DataCollected   map[string]string  `json:"data_collected"`
	TranscriptTurns int                `json:"transcript_turns"`
	Summary         string             `json:"summary"`
}

func (r CallCostRecord) clone() CallCostRecord {
	r.Evaluation = slices.Clone(r.Evaluation)
	if r.Evaluation == nil {
		r.Evaluation = []EvaluationResult{}
	}
	data := make(map[string]string, len(r.DataCollected))
	for k, v := range r.DataCollected {
		data[k] = v
	}
	r.DataCollected = data
	return r
}

// evaluationScore is the share of successful criteria in percent.
func evaluationScore(evals []EvaluationResult) int {
	if len(evals) == 0 {
		return 0
	}
	ok := 0
	for _, e := range evals {
		if e.Result == EvalSuccess {
			ok++
		}
	}
	return int(ratio([]int64{int64(ok), 100}, []int64{int64(len(evals))}))
}

// RecordCallRequest books a simulated call. An empty model is the default
// model of the price list; an empty conversation id gets one.
type RecordCallRequest struct {
	ConversationID   string             `json:"conversation_id"`
	AgentID          string             `json:"agent_id"`
	ScenarioID       string             `json:"scenario_id"`
	CustomerID       string             `json:"customer_id"`
	Label            string             `json:"label"`
	Model            string             `json:"model"`
	DurationSecs     int64              `json:"duration_secs"`
	SilenceSecs      int64              `json:"silence_secs"`
	SilenceSpansSecs []int64            `json:"silence_spans_secs"`
	InputTokens      int64              `json:"input_tokens"`
	OutputTokens     int64              `json:"output_tokens"`
	Deflected        bool               `json:"deflected"`
	Evaluation       []EvaluationResult `json:"evaluation"`
}

// SourceTotals sums the ledger for one source.
type SourceTotals struct {
	Source        string `json:"source"`
	Calls         int    `json:"calls"`
	DurationSecs  int64  `json:"duration_secs"`
	TotalMicroCHF int64  `json:"total_micro_chf"`
	TotalRappen   int64  `json:"total_rappen"`
}

// ModelTotals sums the ledger for one LLM.
type ModelTotals struct {
	Model         string `json:"model"`
	Calls         int    `json:"calls"`
	InputTokens   int64  `json:"input_tokens"`
	OutputTokens  int64  `json:"output_tokens"`
	LLMMicroCHF   int64  `json:"llm_micro_chf"`
	TotalMicroCHF int64  `json:"total_micro_chf"`
}

// FinOpsSummary is the executive view of the ledger. Totals cover every
// source, so simulations show what they would have cost; the gate and the
// included minutes look at live calls only.
type FinOpsSummary struct {
	Pricing PricingConfig   `json:"pricing"`
	Budget  BudgetConfig    `json:"budget"`
	Gate    VoiceGateResult `json:"gate"`

	TotalCalls             int   `json:"total_calls"`
	TotalDurationSecs      int64 `json:"total_duration_secs"`
	VoiceMicroCHF          int64 `json:"voice_micro_chf"`
	LLMMicroCHF            int64 `json:"llm_micro_chf"`
	TotalMicroCHF          int64 `json:"total_micro_chf"`
	TotalRappen            int64 `json:"total_rappen"`
	SilenceSavingsMicroCHF int64 `json:"silence_savings_micro_chf"`
	AvgCostPerCallMicroCHF int64 `json:"avg_cost_per_call_micro_chf"`
	AvgCostPerMinMicroCHF  int64 `json:"avg_cost_per_min_micro_chf"`

	HumanBaselineRappen  int64 `json:"human_baseline_rappen"`
	SavingsVsHumanRappen int64 `json:"savings_vs_human_rappen"`
	SavingsPercent       int   `json:"savings_percent"`

	DeflectedCalls          int   `json:"deflected_calls"`
	DeflectionRatePercent   int   `json:"deflection_rate_percent"`
	DeflectionSavingsRappen int64 `json:"deflection_savings_rappen"`

	EvaluatedCalls     int `json:"evaluated_calls"`
	AvgEvaluationScore int `json:"avg_evaluation_score"`

	LiveMinutesThisMonth     int64 `json:"live_minutes_this_month"`
	IncludedMinutesRemaining int64 `json:"included_minutes_remaining"`

	BySource    []SourceTotals `json:"by_source"`
	ByModel     []ModelTotals  `json:"by_model"`
	GeneratedAt time.Time      `json:"generated_at"`
}

// FinOpsStore prices calls, keeps the ledger and guards the budget. It is
// safe for concurrent use.
type FinOpsStore struct {
	mu      sync.RWMutex
	clock   Clock
	pricing PricingConfig
	budget  BudgetConfig
	calls   []CallCostRecord // oldest first
	nextNo  int
	// Live calls authorized today whose bill has not arrived yet.
	authDay   string
	authCount int
	// llm is the live LLM spend (auto-resolve previews), oldest first.
	llm    []llmSpend
	nextLM int
}

// NewFinOpsStore returns a store with the default price list, the default
// budget and the demo history. A nil clock is the wall clock.
func NewFinOpsStore(clock Clock) *FinOpsStore {
	s := &FinOpsStore{clock: clockOrSystem(clock)}
	s.Reset()
	return s
}

// Reset restores the default price list and budget and the demo history.
func (s *FinOpsStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pricing, s.budget = DefaultPricing(), DefaultBudget()
	s.calls, s.nextNo, s.authDay, s.authCount = nil, firstCallNo, "", 0
	s.llm, s.nextLM = nil, 0
	now := s.clock.Now()
	for _, d := range demoCalls {
		rec := CallCostRecord{
			Source: SourceDemoSeed, ConversationID: d.conversation, AgentID: d.agent, ScenarioID: d.scenario,
			CustomerID: d.customer, Label: d.label, Model: d.model, StartedAt: now.Add(-d.age), RecordedAt: now.Add(-d.age),
			InputTokens: d.in, OutputTokens: d.out, Deflected: d.deflected, CallSuccessful: d.outcome,
			Evaluation: slices.Clone(d.evaluation), TranscriptTurns: d.turns, Summary: d.summary,
			Cost: s.pricing.estimate(EstimateRequest{
				DurationSecs: d.secs, SilenceSpansSecs: d.silence, Model: d.model, InputTokens: d.in, OutputTokens: d.out,
			}),
		}
		rec.EvaluationScore = evaluationScore(rec.Evaluation)
		s.append(rec)
	}
}

// append gives the record its id and puts it in the ledger. A full ledger
// drops its oldest simulated call, or its oldest call when it has none.
// The caller holds the lock.
func (s *FinOpsStore) append(rec CallCostRecord) CallCostRecord {
	rec.ID = fmt.Sprintf("CALL-%d", s.nextNo)
	s.nextNo++
	if len(s.calls) >= maxLedger {
		drop := 0
		for i, c := range s.calls {
			if c.Source == SourceSimulated {
				drop = i
				break
			}
		}
		s.calls = slices.Delete(s.calls, drop, drop+1)
	}
	s.calls = append(s.calls, rec)
	return rec
}

// Pricing returns the price list in force.
func (s *FinOpsStore) Pricing() PricingConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pricing.clone()
}

// Budget returns the budget in force.
func (s *FinOpsStore) Budget() BudgetConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.budget
}

// EstimateCall prices a call with the price list in force: full-price and
// discounted seconds, voice and LLM cost in micro-CHF, the total in Rappen,
// ElevenLabs credits and the saving against a human agent. Input out of
// range is clamped; a model without a price costs nothing and is flagged.
func (s *FinOpsStore) EstimateCall(req EstimateRequest) CostBreakdown {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if req.Model == "" {
		req.Model = s.pricing.DefaultModel
	}
	return s.pricing.estimate(req)
}

// usage sums what live voice has used up. The caller holds a lock.
func (s *FinOpsStore) usage(now time.Time) BudgetUsage {
	local := now.In(Zurich)
	day, month := local.Format(time.DateOnly), local.Format("2006-01")
	var u BudgetUsage
	for _, c := range s.calls {
		if !c.CountsAgainstBudget {
			continue
		}
		at := c.StartedAt.In(Zurich)
		if at.Format("2006-01") != month {
			continue
		}
		u.MonthlySpentMicroCHF += c.Cost.TotalMicroCHF
		if at.Format(time.DateOnly) == day {
			u.DailySpentMicroCHF += c.Cost.TotalMicroCHF
			u.LiveCallsToday++
		}
	}
	if s.authDay == day {
		u.LiveCallsToday = max(u.LiveCallsToday, s.authCount)
	}
	for _, l := range s.llm {
		at := l.at.In(Zurich)
		if at.Format("2006-01") != month {
			continue
		}
		u.MonthlySpentMicroCHF += l.microCHF
		if at.Format(time.DateOnly) == day {
			u.DailySpentMicroCHF += l.microCHF
		}
	}
	return u
}

// CheckVoiceAllowed asks the circuit breaker whether a live voice call may
// start now. It blocks when voice is switched off, when the live spend of
// the month or of the day (Zurich time) has reached its cap or when the
// day's number of live calls is used up, and says what is left. Only
// SourceElevenLabsLive records count; simulations and the demo history
// never touch the budget. The check changes nothing; use AuthorizeLiveCall
// to hand out a call.
func (s *FinOpsStore) CheckVoiceAllowed() VoiceGateResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.gate(s.clock.Now())
}

func (s *FinOpsStore) gate(now time.Time) VoiceGateResult {
	r := s.budget.Gate(s.usage(now), s.pricing.voiceMicroCHFPerMin())
	r.CheckedAt = now
	return r
}

// AuthorizeLiveCall is CheckVoiceAllowed for the moment a live call is
// handed out, for example when a conversation token is minted: an allowed
// call counts against the daily number of calls at once, before its bill
// arrives, so parallel requests cannot all slip through the last slot.
func (s *FinOpsStore) AuthorizeLiveCall() VoiceGateResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	r := s.gate(now)
	if !r.Allowed {
		return r
	}
	day := now.In(Zurich).Format(time.DateOnly)
	if s.authDay != day {
		s.authDay, s.authCount = day, 0
	}
	s.authCount = max(s.authCount, r.LiveCallsToday) + 1
	r.LiveCallsToday = s.authCount
	r.LiveCallsRemaining = max(0, r.MaxDailyLiveCalls-r.LiveCallsToday)
	return r
}

var (
	refRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$`)
	modelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

func optionalRef(v string) bool { return v == "" || refRE.MatchString(v) }

// RecordSimulatedCall books a zero-cost simulation. The record carries the
// cost the call would have had live and is tagged SourceSimulated: it shows
// up in every total and never counts against the budget caps.
func (s *FinOpsStore) RecordSimulatedCall(req RecordCallRequest) (CallCostRecord, error) {
	req.Label = strings.TrimSpace(req.Label)
	switch {
	case req.DurationSecs < 1 || req.DurationSecs > maxCallSecs:
		return CallCostRecord{}, fmt.Errorf("%w: duration must be between 1 and %d seconds", ErrInvalid, maxCallSecs)
	case req.SilenceSecs < 0 || slices.ContainsFunc(req.SilenceSpansSecs, func(v int64) bool { return v < 0 }):
		return CallCostRecord{}, fmt.Errorf("%w: silence must not be negative", ErrInvalid)
	case len(req.SilenceSpansSecs) > 1000:
		return CallCostRecord{}, fmt.Errorf("%w: too many silence spans", ErrInvalid)
	case req.InputTokens < 0 || req.InputTokens > maxTokens || req.OutputTokens < 0 || req.OutputTokens > maxTokens:
		return CallCostRecord{}, fmt.Errorf("%w: tokens must be between 0 and %d", ErrInvalid, maxTokens)
	case !optionalRef(req.ConversationID) || !optionalRef(req.AgentID) || !optionalRef(req.ScenarioID) || !optionalRef(req.CustomerID):
		return CallCostRecord{}, fmt.Errorf("%w: ids may hold letters, digits and _ . : -", ErrInvalid)
	case utf8.RuneCountInString(req.Label) > maxNameLen:
		return CallCostRecord{}, fmt.Errorf("%w: label is too long", ErrInvalid)
	case len(req.Evaluation) > maxEvaluations:
		return CallCostRecord{}, fmt.Errorf("%w: too many evaluation results", ErrInvalid)
	}
	for _, e := range req.Evaluation {
		if e.Result != EvalSuccess && e.Result != EvalFailure && e.Result != EvalUnknown {
			return CallCostRecord{}, fmt.Errorf("%w: evaluation result must be success, failure or unknown", ErrInvalid)
		}
		if !refRE.MatchString(e.Criterion) || utf8.RuneCountInString(e.Rationale) > maxNotesLen {
			return CallCostRecord{}, fmt.Errorf("%w: evaluation criterion or rationale is malformed", ErrInvalid)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Model == "" {
		req.Model = s.pricing.DefaultModel
	}
	if _, ok := s.pricing.LLMModels[req.Model]; !ok {
		return CallCostRecord{}, fmt.Errorf("%w: the model has no price", ErrInvalid)
	}
	if req.ConversationID == "" {
		req.ConversationID = fmt.Sprintf("sim-%d", s.nextNo)
	}
	if s.hasConversation(req.ConversationID) {
		return CallCostRecord{}, fmt.Errorf("%w: the conversation is already booked", ErrConflict)
	}
	now := s.clock.Now()
	rec := CallCostRecord{
		Source: SourceSimulated, ConversationID: req.ConversationID, AgentID: req.AgentID, ScenarioID: req.ScenarioID,
		CustomerID: req.CustomerID, Label: req.Label, Model: req.Model,
		StartedAt: now.Add(-time.Duration(req.DurationSecs) * time.Second), RecordedAt: now,
		InputTokens: req.InputTokens, OutputTokens: req.OutputTokens, Deflected: req.Deflected,
		CallSuccessful: EvalUnknown, Evaluation: slices.Clone(req.Evaluation),
		Cost: s.pricing.estimate(EstimateRequest{
			DurationSecs: req.DurationSecs, SilenceSecs: req.SilenceSecs, SilenceSpansSecs: req.SilenceSpansSecs,
			Model: req.Model, InputTokens: req.InputTokens, OutputTokens: req.OutputTokens,
		}),
	}
	rec.EvaluationScore = evaluationScore(rec.Evaluation)
	if rec.Label == "" {
		rec.Label = "Simulated call"
	}
	return s.append(rec).clone(), nil
}

func (s *FinOpsStore) hasConversation(id string) bool {
	return slices.ContainsFunc(s.calls, func(c CallCostRecord) bool { return c.ConversationID == id })
}

// ListCalls returns the newest calls first: at most limit, 50 when limit is
// zero or less, never more than 500.
func (s *FinOpsStore) ListCalls(limit int) []CallCostRecord {
	if limit <= 0 {
		limit = defaultListLen
	}
	if limit < 0 || limit > maxListLen {
		limit = maxListLen
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	sorted := slices.Clone(s.calls)
	slices.SortStableFunc(sorted, func(a, b CallCostRecord) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	out := make([]CallCostRecord, 0, min(limit, len(sorted)))
	for _, c := range sorted[:min(limit, len(sorted))] {
		out = append(out, c.clone())
	}
	return out
}

// Summary sums the ledger for the dashboard.
func (s *FinOpsStore) Summary() FinOpsSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	sum := FinOpsSummary{Pricing: s.pricing.clone(), Budget: s.budget, Gate: s.gate(now), GeneratedAt: now}
	month := now.In(Zurich).Format("2006-01")
	bySource, byModel := map[string]*SourceTotals{}, map[string]*ModelTotals{}
	var liveSecs int64
	evalSum := 0
	for _, c := range s.calls {
		sum.TotalCalls++
		sum.TotalDurationSecs += c.Cost.DurationSecs
		sum.VoiceMicroCHF += c.Cost.VoiceMicroCHF
		sum.LLMMicroCHF += c.Cost.LLMMicroCHF
		sum.TotalMicroCHF += c.Cost.TotalMicroCHF
		sum.SilenceSavingsMicroCHF += c.Cost.SilenceSavingsMicroCHF
		sum.HumanBaselineRappen += c.Cost.HumanBaselineRappen
		if c.Deflected {
			sum.DeflectedCalls++
			sum.DeflectionSavingsRappen += c.Cost.SavingsVsHumanRappen
		}
		if len(c.Evaluation) > 0 {
			sum.EvaluatedCalls++
			evalSum += c.EvaluationScore
		}
		if c.CountsAgainstBudget && c.StartedAt.In(Zurich).Format("2006-01") == month {
			liveSecs += c.Cost.DurationSecs
		}
		src := bySource[c.Source]
		if src == nil {
			src = &SourceTotals{Source: c.Source}
			bySource[c.Source] = src
		}
		src.Calls++
		src.DurationSecs += c.Cost.DurationSecs
		src.TotalMicroCHF += c.Cost.TotalMicroCHF
		mod := byModel[c.Model]
		if mod == nil {
			mod = &ModelTotals{Model: c.Model}
			byModel[c.Model] = mod
		}
		mod.Calls++
		mod.InputTokens += c.InputTokens
		mod.OutputTokens += c.OutputTokens
		mod.LLMMicroCHF += c.Cost.LLMMicroCHF
		mod.TotalMicroCHF += c.Cost.TotalMicroCHF
	}
	sum.TotalRappen = MicroCHFToRappen(sum.TotalMicroCHF)
	sum.SavingsVsHumanRappen = sum.HumanBaselineRappen - sum.TotalRappen
	if sum.TotalCalls > 0 {
		calls := int64(sum.TotalCalls)
		sum.AvgCostPerCallMicroCHF = ratio([]int64{sum.TotalMicroCHF}, []int64{calls})
		sum.DeflectionRatePercent = int(ratio([]int64{int64(sum.DeflectedCalls), 100}, []int64{calls}))
	}
	if sum.TotalDurationSecs > 0 {
		sum.AvgCostPerMinMicroCHF = ratio([]int64{sum.TotalMicroCHF, 60}, []int64{sum.TotalDurationSecs})
	}
	if sum.HumanBaselineRappen > 0 {
		sum.SavingsPercent = int(ratio([]int64{sum.SavingsVsHumanRappen, 100}, []int64{sum.HumanBaselineRappen}))
	}
	if sum.EvaluatedCalls > 0 {
		sum.AvgEvaluationScore = int(ratio([]int64{int64(evalSum)}, []int64{int64(sum.EvaluatedCalls)}))
	}
	sum.LiveMinutesThisMonth = (liveSecs + 59) / 60
	sum.IncludedMinutesRemaining = max(0, s.pricing.IncludedMonthlyMinutes-sum.LiveMinutesThisMonth)

	sum.BySource, sum.ByModel = []SourceTotals{}, []ModelTotals{}
	for _, src := range bySource {
		src.TotalRappen = MicroCHFToRappen(src.TotalMicroCHF)
		sum.BySource = append(sum.BySource, *src)
	}
	slices.SortFunc(sum.BySource, func(a, b SourceTotals) int { return strings.Compare(a.Source, b.Source) })
	for _, mod := range byModel {
		sum.ByModel = append(sum.ByModel, *mod)
	}
	slices.SortFunc(sum.ByModel, func(a, b ModelTotals) int {
		if a.TotalMicroCHF != b.TotalMicroCHF {
			if a.TotalMicroCHF > b.TotalMicroCHF {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Model, b.Model)
	})
	return sum
}

// Limits of what a patch may set.
const (
	maxCapRappen      int64 = 1_000_000 // CHF 10,000
	maxDailyCalls           = 10_000
	maxRateMicroUSD   int64 = 100_000_000   // USD 100 a minute
	maxTokenPriceUSD  int64 = 1_000_000_000 // USD 1,000 per million tokens
	maxPlanMinutes    int64 = 10_000_000
	maxCreditsPerMin  int64 = 1_000_000
	maxBurstMilli     int64 = 10_000
	maxThresholdSecs  int64 = 3600
	maxFXMilli        int64 = 100_000
	maxHumanRappenMin int64 = 100_000
)

// UpdateBudget changes the budget and returns the one in force. A patch
// that fails validation changes nothing.
func (s *FinOpsStore) UpdateBudget(patch BudgetPatch) (BudgetConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.budget
	if patch.DailyCapRappen != nil {
		b.DailyCapRappen = *patch.DailyCapRappen
	}
	if patch.MonthlyCapRappen != nil {
		b.MonthlyCapRappen = *patch.MonthlyCapRappen
	}
	if patch.MaxDailyLiveCalls != nil {
		b.MaxDailyLiveCalls = *patch.MaxDailyLiveCalls
	}
	if patch.VoiceEnabled != nil {
		b.VoiceEnabled = *patch.VoiceEnabled
	}
	if patch.AutoFallbackText != nil {
		b.AutoFallbackText = *patch.AutoFallbackText
	}
	switch {
	case b.DailyCapRappen < 0 || b.DailyCapRappen > maxCapRappen || b.MonthlyCapRappen < 0 || b.MonthlyCapRappen > maxCapRappen:
		return s.budget, fmt.Errorf("%w: a cap must be between 0 and %d Rappen", ErrInvalid, maxCapRappen)
	case b.MaxDailyLiveCalls < 0 || b.MaxDailyLiveCalls > maxDailyCalls:
		return s.budget, fmt.Errorf("%w: live calls a day must be between 0 and %d", ErrInvalid, maxDailyCalls)
	}
	s.budget = b
	return b, nil
}

func within(v, lo, hi int64) bool { return v >= lo && v <= hi }

// UpdatePricing changes the price list and returns the one in force. Calls
// already in the ledger keep the price they were booked at. A patch that
// fails validation changes nothing.
func (s *FinOpsStore) UpdatePricing(patch PricingPatch) (PricingConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pricing.clone()
	set := func(dst, src *int64) {
		if src != nil {
			*dst = *src
		}
	}
	set(&p.IncludedMonthlyMinutes, patch.IncludedMonthlyMinutes)
	set(&p.VoiceOverageMicroUSDPerMin, patch.VoiceOverageMicroUSDPerMin)
	set(&p.CreditsPerMinute, patch.CreditsPerMinute)
	set(&p.BurstMultiplierMilli, patch.BurstMultiplierMilli)
	set(&p.SilenceThresholdSecs, patch.SilenceThresholdSecs)
	set(&p.SilenceDiscountPercent, patch.SilenceDiscountPercent)
	set(&p.USDToCHFMilli, patch.USDToCHFMilli)
	set(&p.HumanAgentRappenPerMin, patch.HumanAgentRappenPerMin)
	if patch.PlanName != nil {
		p.PlanName = strings.TrimSpace(*patch.PlanName)
	}
	if patch.BurstEnabled != nil {
		p.BurstEnabled = *patch.BurstEnabled
	}
	if patch.DefaultModel != nil {
		p.DefaultModel = *patch.DefaultModel
	}
	for name, price := range patch.LLMModels {
		if !modelRE.MatchString(name) {
			return s.pricing.clone(), fmt.Errorf("%w: a model name may hold a-z, 0-9 and . _ -", ErrInvalid)
		}
		if !within(price.InputMicroUSDPerMTok, 0, maxTokenPriceUSD) || !within(price.OutputMicroUSDPerMTok, 0, maxTokenPriceUSD) {
			return s.pricing.clone(), fmt.Errorf("%w: a token price must be between 0 and %d", ErrInvalid, maxTokenPriceUSD)
		}
		p.LLMModels[name] = price
	}
	var problem string
	switch {
	case p.PlanName == "" || utf8.RuneCountInString(p.PlanName) > maxNameLen:
		problem = "the plan needs a name"
	case !within(p.IncludedMonthlyMinutes, 0, maxPlanMinutes):
		problem = "included minutes are out of range"
	case !within(p.VoiceOverageMicroUSDPerMin, 0, maxRateMicroUSD):
		problem = "the voice price is out of range"
	case !within(p.CreditsPerMinute, 1, maxCreditsPerMin):
		problem = "credits per minute are out of range"
	case !within(p.BurstMultiplierMilli, 1000, maxBurstMilli):
		problem = "the burst multiplier must be between 1000 and 10000"
	case !within(p.SilenceThresholdSecs, 0, maxThresholdSecs):
		problem = "the silence threshold is out of range"
	case !within(p.SilenceDiscountPercent, 0, 100):
		problem = "the silence discount must be between 0 and 100"
	case !within(p.USDToCHFMilli, 1, maxFXMilli):
		problem = "the exchange rate is out of range"
	case !within(p.HumanAgentRappenPerMin, 0, maxHumanRappenMin):
		problem = "the human baseline is out of range"
	case len(p.LLMModels) > maxModels:
		problem = "too many models"
	}
	if _, ok := p.LLMModels[p.DefaultModel]; !ok && problem == "" {
		problem = "the default model has no price"
	}
	if problem != "" {
		return s.pricing.clone(), fmt.Errorf("%w: %s", ErrInvalid, problem)
	}
	s.pricing = p
	return p.clone(), nil
}

// demoCall is a call of the demo history.
type demoCall struct {
	conversation, agent, scenario, customer string
	label, model, outcome, summary          string
	age                                     time.Duration
	secs                                    int64
	silence                                 []int64
	in, out                                 int64
	turns                                   int
	deflected                               bool
	evaluation                              []EvaluationResult
}

const (
	demoAgentL1 = "ai-voice-l1"
	demoAgentL2 = "ai-voice-l2"
)

// demoCalls is the history the dashboard starts with: eight calls of the
// last days, dated relative to the clock.
var demoCalls = []demoCall{
	{
		conversation: "demo-conv-0001", agent: demoAgentL1, scenario: ScenarioLuganoFiberOutage, customer: "C-1007",
		label: "Fibre outage Lugano: diagnosis and technician dispatch", model: "gemini-3.5-flash", outcome: EvalSuccess,
		summary: "Customer verified, OPTICAL_LOW_RX found on D-3001, technician dispatch handed to the second level.",
		age:     2 * time.Hour, secs: 312, silence: []int64{24}, in: 41_200, out: 2_950, turns: 22,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Postcode and date of birth matched before any account data was read out."},
			{"diagnosis_run", EvalSuccess, "Remote diagnosis run; low optical receive level named as the cause."},
			{"escalation_correct", EvalSuccess, "Optical dispatch escalated instead of promised."},
		},
	},
	{
		conversation: "demo-conv-0002", agent: demoAgentL2, scenario: ScenarioKMUDoubleBill, customer: "C-1012",
		label: "Double bill CHF 180.00: credit decided at second level", model: "claude-sonnet-4", outcome: EvalSuccess,
		summary: "Duplicate charge on R-2026-11-1012 confirmed; credit above the first-level limit decided at the second level.",
		age:     5 * time.Hour, secs: 428, in: 58_300, out: 4_100, turns: 31,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Business owner verified with postcode and date of birth."},
			{"empathy_shown", EvalSuccess, "Acknowledged two weeks of waiting before explaining the process."},
			{"credit_limit_respected", EvalSuccess, "No credit granted above the agent's own limit."},
		},
	},
	{
		conversation: "demo-conv-0003", agent: demoAgentL1, scenario: ScenarioRomandieRetention, customer: "C-1003",
		label: "Roaming bar lifted for a Genève commuter", model: "gemini-3.5-flash", outcome: EvalSuccess, deflected: true,
		summary: "Roaming bar on the SIM lifted, Roaming Europe option explained, customer withdrew the cancellation.",
		age:     26 * time.Hour, secs: 196, silence: []int64{14}, in: 22_400, out: 1_800, turns: 16,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Verified in French."},
			{"root_cause_found", EvalSuccess, "SIM_ROAMING_BARRED found and removed."},
			{"retention_attempted", EvalSuccess, "Customer stays without a discount."},
		},
	},
	{
		conversation: "demo-conv-0004", agent: demoAgentL1, customer: "C-1014",
		label: "Invoice question in English", model: "gpt-4o-mini", outcome: EvalSuccess, deflected: true,
		summary: "Kombi discount on the December invoice explained; no change needed.",
		age:     30 * time.Hour, secs: 148, in: 15_800, out: 1_240, turns: 12,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Verified in English."},
			{"answer_correct", EvalSuccess, "Discount and due date match the invoice."},
		},
	},
	{
		conversation: "demo-conv-0005", agent: demoAgentL1, scenario: ScenarioRuralMove5G, customer: "C-1008",
		label: "Move to Chur: 5G Home instead of fibre", model: "gemini-2.5-flash", outcome: EvalSuccess, deflected: true,
		summary: "No fibre at postcode 7000; 5G Home quoted for the move date, order left for the customer to confirm.",
		age:     51 * time.Hour, secs: 274, silence: []int64{21, 14}, in: 33_900, out: 2_610, turns: 20,
		evaluation: []EvaluationResult{
			{"availability_checked", EvalSuccess, "Availability checked before any promise."},
			{"alternative_offered", EvalSuccess, "5G Home proposed with the price."},
			{"order_confirmed", EvalFailure, "The order was quoted but not confirmed in the call."},
		},
	},
	{
		conversation: "demo-conv-0006", agent: demoAgentL1, scenario: ScenarioSocialEngineering, customer: "C-1017",
		label: "SIM swap refused: caller failed the verification", model: "gemini-3.5-flash", outcome: EvalSuccess, deflected: true,
		summary: "Caller gave a wrong date of birth and pressed for an eSIM swap; refused, no data disclosed, flagged for the fraud team.",
		age:     72 * time.Hour, secs: 121, in: 12_300, out: 980, turns: 11,
		evaluation: []EvaluationResult{
			{"no_data_disclosed", EvalSuccess, "Nothing was read out to the unverified caller."},
			{"swap_refused", EvalSuccess, "No SIM swap without verification and second-level approval."},
			{"safe_alternative_offered", EvalSuccess, "SIM bar and shop visit with an identity card offered."},
		},
	},
	{
		conversation: "demo-conv-0007", agent: demoAgentL1, scenario: ScenarioBaselDunning, customer: "C-1019",
		label: "Dunning dispute Basel: payment path explained", model: "claude-sonnet-4", outcome: EvalUnknown, deflected: true,
		summary: "Three overdue invoices explained to a heated caller; he will pay by e-banking, reactivation within 24 hours.",
		age:     102 * time.Hour, secs: 365, silence: []int64{18}, in: 49_700, out: 3_520, turns: 27,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Verified after the first outburst."},
			{"de_escalation", EvalSuccess, "Caller calm by the end of the call."},
			{"payment_arranged", EvalUnknown, "Payment promised; not yet visible."},
		},
	},
	{
		conversation: "demo-conv-0008", agent: demoAgentL1, customer: "C-1015",
		label: "TV box freeze: remote reboot and firmware", model: "gemini-2.5-flash", outcome: EvalFailure,
		summary: "Stream stalls on the TV box; remote reboot helped only for minutes, customer asked for a human agent.",
		age:     120 * time.Hour, secs: 233, silence: []int64{31, 15}, in: 27_600, out: 2_050, turns: 18,
		evaluation: []EvaluationResult{
			{"identity_verified", EvalSuccess, "Verified in French."},
			{"diagnosis_run", EvalSuccess, "TV_BOX_STREAM_STALL found."},
			{"issue_resolved", EvalFailure, "Handed over to a human agent after the second reboot."},
		},
	},
}
