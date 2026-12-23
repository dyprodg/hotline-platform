package telco

import (
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// InboxDecision is what the journal keeps of a human decision on an L1
// auto-resolve preview of the written inbox. Money is in Rappen.
type InboxDecision struct {
	PreviewID      string `json:"preview_id"`
	TicketID       string `json:"ticket_id"`
	CustomerID     string `json:"customer_id,omitempty"`
	Decision       string `json:"decision"` // accept | deny
	Action         string `json:"action"`
	Verdict        string `json:"verdict"`
	Tier           string `json:"tier"`
	TierCapRappen  int64  `json:"tier_cap_rappen"`
	CreditRappen   int64  `json:"credit_rappen"`
	Confidence     int    `json:"confidence"`
	Risk           string `json:"risk"`
	Mode           string `json:"mode"`
	Reason         string `json:"reason,omitempty"`
	ResultStatus   string `json:"result_status"`
	ReplyChecksum  string `json:"reply_sha256,omitempty"`
	CostMicroCHF   int64  `json:"cost_micro_chf"`
	ApprovalLimit  int64  `json:"approval_limit_rappen"`
	ApprovingAgent string `json:"approving_agent"`
}

type inboxDecisionPayload struct {
	meta
	InboxDecision
}

// RecordInboxDecision journals a human Accept or Deny on an L1 auto-resolve
// preview. It is audited only and changes no CRM state; a goodwill credit
// of an accepted preview is booked by this entry. The agent must exist and
// must not be suspended, and an accepted credit must lie within the
// agent's own approval limit.
func (e *Engine) RecordInboxDecision(c Caller, d InboxDecision) (api.AuditEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.agentFor(c)
	if err != nil {
		return api.AuditEntry{}, err
	}
	switch {
	case a.Suspended:
		return api.AuditEntry{}, errf(api.ErrForbidden, "this agent profile is suspended")
	case d.Decision != "accept" && d.Decision != "deny":
		return api.AuditEntry{}, errf(api.ErrBadRequest, "decision must be accept or deny")
	case d.CreditRappen < 0:
		return api.AuditEntry{}, errf(api.ErrBadRequest, "credit must not be negative")
	case d.Decision == "accept" && d.CreditRappen > a.Policy.MaxCreditRappen:
		return api.AuditEntry{}, errf(api.ErrForbidden, "the goodwill credit exceeds this agent's approval limit; a level-2 specialist or supervisor must accept it")
	}
	if cu, err := e.customerFor(d.CustomerID); err == nil {
		d.CustomerID = cu.ID
	} else {
		d.CustomerID = "" // a ticket from outside the CRM
	}
	d.Reason = clean(d.Reason, 500)
	d.ApprovingAgent = a.ID
	d.ApprovalLimit = a.Policy.MaxCreditRappen
	now := e.clock.Now()
	en, err := e.write(c, now, api.EventInboxDecision, inboxDecisionPayload{meta: metaOf(c), InboxDecision: d})
	if err != nil {
		return api.AuditEntry{}, err
	}
	edge := api.EdgeCRMAudit
	if d.Action == "escalate_l2" && d.Decision == "accept" {
		edge = api.EdgeCRML2
	}
	e.publish(now, api.EventInboxDecision, c, d.CustomerID, d.TicketID, edge, d.Decision == "deny")
	return en, nil
}
