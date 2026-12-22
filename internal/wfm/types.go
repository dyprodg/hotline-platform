// Package wfm is a workforce management and skills-based routing engine
// modelled on the four layers of Genesys Cloud: a skills catalog, virtual
// queues with bullseye routing rings, planning groups, and work plans with
// multi-week shift rotations.
//
// It forecasts demand per 15-minute interval, sizes it with Erlang C,
// schedules 56 agents under the constraints of the Swiss labour law
// (Arbeitsgesetz, ArG), audits the result and simulates how the bullseye
// rings route a single contact at any moment of the week.
//
// The package is pure Go, has no dependencies outside the standard library
// and is deterministic: the same model, incidents and overrides always give
// the same schedule. Every type is a JSON DTO, so [Store] can be mounted
// behind a REST API as it is.
//
// Every figure is synthetic: the brand HelvetiaTel AG does not exist and the
// agent names are invented.
package wfm

import "errors"

// Errors returned by [Store] and the validating functions. REST handlers map
// ErrNotFound to 404 and ErrInvalid to 400.
var (
	ErrNotFound = errors.New("wfm: not found")
	ErrInvalid  = errors.New("wfm: invalid input")
)

// SkillCategory groups the skills of the catalog.
type SkillCategory string

// Skill categories.
const (
	CategoryLanguage   SkillCategory = "language"
	CategoryProduct    SkillCategory = "product"
	CategoryGovernance SkillCategory = "governance"
)

// Proficiency bounds. An agent without a skill has proficiency 0.
const (
	MinProficiency = 1
	MaxProficiency = 5
)

// Skill is one entry of the skills catalog (layer 1).
type Skill struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Category    SkillCategory `json:"category"`
	Description string        `json:"description"`
}

// AgentSkill is one skill of an agent with its proficiency (1 to 5).
type AgentSkill struct {
	SkillID     string `json:"skill_id"`
	Proficiency int    `json:"proficiency"`
}

// Channel is a media type a virtual queue serves.
type Channel string

// Channels.
const (
	ChannelVoice   Channel = "voice"
	ChannelChat    Channel = "chat"
	ChannelCase    Channel = "case"
	ChannelWritten Channel = "written"
)

// BullseyeRing is one ring of a virtual queue. A contact starts in ring 1
// and moves outwards as it waits; every ring widens the pool of agents by
// relaxing the proficiency or dropping an optional skill.
type BullseyeRing struct {
	Ring int `json:"ring"`
	// FromSec and ToSec bound the waiting time in which the ring is active.
	// ToSec 0 means the ring stays active for as long as the contact waits.
	FromSec int `json:"from_sec"`
	ToSec   int `json:"to_sec"`
	// MinProficiency is required for every skill in RequiredSkills.
	MinProficiency int      `json:"min_proficiency"`
	RequiredSkills []string `json:"required_skills"`
	// OverflowVQ names a backup queue whose widest ring is added to the
	// pool. Only the last ring uses it.
	OverflowVQ string `json:"overflow_vq,omitempty"`
}

// VirtualQueue is a routing target (layer 2).
type VirtualQueue struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	PlanningGroupID string    `json:"planning_group_id"`
	Channels        []Channel `json:"channels"`
	// ServiceLevelPct of the contacts are to be answered within
	// ServiceLevelSec.
	ServiceLevelPct float64 `json:"service_level_pct"`
	ServiceLevelSec int     `json:"service_level_sec"`
	// Priority orders the queues when an agent could serve several (higher
	// is served first).
	Priority int `json:"priority"`
	AHTSec   int `json:"aht_sec"`
	// DailyVolume is the forecast for a weekday with factor 1.0.
	DailyVolume float64 `json:"daily_volume"`
	// SaturdayFactor is the Saturday volume as a share of DailyVolume. Zero
	// means the queue is closed on Saturdays.
	SaturdayFactor float64 `json:"saturday_factor"`
	// RequiredSkills are needed in every ring, OptionalSkills only in ring 1.
	RequiredSkills []string       `json:"required_skills"`
	OptionalSkills []string       `json:"optional_skills"`
	Rings          []BullseyeRing `json:"rings"`
}

// WrittenOnly reports whether the queue serves nothing but written work.
// Such a queue is worked by agents in a written block, not by agents on the
// phone queue.
func (q VirtualQueue) WrittenOnly() bool {
	return len(q.Channels) == 1 && q.Channels[0] == ChannelWritten
}

