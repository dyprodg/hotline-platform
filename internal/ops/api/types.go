package api

import "time"

// Presence represents an agent's top-level availability state.
type Presence string

// Presence values supported by the live ACD engine.
const (
	PresenceOffline   Presence = "OFFLINE"
	PresenceAvailable Presence = "AVAILABLE"
	PresenceOnQueue   Presence = "ON_QUEUE"
	PresenceBreak     Presence = "BREAK"
	PresenceMeal      Presence = "MEAL"
	PresenceTraining  Presence = "TRAINING"
	PresenceMeeting   Presence = "MEETING"
	PresenceOffQueue  Presence = "OFF_QUEUE"
)

// AllPresences lists every valid Presence value.
var AllPresences = []Presence{
	PresenceOffline,
	PresenceAvailable,
	PresenceOnQueue,
	PresenceBreak,
	PresenceMeal,
	PresenceTraining,
	PresenceMeeting,
	PresenceOffQueue,
}

// Valid reports whether p is a recognized Presence value.
func (p Presence) Valid() bool {
	for _, v := range AllPresences {
		if p == v {
			return true
		}
	}
	return false
}

// RoutingStatus represents an agent's ACD routing state.
type RoutingStatus string

// RoutingStatus values supported by the live ACD engine.
const (
	RoutingOffQueue      RoutingStatus = "OFF_QUEUE"
	RoutingIdle          RoutingStatus = "IDLE"
	RoutingAlerting      RoutingStatus = "ALERTING"
	RoutingInteracting   RoutingStatus = "INTERACTING"
	RoutingACW           RoutingStatus = "ACW"
	RoutingNotResponding RoutingStatus = "NOT_RESPONDING"
)

// AllRoutingStatuses lists every valid RoutingStatus value.
var AllRoutingStatuses = []RoutingStatus{
	RoutingOffQueue,
	RoutingIdle,
	RoutingAlerting,
	RoutingInteracting,
	RoutingACW,
	RoutingNotResponding,
}

// Valid reports whether s is a recognized RoutingStatus value.
func (s RoutingStatus) Valid() bool {
	for _, v := range AllRoutingStatuses {
		if s == v {
			return true
		}
	}
	return false
}

// AgentKind identifies whether an agent is human or AI.
type AgentKind string

// Supported agent kinds.
const (
	AgentKindHuman AgentKind = "human"
	AgentKindAI    AgentKind = "ai"
)

// Channel identifies a contact channel.
type Channel string

// Supported contact channels.
const (
	ChannelVoice  Channel = "voice"
	ChannelChat   Channel = "chat"
	ChannelMail   Channel = "mail"
	ChannelPortal Channel = "portal"
)

// InteractionState represents the lifecycle state of an interaction.
type InteractionState string

// Supported interaction states.
const (
	StateFlow            InteractionState = "flow"
	StateQueued          InteractionState = "queued"
	StateAlerting        InteractionState = "alerting"
	StateConnected       InteractionState = "connected"
	StateACW             InteractionState = "acw"
	StateCallbackPending InteractionState = "callback_pending"
	StateEnded           InteractionState = "ended"
	StateAbandoned       InteractionState = "abandoned"
)

// RoutingMethod selects how an interaction picks an agent inside a queue.
// UI labels use neutral terminology (e.g. Ring-Routing for ring_routing).
type RoutingMethod string

// Supported routing methods.
const (
	MethodAllSkillsMatching RoutingMethod = "all_skills_matching"
	MethodBestAvailable     RoutingMethod = "best_available"
	MethodRingRouting       RoutingMethod = "ring_routing"
	MethodPredictive        RoutingMethod = "predictive"
	MethodPreferredAgent    RoutingMethod = "preferred_agent"
)

// CommandType identifies a supervisor or admin command sent to POST /v1/acd/commands.
type CommandType string

// Supported supervisor and admin command types.
const (
	CmdAgentSetPresence    CommandType = "agent.set_presence"
	CmdAgentForceLogoff    CommandType = "agent.force_logoff"
	CmdAgentQueueAssign    CommandType = "agent.queue_assign"
	CmdAgentQueueRemove    CommandType = "agent.queue_remove"
	CmdAgentSetProficiency CommandType = "agent.set_proficiency"
	CmdInteractionTransfer CommandType = "interaction.transfer"
	CmdInteractionSetPrio  CommandType = "interaction.set_priority"
	CmdInteractionEnd      CommandType = "interaction.end"
	CmdSupervisionStart    CommandType = "supervision.start"
	CmdSupervisionStop     CommandType = "supervision.stop"
	CmdQueueSetEmergency   CommandType = "queue.set_emergency"
)

