package telco

import (
	"slices"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// AIL2CreditCapRappen is the hard limit of the level-2 voice AI: no policy
// edit can lift it (ADR 0008, rule 5).
const AIL2CreditCapRappen = 10000

// MaxCreditCapRappen and MaxDiscountCapPercent bound what a supervisor may
// set as an agent's limit.
const (
	MaxCreditCapRappen    = 200000
	MaxDiscountCapPercent = 50
)

// FourEyesKinds always go to a level-2 case and need a human approver who is
// not the requester.
var FourEyesKinds = []api.ChangeKind{api.ChangeSIMSwap, api.ChangeCancellation, api.ChangeOpticalDispatch}

// Units of trace entries.
const (
	unitRappen  = "rappen"
	unitPercent = "percent"
	unitBool    = "bool"
)

// Decision is the result of a policy evaluation: an outcome, every rule it
// went through, and for denials the error code and a sentence.
type Decision struct {
	Outcome api.Outcome
	Trace   []api.PolicyTraceEntry
	Code    api.ErrorCode
	Reason  string
}

type evaluator struct{ d Decision }

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// boolRule records a yes/no rule; failing it gives result.
func (e *evaluator) boolRule(rule string, ok bool, result string) bool {
	r := api.TraceAllow
	if !ok {
		r = result
	}
	e.d.Trace = append(e.d.Trace, api.PolicyTraceEntry{Rule: rule, Limit: 1, Requested: b2i(ok), Unit: unitBool, Result: r})
	return ok
}

// limitRule records requested <= limit; exceeding it gives result.
func (e *evaluator) limitRule(rule string, limit, requested int64, unit, result string) bool {
	ok := requested <= limit
	r := api.TraceAllow
	if !ok {
		r = result
	}
	e.d.Trace = append(e.d.Trace, api.PolicyTraceEntry{Rule: rule, Limit: limit, Requested: requested, Unit: unit, Result: r})
	return ok
}

// outcome folds the trace: any deny denies, else any escalate escalates.
func (e *evaluator) outcome(ok api.Outcome) Decision {
	e.d.Outcome = ok
	for _, t := range e.d.Trace {
		if t.Result == api.TraceDeny {
			e.d.Outcome = api.OutcomeDenied
			return e.d
		}
		if t.Result == api.TraceEscalate {
			e.d.Outcome = api.OutcomeEscalated
		}
	}
	return e.d
}

func (e *evaluator) deny(code api.ErrorCode, reason string) Decision {
	e.d.Outcome, e.d.Code, e.d.Reason = api.OutcomeDenied, code, reason
	return e.d
}

// creditRule names the credit limit after the agent's level, as the policy
// trace shows it ("credit.max_l1").
func creditRule(r api.Role) string {
	switch r {
	case api.RoleAIVoiceL1, api.RoleL1Agent:
		return "credit.max_l1"
	case api.RoleAIVoiceL2, api.RoleL2Specialist:
		return "credit.max_l2"
	case api.RoleSupervisor:
		return "credit.max_supervisor"
	}
	return "credit.max"
}

func isHuman(a *api.AgentProfile) bool { return a.Kind == api.AgentKindHuman }

// ChangeInput is what a change evaluation needs besides the agent.
type ChangeInput struct {
	Kind           api.ChangeKind
	AmountRappen   int64
	Verified       bool
	BilledRappen   int64 // sum of the customer's last three invoices: no credit above it
	MonthlyRappen  int64 // list price of the target, for the discount check
	ForceEscalate  bool  // escalate_case: the agent hands over on purpose
	CustomerActive bool
}

// EvaluateChange decides a change request: draft, escalated or denied.
func EvaluateChange(a *api.AgentProfile, in ChangeInput) Decision {
	var e evaluator
	if !e.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent profile is suspended")
	}
	if !e.boolRule("identity.verified", in.Verified, api.TraceDeny) {
		e.d.Outcome, e.d.Code, e.d.Reason = api.OutcomeVerificationRequired, api.ErrVerificationRequired,
			"the caller must be verified first"
		return e.d
	}
	if !e.boolRule("customer.active", in.CustomerActive, api.TraceDeny) {
		return e.deny(api.ErrConflict, "the customer account is not active")
	}
	if slices.Contains(FourEyesKinds, in.Kind) {
		e.boolRule("four_eyes.required", false, api.TraceEscalate)
	} else {
		e.boolRule("change.allowed", slices.Contains(a.Policy.AllowedChanges, in.Kind), api.TraceEscalate)
	}
	switch in.Kind {
	case api.ChangeCredit:
		e.limitRule("credit.max_billed", in.BilledRappen, in.AmountRappen, unitRappen, api.TraceDeny)
		over := api.TraceEscalate
		if a.Role == api.RoleSupervisor {
			over = api.TraceDeny
		}
		e.limitRule(creditRule(a.Role), a.Policy.MaxCreditRappen, in.AmountRappen, unitRappen, over)
		if a.Role == api.RoleAIVoiceL2 {
			e.limitRule("ai_l2.credit_cap", AIL2CreditCapRappen, in.AmountRappen, unitRappen, api.TraceEscalate)
		}
	case api.ChangePlan, api.ChangeAddOption:
		if in.AmountRappen > 0 && in.MonthlyRappen > 0 {
			pct := (in.AmountRappen*100 + in.MonthlyRappen - 1) / in.MonthlyRappen
			e.limitRule("discount.max_percent", int64(a.Policy.MaxDiscountPercent), pct, unitPercent, api.TraceEscalate)
		}
	case api.ChangeSIMSwap, api.ChangeCancellation, api.ChangeOpticalDispatch:
	}
	if in.ForceEscalate {
		e.boolRule("escalation.requested", false, api.TraceEscalate)
	}
	return e.outcome(api.OutcomeDraft)
}

