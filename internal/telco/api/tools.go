package api

// The 19 MCP tools: the 14 of v2, in their order, and five of v3 after them. Names match ^[a-z0-9_]{1,64}$ (stricter than ElevenLabs'
// own pattern). The level-1 token sees L1Tools, the level-2 token AllTools.
const (
	ToolFindCustomer           = "find_customer"
	ToolVerifyCustomerIdentity = "verify_customer_identity"
	ToolGetCustomerOverview    = "get_customer_overview"
	ToolListInvoices           = "list_invoices"
	ToolRunDiagnostics         = "run_diagnostics"
	ToolRunRemoteAction        = "run_remote_action"
	ToolQuoteBundle            = "quote_bundle"
	ToolRequestChange          = "request_change"
	ToolConfirmChange          = "confirm_change"
	ToolEscalateCase           = "escalate_case"
	ToolGetCase                = "get_case"
	ToolListL2Queue            = "list_l2_queue"
	ToolDecideCase             = "decide_case"
	ToolGetMyPolicy            = "get_my_policy"

	ToolListCatalog            = "list_catalog"
	ToolCheckFiberAvailability = "check_fiber_availability"
	ToolGetCustomerTimeline    = "get_customer_timeline"
	ToolScheduleCancellation   = "schedule_cancellation"
	ToolApplyRetentionOffer    = "apply_retention_offer"
)

// ToolNamePattern is what every tool name matches.
const ToolNamePattern = `^[a-z0-9_]{1,64}$`

// AllTools lists every tool in the order of tools/list.
var AllTools = []string{
	ToolFindCustomer, ToolVerifyCustomerIdentity, ToolGetCustomerOverview, ToolListInvoices,
	ToolRunDiagnostics, ToolRunRemoteAction, ToolQuoteBundle, ToolRequestChange,
	ToolConfirmChange, ToolEscalateCase, ToolGetCase, ToolListL2Queue,
	ToolDecideCase, ToolGetMyPolicy,
	ToolListCatalog, ToolCheckFiberAvailability, ToolGetCustomerTimeline,
	ToolScheduleCancellation, ToolApplyRetentionOffer,
}

// L1Tools are the tools of the level-1 voice agent: everything except the
// level-2 queue and decisions.
var L1Tools = []string{
	ToolFindCustomer, ToolVerifyCustomerIdentity, ToolGetCustomerOverview, ToolListInvoices,
	ToolRunDiagnostics, ToolRunRemoteAction, ToolQuoteBundle, ToolRequestChange,
	ToolConfirmChange, ToolEscalateCase, ToolGetCase, ToolGetMyPolicy,
	ToolListCatalog, ToolCheckFiberAvailability, ToolGetCustomerTimeline,
	ToolScheduleCancellation, ToolApplyRetentionOffer,
}

// L2Tools are the tools of the level-2 voice agent.
var L2Tools = AllTools

// ReadOnlyTools change nothing (MCP annotation readOnlyHint).
var ReadOnlyTools = []string{
	ToolFindCustomer, ToolGetCustomerOverview, ToolListInvoices, ToolQuoteBundle,
	ToolGetCase, ToolListL2Queue, ToolGetMyPolicy,
	ToolListCatalog, ToolCheckFiberAvailability, ToolGetCustomerTimeline,
}

// MCP wire constants (Streamable HTTP, stateless: no Mcp-Session-Id).
const (
	MCPServerName = "hotline-crm"
	// MCPDefaultProtocolVersion answers an initialize with an unknown version.
	MCPDefaultProtocolVersion = "2025-06-18"
	// MCPAssumedProtocolVersion applies when the MCP-Protocol-Version header
	// is missing.
	MCPAssumedProtocolVersion = "2025-03-26"
	// MCPRealm is sent in WWW-Authenticate on 401.
	MCPRealm = "hotline-mcp"
)

// MCPProtocolVersions are the versions the server speaks, newest first.
var MCPProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// JSON-RPC 2.0 error codes.
const (
	RPCParseError     = -32700
	RPCInvalidRequest = -32600
	RPCMethodNotFound = -32601
	RPCInvalidParams  = -32602
	RPCInternalError  = -32603
)
