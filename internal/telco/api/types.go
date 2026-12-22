// Package api is the frozen contract of the telco CRM (docs/adr/0008-telco-crm-mcp.md):
// the JSON shapes of the internal REST API, the server-sent events, the MCP
// tool names and the metric names. crm-service, wallboard-api, the front end
// and the monitoring rules all build on it, so a change here is a change of
// the contract and needs its own pull request.
//
// Every figure is synthetic: the brand HelvetiaTel AG does not exist, IBANs
// carry the check digits 00 (never valid), phone numbers use +41 00 000 00 xx.
// Money is in Rappen (1 CHF = 100 Rappen) so no amount is ever a float.
package api

import "encoding/json"

// Outcome is the result of a business decision. Business outcomes are never
// errors: an MCP tool answers them with isError false so the voice agent can
// say what happened.
type Outcome string

// Outcomes.
const (
	OutcomeOK                   Outcome = "ok"
	OutcomeDraft                Outcome = "draft"
	OutcomeConfirmed            Outcome = "confirmed"
	OutcomeEscalated            Outcome = "escalated"
	OutcomeDenied               Outcome = "denied"
	OutcomeApproved             Outcome = "approved"
	OutcomeRejected             Outcome = "rejected"
	OutcomeVerificationRequired Outcome = "verification_required"
)

// Outcomes lists every outcome.
var Outcomes = []Outcome{
	OutcomeOK, OutcomeDraft, OutcomeConfirmed, OutcomeEscalated,
	OutcomeDenied, OutcomeApproved, OutcomeRejected, OutcomeVerificationRequired,
}

// ErrorCode classifies an error answer of the REST API.
type ErrorCode string

// Error codes.
const (
	ErrBadRequest           ErrorCode = "bad_request"
	ErrUnsupportedMediaType ErrorCode = "unsupported_media_type"
	ErrNotFound             ErrorCode = "not_found"
	ErrForbidden            ErrorCode = "forbidden"
	ErrReadOnly             ErrorCode = "read_only"
	ErrFourEyes             ErrorCode = "four_eyes"
	ErrVerificationRequired ErrorCode = "verification_required"
	ErrConflict             ErrorCode = "conflict"
	ErrRateLimited          ErrorCode = "rate_limited"
	ErrNotImplemented       ErrorCode = "not_implemented"
	ErrUnavailable          ErrorCode = "unavailable"
	ErrInternal             ErrorCode = "internal"
)

// Error is the body of every error answer: the shape of wallboard-api's
// jsonError plus a code. The message never echoes input.
type Error struct {
	Error string    `json:"error"`
	Code  ErrorCode `json:"code"`
}

// EventKind names what happened, in the journal and on the event stream.
type EventKind string

// Event kinds.
const (
	EventIdentityVerified EventKind = "identity.verified"
	EventCustomerViewed   EventKind = "customer.viewed"
	EventDiagnosticsRun   EventKind = "device.diagnostics"
	EventRemoteAction     EventKind = "device.action"
	EventQuoteCreated     EventKind = "quote.created"
	EventChangeDrafted    EventKind = "change.drafted"
	EventChangeConfirmed  EventKind = "change.confirmed"
	EventCaseEscalated    EventKind = "case.escalated"
	EventCaseDecided      EventKind = "case.decided"
	EventPolicyChanged    EventKind = "agent.policy_changed"
	EventMCPCall          EventKind = "mcp.call"
	EventDemoReset        EventKind = "demo.reset"
)

// EdgeID is one edge of the traffic flow view (/flow). Core-traffic edges
// are derived from wallboard snapshots; CRM edges come from CRMEvent.
type EdgeID string