// EvaluateDecision decides whether an agent may approve or reject a case.
func EvaluateDecision(a *api.AgentProfile, c *api.SecondLevelCase, decision string) Decision {
	var e evaluator
	if !e.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent profile is suspended")
	}
	if !e.boolRule("case.can_decide", a.Policy.CanDecideCases, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent may not decide level-2 cases")
	}
	if !e.boolRule("four_eyes.approver_differs", a.ID != c.RequestedBy, api.TraceDeny) {
		return e.deny(api.ErrFourEyes, "the requester of a case cannot decide it")
	}
	if decision == api.DecisionReject {
		return e.outcome(api.OutcomeRejected)
	}
	if slices.Contains(FourEyesKinds, c.Kind) {
		if !e.boolRule("four_eyes.human_required", isHuman(a), api.TraceDeny) {
			return e.deny(api.ErrFourEyes, "a SIM swap, cancellation or optical dispatch needs a human level-2 specialist or supervisor")
		}
	} else if !e.boolRule("change.allowed", slices.Contains(a.Policy.AllowedChanges, c.Kind), api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent may not approve this kind of change")
	}
	if c.Kind == api.ChangeCredit {
		if a.Role == api.RoleAIVoiceL2 &&
			!e.limitRule("ai_l2.credit_cap", AIL2CreditCapRappen, c.AmountRappen, unitRappen, api.TraceDeny) {
			return e.deny(api.ErrForbidden, "the level-2 voice AI may approve credits up to CHF 100 only")
		}
		if !e.limitRule(creditRule(a.Role), a.Policy.MaxCreditRappen, c.AmountRappen, unitRappen, api.TraceDeny) {
			return e.deny(api.ErrForbidden, "the credit exceeds this agent's approval limit")
		}
	}
	return e.outcome(api.OutcomeApproved)
}

// EvaluateAction decides a remote action on a device.
func EvaluateAction(a *api.AgentProfile, verified bool) Decision {
	var e evaluator
	if !e.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent profile is suspended")
	}
	if !e.boolRule("identity.verified", verified, api.TraceDeny) {
		e.d.Outcome, e.d.Code, e.d.Reason = api.OutcomeVerificationRequired, api.ErrVerificationRequired,
			"the caller must be verified first"
		return e.d
	}
	e.boolRule("action.allowed", true, api.TraceDeny)
	return e.outcome(api.OutcomeOK)
}

// EvaluatePolicyPatch decides whether editor may change target's limits.
func EvaluatePolicyPatch(editor, target *api.AgentProfile, p api.AgentPolicyPatch) Decision {
	var e evaluator
	if !e.boolRule("agent.active", !editor.Suspended, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "this agent profile is suspended")
	}
	if !e.boolRule("policy.supervisor_only", editor.Role == api.RoleSupervisor, api.TraceDeny) {
		return e.deny(api.ErrForbidden, "only a supervisor may change agent limits")
	}
	if p.Suspended != nil && *p.Suspended {
		if !e.boolRule("policy.not_self", editor.ID != target.ID, api.TraceDeny) {
			return e.deny(api.ErrForbidden, "a supervisor cannot suspend their own profile")
		}
	}
	if p.MaxCreditRappen != nil {
		limit := int64(MaxCreditCapRappen)
		if target.Role == api.RoleAIVoiceL2 {
			limit = AIL2CreditCapRappen
		}
		if *p.MaxCreditRappen < 0 || !e.limitRule("policy.max_credit_cap", limit, *p.MaxCreditRappen, unitRappen, api.TraceDeny) {
			return e.deny(api.ErrBadRequest, "the credit limit is out of range")
		}
	}
	if p.MaxDiscountPercent != nil {
		if *p.MaxDiscountPercent < 0 ||
			!e.limitRule("policy.max_discount_cap", MaxDiscountCapPercent, int64(*p.MaxDiscountPercent), unitPercent, api.TraceDeny) {
			return e.deny(api.ErrBadRequest, "the discount limit is out of range")
		}
	}
	return e.outcome(api.OutcomeOK)
}