// PlanningGroup bundles virtual queues that are forecast and staffed
// together (layer 3).
type PlanningGroup struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	VirtualQueues []string `json:"virtual_queues"`
	// ShrinkagePct is the share of paid time that is not spent on the
	// queue: breaks, training, meetings and absence.
	ShrinkagePct    float64 `json:"shrinkage_pct"`
	ServiceLevelPct float64 `json:"service_level_pct"`
	ServiceLevelSec int     `json:"service_level_sec"`
	// MaxOccupancyPct caps how busy the agents may be planned.
	MaxOccupancyPct float64 `json:"max_occupancy_pct"`
}

// ShiftPattern is the shift of one rotation week of a work plan.
type ShiftPattern struct {
	Week     int    `json:"week"`
	Label    string `json:"label"`
	Start    string `json:"start"`
	End      string `json:"end"`
	StartMin int    `json:"start_min"`
	EndMin   int    `json:"end_min"`
}

// SaturdayRule describes the Saturday duty of a work plan.
type SaturdayRule struct {
	// EveryNWeeks is the rotation: an agent works one Saturday in N weeks.
	EveryNWeeks int `json:"every_n_weeks"`
	// RotationWeek is the week of the rotation that carries the duty.
	RotationWeek int    `json:"rotation_week"`
	Start        string `json:"start"`
	End          string `json:"end"`
	StartMin     int    `json:"start_min"`
	EndMin       int    `json:"end_min"`
	// CompensationMin is the length of the weekday shift that replaces a
	// full shift in a week with Saturday duty, so the week stays within
	// the weekly cap.
	CompensationMin int `json:"compensation_min"`
}

// WorkPlan is a contract with its shift rotation and break rules (layer 4).
type WorkPlan struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	WeeklyHours float64 `json:"weekly_hours"`
	FTEPct      int     `json:"fte_pct"`
	// Rotation has one pattern per rotation week; its length is the cycle.
	Rotation []ShiftPattern `json:"rotation"`
	Days     []string       `json:"days"`
	// LunchMin is unpaid; the short breaks are paid.
	LunchMin        int           `json:"lunch_min"`
	PaidBreaks      int           `json:"paid_breaks"`
	PaidBreakMin    int           `json:"paid_break_min"`
	WrittenBlockMin int           `json:"written_block_min"`
	Saturday        *SaturdayRule `json:"saturday,omitempty"`
}

// Team is an organisational unit at one site.
type Team struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Site     string `json:"site"`
	Language string `json:"language"`
}

// WFMAgent is one schedulable agent.
//
//nolint:revive // the name is part of the published contract of this package
type WFMAgent struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	TeamID          string `json:"team_id"`
	Site            string `json:"site"`
	PlanningGroupID string `json:"planning_group_id"`
	WorkPlanID      string `json:"work_plan_id"`
	// RotationOffset shifts the agent within the rotation of the work
	// plan, so a team is spread over early, mid and late shifts.
	RotationOffset int `json:"rotation_offset"`
	// SaturdayTurnus marks agents who take part in the Saturday rotation.
	SaturdayTurnus bool `json:"saturday_turnus"`
	// Skills maps skill id to proficiency 1 to 5. A missing skill means
	// the agent does not have it.
	Skills map[string]int `json:"skills"`
}

// SkillList returns the agent's skills ordered by skill id.
func (a WFMAgent) SkillList() []AgentSkill {
	out := make([]AgentSkill, 0, len(a.Skills))
	for _, id := range sortedKeys(a.Skills) {
		out = append(out, AgentSkill{SkillID: id, Proficiency: a.Skills[id]})
	}
	return out
}

// Incident targets.
const (
	TargetPlanningGroup = "planning_group"
	TargetVirtualQueue  = "virtual_queue"
)

// IncidentImpact raises the volume of a planning group or a virtual queue.
type IncidentImpact struct {
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	// VolumePct is the extra volume in percent: 350 means +350 %, that is
	// 4.5 times the normal volume. The impacts of several incidents add up.
	VolumePct float64 `json:"volume_pct"`
}

