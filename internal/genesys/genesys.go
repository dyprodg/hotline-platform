// Package genesys translates domain events into the shape that Genesys
// Cloud delivers to Amazon EventBridge: an EventBridge envelope whose
// "detail" carries the notification topic name and an "eventBody".
//
// The topic names follow the public Genesys Cloud documentation of Analytics
// Detail Events and user topics. The eventBody fields are modelled on that
// documentation; they have not been verified against a live Genesys org,
// because Genesys offers no free sandbox. The JSON Schemas in schemas/ are
// the contract this repository guarantees, and every emitted event is
// validated against them in tests.
package genesys

import (
	"fmt"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
)

// Envelope is an Amazon EventBridge event as delivered by a partner event
// source.
type Envelope struct {
	Version    string   `json:"version"`
	ID         string   `json:"id"`
	DetailType string   `json:"detail-type"`
	Source     string   `json:"source"`
	Account    string   `json:"account"`
	Time       string   `json:"time"`
	Region     string   `json:"region"`
	Resources  []string `json:"resources"`
	Detail     Detail   `json:"detail"`
}

// Detail is the Genesys part of the event.
type Detail struct {
	TopicName string         `json:"topicName"`
	Version   string         `json:"version"`
	EventBody map[string]any `json:"eventBody"`
	Metadata  Metadata       `json:"metadata"`
	Timestamp string         `json:"timestamp"`
}

// Metadata carries the correlation id Genesys attaches to each event.
type Metadata struct {
	CorrelationID string `json:"CorrelationId"`
}

// Topic patterns. "{id}" is replaced by the conversation or user id.
const (
	TopicCustomerStart = "v2.detail.events.conversation.{id}.customer.start"
	TopicCustomerEnd   = "v2.detail.events.conversation.{id}.customer.end"
	TopicFlowStart     = "v2.detail.events.conversation.{id}.flow.start"
	TopicFlowOutcome   = "v2.detail.events.conversation.{id}.flow.outcome"
	TopicFlowEnd       = "v2.detail.events.conversation.{id}.flow.end"
	TopicACDStart      = "v2.detail.events.conversation.{id}.acd.start"
	TopicACDEnd        = "v2.detail.events.conversation.{id}.acd.end"
	TopicUserStart     = "v2.detail.events.conversation.{id}.user.start"
	TopicUserEnd       = "v2.detail.events.conversation.{id}.user.end"
	TopicACW           = "v2.detail.events.conversation.{id}.acw"
	TopicAttributes    = "v2.detail.events.conversation.{id}.attributes"
	TopicRoutingStatus = "v2.users.{id}.routingStatus"
	TopicActivity      = "v2.users.{id}.activity"
)

var topics = map[domain.Kind]string{
	domain.CustomerStart:      TopicCustomerStart,
	domain.CustomerEnd:        TopicCustomerEnd,
	domain.FlowStart:          TopicFlowStart,
	domain.FlowOutcome:        TopicFlowOutcome,
	domain.FlowEnd:            TopicFlowEnd,
	domain.ACDStart:           TopicACDStart,
	domain.ACDEnd:             TopicACDEnd,
	domain.UserStart:          TopicUserStart,
	domain.UserEnd:            TopicUserEnd,
	domain.AfterCallWork:      TopicACW,
	domain.Attributes:         TopicAttributes,
	domain.AgentRoutingStatus: TopicRoutingStatus,
	domain.AgentPresence:      TopicActivity,
}

// Topics returns every topic pattern this package emits.
func Topics() []string {
	out := make([]string, 0, len(topics))
	for _, t := range topics {
		out = append(out, t)
	}
	return out
}

// PatternOf turns a concrete topic name back into its pattern, e.g.
// "v2.users.abc.activity" into "v2.users.{id}.activity".
func PatternOf(topic string) (string, bool) {
	parts := strings.Split(topic, ".")
	for _, p := range topics {
		pp := strings.Split(p, ".")
		if len(pp) != len(parts) {
			continue
		}
		match := true
		for i := range pp {
			if pp[i] != "{id}" && pp[i] != parts[i] {
				match = false
				break
			}
		}
		if match {
			return p, true
		}
	}
	return "", false
}

// Mapper converts domain events. It needs an id source so that envelope ids
// are reproducible in tests.
type Mapper struct {
	OrgID       string
	Integration string
	Account     string
	Region      string
	DivisionID  string
	NewID       func() string
}

var mediaTypes = map[domain.Channel]string{
	domain.Voice:   "VOICE",
	domain.Message: "MESSAGE",
	domain.Email:   "EMAIL",
}