// Flow edges.
const (
	EdgeCallerIVR    EdgeID = "caller->ivr"
	EdgeIVRQueue     EdgeID = "ivr->queue"
	EdgeQueueAgent   EdgeID = "queue->agent"
	EdgeQueueAbandon EdgeID = "queue->abandon"
	EdgeAgentCRM     EdgeID = "agent->crm"
	EdgeAIL1MCP      EdgeID = "ai_l1->mcp"
	EdgeMCPCRM       EdgeID = "mcp->crm"
	EdgeCRML2        EdgeID = "crm->l2"
	EdgeL2CRM        EdgeID = "l2->crm"
	EdgeCRMAudit     EdgeID = "crm->audit"
)

// Edges lists every edge in flow order.
var Edges = []EdgeID{
	EdgeCallerIVR, EdgeIVRQueue, EdgeQueueAgent, EdgeQueueAbandon, EdgeAgentCRM,
	EdgeAIL1MCP, EdgeMCPCRM, EdgeCRML2, EdgeL2CRM, EdgeCRMAudit,
}

// Severity of an event on the flow view.
type Severity string

// Severities.
const (
	SeverityNormal  Severity = "normal"
	SeverityAnomaly Severity = "anomaly"
)

// Role of an agent profile. The role decides the policy, not who is signed
// in: acting as a persona is a simulation, not authorisation.
type Role string

// Roles.
const (
	RoleAIVoiceL1    Role = "ai_voice_l1"
	RoleAIVoiceL2    Role = "ai_voice_l2"
	RoleL1Agent      Role = "level_1_agent"
	RoleL2Specialist Role = "level_2_specialist"
	RoleSupervisor   Role = "supervisor"
)

// Roles lists every role.
var Roles = []Role{RoleAIVoiceL1, RoleAIVoiceL2, RoleL1Agent, RoleL2Specialist, RoleSupervisor}

// Enumerated string values of the DTOs below.
const (
	AgentKindHuman = "human"
	AgentKindAI    = "ai"

	DecisionApprove = "approve"
	DecisionReject  = "reject"

	CaseStatusPendingL2 = "pending_l2"
	CaseStatusApproved  = "approved"
	CaseStatusRejected  = "rejected"

	CheckPass = "pass"
	CheckWarn = "warn"
	CheckFail = "fail"

	TraceAllow    = "allow"
	TraceEscalate = "escalate"
	TraceDeny     = "deny"

	ActionRebootRouter = "reboot_router"
	ActionResetTVBox   = "reset_tv_box"
	ActionOptimizeWiFi = "optimize_wifi"
)

// List limits; larger requested limits are clamped.
const (
	MaxPageLimit      = 50
	MaxAuditPageLimit = 200
)

// Call Lab scenarios: five presets, no free text. The billing disputes end
// in a small refund the level-1 AI may grant and a large one it must
// escalate.
const (
	CallLabRouterFault         = "router_fault"
	CallLabBillingDisputeSmall = "billing_dispute_small"
	CallLabBillingDisputeLarge = "billing_dispute_large"
	CallLabSIMSwap             = "sim_swap"
	CallLabPlanUpgrade         = "plan_upgrade"
)

// CallLabScenarios lists the scenarios in display order.
var CallLabScenarios = []string{
	CallLabRouterFault, CallLabBillingDisputeSmall, CallLabBillingDisputeLarge, CallLabSIMSwap, CallLabPlanUpgrade,
}

// ChangeKind is what a change request asks for.
type ChangeKind string

// Change kinds. SIM swaps, cancellations and optical dispatches always need
// a human level-2 specialist or supervisor (four-eyes rule).
const (
	ChangeCredit          ChangeKind = "credit"
	ChangePlan            ChangeKind = "plan_change"
	ChangeAddOption       ChangeKind = "add_option"
	ChangeSIMSwap         ChangeKind = "sim_swap"
	ChangeCancellation    ChangeKind = "cancellation"
	ChangeOpticalDispatch ChangeKind = "optical_dispatch"
)

// ChangeKinds lists every change kind.
var ChangeKinds = []ChangeKind{
	ChangeCredit, ChangePlan, ChangeAddOption, ChangeSIMSwap, ChangeCancellation, ChangeOpticalDispatch,
}