// IncidentPreset is a what-if event that can be switched on and off.
type IncidentPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Days limits the incident to some days; empty means the whole week.
	Days []string `json:"days"`
	// StartMin and EndMin limit it to a time window; both zero means all day.
	StartMin int              `json:"start_min"`
	EndMin   int              `json:"end_min"`
	Impacts  []IncidentImpact `json:"impacts"`
	// SickAgents are marked sick for the whole week while it is active.
	SickAgents []string `json:"sick_agents"`
	Active     bool     `json:"active"`
}

// ActivityKind says what an agent does in a part of a shift.
type ActivityKind string

// Activity kinds. Only ActivityOnQueue takes live contacts.
const (
	ActivityOnQueue  ActivityKind = "on_queue"
	ActivityBreak    ActivityKind = "break"
	ActivityLunch    ActivityKind = "lunch"
	ActivityWritten  ActivityKind = "written"
	ActivityTraining ActivityKind = "training"
	ActivityMeeting  ActivityKind = "meeting"
	ActivitySick     ActivityKind = "sick"
	ActivityVacation ActivityKind = "vacation"
)

// Activity is a contiguous part of a shift.
type Activity struct {
	Kind     ActivityKind `json:"kind"`
	Start    string       `json:"start"`
	End      string       `json:"end"`
	StartMin int          `json:"start_min"`
	EndMin   int          `json:"end_min"`
	Paid     bool         `json:"paid"`
	Note     string       `json:"note,omitempty"`
}

// ShiftKind tells a regular shift from the special ones.
type ShiftKind string

// Shift kinds.
const (
	ShiftRegular  ShiftKind = "regular"
	ShiftHalfDay  ShiftKind = "half_day"
	ShiftSaturday ShiftKind = "saturday"
)

// Shift is the working window of one agent on one day. Its activities tile
// the window without gaps.
type Shift struct {
	Day      string    `json:"day"`
	Kind     ShiftKind `json:"kind"`
	Start    string    `json:"start"`
	End      string    `json:"end"`
	StartMin int       `json:"start_min"`
	EndMin   int       `json:"end_min"`
	// PaidMin is the shift without the unpaid lunch.
	PaidMin int `json:"paid_min"`
	// Absence is set when the agent is away for the whole shift.
	Absence       ActivityKind `json:"absence,omitempty"`
	AbsenceReason string       `json:"absence_reason,omitempty"`
	Activities    []Activity   `json:"activities"`
}

// Worked reports whether the agent is at work during the shift. Training
// and meetings are work, sickness and vacation are not.
func (s Shift) Worked() bool {
	return s.Absence != ActivitySick && s.Absence != ActivityVacation
}

// AgentWeek is the schedule of one agent for one week.
type AgentWeek struct {
	AgentID         string `json:"agent_id"`
	Name            string `json:"name"`
	TeamID          string `json:"team_id"`
	PlanningGroupID string `json:"planning_group_id"`
	WorkPlanID      string `json:"work_plan_id"`
	// RotationWeek and RotationLabel say which pattern of the work plan
	// applies this week, for example week 2, "late".
	RotationWeek  int     `json:"rotation_week"`
	RotationLabel string  `json:"rotation_label"`
	PaidHours     float64 `json:"paid_hours"`
	PaidMin       int     `json:"paid_min"`
	// ContractMin is the weekly cap of the work plan in minutes.
	ContractMin int `json:"contract_min"`
	// RestBeforeWeekMin is the rest between the last shift of the week
	// before and the first shift of this week.
	RestBeforeWeekMin int `json:"rest_before_week_min"`
	// SaturdayAllowed says whether the work plan and the agent take part
	// in the Saturday rotation; PriorSaturdays counts the Saturdays worked
	// in the weeks before that the rotation should have kept free.
	SaturdayAllowed bool    `json:"saturday_allowed"`
	PriorSaturdays  int     `json:"prior_saturdays"`
	Shifts          []Shift `json:"shifts"`
}

// Staffing status of an interval.
const (
	StatusUnderstaffed = "understaffed"
	StatusOptimal      = "optimal"
	StatusOverstaffed  = "overstaffed"
)

