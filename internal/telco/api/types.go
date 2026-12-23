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
	// EventInboxDecision records a human Accept or Deny on an L1
	// auto-resolve preview of the written inbox. Audited only.
	EventInboxDecision EventKind = "inbox.auto_resolve_decided"
)

// Event kinds of v3: accounts, the editable catalog, customer master data,
// the contract lifecycle and billing.
const (
	EventUserCreated           EventKind = "user.created"
	EventUserUpdated           EventKind = "user.updated"
	EventUserPasswordReset     EventKind = "user.password_reset"
	EventUserDeleted           EventKind = "user.deleted"
	EventProductSaved          EventKind = "catalog.product_saved"
	EventProductArchived       EventKind = "catalog.product_archived"
	EventBundleSaved           EventKind = "catalog.bundle_saved"
	EventRetentionSaved        EventKind = "catalog.retention_saved"
	EventPriceAnnounced        EventKind = "catalog.price_announced"
	EventCustomerCreated       EventKind = "customer.created"
	EventCustomerUpdated       EventKind = "customer.updated"
	EventCancellationScheduled EventKind = "contract.cancellation_scheduled"
	EventContractRetained      EventKind = "contract.retained"
	EventLifecycleAdvanced     EventKind = "lifecycle.advanced"
	EventInvoiceCreated        EventKind = "invoice.created"
	EventInvoiceItemAdded      EventKind = "invoice.item_added"
	EventInvoicePaid           EventKind = "invoice.paid"
	EventInvoiceDunning        EventKind = "invoice.dunning"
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

// PlatformRole is what a signed-in dashboard user may see and do. It is
// separate from Role: an agent profile decides the CRM policy of a persona,
// a platform role decides which pages and administrative routes a real
// account may use.
type PlatformRole string

// Platform roles.
const (
	PlatformRoleAgentL1        PlatformRole = "agent_l1"
	PlatformRoleAgentL2        PlatformRole = "agent_l2"
	PlatformRoleWFMPlanner     PlatformRole = "wfm_planner"
	PlatformRoleProductManager PlatformRole = "product_manager"
	PlatformRoleSupervisor     PlatformRole = "supervisor"
	PlatformRoleAdmin          PlatformRole = "admin"
)

// PlatformRoles lists every platform role, least privileged first.
var PlatformRoles = []PlatformRole{
	PlatformRoleAgentL1, PlatformRoleAgentL2, PlatformRoleWFMPlanner,
	PlatformRoleProductManager, PlatformRoleSupervisor, PlatformRoleAdmin,
}

// ValidPlatformRole reports whether s names a platform role.
func ValidPlatformRole(s string) bool {
	for _, r := range PlatformRoles {
		if string(r) == s {
			return true
		}
	}
	return false
}

// Routes are the pages of the single-page front end, in navigation order.
var Routes = []string{
	"/", "/wallboard", "/flow", "/crm", "/catalog", "/queues", "/agents", "/call-lab",
	"/report", "/wfm", "/inbox", "/portal", "/workspace", "/voice", "/finops", "/admin/users",
	"/monitor", "/routing", "/flows", "/integrations", "/adherence",
	"/warroom", "/twin",
}

// roleRoutes are the pages of each role besides the administrator, who sees
// every page.
var roleRoutes = map[PlatformRole][]string{
	PlatformRoleAgentL1:        {"/", "/wallboard", "/flow", "/crm", "/catalog", "/call-lab", "/inbox", "/portal", "/workspace", "/voice"},
	PlatformRoleAgentL2:        {"/", "/wallboard", "/flow", "/crm", "/catalog", "/queues", "/call-lab", "/inbox", "/portal", "/workspace", "/voice"},
	PlatformRoleWFMPlanner:     {"/", "/wallboard", "/flow", "/queues", "/agents", "/report", "/wfm", "/finops", "/monitor", "/adherence", "/warroom", "/twin"},
	PlatformRoleProductManager: {"/", "/wallboard", "/flow", "/crm", "/catalog", "/report", "/portal", "/finops", "/warroom", "/twin"},
	PlatformRoleSupervisor: {"/", "/wallboard", "/flow", "/crm", "/catalog", "/queues", "/agents", "/call-lab",
		"/report", "/wfm", "/inbox", "/portal", "/workspace", "/voice", "/finops",
		"/monitor", "/routing", "/flows", "/integrations", "/adherence", "/warroom", "/twin"},
}

// AllowedRoutesFor lists the front-end pages a role may open, in navigation
// order. An unknown role sees nothing.
func AllowedRoutesFor(role PlatformRole) []string {
	if role == PlatformRoleAdmin {
		return append([]string(nil), Routes...)
	}
	return append([]string{}, roleRoutes[role]...)
}

// User account sources.
const (
	// UserSourceBootstrap marks an account of wallboard-api's users file
	// (AUTH_USERS_FILE). It is always an administrator and cannot be changed
	// through the API.
	UserSourceBootstrap = "bootstrap"
	// UserSourceCRM marks an account kept by crm-service.
	UserSourceCRM = "crm"
)

// MinPasswordLength is the shortest password an account may get.
const MinPasswordLength = 10

// UserAccount is a dashboard account. It never carries a password or its
// hash; HasPassword tells whether the account can sign in at all.
type UserAccount struct {
	Username    string       `json:"username"`
	DisplayName string       `json:"display_name"`
	Email       string       `json:"email"`
	Role        PlatformRole `json:"role"`
	Active      bool         `json:"active"`
	AgentID     string       `json:"agent_id,omitempty"` // linked agent profile, for example marco-l2
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	Source      string       `json:"source"` // bootstrap | crm
	HasPassword bool         `json:"has_password"`
}

// UserCreateRequest creates an account. Administrators only.
type UserCreateRequest struct {
	Username    string       `json:"username"`
	DisplayName string       `json:"display_name"`
	Email       string       `json:"email"`
	Role        PlatformRole `json:"role"`
	Password    string       `json:"password"` // at least MinPasswordLength characters
	AgentID     string       `json:"agent_id,omitempty"`
}

// UserPatch changes an account. Absent fields stay as they are.
type UserPatch struct {
	DisplayName *string       `json:"display_name,omitempty"`
	Email       *string       `json:"email,omitempty"`
	Role        *PlatformRole `json:"role,omitempty"`
	Active      *bool         `json:"active,omitempty"`
	AgentID     *string       `json:"agent_id,omitempty"`
}

// PasswordResetRequest sets a new password on an account.
type PasswordResetRequest struct {
	Password string `json:"password"`
}

// AuthVerifyRequest asks crm-service to check a login (internal port only).
type AuthVerifyRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// AuthVerifyResult answers a login check. Tag is a fingerprint of the
// password hash: a session carries it and ends when it changes.
type AuthVerifyResult struct {
	OK          bool         `json:"ok"`
	Username    string       `json:"username,omitempty"`
	Role        PlatformRole `json:"role,omitempty"`
	DisplayName string       `json:"display_name,omitempty"`
	Tag         string       `json:"tag,omitempty"`
}

// AuthUserStatus tells wallboard-api whether a session of a CRM account is
// still good (internal port only).
type AuthUserStatus struct {
	Exists      bool         `json:"exists"`
	Active      bool         `json:"active"`
	Role        PlatformRole `json:"role,omitempty"`
	DisplayName string       `json:"display_name,omitempty"`
	Tag         string       `json:"tag,omitempty"`
}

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

// Enumerated string values of the v3 lifecycle and billing DTOs.
const (
	CustomerStatusActive    = "active"
	CustomerStatusSuspended = "suspended"
	CustomerStatusCancelled = "cancelled"

	ContractStatusActive              = "active"
	ContractStatusEnding              = "ending" // v2: cancellation approved by level 2
	ContractStatusPendingCancellation = "pending_cancellation"
	ContractStatusTerminated          = "terminated"

	DeviceStatusOnline        = "online"
	DeviceStatusSuspended     = "suspended"
	DeviceStatusDeprovisioned = "deprovisioned"

	CancelOrdinary        = "ordinary"
	CancelExtraordinary   = "extraordinary"
	CancelProviderDunning = "provider_dunning"
	CancelProviderFraud   = "provider_fraud"

	CancelledByCustomer = "customer"
	CancelledByProvider = "provider"

	InvoiceOpen                 = "open"
	InvoicePaid                 = "paid"
	InvoiceOverdue              = "overdue"
	InvoiceDisputed             = "disputed"
	InvoiceCredited             = "credited"
	InvoiceReminder1            = "reminder_1"
	InvoiceReminder2            = "reminder_2"
	InvoiceDunningSuspended     = "dunning_suspended"
	InvoiceTerminatedByProvider = "terminated_by_provider"

	PaymentQRBill = "qr_bill"
	PaymentLSV    = "lsv"
	PaymentCard   = "card"
	PaymentTWINT  = "twint"
)

// CancellationModes lists the ways a contract can be cancelled.
var CancellationModes = []string{CancelOrdinary, CancelExtraordinary, CancelProviderDunning, CancelProviderFraud}

// PaymentMethods lists the accepted payment methods.
var PaymentMethods = []string{PaymentQRBill, PaymentLSV, PaymentCard, PaymentTWINT}

// Billing constants. Prices include VAT; the Swiss standard rate is 8.1 %.
const (
	VATRateBps = 810
	// CreditorIBAN is HelvetiaTel's synthetic account (check digits 00,
	// never valid).
	CreditorIBAN = "CH00 0070 0110 0061 1600 2" //nolint:gosec // a synthetic account number, not a credential
	// Reminder fees of the first and second reminder.
	DunningFee1Rappen = 2000
	DunningFee2Rappen = 3500
	// MaxEarlyTerminationFeeRappen caps the fee of an extraordinary
	// cancellation inside the minimum term.
	MaxEarlyTerminationFeeRappen = 40000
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
	Street        string `json:"street,omitempty"`
	// PostalCode is half of what verifies a caller, so it is only set on the
	// 360° view and on master data answers, never on search results.
	PostalCode string `json:"postal_code,omitempty"`
}

// CustomerOverview is the 360° view.
type CustomerOverview struct {
	Customer  Customer          `json:"customer"`
	Contracts []Contract        `json:"contracts"`
	Bundle    *BundleSummary    `json:"bundle,omitempty"`
	Devices   []Device          `json:"devices"`
	OpenCases []SecondLevelCase `json:"open_cases"`
	Invoices  []Invoice         `json:"invoices"`
	// Coverage is the fibre availability at the customer's address; set on
	// the answer to an onboarding.
	Coverage *Coverage `json:"coverage,omitempty"`
}

// Contract is one product subscription.
type Contract struct {
	ID            string `json:"id"` // K-2001
	CustomerID    string `json:"customer_id"`
	Product       string `json:"product"`
	Kind          string `json:"kind"`   // mobile | internet | tv | landline
	Status        string `json:"status"` // active | ending | pending_cancellation | terminated
	StartDate     string `json:"start_date"`
	MinTermEnd    string `json:"min_term_end"`
	MonthlyRappen int64  `json:"monthly_rappen"`

	Code                      string `json:"code,omitempty"` // catalog code
	NoticeDays                int    `json:"notice_days,omitempty"`
	CancellationReason        string `json:"cancellation_reason,omitempty"`
	CancelledBy               string `json:"cancelled_by,omitempty"` // customer | provider
	CancelledAt               string `json:"cancelled_at,omitempty"` // RFC 3339
	EffectiveDate             string `json:"effective_date,omitempty"`
	EarlyTerminationFeeRappen int64  `json:"early_termination_fee_rappen,omitempty"`
	RetentionOfferCode        string `json:"retention_offer_code,omitempty"`
	RetentionDiscountPercent  int    `json:"retention_discount_percent,omitempty"`
	RetentionUntil            string `json:"retention_until,omitempty"`
	// SpecialCancellationUntil is the last day of the fee-free cancellation
	// right a price announcement gives.
	SpecialCancellationUntil string `json:"special_cancellation_until,omitempty"`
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
	Status       string `json:"status"` // open | paid | overdue | disputed | credited | reminder_1 | reminder_2 | dunning_suspended | terminated_by_provider
	DueDate      string `json:"due_date"`

	LineItems        []InvoiceLineItem `json:"line_items,omitempty"`
	SubtotalRappen   int64             `json:"subtotal_rappen,omitempty"` // without VAT
	VATRappen        int64             `json:"vat_rappen,omitempty"`      // contained in AmountRappen
	DunningLevel     int               `json:"dunning_level,omitempty"`   // 0..3
	DunningFeeRappen int64             `json:"dunning_fee_rappen,omitempty"`
	QRReference      string            `json:"qr_reference,omitempty"` // 27 digits, synthetic
	CreditorIBAN     string            `json:"creditor_iban,omitempty"`
	PaidAt           string            `json:"paid_at,omitempty"`
	PaymentMethod    string            `json:"payment_method,omitempty"` // qr_bill | lsv | card | twint
}

// InvoiceLineItem is one position of an invoice. Amounts include VAT at
// VATRateBps (basis points); a credit is a negative position.
type InvoiceLineItem struct {
	Description string `json:"description"`
	Quantity    int64  `json:"quantity"`
	UnitRappen  int64  `json:"unit_rappen"`
	TotalRappen int64  `json:"total_rappen"`
	VATRateBps  int    `json:"vat_rate_bps"`
}

// Device is customer premises equipment or a SIM.
type Device struct {
	ID         string `json:"id"` // D-3001
	CustomerID string `json:"customer_id"`
	Kind       string `json:"kind"` // router | tv_box | ont | sim
	Model      string `json:"model"`
	Status     string `json:"status"` // online | degraded | offline | suspended | deprovisioned
	Firmware   string `json:"firmware"`
	LastSeen   string `json:"last_seen"` // RFC 3339
	// ContractID is the contract the device came with.
	ContractID string `json:"contract_id,omitempty"`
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

// Coverage answers a fibre availability check for a Swiss postcode.
type Coverage struct {
	PostalCode         string `json:"postal_code"`
	City               string `json:"city"`
	Fiber10G           bool   `json:"fiber_10g"`
	Fiber1G            bool   `json:"fiber_1g"`
	Home5G             bool   `json:"home_5g"`
	MaxDownMbit        int    `json:"max_down_mbit"`
	RecommendedProduct string `json:"recommended_product"`
	Note               string `json:"note"`
}

// CustomerCreateRequest onboards a customer. Contact data stays synthetic:
// phone and e-mail may be left empty and are then generated.
type CustomerCreateRequest struct {
	Name       string   `json:"name"`
	Segment    string   `json:"segment"`  // private | business
	Language   string   `json:"language"` // de | fr | it | en
	Street     string   `json:"street"`
	PostalCode string   `json:"postal_code"`
	City       string   `json:"city"`
	BirthDate  string   `json:"birth_date"` // YYYY-MM-DD
	Phone      string   `json:"phone,omitempty"`
	Email      string   `json:"email,omitempty"`
	Products   []string `json:"products"` // catalog codes
}

// CustomerPatch edits master data. Absent fields stay as they are.
type CustomerPatch struct {
	Name       *string `json:"name,omitempty"`
	Email      *string `json:"email,omitempty"`
	Phone      *string `json:"phone,omitempty"`
	Language   *string `json:"language,omitempty"`
	Segment    *string `json:"segment,omitempty"`
	Street     *string `json:"street,omitempty"`
	PostalCode *string `json:"postal_code,omitempty"`
	City       *string `json:"city,omitempty"`
	Status     *string `json:"status,omitempty"`
}

// CustomerUpdateResult answers a master data edit. MoveWarning is set when
// the customer moved to an address their internet product does not reach.
type CustomerUpdateResult struct {
	Customer    Customer `json:"customer"`
	Coverage    Coverage `json:"coverage"`
	MoveWarning string   `json:"move_warning,omitempty"`
}

// CancellationRequest schedules the cancellation of one contract.
type CancellationRequest struct {
	Mode           string `json:"mode"` // ordinary | extraordinary | provider_dunning | provider_fraud
	Reason         string `json:"reason"`
	VerificationID string `json:"verification_id,omitempty"`
}

// RetentionRequest saves a contract under notice with a retention offer.
type RetentionRequest struct {
	OfferCode      string `json:"offer_code"`
	Reason         string `json:"reason"`
	VerificationID string `json:"verification_id,omitempty"`
}

// ContractResult answers a cancellation or a retention.
type ContractResult struct {
	Contract Contract           `json:"contract"`
	Outcome  Outcome            `json:"outcome"` // ok | denied | verification_required
	Message  string             `json:"message"`
	Trace    []PolicyTraceEntry `json:"trace"`
}

// PendingCancellation is one contract under notice.
type PendingCancellation struct {
	CustomerID                string `json:"customer_id"`
	CustomerName              string `json:"customer_name"`
	ContractID                string `json:"contract_id"`
	Product                   string `json:"product"`
	Status                    string `json:"status"`
	EffectiveDate             string `json:"effective_date"`
	CancelledBy               string `json:"cancelled_by,omitempty"`
	CancellationReason        string `json:"cancellation_reason,omitempty"`
	EarlyTerminationFeeRappen int64  `json:"early_termination_fee_rappen,omitempty"`
	DaysLeft                  int    `json:"days_left"`
}

// LifecycleStatus is where the contract lifecycle stands. LifecycleDate is
// the business date the ticker has reached; it only moves when advanced.
type LifecycleStatus struct {
	LifecycleDate           string                `json:"lifecycle_date"`
	PendingCancellations    []PendingCancellation `json:"pending_cancellations"`
	TerminatedCount         int                   `json:"terminated_count"`
	SuspendedCustomersCount int                   `json:"suspended_customers_count"`
	DunningInvoicesCount    int                   `json:"dunning_invoices_count"`
}

// LifecycleAdvanceRequest moves the lifecycle date forward.
type LifecycleAdvanceRequest struct {
	Days int `json:"days"` // 0..365
}

// LifecycleAdvanceResult lists what an advance carried out.
type LifecycleAdvanceResult struct {
	LifecycleDate        string     `json:"lifecycle_date"`
	TerminatedContracts  []Contract `json:"terminated_contracts"`
	DeprovisionedDevices []Device   `json:"deprovisioned_devices"`
	GeneratedInvoices    []Invoice  `json:"generated_invoices"`
}

// InvoiceCreateRequest creates a manual invoice.
type InvoiceCreateRequest struct {
	Period    string            `json:"period"`   // YYYY-MM
	DueDate   string            `json:"due_date"` // YYYY-MM-DD
	LineItems []InvoiceLineItem `json:"line_items"`
}

// PaymentRequest records a payment of an invoice.
type PaymentRequest struct {
	Method    string `json:"method"` // qr_bill | lsv | card | twint
	Reference string `json:"reference,omitempty"`
}

// DunningRequest moves an invoice one dunning stage further.
type DunningRequest struct {
	Reason string `json:"reason,omitempty"`
}

// TimelineEvent is one entry of a customer's history.
type TimelineEvent struct {
	Seq     int64     `json:"seq"` // journal sequence; 0 for history older than the journal
	TS      string    `json:"ts"`
	Kind    EventKind `json:"kind"`
	Actor   string    `json:"actor"`
	Via     string    `json:"via,omitempty"`
	Summary string    `json:"summary"`
}
