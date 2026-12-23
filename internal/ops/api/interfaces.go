package api

import (
	"context"
	"time"
)

// FlowRunner executes published Flow Studio documents step by step.
type FlowRunner interface {
	Step(ctx context.Context, flowID string, nodeID string, vars map[string]any) (StepResult, error)
}

// ActionInvoker executes Data Actions (mock-only via mock.hotline.internal).
type ActionInvoker interface {
	Invoke(ctx context.Context, req ActionRequest) (ActionResponse, error)
}

// ConfigSource provides published routing configuration snapshots.
type ConfigSource interface {
	Queue(vqID string) (QueueConfig, bool)
	Queues() []QueueConfig
	EmergencyActive(groupID string) bool
}

// ArrivalSource supplies deterministic incoming contacts for a time window.
type ArrivalSource interface {
	Next(from time.Time, to time.Time) []Arrival
}

// ScheduleSource evaluates business hours, holidays, and schedule groups.
type ScheduleSource interface {
	Status(groupID string, at time.Time) ScheduleStatus
}
