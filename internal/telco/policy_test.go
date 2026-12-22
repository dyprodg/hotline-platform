package telco

import (
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func agentByID(t *testing.T, id string) *api.AgentProfile {
	t.Helper()
	for _, a := range seedAgents() {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no agent %s", id)
	return nil
}

func lastRule(d Decision) api.PolicyTraceEntry { return d.Trace[len(d.Trace)-1] }

func TestEvaluateChange(t *testing.T) {
	in := func(kind api.ChangeKind, amount int64) ChangeInput {
		return ChangeInput{Kind: kind, AmountRappen: amount, Verified: true, BilledRappen: 50000, CustomerActive: true}
	}
	for _, tc := range []struct {
		name  string
		agent string
		in    ChangeInput
		want  api.Outcome
		rule  string
	}{
		{"l1 ai credit within limit", AgentAIL1, in(api.ChangeCredit, 2000), api.OutcomeDraft, "credit.max_l1"},
		{"l1 ai credit above limit", AgentAIL1, in(api.ChangeCredit, 12000), api.OutcomeEscalated, "credit.max_l1"},
		{"l1 ai plan change not allowed", AgentAIL1, in(api.ChangePlan, 0), api.OutcomeEscalated, "change.allowed"},
		{"l2 ai credit above CHF 100 escalates", AgentAIL2, in(api.ChangeCredit, 12000), api.OutcomeEscalated, "ai_l2.credit_cap"},
		{"sim swap always four eyes", AgentL2, in(api.ChangeSIMSwap, 0), api.OutcomeEscalated, "four_eyes.required"},
		{"optical dispatch from ai", AgentAIL1, in(api.ChangeOpticalDispatch, 0), api.OutcomeEscalated, "four_eyes.required"},
		{"credit above billed is denied", AgentSupervisor, ChangeInput{Kind: api.ChangeCredit, AmountRappen: 60000, Verified: true, BilledRappen: 50000, CustomerActive: true}, api.OutcomeDenied, "credit.max_supervisor"},
		{"unverified", AgentAIL1, ChangeInput{Kind: api.ChangeCredit, AmountRappen: 100, CustomerActive: true}, api.OutcomeVerificationRequired, "identity.verified"},
		{"discount above limit", AgentAIL2, ChangeInput{Kind: api.ChangePlan, AmountRappen: 1000, MonthlyRappen: 4900, Verified: true, CustomerActive: true}, api.OutcomeEscalated, "discount.max_percent"},
		{"forced escalation", AgentAIL1, ChangeInput{Kind: api.ChangeCredit, AmountRappen: 100, Verified: true, BilledRappen: 5000, CustomerActive: true, ForceEscalate: true}, api.OutcomeEscalated, "escalation.requested"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := EvaluateChange(agentByID(t, tc.agent), tc.in)
			if d.Outcome != tc.want {
				t.Fatalf("outcome %s, want %s; trace %+v", d.Outcome, tc.want, d.Trace)
			}
			found := false
			for _, e := range d.Trace {
				found = found || e.Rule == tc.rule
			}
			if !found {
				t.Errorf("rule %s not in trace %+v", tc.rule, d.Trace)
			}
		})
	}
	suspended := agentByID(t, AgentAIL1)
	suspended.Suspended = true
	if d := EvaluateChange(suspended, in(api.ChangeCredit, 100)); d.Outcome != api.OutcomeDenied || d.Trace[0].Rule != "agent.active" {
		t.Errorf("suspended agent: %+v", d)
	}
}

func TestEvaluateDecisionFourEyes(t *testing.T) {
	credit := func(amount int64, by string) *api.SecondLevelCase {
		return &api.SecondLevelCase{ID: "L2-0009", Kind: api.ChangeCredit, AmountRappen: amount, RequestedBy: by}
	}
	of := func(kind api.ChangeKind) *api.SecondLevelCase {
		return &api.SecondLevelCase{ID: "L2-0009", Kind: kind, RequestedBy: AgentAIL1}
	}
	for _, tc := range []struct {
		name     string
		agent    string
		c        *api.SecondLevelCase
		decision string
		want     api.Outcome
		code     api.ErrorCode
		rule     string
	}{
		{"approver is requester", AgentL2, credit(1000, AgentL2), api.DecisionApprove, api.OutcomeDenied, api.ErrFourEyes, "four_eyes.approver_differs"},
		{"rejecting own case is refused too", AgentL2, credit(1000, AgentL2), api.DecisionReject, api.OutcomeDenied, api.ErrFourEyes, "four_eyes.approver_differs"},
		{"level 1 cannot decide", AgentL1, credit(1000, AgentAIL1), api.DecisionApprove, api.OutcomeDenied, api.ErrForbidden, "case.can_decide"},
		{"l2 ai within CHF 100", AgentAIL2, credit(10000, AgentAIL1), api.DecisionApprove, api.OutcomeApproved, "", "credit.max_l2"},
		{"l2 ai above CHF 100", AgentAIL2, credit(10001, AgentAIL1), api.DecisionApprove, api.OutcomeDenied, api.ErrForbidden, "ai_l2.credit_cap"},
		{"l2 ai sim swap", AgentAIL2, of(api.ChangeSIMSwap), api.DecisionApprove, api.OutcomeDenied, api.ErrFourEyes, "four_eyes.human_required"},
		{"l2 ai cancellation", AgentAIL2, of(api.ChangeCancellation), api.DecisionApprove, api.OutcomeDenied, api.ErrFourEyes, "four_eyes.human_required"},
		{"l2 ai optical dispatch", AgentAIL2, of(api.ChangeOpticalDispatch), api.DecisionApprove, api.OutcomeDenied, api.ErrFourEyes, "four_eyes.human_required"},
		{"l2 ai may reject a sim swap", AgentAIL2, of(api.ChangeSIMSwap), api.DecisionReject, api.OutcomeRejected, "", "four_eyes.approver_differs"},
		{"human l2 sim swap", AgentL2, of(api.ChangeSIMSwap), api.DecisionApprove, api.OutcomeApproved, "", "four_eyes.human_required"},
		{"human l2 above own limit", AgentL2, credit(60000, AgentAIL1), api.DecisionApprove, api.OutcomeDenied, api.ErrForbidden, "credit.max_l2"},
		{"supervisor", AgentSupervisor, credit(60000, AgentAIL1), api.DecisionApprove, api.OutcomeApproved, "", "credit.max_supervisor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := EvaluateDecision(agentByID(t, tc.agent), tc.c, tc.decision)
			if d.Outcome != tc.want || d.Code != tc.code || lastRule(d).Rule != tc.rule {
				t.Fatalf("got %s %s last rule %s; want %s %s %s; trace %+v", d.Outcome, d.Code, lastRule(d).Rule, tc.want, tc.code, tc.rule, d.Trace)
			}
		})
	}
}