// IntervalStaffing compares demand and schedule of one planning group in
// one 15-minute interval.
type IntervalStaffing struct {
	PlanningGroupID string `json:"planning_group_id"`
	Day             string `json:"day"`
	// Index counts the intervals of the day from the opening time.
	Index    int    `json:"index"`
	Time     string `json:"time"`
	StartMin int    `json:"start_min"`
	// Offered is the forecast number of contacts in the interval.
	Offered float64 `json:"offered"`
	AHTSec  float64 `json:"aht_sec"`
	// RequiredNet agents have to be on the queue; RequiredGross have to be
	// on the payroll once shrinkage is added.
	RequiredNet      int `json:"required_net"`
	RequiredGross    int `json:"required_gross"`
	ScheduledOnQueue int `json:"scheduled_on_queue"`
	// NetDelta is ScheduledOnQueue minus RequiredNet.
	NetDelta        int     `json:"net_delta"`
	PredictedSLPct  float64 `json:"predicted_sl_pct"`
	PredictedASASec float64 `json:"predicted_asa_sec"`
	OccupancyPct    float64 `json:"occupancy_pct"`
	Status          string  `json:"status"`
}

// VQDayForecast is the forecast volume of one virtual queue on one day.
type VQDayForecast struct {
	VirtualQueueID string  `json:"virtual_queue_id"`
	Day            string  `json:"day"`
	Offered        float64 `json:"offered"`
}

// Absence takes an agent off the queue for a whole day.
type Absence struct {
	AgentID string       `json:"agent_id"`
	Day     string       `json:"day"`
	Kind    ActivityKind `json:"kind"`
	Reason  string       `json:"reason,omitempty"`
	// Source is "manual" or the id of the incident that caused it.
	Source string `json:"source"`
}

// IntradayBlock overrides a part of a shift, for example with a meeting.
type IntradayBlock struct {
	AgentID  string       `json:"agent_id"`
	Day      string       `json:"day"`
	StartMin int          `json:"start_min"`
	EndMin   int          `json:"end_min"`
	Kind     ActivityKind `json:"kind"`
	Note     string       `json:"note,omitempty"`
}

// PlanningGroupSummary sums up the week of one planning group.
type PlanningGroupSummary struct {
	PlanningGroupID       string  `json:"planning_group_id"`
	Offered               float64 `json:"offered"`
	Intervals             int     `json:"intervals"`
	UnderstaffedIntervals int     `json:"understaffed_intervals"`
	OptimalIntervals      int     `json:"optimal_intervals"`
	OverstaffedIntervals  int     `json:"overstaffed_intervals"`
	// PeakDeficit is the largest shortfall of agents in one interval.
	PeakDeficit int `json:"peak_deficit"`
	// DeficitAgentHours sums the shortfall over the week.
	DeficitAgentHours float64 `json:"deficit_agent_hours"`
	// PredictedSLPct, PredictedASASec and OccupancyPct are weighted by
	// the offered volume.
	PredictedSLPct  float64 `json:"predicted_sl_pct"`
	PredictedASASec float64 `json:"predicted_asa_sec"`
	OccupancyPct    float64 `json:"occupancy_pct"`
}

// ScheduleSummary holds the key figures of a week.
type ScheduleSummary struct {
	Offered               float64 `json:"offered"`
	Intervals             int     `json:"intervals"`
	UnderstaffedIntervals int     `json:"understaffed_intervals"`
	OptimalIntervals      int     `json:"optimal_intervals"`
	OverstaffedIntervals  int     `json:"overstaffed_intervals"`
	PeakDeficit           int     `json:"peak_deficit"`
	PeakDeficitAt         string  `json:"peak_deficit_at,omitempty"`
	DeficitAgentHours     float64 `json:"deficit_agent_hours"`
	PredictedSLPct        float64 `json:"predicted_sl_pct"`
	PredictedASASec       float64 `json:"predicted_asa_sec"`
	OccupancyPct          float64 `json:"occupancy_pct"`
	AgentsScheduled       int     `json:"agents_scheduled"`
	AgentsAbsent          int     `json:"agents_absent"`
	PaidHours             float64 `json:"paid_hours"`
	OnQueueHours          float64 `json:"on_queue_hours"`
	// ShrinkagePct is the share of paid time not spent on the queue or on
	// written work.
	ShrinkagePct    float64                `json:"shrinkage_pct"`
	ArGViolations   int                    `json:"arg_violations"`
	PlanningGroups  []PlanningGroupSummary `json:"planning_groups"`
	ActiveIncidents []string               `json:"active_incidents"`
}