var providers = map[domain.Channel]string{
	domain.Voice:   "Edge",
	domain.Message: "PureCloud Messaging",
	domain.Email:   "PureCloud Email",
}

// Map converts one domain event into an EventBridge envelope.
func (m Mapper) Map(e domain.Event) (Envelope, error) {
	pattern, ok := topics[e.Kind]
	if !ok {
		return Envelope{}, fmt.Errorf("no Genesys topic for event kind %q", e.Kind)
	}
	id := e.ConversationID
	var body map[string]any
	if e.Kind == domain.AgentRoutingStatus || e.Kind == domain.AgentPresence {
		id = e.UserID
		body = m.userBody(e)
	} else {
		body = m.conversationBody(e)
	}
	topic := strings.Replace(pattern, "{id}", id, 1)
	ts := e.Time.UTC()
	return Envelope{
		Version:    "0",
		ID:         m.NewID(),
		DetailType: topic,
		Source:     fmt.Sprintf("aws.partner/genesys.com/cloud/%s/%s", m.OrgID, m.Integration),
		Account:    m.Account,
		Time:       ts.Format(time.RFC3339),
		Region:     m.Region,
		Resources:  []string{},
		Detail: Detail{
			TopicName: topic,
			Version:   "2",
			EventBody: body,
			Metadata:  Metadata{CorrelationID: m.NewID()},
			Timestamp: ts.Format(time.RFC3339Nano),
		},
	}, nil
}

func ms(d time.Duration) int64 { return d.Milliseconds() }

func (m Mapper) conversationBody(e domain.Event) map[string]any {
	b := map[string]any{
		"eventTime":      e.Time.UnixMilli(),
		"conversationId": e.ConversationID,
		"participantId":  e.ParticipantID,
		"sessionId":      e.SessionID,
		"mediaType":      mediaTypes[e.Channel],
		"provider":       providers[e.Channel],
		"direction":      "INBOUND",
		"ani":            e.ANI,
		"dnis":           e.DNIS,
		"divisionId":     m.DivisionID,
	}
	switch e.Kind {
	case domain.CustomerEnd:
		b["disconnectType"] = e.Disconnect
		b["connectedDurationMs"] = ms(e.ConnectedDuration)
	case domain.FlowStart:
		b["flowId"], b["flowName"], b["flowType"] = e.FlowID, e.FlowName, "INBOUNDCALL"
	case domain.FlowOutcome:
		b["flowId"], b["flowName"], b["flowOutcomeValue"] = e.FlowID, e.FlowName, e.FlowOutcome
	case domain.FlowEnd:
		b["flowId"], b["flowName"], b["exitReason"] = e.FlowID, e.FlowName, e.FlowExit
	case domain.ACDStart:
		b["queueId"], b["routingPriority"] = e.QueueID, e.Priority
		b["requestedRoutings"] = []string{"Standard"}
	case domain.ACDEnd:
		b["queueId"], b["acdOutcome"] = e.QueueID, e.ACDOutcome
		b["connectedDurationMs"] = ms(e.ConnectedDuration)
	case domain.UserStart:
		b["userId"], b["queueId"] = e.UserID, e.QueueID
	case domain.UserEnd:
		b["userId"], b["queueId"], b["disconnectType"] = e.UserID, e.QueueID, e.Disconnect
		b["alertingDurationMs"] = ms(e.AlertingDuration)
		b["interactingDurationMs"] = ms(e.InteractingDuration)
		b["heldDurationMs"] = ms(e.HeldDuration)
		b["connectedDurationMs"] = ms(e.ConnectedDuration)
	case domain.AfterCallWork:
		b["userId"], b["queueId"], b["wrapupCode"] = e.UserID, e.QueueID, e.WrapUpCode
		b["afterCallWorkDurationMs"] = ms(e.WrapUpDuration)
	case domain.Attributes:
		b["attributes"] = e.Attributes
	}
	return b
}

func (m Mapper) userBody(e domain.Event) map[string]any {
	when := e.Time.UTC().Format("2006-01-02T15:04:05.000Z")
	if e.Kind == domain.AgentRoutingStatus {
		return map[string]any{
			"id":            e.UserID,
			"routingStatus": map[string]any{"status": e.RoutingState, "startTime": when},
		}
	}
	queues := e.QueueIDs
	if queues == nil {
		queues = []string{}
	}
	return map[string]any{
		"id": e.UserID,
		"presence": map[string]any{
			"presenceDefinition": map[string]any{"systemPresence": e.Presence},
			"modifiedDate":       when,
		},
		"activeQueueIds": queues,
		"outOfOffice":    map[string]any{"active": false},
	}
}
