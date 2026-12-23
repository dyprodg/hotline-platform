package omni

import (
	"fmt"
	"slices"
	"time"
)

// Reasons of an LLMGateResult besides GateOK, GateDailyCapReached and
// GateMonthlyCapReached.
const (
	GateLLMNoKey        = "llm_no_key"
	GateLLMUnknownModel = "llm_unknown_model"
	GateLLMError        = "llm_error"
)

const maxLLMLedger = 2000

// llmSpend is one live LLM request booked against the budget.
type llmSpend struct {
	id       int
	at       time.Time
	model    string
	microCHF int64
}

// LLMGateResult is the answer of the budget gate for one live LLM request.
// The request is priced before it is sent; an allowed request reserves its
// estimate at once, so parallel requests cannot overrun the cap.
type LLMGateResult struct {
	Allowed                bool   `json:"allowed"`
	Reason                 string `json:"reason"`
	Message                string `json:"message"`
	Model                  string `json:"model"`
	EstimateMicroCHF       int64  `json:"estimate_micro_chf"`
	EstimateRappen         int64  `json:"estimate_rappen"`
	DailyRemainingRappen   int64  `json:"daily_remaining_rappen"`
	MonthlyRemainingRappen int64  `json:"monthly_remaining_rappen"`
	// Reservation settles the request with SettleLLM. Zero when closed.
	Reservation int `json:"-"`
}

// llmMicroCHF prices a token count with the price list. The caller holds a
// lock.
func (s *FinOpsStore) llmMicroCHF(model string, in, out int64) (int64, bool) {
	if _, ok := s.pricing.LLMModels[model]; !ok {
		return 0, false
	}
	c := s.pricing.estimate(EstimateRequest{Model: model, InputTokens: in, OutputTokens: out})
	return c.LLMMicroCHF, true
}

// AuthorizeLLM asks whether a live LLM request of about in and out tokens
// may be sent now. It shares the daily and monthly caps with live voice:
// the request is allowed only when its estimate, rounded up to whole
// Rappen, fits into what is left of both. An allowed request is reserved
// at once; settle it with SettleLLM when the bill is known.
func (s *FinOpsStore) AuthorizeLLM(model string, in, out int64) LLMGateResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if model == "" {
		model = s.pricing.DefaultModel
	}
	now := s.clock.Now()
	u := s.usage(now)
	r := LLMGateResult{Model: model}
	r.DailyRemainingRappen = max(0, s.budget.DailyCapRappen-ceilRappen(u.DailySpentMicroCHF))
	r.MonthlyRemainingRappen = max(0, s.budget.MonthlyCapRappen-ceilRappen(u.MonthlySpentMicroCHF))
	micro, ok := s.llmMicroCHF(model, bounded(in, maxTokens), bounded(out, maxTokens))
	if !ok {
		r.Reason, r.Message = GateLLMUnknownModel, "The model has no price; the request is not sent."
		return r
	}
	r.EstimateMicroCHF, r.EstimateRappen = micro, max(1, ceilRappen(micro))
	switch {
	case r.EstimateRappen > r.MonthlyRemainingRappen:
		r.Reason = GateMonthlyCapReached
		r.Message = fmt.Sprintf("The monthly budget of %s does not cover the LLM request.", CHF(s.budget.MonthlyCapRappen))
		return r
	case r.EstimateRappen > r.DailyRemainingRappen:
		r.Reason = GateDailyCapReached
		r.Message = fmt.Sprintf("The daily budget of %s does not cover the LLM request.", CHF(s.budget.DailyCapRappen))
		return r
	}
	s.nextLM++
	s.llm = append(s.llm, llmSpend{id: s.nextLM, at: now, model: model, microCHF: micro})
	if len(s.llm) > maxLLMLedger {
		s.llm = slices.Delete(s.llm, 0, 1)
	}
	r.Allowed, r.Reason, r.Reservation = true, GateOK, s.nextLM
	r.Message = fmt.Sprintf("Live LLM allowed: about %s.", CHF(r.EstimateRappen))
	return r
}

// SettleLLM replaces the estimate of a reservation with the bill of the
// tokens actually used and returns that bill in micro-CHF. A request that
// failed before an answer settles with zero tokens.
func (s *FinOpsStore) SettleLLM(reservation int, in, out int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.llm {
		if s.llm[i].id != reservation {
			continue
		}
		micro, _ := s.llmMicroCHF(s.llm[i].model, bounded(in, maxTokens), bounded(out, maxTokens))
		s.llm[i].microCHF = micro
		return micro
	}
	return 0
}