// WeekSchedule is a complete schedule from Monday to Saturday.
type WeekSchedule struct {
	WeekOffset int `json:"week_offset"`
	// Optimized is false when breaks were placed at fixed times instead of
	// by the deficit-aware solver.
	Optimized      bool               `json:"optimized"`
	Days           []string           `json:"days"`
	IntervalMin    int                `json:"interval_min"`
	Agents         []AgentWeek        `json:"agents"`
	Intervals      []IntervalStaffing `json:"intervals"`
	Forecast       []VQDayForecast    `json:"forecast"`
	Absences       []Absence          `json:"absences"`
	IntradayBlocks []IntradayBlock    `json:"intraday_blocks"`
	ArG            ArGReport          `json:"arg"`
	Summary        ScheduleSummary    `json:"summary"`
}

// FilterDay returns a copy that carries the shifts, intervals and forecast
// of one day only. The audit and the summary still cover the whole week.
func (w WeekSchedule) FilterDay(day string) WeekSchedule {
	out := w
	out.Days = []string{day}
	out.Agents = make([]AgentWeek, len(w.Agents))
	for i, a := range w.Agents {
		a.Shifts = filter(a.Shifts, func(s Shift) bool { return s.Day == day })
		out.Agents[i] = a
	}
	out.Intervals = filter(w.Intervals, func(iv IntervalStaffing) bool { return iv.Day == day })
	out.Forecast = filter(w.Forecast, func(f VQDayForecast) bool { return f.Day == day })
	return out
}

// ArG rules checked by [AuditArG].
const (
	RuleDailyRest       = "min_daily_rest_11h"
	RuleWeeklyHours     = "max_weekly_hours_42h"
	RuleMandatoryBreaks = "mandatory_breaks"
	RuleSaturday        = "saturday_rotation"
)