func TestEvaluatePolicyPatch(t *testing.T) {
	p := func(credit int64) api.AgentPolicyPatch { return api.AgentPolicyPatch{MaxCreditRappen: &credit} }
	yes := true
	for _, tc := range []struct {
		name, editor, target string
		patch                api.AgentPolicyPatch
		want                 api.Outcome
	}{
		{"supervisor raises l1", AgentSupervisor, AgentAIL1, p(5000), api.OutcomeOK},
		{"specialist may not edit", AgentL2, AgentAIL1, p(5000), api.OutcomeDenied},
		{"ai l2 hard cap", AgentSupervisor, AgentAIL2, p(10001), api.OutcomeDenied},
		{"negative", AgentSupervisor, AgentAIL1, p(-1), api.OutcomeDenied},
		{"suspend self", AgentSupervisor, AgentSupervisor, api.AgentPolicyPatch{Suspended: &yes}, api.OutcomeDenied},
		{"suspend ai", AgentSupervisor, AgentAIL1, api.AgentPolicyPatch{Suspended: &yes}, api.OutcomeOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if d := EvaluatePolicyPatch(agentByID(t, tc.editor), agentByID(t, tc.target), tc.patch); d.Outcome != tc.want {
				t.Fatalf("outcome %s, want %s: %+v", d.Outcome, tc.want, d)
			}
		})
	}
}
