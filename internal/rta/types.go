// Package rta implements the Real-Time Adherence and Conformance engine for
// Hotline Platform v4.
//
// It compares planned agent schedules (using wfm.ActivityKind) against actual
// ACD states (using api.Presence and api.RoutingStatus), opens adherence
// exceptions after a configurable tolerance window (default 60s), tracks
// dual-track intraday timelines, supports excused overrides with Reason Codes
// and a hash-chained audit log, and provides an agent self-adjustment request
// workflow.
//
// Snapshots expose named agents by default. Callers may set Pseudonymize: true
// on SnapshotRequest to enable privacy mode.
package rta

import (
	"errors"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// DefaultTolerance is the default grace period before an out-of-adherence
// interval opens an exception.
const DefaultTolerance = 60 * time.Second

// Errors returned by Engine methods.
var (
	ErrNotFound          = errors.New("rta: not found")
	ErrInvalid           = errors.New("rta: invalid input")
	ErrInvalidReasonCode = errors.New("rta: invalid reason code")
	ErrAlreadyExcused    = errors.New("rta: exception already excused")
	ErrAlreadyReviewed   = errors.New("rta: adjustment already reviewed")
)

// Severity classifies the adherence status of an interval or exception.
type Severity string

// Adherence severity values.
const (
	SeverityInAdherence        Severity = "in_adherence"
	SeverityLateLogin          Severity = "late_login"
	SeverityLateBreakReturn    Severity = "late_break_return"
	SeverityUnscheduledAux     Severity = "unscheduled_aux"
	SeverityOfflineDuringShift Severity = "offline_during_shift"
	SeverityEarlyLogout        Severity = "early_logout"
	SeverityOvertime           Severity = "overtime"
)

// AllSeverities lists every valid Severity value.
var AllSeverities = []Severity{
	SeverityInAdherence,
	SeverityLateLogin,
	SeverityLateBreakReturn,
	SeverityUnscheduledAux,
	SeverityOfflineDuringShift,
	SeverityEarlyLogout,
	SeverityOvertime,
}

// Valid reports whether s is a recognized Severity.
func (s Severity) Valid() bool {
	for _, v := range AllSeverities {
		if s == v {
			return true
		}
	}
	return false
}

// ReasonCode identifies why an adherence exception is excused or adjusted.
type ReasonCode string

// Supported reason codes for excuses and adjustment requests.
const (
	ReasonMedical          ReasonCode = "medical"
	ReasonTechnicalIssue   ReasonCode = "technical_issue"
	ReasonCoachingOverride ReasonCode = "coaching_override"
	ReasonEmergencyCover   ReasonCode = "emergency_cover"
	ReasonSystemError      ReasonCode = "system_error"
)

// AllReasonCodes lists every valid ReasonCode value.
var AllReasonCodes = []ReasonCode{
	ReasonMedical,
	ReasonTechnicalIssue,
	ReasonCoachingOverride,
	ReasonEmergencyCover,
	ReasonSystemError,
}

// Valid reports whether r is a recognized ReasonCode.
func (r ReasonCode) Valid() bool {
	for _, v := range AllReasonCodes {
		if r == v {
			return true
		}
	}
	return false
}

// AdjustmentStatus tracks the lifecycle of an agent self-adjustment request.
type AdjustmentStatus string

// Adjustment request states.
const (
	AdjustmentPending  AdjustmentStatus = "pending"
	AdjustmentApproved AdjustmentStatus = "approved"
	AdjustmentRejected AdjustmentStatus = "rejected"
)

// AgentProfile holds the identity and rollup metadata for a tracked agent.
type AgentProfile struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	TeamID          string `json:"team_id"`
	PlanningGroupID string `json:"planning_group_id"`
}

// PlannedSlice is one contiguous scheduled activity interval for an agent.
type PlannedSlice struct {
	Start    time.Time        `json:"start"`
	End      time.Time        `json:"end"`
	Activity wfm.ActivityKind `json:"activity"`
}

// ActualSlice is one contiguous observed ACD state interval for an agent.
type ActualSlice struct {
	Start        time.Time         `json:"start"`
	End          time.Time         `json:"end"`
	Presence     api.Presence      `json:"presence"`
	Routing      api.RoutingStatus `json:"routing"`
	WrittenQueue bool              `json:"written_queue,omitempty"`
}

// TimelineSlice is one aligned segment on an agent's dual-track intraday timeline.
type TimelineSlice struct {
	Start           time.Time         `json:"start"`
	End             time.Time         `json:"end"`
	Planned         wfm.ActivityKind  `json:"planned"`
	ActualPresence  api.Presence      `json:"actual_presence"`
	ActualRouting   api.RoutingStatus `json:"actual_routing"`
	Severity        Severity          `json:"severity"`
	InAdherence     bool              `json:"in_adherence"`
	Excused         bool              `json:"excused,omitempty"`
	ReasonCode      ReasonCode        `json:"reason_code,omitempty"`
	ExceptionID     string            `json:"exception_id,omitempty"`
	DurationSeconds int64             `json:"duration_seconds"`
}