// Page is one page of a list. Next is the cursor of the following page.
type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

// Customer is a HelvetiaTel AG customer.
type Customer struct {
	ID            string `json:"id"` // C-1001
	Name          string `json:"name"`
	Segment       string `json:"segment"`  // private | business
	Language      string `json:"language"` // de | fr | it | en
	City          string `json:"city"`
	Phone         string `json:"phone"`
	Email         string `json:"email"`
	IBAN          string `json:"iban"`           // masked, check digits 00
	Status        string `json:"status"`         // active | suspended | cancelled
	CustomerSince string `json:"customer_since"` // YYYY-MM-DD
}

// CustomerOverview is the 360° view.
type CustomerOverview struct {
	Customer  Customer          `json:"customer"`
	Contracts []Contract        `json:"contracts"`
	Bundle    *BundleSummary    `json:"bundle,omitempty"`
	Devices   []Device          `json:"devices"`
	OpenCases []SecondLevelCase `json:"open_cases"`
	Invoices  []Invoice         `json:"invoices"`
}

// Contract is one product subscription.
type Contract struct {
	ID            string `json:"id"` // K-2001
	CustomerID    string `json:"customer_id"`
	Product       string `json:"product"`
	Kind          string `json:"kind"`   // mobile | internet | tv | landline
	Status        string `json:"status"` // active | ending | cancelled
	StartDate     string `json:"start_date"`
	MinTermEnd    string `json:"min_term_end"`
	MonthlyRappen int64  `json:"monthly_rappen"`
}

// BundleSummary is the customer's Kombi bundle.
type BundleSummary struct {
	Name           string   `json:"name"`
	Components     []string `json:"components"` // contract ids
	MonthlyRappen  int64    `json:"monthly_rappen"`
	DiscountRappen int64    `json:"discount_rappen"`
}

// Invoice is one monthly bill.
type Invoice struct {
	ID           string `json:"id"` // R-2026-12-1001
	CustomerID   string `json:"customer_id"`
	Period       string `json:"period"` // YYYY-MM
	AmountRappen int64  `json:"amount_rappen"`
	Status       string `json:"status"` // open | paid | overdue | credited
	DueDate      string `json:"due_date"`
}

// Device is customer premises equipment or a SIM.
type Device struct {
	ID         string `json:"id"` // D-3001
	CustomerID string `json:"customer_id"`
	Kind       string `json:"kind"` // router | tv_box | ont | sim
	Model      string `json:"model"`
	Status     string `json:"status"` // online | degraded | offline
	Firmware   string `json:"firmware"`
	LastSeen   string `json:"last_seen"` // RFC 3339
}

// DiagnosticCheck is one step of a diagnosis.
type DiagnosticCheck struct {
	Name   string `json:"name"`
	Result string `json:"result"` // pass | warn | fail
	Detail string `json:"detail"`
}

// DiagnosticsResult answers a diagnosis of one device.
type DiagnosticsResult struct {
	DeviceID          string            `json:"device_id"`
	Status            string            `json:"status"`
	Checks            []DiagnosticCheck `json:"checks"`
	Fault             string            `json:"fault,omitempty"` // fault code, empty when healthy
	RecommendedAction string            `json:"recommended_action,omitempty"`
}

// RemoteActionRequest asks for a remote action on a device.
type RemoteActionRequest struct {
	Action         string `json:"action"` // reboot_router | reset_tv_box | optimize_wifi
	VerificationID string `json:"verification_id,omitempty"`
}

// RemoteActionResult answers a remote action.
type RemoteActionResult struct {
	DeviceID string             `json:"device_id"`
	Action   string             `json:"action"`
	Outcome  Outcome            `json:"outcome"`
	Message  string             `json:"message"`
	Trace    []PolicyTraceEntry `json:"trace"`
}

// QuoteRequest asks for a read-only price quote.
type QuoteRequest struct {
	CustomerID string   `json:"customer_id"`
	Bundle     string   `json:"bundle"`
	Options    []string `json:"options,omitempty"`
}

