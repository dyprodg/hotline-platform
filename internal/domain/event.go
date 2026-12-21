// Package domain holds the simulator's internal event model. It is
// deliberately independent of any vendor format: package genesys translates
// these events into the Genesys Cloud EventBridge format at the edge.
package domain

import "time"

// Kind is the type of a domain event.
type Kind string

// Conversation events follow one contact from arrival to wrap-up.
const (
	CustomerStart Kind = "customer.start"
	CustomerEnd   Kind = "customer.end"
	FlowStart     Kind = "flow.start"
	FlowOutcome   Kind = "flow.outcome"
	FlowEnd       Kind = "flow.end"
	ACDStart      Kind = "acd.start"
	ACDEnd        Kind = "acd.end"
	UserStart     Kind = "user.start"
	UserEnd       Kind = "user.end"
	AfterCallWork Kind = "acw"
	Attributes    Kind = "attributes"
)

// Agent events describe the state of one agent.
const (
	AgentRoutingStatus Kind = "agent.routing"
	AgentPresence      Kind = "agent.presence"
)

// Channel is the medium of a contact.
type Channel string

// Supported channels.
const (
	Voice   Channel = "voice"
	Message Channel = "message"
	Email   Channel = "email"
)

// ACD outcomes.
const (
	OutcomeAnswered = "ANSWERED"
	OutcomeAbandon  = "ABANDON"
	OutcomeFlowOut  = "FLOWOUT"
	// OutcomeDisconnect closes contacts still queued when a scenario ends.
	OutcomeDisconnect = "DISCONNECT"
)

// Disconnect types.
const (
	DisconnectClient   = "client"   // the customer hung up
	DisconnectEndpoint = "endpoint" // the system ended the contact
	DisconnectPeer     = "peer"     // the agent ended the contact
	DisconnectTransfer = "transfer" // the agent transferred the contact
	DisconnectSystem   = "system"   // the simulation ended
)

// Agent routing statuses.
const (
	RoutingOffQueue    = "OFF_QUEUE"
	RoutingIdle        = "IDLE"
	RoutingInteracting = "INTERACTING"
)

// Agent presences.
const (
	PresenceOffline = "OFFLINE"
	PresenceOnQueue = "ON_QUEUE"
	PresenceBreak   = "BREAK"
	PresenceMeal    = "MEAL"
)

// Event is one thing that happened in the simulated contact center. Fields
// that do not apply to a Kind are left empty.
type Event struct {
	Kind Kind
	Time time.Time

	ConversationID string
	ParticipantID  string
	SessionID      string
	Channel        Channel
	ANI            string
	DNIS           string

	QueueID  string
	UserID   string
	Priority int

	FlowID       string
	FlowName     string
	FlowOutcome  string // flow.outcome: SUCCESS or FAILURE
	FlowExit     string // flow.end: TRANSFER or DISCONNECT
	ACDOutcome   string
	Disconnect   string
	WrapUpCode   string
	Attributes   map[string]string
	RoutingState string
	Presence     string
	QueueIDs     []string // agent.presence: queues the agent is active in

	AlertingDuration    time.Duration
	ConnectedDuration   time.Duration
	InteractingDuration time.Duration
	HeldDuration        time.Duration
	WrapUpDuration      time.Duration
}

// Sink receives events in simulated time order.
type Sink interface {
	Emit(Event) error
}

// SinkFunc adapts a function to the Sink interface.
type SinkFunc func(Event) error

// Emit calls f.
func (f SinkFunc) Emit(e Event) error { return f(e) }