// DualTrackTimeline holds planned, actual, and aligned comparison tracks for an agent.
type DualTrackTimeline struct {
	AgentID    string          `json:"agent_id"`
	Name       string          `json:"name"`
	Planned    []PlannedSlice  `json:"planned"`
	Actual     []ActualSlice   `json:"actual"`
	Comparison []TimelineSlice `json:"comparison"`
}

// Exception represents an out-of-adherence interval exceeding the tolerance window.
type Exception struct {
	ID              string            `json:"id"`
	AgentID         string            `json:"agent_id"`
	Severity        Severity          `json:"severity"`
	Start           time.Time         `json:"start"`
	End             time.Time         `json:"end"`
	DurationSec     int64             `json:"duration_sec"`
	PlannedActivity wfm.ActivityKind  `json:"planned_activity"`
	ActualPresence  api.Presence      `json:"actual_presence"`
	ActualRouting   api.RoutingStatus `json:"actual_routing"`
	Excused         bool              `json:"excused"`
	ReasonCode      ReasonCode        `json:"reason_code,omitempty"`
	Note            string            `json:"note,omitempty"`
	ExcusedBy       string            `json:"excused_by,omitempty"`
	ExcusedAt       time.Time         `json:"excused_at,omitempty"`
}

// AuditRecord is a single entry in the hash-chained adherence audit journal.
type AuditRecord struct {
	Seq        uint64     `json:"seq"`
	Timestamp  time.Time  `json:"timestamp"`
	Action     string     `json:"action"`
	Actor      string     `json:"actor"`
	TargetID   string     `json:"target_id"`
	AgentID    string     `json:"agent_id"`
	ReasonCode ReasonCode `json:"reason_code,omitempty"`
	Note       string     `json:"note,omitempty"`
	PrevHash   string     `json:"prev_hash"`
	Hash       string     `json:"hash"`
}

// AdjustmentRequest is an agent-submitted request to excuse an exception.
type AdjustmentRequest struct {
	ID          string           `json:"id"`
	AgentID     string           `json:"agent_id"`
	ExceptionID string           `json:"exception_id"`
	ReasonCode  ReasonCode       `json:"reason_code"`
	Note        string           `json:"note,omitempty"`
	Status      AdjustmentStatus `json:"status"`
	RequestedAt time.Time        `json:"requested_at"`
	ReviewedBy  string           `json:"reviewed_by,omitempty"`
	ReviewedAt  time.Time        `json:"reviewed_at,omitempty"`
	ReviewNote  string           `json:"review_note,omitempty"`
}

// Metrics holds adherence and conformance figures for an agent, group, or fleet.
type Metrics struct {
	ScheduledSec           int64   `json:"scheduled_sec"`
	OutOfAdherenceSec      int64   `json:"out_of_adherence_sec"`
	ExcusedSec             int64   `json:"excused_sec"`
	ScheduledProductiveSec int64   `json:"scheduled_productive_sec"`
	ActualProductiveSec    int64   `json:"actual_productive_sec"`
	AdherencePct           float64 `json:"adherence_pct"`
	ConformancePct         float64 `json:"conformance_pct"`
}

// AgentSnapshot summarizes adherence, conformance, timeline, and exceptions for one agent.
type AgentSnapshot struct {
	AgentID         string            `json:"agent_id"`
	Name            string            `json:"name"`
	TeamID          string            `json:"team_id"`
	PlanningGroupID string            `json:"planning_group_id"`
	CurrentSeverity Severity          `json:"current_severity"`
	CurrentPresence api.Presence      `json:"current_presence"`
	CurrentRouting  api.RoutingStatus `json:"current_routing"`
	Metrics         Metrics           `json:"metrics"`
	Timeline        DualTrackTimeline `json:"timeline"`
	Exceptions      []Exception       `json:"exceptions"`
}

// Rollup aggregates adherence and conformance metrics across a team or planning group.
type Rollup struct {
	ID             string  `json:"id"`
	AgentCount     int     `json:"agent_count"`
	Metrics        Metrics `json:"metrics"`
	ExceptionCount int     `json:"exception_count"`
	ExcusedCount   int     `json:"excused_count"`
}

// SnapshotRequest configures an adherence snapshot query.
// Agents are returned with their real names by default; set Pseudonymize to true
// for privacy mode.
type SnapshotRequest struct {
	WindowStart  time.Time `json:"window_start"`
	WindowEnd    time.Time `json:"window_end"`
	Pseudonymize bool      `json:"pseudonymize,omitempty"`
}

// Snapshot is the complete real-time adherence view for a time window.
type Snapshot struct {
	WindowStart        time.Time       `json:"window_start"`
	WindowEnd          time.Time       `json:"window_end"`
	Pseudonymized      bool            `json:"pseudonymized"`
	ToleranceSec       int64           `json:"tolerance_sec"`
	Overall            Metrics         `json:"overall"`
	Agents             []AgentSnapshot `json:"agents"`
	ByTeam             []Rollup        `json:"by_team"`
	ByPlanningGroup    []Rollup        `json:"by_planning_group"`
	OpenExceptions     int             `json:"open_exceptions"`
	PendingAdjustments int             `json:"pending_adjustments"`
}