// ArGViolation is one breach of a rule.
type ArGViolation struct {
	Rule      string `json:"rule"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Day       string `json:"day,omitempty"`
	Detail    string `json:"detail"`
}

// ArGRuleResult counts the checks and breaches of one rule.
type ArGRuleResult struct {
	Rule        string `json:"rule"`
	Description string `json:"description"`
	Checked     int    `json:"checked"`
	Violations  int    `json:"violations"`
}

// ArGReport is the result of the compliance audit of a week.
type ArGReport struct {
	WeekOffset int             `json:"week_offset"`
	Compliant  bool            `json:"compliant"`
	Checked    int             `json:"checked"`
	Rules      []ArGRuleResult `json:"rules"`
	Violations []ArGViolation  `json:"violations"`
}

// RoutingSimRequest asks how one contact would be routed.
type RoutingSimRequest struct {
	VQID string `json:"vq_id"`
	// Day is "monday" to "saturday", Time is "HH:MM".
	Day        string `json:"day"`
	Time       string `json:"time"`
	WeekOffset int    `json:"week_offset"`
	// ExtraSkills are required on top of the skills of every ring.
	ExtraSkills []string `json:"extra_skills,omitempty"`
	// BusyRate is the share of on-queue agents who are in a conversation,
	// from 0 to 0.95. Who is busy follows from a hash of agent and time,
	// so the same request always gives the same answer.
	BusyRate float64 `json:"busy_rate"`
}

// RoutedAgent is an agent in the result of a routing simulation.
type RoutedAgent struct {
	AgentID         string `json:"agent_id"`
	Name            string `json:"name"`
	TeamID          string `json:"team_id"`
	PlanningGroupID string `json:"planning_group_id"`
	// Skills lists the proficiencies in the skills the ring asked for.
	Skills []AgentSkill `json:"skills"`
	// Score is the sum of those proficiencies.
	Score int `json:"score"`
	// FreeInSec is zero for an idle agent, otherwise the time until the
	// current conversation ends.
	FreeInSec int `json:"free_in_sec"`
}

// RingEvaluation is one step of the bullseye evaluation.
type RingEvaluation struct {
	Ring int `json:"ring"`
	// VQID is the queue whose ring was evaluated; it differs from the
	// requested queue for the overflow step.
	VQID           string   `json:"vq_id"`
	Overflow       bool     `json:"overflow"`
	FromSec        int      `json:"from_sec"`
	ToSec          int      `json:"to_sec"`
	MinProficiency int      `json:"min_proficiency"`
	RequiredSkills []string `json:"required_skills"`
	// MatchedAgents is the number of agents on the queue who meet the
	// skills; IdleAgents of them are free right away.
	MatchedAgents   int      `json:"matched_agents"`
	IdleAgents      int      `json:"idle_agents"`
	MatchedAgentIDs []string `json:"matched_agent_ids"`
	Selected        bool     `json:"selected"`
	// SkippedReason says why the ring did not take the contact.
	SkippedReason string `json:"skipped_reason,omitempty"`
	// WaitAddedSec is the waiting time the contact spent in this ring.
	WaitAddedSec int `json:"wait_added_sec"`
}

// RoutingSimResult is the answer to a [RoutingSimRequest].
type RoutingSimResult struct {
	Request RoutingSimRequest `json:"request"`
	// OnQueueAgents is the number of agents on the queue at that time,
	// before any skill is looked at; BusyAgents of them are busy.
	OnQueueAgents int              `json:"on_queue_agents"`
	BusyAgents    int              `json:"busy_agents"`
	Rings         []RingEvaluation `json:"rings"`
	Routed        bool             `json:"routed"`
	SelectedAgent *RoutedAgent     `json:"selected_agent"`
	// MatchedRing is the ring that took the contact, 0 if none did.
	MatchedRing      int    `json:"matched_ring"`
	OverflowedToVQ   string `json:"overflowed_to_vq,omitempty"`
	EstimatedWaitSec int    `json:"estimated_wait_sec"`
	// Reason explains in one sentence what happened.
	Reason string `json:"reason"`
}

// VirtualQueuePatch changes some fields of a virtual queue; nil fields stay.
type VirtualQueuePatch struct {
	Name            *string         `json:"name,omitempty"`
	ServiceLevelPct *float64        `json:"service_level_pct,omitempty"`
	ServiceLevelSec *int            `json:"service_level_sec,omitempty"`
	Priority        *int            `json:"priority,omitempty"`
	AHTSec          *int            `json:"aht_sec,omitempty"`
	DailyVolume     *float64        `json:"daily_volume,omitempty"`
	SaturdayFactor  *float64        `json:"saturday_factor,omitempty"`
	Rings           *[]BullseyeRing `json:"rings,omitempty"`
}

// PlanningGroupPatch changes some fields of a planning group; nil fields stay.
type PlanningGroupPatch struct {
	Name            *string  `json:"name,omitempty"`
	ShrinkagePct    *float64 `json:"shrinkage_pct,omitempty"`
	ServiceLevelPct *float64 `json:"service_level_pct,omitempty"`
	ServiceLevelSec *int     `json:"service_level_sec,omitempty"`
	MaxOccupancyPct *float64 `json:"max_occupancy_pct,omitempty"`
}

// IncidentResult is the answer to switching an incident on or off.
type IncidentResult struct {
	Incident        IncidentPreset `json:"incident"`
	ActiveIncidents []string       `json:"active_incidents"`
	// WeekOffset is the week Before and After were computed for.
	WeekOffset int             `json:"week_offset"`
	Before     ScheduleSummary `json:"before"`
	After      ScheduleSummary `json:"after"`
}

// HeatmapCell is one interval of the forecast heatmap.
type HeatmapCell struct {
	Time        string  `json:"time"`
	StartMin    int     `json:"start_min"`
	Offered     float64 `json:"offered"`
	RequiredNet int     `json:"required_net"`
	Scheduled   int     `json:"scheduled"`
	NetDelta    int     `json:"net_delta"`
	Status      string  `json:"status"`
}

// HeatmapRow is one planning group on one day.
type HeatmapRow struct {
	PlanningGroupID string        `json:"planning_group_id"`
	Day             string        `json:"day"`
	Cells           []HeatmapCell `json:"cells"`
}

// Snapshot is the complete state the WFM page needs.
type Snapshot struct {
	WeekOffset int `json:"week_offset"`
	// Day is the day Schedule is narrowed to; empty means the whole week.
	Day            string           `json:"day"`
	Days           []string         `json:"days"`
	Skills         []Skill          `json:"skills"`
	VirtualQueues  []VirtualQueue   `json:"virtual_queues"`
	PlanningGroups []PlanningGroup  `json:"planning_groups"`
	WorkPlans      []WorkPlan       `json:"work_plans"`
	Teams          []Team           `json:"teams"`
	Agents         []WFMAgent       `json:"agents"`
	Incidents      []IncidentPreset `json:"incidents"`
	Schedule       WeekSchedule     `json:"schedule"`
	// Heatmap covers the whole week whatever Day is.
	Heatmap []HeatmapRow    `json:"heatmap"`
	ArG     ArGReport       `json:"arg"`
	KPI     ScheduleSummary `json:"kpi"`
}
