// Package api defines shared types, enums, event contracts, interfaces, and
// deterministic fixtures for Hotline Platform v4 live operations.
//
// This package uses the Go standard library only and imports nothing from the
// rest of the repository so downstream modules can depend on it in parallel.
package api

// SchemaVersion identifies the v4 ops stream wire format.
const SchemaVersion = "ops.v1"

// MockHost is the in-process hostname answered by the mock integrations responder.
const MockHost = "mock.hotline.internal"

// SSE stream topic names used to filter /v1/ops/stream subscriptions.
const (
	TopicAgents       = "agents"
	TopicQueues       = "queues"
	TopicInteractions = "interactions"
	TopicAdherence    = "adherence"
	TopicAlerts       = "alerts"
	TopicIntegrations = "integrations"
	TopicOps          = "ops"
)

// AllTopics lists every supported ops stream topic.
var AllTopics = []string{
	TopicAgents,
	TopicQueues,
	TopicInteractions,
	TopicAdherence,
	TopicAlerts,
	TopicIntegrations,
	TopicOps,
}

// Event kind constants shared across SSE streams, webhooks, and alert rules.
const (
	// Interaction events.
	EventInteractionCreated           = "interaction.created"
	EventInteractionQueued            = "interaction.queued"
	EventInteractionRingChanged       = "interaction.ring_changed"
	EventInteractionAssigned          = "interaction.assigned"
	EventInteractionAnswered          = "interaction.answered"
	EventInteractionTransferred       = "interaction.transferred"
	EventInteractionAbandoned         = "interaction.abandoned"
	EventInteractionCallbackScheduled = "interaction.callback_scheduled"
	EventInteractionEnded             = "interaction.ended"
	EventCallWrapup                   = "call.wrapup"

	// Agent events.
	EventAgentStateChanged           = "agent.state_changed"
	EventAgentQueueMembershipChanged = "agent.queue_membership_changed"
	EventAgentSkillChanged           = "agent.skill_changed"

	// Queue events.
	EventQueueStats            = "queue.stats"
	EventQueueSLABreach        = "queue.sla_breach"
	EventQueueEmergencyChanged = "queue.emergency_changed"

	// Adherence events.
	EventAdherenceException = "adherence.exception"
	EventAdherenceExcused   = "adherence.excused"

	// Operations events.
	EventSupervisionStarted = "supervision.started"
	EventSupervisionStopped = "supervision.stopped"
	EventCommandApplied     = "command.applied"
	EventAlertFired         = "alert.fired"
	EventAlertResolved      = "alert.resolved"
	EventConfigPublished    = "config.published"
	EventCaseEscalated      = "case.escalated"

	// Integration events.
	EventIntegrationActionExecuted = "integration.action_executed"
	EventWebhookDeliveryFailed     = "webhook.delivery_failed"
	EventWebhookDeadLettered       = "webhook.dead_lettered"
)

var eventTopics = map[string]string{
	EventInteractionCreated:           TopicInteractions,
	EventInteractionQueued:            TopicInteractions,
	EventInteractionRingChanged:       TopicInteractions,
	EventInteractionAssigned:          TopicInteractions,
	EventInteractionAnswered:          TopicInteractions,
	EventInteractionTransferred:       TopicInteractions,
	EventInteractionAbandoned:         TopicInteractions,
	EventInteractionCallbackScheduled: TopicInteractions,
	EventInteractionEnded:             TopicInteractions,
	EventCallWrapup:                   TopicInteractions,

	EventAgentStateChanged:           TopicAgents,
	EventAgentQueueMembershipChanged: TopicAgents,
	EventAgentSkillChanged:           TopicAgents,

	EventQueueStats:            TopicQueues,
	EventQueueSLABreach:        TopicQueues,
	EventQueueEmergencyChanged: TopicQueues,

	EventAdherenceException: TopicAdherence,
	EventAdherenceExcused:   TopicAdherence,

	EventSupervisionStarted: TopicOps,
	EventSupervisionStopped: TopicOps,
	EventCommandApplied:     TopicOps,
	EventAlertFired:         TopicAlerts,
	EventAlertResolved:      TopicAlerts,
	EventConfigPublished:    TopicOps,
	EventCaseEscalated:      TopicOps,

	EventIntegrationActionExecuted: TopicIntegrations,
	EventWebhookDeliveryFailed:     TopicIntegrations,
	EventWebhookDeadLettered:       TopicIntegrations,
}

var allEventKinds = []string{
	EventInteractionCreated,
	EventInteractionQueued,
	EventInteractionRingChanged,
	EventInteractionAssigned,
	EventInteractionAnswered,
	EventInteractionTransferred,
	EventInteractionAbandoned,
	EventInteractionCallbackScheduled,
	EventInteractionEnded,
	EventCallWrapup,

	EventAgentStateChanged,
	EventAgentQueueMembershipChanged,
	EventAgentSkillChanged,

	EventQueueStats,
	EventQueueSLABreach,
	EventQueueEmergencyChanged,

	EventAdherenceException,
	EventAdherenceExcused,

	EventSupervisionStarted,
	EventSupervisionStopped,
	EventCommandApplied,
	EventAlertFired,
	EventAlertResolved,
	EventConfigPublished,
	EventCaseEscalated,

	EventIntegrationActionExecuted,
	EventWebhookDeliveryFailed,
	EventWebhookDeadLettered,
}

// AllEventKinds returns a copy of every registered ops event kind.
func AllEventKinds() []string {
	out := make([]string, len(allEventKinds))
	copy(out, allEventKinds)
	return out
}

// EventTopic returns the SSE topic for an event kind, or empty string if unknown.
func EventTopic(kind string) string {
	return eventTopics[kind]
}

// ValidEventKind reports whether kind is a registered ops event kind.
func ValidEventKind(kind string) bool {
	_, ok := eventTopics[kind]
	return ok
}