// Agent represents a human or AI agent in the live ACD engine.
type Agent struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	TeamID       string         `json:"team_id"`
	Kind         AgentKind      `json:"kind"`
	Presence     Presence       `json:"presence"`
	Routing      RoutingStatus  `json:"routing"`
	Since        time.Time      `json:"since"`
	Queues       []string       `json:"queues"`
	Skills       map[string]int `json:"skills"`
	Capacity     map[string]int `json:"capacity"`
	Interactions []string       `json:"interactions"`
	LastACDEnd   time.Time      `json:"last_acd_end"`
}

// Decision records one explainable routing evaluation step for an interaction.
type Decision struct {
	Timestamp time.Time `json:"t"`
	Ring      int       `json:"ring"`
	AgentID   string    `json:"agent_id,omitempty"`
	Score     float64   `json:"score,omitempty"`
	Accepted  bool      `json:"accepted"`
	Reason    string    `json:"reason"`
}

// Interaction represents a live or recently completed contact.
type Interaction struct {
	ID           string            `json:"id"`
	Channel      Channel           `json:"channel"`
	CustomerID   string            `json:"customer_id"`
	Language     string            `json:"language"`
	VQID         string            `json:"vq_id"`
	State        InteractionState  `json:"state"`
	BasePriority int               `json:"base_priority"`
	Ring         int               `json:"ring"`
	EnqueuedAt   time.Time         `json:"enqueued_at"`
	AgentID      string            `json:"agent_id,omitempty"`
	FlowID       string            `json:"flow_id,omitempty"`
	FlowVersion  int               `json:"flow_version,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
	Mood         float64           `json:"mood"`
	Trace        []Decision        `json:"trace,omitempty"`
}

// Command represents a supervisor or admin action against the live ACD engine.
type Command struct {
	Type           CommandType    `json:"type"`
	AgentIDs       []string       `json:"agent_ids,omitempty"`
	InteractionID  string         `json:"interaction_id,omitempty"`
	Args           map[string]any `json:"args,omitempty"`
	Reason         string         `json:"reason,omitempty"`
	IdempotencyKey string         `json:"idempotency_key,omitempty"`
	DryRun         bool           `json:"dry_run,omitempty"`
}

// Rejection explains why a command could not be applied to a target ID.
type Rejection struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// QueueImpact captures the projected service-level change for a single queue.
type QueueImpact struct {
	VQID        string  `json:"vq_id"`
	BeforeSLPct float64 `json:"before_sl_pct"`
	AfterSLPct  float64 `json:"after_sl_pct"`
	DeltaSLPct  float64 `json:"delta_sl_pct"`
	BeforeEWT   int     `json:"before_ewt_sec"`
	AfterEWT    int     `json:"after_ewt_sec"`
}

// Impact summarizes dry-run projected effects across affected queues.
type Impact struct {
	Queues []QueueImpact `json:"queues"`
}

// CommandResult is returned by POST /v1/acd/commands.
type CommandResult struct {
	ID       string      `json:"id"`
	Applied  []string    `json:"applied"`
	Rejected []Rejection `json:"rejected,omitempty"`
	Impact   *Impact     `json:"impact,omitempty"`
	AuditSeq uint64      `json:"audit_seq"`
}

// QueueStats holds live telemetry for a virtual queue.
type QueueStats struct {
	VQID          string  `json:"vq"`
	Waiting       int     `json:"waiting"`
	LongestWaitMs int64   `json:"longest_wait_ms"`
	SLPct         float64 `json:"sl_pct"`
	Heat          float64 `json:"heat"`
	ActiveAgents  int     `json:"active_agents"`
	IdleAgents    int     `json:"idle_agents"`
	Emergency     bool    `json:"emergency,omitempty"`
}

// OpsEvent is one structured event inside a DeltaBatch on the SSE ops stream.
// Field names match the compact wire format in the v4 specification.
type OpsEvent struct {
	Kind          string         `json:"k"`
	ID            string         `json:"id,omitempty"`
	VQID          string         `json:"vq,omitempty"`
	Channel       Channel        `json:"ch,omitempty"`
	Priority      int            `json:"prio,omitempty"`
	CustomerID    string         `json:"cust,omitempty"`
	Language      string         `json:"lang,omitempty"`
	AgentID       string         `json:"agent,omitempty"`
	Ring          int            `json:"ring,omitempty"`
	WaitedMs      int64          `json:"waited_ms,omitempty"`
	Why           string         `json:"why,omitempty"`
	Presence      Presence       `json:"presence,omitempty"`
	Routing       RoutingStatus  `json:"routing,omitempty"`
	Since         string         `json:"since,omitempty"`
	Waiting       *int           `json:"waiting,omitempty"`
	LongestWaitMs *int64         `json:"longest_wait_ms,omitempty"`
	SLPct         *float64       `json:"sl_pct,omitempty"`
	Heat          *float64       `json:"heat,omitempty"`
	Data          map[string]any `json:"data,omitempty"`
}

// DeltaBatch is one sequenced SSE delta payload.
type DeltaBatch struct {
	Seq    uint64     `json:"seq"`
	Time   time.Time  `json:"t"`
	Events []OpsEvent `json:"ev"`
}

// StreamHello is the initial metadata event emitted when a client connects.
type StreamHello struct {
	Schema     string    `json:"schema"`
	Seq        uint64    `json:"seq"`
	ServerTime time.Time `json:"server_time"`
	SimTime    time.Time `json:"sim_time"`
	Speed      float64   `json:"speed"`
}

// Snapshot carries the full live state sent on initial connect or after a gap.
type Snapshot struct {
	Seq          uint64        `json:"seq"`
	ServerTime   time.Time     `json:"server_time"`
	SimTime      time.Time     `json:"sim_time"`
	Agents       []Agent       `json:"agents"`
	Interactions []Interaction `json:"interactions"`
	Queues       []QueueStats  `json:"queues"`
}

// FlowVariable declares a typed variable inside a flow document.
type FlowVariable struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// FlowNode describes a single node in a Flow Studio document.
type FlowNode struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	X      int               `json:"x,omitempty"`
	Y      int               `json:"y,omitempty"`
	Next   string            `json:"next,omitempty"`
	On     map[string]string `json:"on,omitempty"`
	Config map[string]any    `json:"config,omitempty"`
}

// FlowDocument is the declarative representation of a Flow Studio flow.
type FlowDocument struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Version   int            `json:"version"`
	State     string         `json:"state"`
	SHA256    string         `json:"sha256,omitempty"`
	Start     string         `json:"start"`
	Variables []FlowVariable `json:"variables,omitempty"`
	Nodes     []FlowNode     `json:"nodes"`
}

// StepResult is returned by a single step of the flow interpreter.
type StepResult struct {
	Node     string         `json:"node"`
	Effects  []string       `json:"effects,omitempty"`
	VarsDiff map[string]any `json:"vars_diff,omitempty"`
	Next     string         `json:"next,omitempty"`
	Done     bool           `json:"done,omitempty"`
}

// ActionRequest invokes a registered mock Data Action.
type ActionRequest struct {
	ActionID string         `json:"action_id"`
	Inputs   map[string]any `json:"inputs,omitempty"`
	TraceID  string         `json:"trace_id,omitempty"`
}

// ActionResponse holds the result of a Data Action invocation.
type ActionResponse struct {
	ActionID  string         `json:"action_id"`
	Status    int            `json:"status"`
	Outputs   map[string]any `json:"outputs,omitempty"`
	LatencyMs int64          `json:"latency_ms"`
	Error     string         `json:"error,omitempty"`
}

// QueueConfig defines routing behavior for a virtual queue.
type QueueConfig struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Method         RoutingMethod `json:"method"`
	SLTargetPct    float64       `json:"sl_target_pct"`
	SLTargetSec    int           `json:"sl_target_sec"`
	ACWSec         int           `json:"acw_sec"`
	AgingEverySec  int           `json:"aging_every_sec,omitempty"`
	AgingStep      int           `json:"aging_step,omitempty"`
	AgingMax       int           `json:"aging_max,omitempty"`
	EmergencyGroup string        `json:"emergency_group,omitempty"`
	OverflowVQ     string        `json:"overflow_vq,omitempty"`
}

// ScheduleStatus reports whether a schedule group is currently open.
type ScheduleStatus struct {
	GroupID string `json:"group_id"`
	Open    bool   `json:"open"`
	Reason  string `json:"reason"`
}

// Arrival describes a newly generated incoming contact.
type Arrival struct {
	ID         string    `json:"id"`
	Channel    Channel   `json:"channel"`
	CustomerID string    `json:"customer_id"`
	Language   string    `json:"language"`
	VQID       string    `json:"vq_id"`
	At         time.Time `json:"at"`
}