// QuoteLine is one line of a quote.
type QuoteLine struct {
	Label         string `json:"label"`
	MonthlyRappen int64  `json:"monthly_rappen"`
}

// QuoteResult is a price quote. It changes nothing.
type QuoteResult struct {
	CustomerID    string      `json:"customer_id"`
	Bundle        string      `json:"bundle"`
	Lines         []QuoteLine `json:"lines"`
	MonthlyRappen int64       `json:"monthly_rappen"`
	OneOffRappen  int64       `json:"one_off_rappen"`
	ValidUntil    string      `json:"valid_until"`
}

// ChangeRequest asks for a change. It never commits: the answer is a draft
// that must be confirmed, or an escalation, or a denial.
type ChangeRequest struct {
	CustomerID     string     `json:"customer_id"`
	Kind           ChangeKind `json:"kind"`
	AmountRappen   int64      `json:"amount_rappen,omitempty"` // credits
	Target         string     `json:"target,omitempty"`        // new product, option or device
	Reason         string     `json:"reason"`
	VerificationID string     `json:"verification_id,omitempty"`
}

// ChangeDraft answers a change request.
type ChangeDraft struct {
	ID           string             `json:"id"` // CHG-000123
	CustomerID   string             `json:"customer_id"`
	Kind         ChangeKind         `json:"kind"`
	Outcome      Outcome            `json:"outcome"` // draft | escalated | denied
	Summary      string             `json:"summary"`
	AmountRappen int64              `json:"amount_rappen,omitempty"`
	CaseID       string             `json:"case_id,omitempty"` // when escalated
	ExpiresAt    string             `json:"expires_at,omitempty"`
	Trace        []PolicyTraceEntry `json:"trace"`
}

// PolicyTraceEntry is one rule a decision went through, for example
// {rule: credit.max_l1, limit: 3000, requested: 12000, result: escalate}.
type PolicyTraceEntry struct {
	Rule      string `json:"rule"`
	Limit     int64  `json:"limit"`
	Requested int64  `json:"requested"`
	Unit      string `json:"unit"`   // rappen | percent | count | bool
	Result    string `json:"result"` // allow | escalate | deny
}

// Receipt confirms a committed change. Its id is a display number, not a
// credential.
type Receipt struct {
	ID          string     `json:"id"` // CNF-000123
	ChangeID    string     `json:"change_id"`
	CustomerID  string     `json:"customer_id"`
	Kind        ChangeKind `json:"kind"`
	Summary     string     `json:"summary"`
	ConfirmedBy string     `json:"confirmed_by"`
	ConfirmedAt string     `json:"confirmed_at"`
	AuditSeq    int64      `json:"audit_seq"`
	AuditHash   string     `json:"audit_hash"`
}

// SecondLevelCase is a request that waits for a level-2 decision.
type SecondLevelCase struct {
	ID           string             `json:"id"` // L2-0004
	CustomerID   string             `json:"customer_id"`
	Kind         ChangeKind         `json:"kind"`
	Status       string             `json:"status"` // pending_l2 | approved | rejected
	Summary      string             `json:"summary"`
	AmountRappen int64              `json:"amount_rappen,omitempty"`
	RequestedBy  string             `json:"requested_by"`
	RequestedAt  string             `json:"requested_at"`
	DueAt        string             `json:"due_at"`
	Evidence     []string           `json:"evidence"`
	Trace        []PolicyTraceEntry `json:"trace"`
	DecidedBy    string             `json:"decided_by,omitempty"`
	DecidedAt    string             `json:"decided_at,omitempty"`
	Reason       string             `json:"reason,omitempty"`
}

// DecisionRequest decides a case. The approver must differ from the
// requester (four-eyes rule).
type DecisionRequest struct {
	Decision string `json:"decision"` // approve | reject
	Reason   string `json:"reason"`
}

