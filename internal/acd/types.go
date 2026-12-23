// Package acd implements a deterministic, event-driven live Automatic Call
// Distributor (ACD) engine with explainable routing traces, per-channel
// capacity enforcement, idempotent supervisor commands, and Erlang-C dry-run
// impact previews.
package acd

import (
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
)

// SupervisionMode identifies how a supervisor observes or joins an interaction.
type SupervisionMode string

// Supported supervision modes.
const (
	SupervisionMonitor SupervisionMode = "monitor"
	SupervisionCoach   SupervisionMode = "coach"
	SupervisionBarge   SupervisionMode = "barge"
)

// Valid reports whether m is a recognized supervision mode.
func (m SupervisionMode) Valid() bool {
	switch m {
	case SupervisionMonitor, SupervisionCoach, SupervisionBarge:
		return true
	default:
		return false
	}
}

// SupervisionSession records an active monitor/coach/barge session on an interaction.
type SupervisionSession struct {
	ID             string          `json:"id"`
	InteractionID  string          `json:"interaction_id"`
	SupervisorID   string          `json:"supervisor_id"`
	Mode           SupervisionMode `json:"mode"`
	VisibleToAgent bool            `json:"visible_to_agent"`
	StartedAt      time.Time       `json:"started_at"`
}

// RingRule defines one expanding ring in ring_routing.
type RingRule struct {
	Ring         int
	AfterWaitSec int
	MinSkill     int
}

// DefaultRingRules returns the standard R1..R3 expanding ring schedule.
func DefaultRingRules() []RingRule {
	return []RingRule{
		{Ring: 1, AfterWaitSec: 0, MinSkill: 4},
		{Ring: 2, AfterWaitSec: 20, MinSkill: 2},
		{Ring: 3, AfterWaitSec: 45, MinSkill: 0},
	}
}

// PredictiveWeights configures the weighted synthetic predictive routing model.
type PredictiveWeights struct {
	FCR  float64
	AHT  float64
	CSAT float64
	Idle float64
}

// DefaultPredictiveWeights returns balanced weights for the simulated model.
func DefaultPredictiveWeights() PredictiveWeights {
	return PredictiveWeights{
		FCR:  0.30,
		AHT:  0.25,
		CSAT: 0.25,
		Idle: 0.20,
	}
}

// AgentMetrics holds synthetic historical KPIs used by the simulated predictive router.
type AgentMetrics struct {
	FCR     float64 // 0..1
	AHTNorm float64 // 0..1 (lower is faster)
	CSAT    float64 // 0..1
}

// QueueSpec extends api.QueueConfig with ACD engine defaults and ring settings.
type QueueSpec struct {
	api.QueueConfig
	// RequiredSkills lists skill IDs an agent must possess for strict matching.
	RequiredSkills []string
	// RingRules configures ring_routing expansion thresholds (R1..R3).
	RingRules []RingRule
	// FallbackMethod is used by preferred_agent after PreferredWaitSec expires.
	FallbackMethod api.RoutingMethod
	// PreferredWindow is how far back last-agent affinity is honored.
	PreferredWindow time.Duration
	// PreferredWaitSec is how long to wait for the preferred agent before falling back.
	PreferredWaitSec int
	// AHTSec is the mean handle time in seconds for synthetic completion scheduling.
	AHTSec int
	// OfferedPerHour is the baseline contact arrival rate used in dry-run Erlang-C previews.
	OfferedPerHour float64
	// PredictiveWeights overrides the default simulated predictive score weights.
	PredictiveWeights *PredictiveWeights
}

// DefaultHumanCapacity returns the standard per-channel concurrency limits for human agents.
func DefaultHumanCapacity() map[string]int {
	return map[string]int{
		string(api.ChannelVoice):  1,
		string(api.ChannelChat):   3,
		string(api.ChannelMail):   5,
		string(api.ChannelPortal): 5,
	}
}

// DefaultAICapacity returns higher default per-channel concurrency limits for AI agents.
func DefaultAICapacity() map[string]int {
	return map[string]int{
		string(api.ChannelVoice):  8,
		string(api.ChannelChat):   16,
		string(api.ChannelMail):   16,
		string(api.ChannelPortal): 16,
	}
}

// AgentCapacity returns the effective capacity for an agent on a channel.
func AgentCapacity(a *api.Agent, ch api.Channel) int {
	if a == nil {
		return 0
	}
	if a.Capacity != nil {
		if c, ok := a.Capacity[string(ch)]; ok {
			return c
		}
	}
	if a.Kind == api.AgentKindAI {
		return DefaultAICapacity()[string(ch)]
	}
	return DefaultHumanCapacity()[string(ch)]
}

// Options configures an Engine instance.
type Options struct {
	// Seed seeds the internal math/rand/v2 PRNG for deterministic behavior.
	Seed uint64
	// StartTime is the initial simulation clock timestamp when Clock is nil.
	StartTime time.Time
	// Clock optionally supplies the current timestamp. When nil, the engine uses
	// its internal deterministic simulation clock initialized to StartTime.
	Clock func() time.Time
	// Bus optionally receives all published ops events. When nil, a new Bus is created.
	Bus *opsbus.Bus
	// AlertDelay is the delay between alerting and connected state. Zero answers immediately.
	AlertDelay time.Duration
	// DefaultACWSec overrides wrap-up duration when a queue does not set ACWSec.
	DefaultACWSec int
	// DefaultAHTSec overrides mean handle time when a queue does not set AHTSec.
	DefaultAHTSec int
	// PredictiveMetrics optionally seeds synthetic historical KPIs per agent ID.
	PredictiveMetrics map[string]AgentMetrics
	// PreferredHistory optionally seeds customerID -> last agent affinity.
	PreferredHistory map[string]PreferredRecord
	// Realism enables caller patience and abandonment, wrap-up codes,
	// synthetic SIP/Q.850 signalling and multi-site language spillover. Nil
	// keeps the engine frictionless and its event stream unchanged.
	Realism *RealismConfig
}

// PreferredRecord tracks the last agent who served a customer.
type PreferredRecord struct {
	AgentID  string
	ServedAt time.Time
}

// EnqueueRequest specifies a new interaction entering the ACD engine.
type EnqueueRequest struct {
	ID             string
	Channel        api.Channel
	CustomerID     string
	Language       string
	VQID           string
	BasePriority   int
	RequiredSkills []string
	FlowID         string
	FlowVersion    int
	Attributes     map[string]string
	Mood           float64
}