// AgentPolicy is what an agent may do.
type AgentPolicy struct {
	MaxCreditRappen    int64        `json:"max_credit_rappen"`
	MaxDiscountPercent int          `json:"max_discount_percent"`
	AllowedChanges     []ChangeKind `json:"allowed_changes"`
	CanDecideCases     bool         `json:"can_decide_cases"`
	Tools              []string     `json:"tools"`
}

// AgentProfile is a human or AI agent.
type AgentProfile struct {
	ID        string      `json:"id"` // ai-voice-l1
	Name      string      `json:"name"`
	Role      Role        `json:"role"`
	Kind      string      `json:"kind"` // human | ai
	Suspended bool        `json:"suspended"`
	Policy    AgentPolicy `json:"policy"`
}

// AgentPolicyPatch changes the editable parts of a policy. Absent fields
// stay as they are. Supervisors only; every change is audited.
type AgentPolicyPatch struct {
	MaxCreditRappen    *int64 `json:"max_credit_rappen,omitempty"`
	MaxDiscountPercent *int   `json:"max_discount_percent,omitempty"`
	Suspended          *bool  `json:"suspended,omitempty"`
}

// AuditEntry is one line of the hash-chained journal:
// Hash = SHA-256(Prev || canonical JSON of the other fields).
type AuditEntry struct {
	Seq     int64           `json:"seq"`
	TS      string          `json:"ts"`
	Actor   string          `json:"actor"`
	Kind    EventKind       `json:"kind"`
	Payload json.RawMessage `json:"payload"`
	Prev    string          `json:"prev"`
	Hash    string          `json:"hash"`
}

// AuditVerifyResult answers a check of the whole chain.
type AuditVerifyResult struct {
	OK          bool   `json:"ok"`
	Entries     int64  `json:"entries"`
	Head        string `json:"head"`
	FailedAtSeq int64  `json:"failed_at_seq,omitempty"`
	Error       string `json:"error,omitempty"`
}

// CRMEvent is one server-sent event (event: crm) on /v1/events.
type CRMEvent struct {
	Seq        int64     `json:"seq"`
	TS         string    `json:"ts"`
	Kind       EventKind `json:"kind"`
	Actor      string    `json:"actor"`
	CustomerID string    `json:"customer_id,omitempty"`
	CaseID     string    `json:"case_id,omitempty"`
	Edge       EdgeID    `json:"edge"`
	Severity   Severity  `json:"severity"`
}

// CallLabRunRequest starts one deterministic scenario on a copy-on-write
// fork of the seed state.
type CallLabRunRequest struct {
	Scenario string `json:"scenario"`
}

// CallLabStep is one step of a Call Lab transcript.
type CallLabStep struct {
	Seq      int                `json:"seq"`
	Actor    string             `json:"actor"`
	Edge     EdgeID             `json:"edge"`
	Say      string             `json:"say,omitempty"`
	Tool     string             `json:"tool,omitempty"`
	Request  json.RawMessage    `json:"request,omitempty"`
	Response json.RawMessage    `json:"response,omitempty"`
	Trace    []PolicyTraceEntry `json:"trace,omitempty"`
}

// CallLabRunResult is the full transcript of a run. The same scenario always
// gives the same transcript.
type CallLabRunResult struct {
	Scenario string        `json:"scenario"`
	Outcome  Outcome       `json:"outcome"`
	Steps    []CallLabStep `json:"steps"`
}

// MonitoringTargets counts scrape targets.
type MonitoringTargets struct {
	Up   int `json:"up"`
	Down int `json:"down"`
}

// MonitoringAlert is one firing alert.
type MonitoringAlert struct {
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Since    string `json:"since"`
}

// MonitoringStatus is the reduced Prometheus summary wallboard-api serves at
// /api/v1/monitoring/status. Configured is false without a Prometheus.
type MonitoringStatus struct {
	Configured bool              `json:"configured"`
	Targets    MonitoringTargets `json:"targets"`
	Alerts     []MonitoringAlert `json:"alerts"`
}
