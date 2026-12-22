// Package routingcfg provides a draft/validate/publish/rollback routing
// configuration store implementing api.ConfigSource and api.ScheduleSource.
//
// It uses neutral terminology throughout (Ring-Routing rather than vendor
// trademark names) and depends only on the Go standard library and
// internal/ops/api.
package routingcfg

import (
	"fmt"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Skill defines a routable agent competency.
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category,omitempty"`
	Description string `json:"description,omitempty"`
}

// Language defines a supported customer interaction language.
type Language struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// WrapUpCode defines a post-interaction disposition code.
type WrapUpCode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category,omitempty"`
	Billable    bool   `json:"billable,omitempty"`
	Description string `json:"description,omitempty"`
}

// RingRule describes one expansion tier in Ring-Routing.
// After WaitThresholdSec seconds in queue, the router expands eligibility to
// agents meeting MinProficiency and matching the listed RequiredSkills.
type RingRule struct {
	Ring             int      `json:"ring"`
	Label            string   `json:"label"`
	WaitThresholdSec int      `json:"wait_threshold_sec"`
	MinProficiency   int      `json:"min_proficiency"`
	RequiredSkills   []string `json:"required_skills,omitempty"`
	RelaxSkills      []string `json:"relax_skills,omitempty"`
}

// PriorityAging configures automatic priority escalation while waiting.
//
// Formula:
//
//	effective_priority = base_priority + min(Max, floor(wait_sec / EverySec) * Step)
type PriorityAging struct {
	EverySec int `json:"every_sec"`
	Step     int `json:"step"`
	Max      int `json:"max"`
}

// VirtualQueue holds the full routing configuration for a single queue.
type VirtualQueue struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Channel        api.Channel       `json:"channel"`
	Method         api.RoutingMethod `json:"method"`
	SLTargetPct    float64           `json:"sl_target_pct"`
	SLTargetSec    int               `json:"sl_target_sec"`
	ACWSec         int               `json:"acw_sec"`
	Aging          PriorityAging     `json:"aging"`
	RequiredSkills []string          `json:"required_skills,omitempty"`
	Languages      []string          `json:"languages,omitempty"`
	WrapUpCodes    []string          `json:"wrap_up_codes,omitempty"`
	Rings          []RingRule        `json:"rings,omitempty"`
	ScheduleGroup  string            `json:"schedule_group,omitempty"`
	EmergencyGroup string            `json:"emergency_group,omitempty"`
	OverflowVQ     string            `json:"overflow_vq,omitempty"`
}

// ToAPIQueueConfig converts a VirtualQueue to the shared api.QueueConfig contract.
func (vq VirtualQueue) ToAPIQueueConfig() api.QueueConfig {
	return api.QueueConfig{
		ID:             vq.ID,
		Name:           vq.Name,
		Method:         vq.Method,
		SLTargetPct:    vq.SLTargetPct,
		SLTargetSec:    vq.SLTargetSec,
		ACWSec:         vq.ACWSec,
		AgingEverySec:  vq.Aging.EverySec,
		AgingStep:      vq.Aging.Step,
		AgingMax:       vq.Aging.Max,
		EmergencyGroup: vq.EmergencyGroup,
		OverflowVQ:     vq.OverflowVQ,
	}
}

// BusinessHoursWindow defines a weekly open interval in a schedule group's timezone.
// Start and End use 24-hour "HH:MM" format (e.g. "08:00" to "18:00"; "24:00" allowed for end-of-day).
type BusinessHoursWindow struct {
	Weekday time.Weekday `json:"weekday"`
	Start   string       `json:"start"`
	End     string       `json:"end"`
}

// Holiday defines a calendar date closure. If Canton is empty or "CH", it applies nationally.
type Holiday struct {
	Date   string `json:"date"`             // YYYY-MM-DD
	Name   string `json:"name"`             // Human-readable name
	Canton string `json:"canton,omitempty"` // Two-letter Swiss canton code or "CH"
}

// ScheduleGroup bundles business hours, timezone, cantons, and optional custom holidays.
type ScheduleGroup struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	Timezone       string                `json:"timezone"`
	Cantons        []string              `json:"cantons,omitempty"`
	BusinessHours  []BusinessHoursWindow `json:"business_hours"`
	CustomHolidays []Holiday             `json:"custom_holidays,omitempty"`
	EmergencyGroup string                `json:"emergency_group,omitempty"`
}

// ChannelCapacityRule defines concurrency limits and interruption behavior for a channel.
type ChannelCapacityRule struct {
	MaxConcurrent    int      `json:"max_concurrent"`
	Interruptible    bool     `json:"interruptible"`
	InterruptibleBy  []string `json:"interruptible_by,omitempty"`
	ReserveForUrgent int      `json:"reserve_for_urgent,omitempty"`
}

// CapacityMatrix defines cross-channel concurrent interaction limits and interruption rules.
// Supported canonical keys include "voice", "chat", and "email".
type CapacityMatrix struct {
	Voice ChannelCapacityRule `json:"voice"`
	Chat  ChannelCapacityRule `json:"chat"`
	Email ChannelCapacityRule `json:"email"`
}

// EmergencyGroup defines an override switch that can force a global or queue-scoped
// emergency state with an operator banner.
type EmergencyGroup struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Scope       string    `json:"scope"` // "global" or "queue"
	QueueIDs    []string  `json:"queue_ids,omitempty"`
	Active      bool      `json:"active"`
	Reason      string    `json:"reason,omitempty"`
	Author      string    `json:"author,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
	BannerLabel string    `json:"banner_label,omitempty"`
}

// Config is the complete routing configuration snapshot that can be drafted,
// validated, atomically published, versioned, and rolled back.
type Config struct {
	Skills          []Skill          `json:"skills"`
	Languages       []Language       `json:"languages"`
	WrapUpCodes     []WrapUpCode     `json:"wrap_up_codes"`
	Queues          []VirtualQueue   `json:"queues"`
	ScheduleGroups  []ScheduleGroup  `json:"schedule_groups"`
	Capacity        CapacityMatrix   `json:"capacity"`
	EmergencyGroups []EmergencyGroup `json:"emergency_groups"`
}

// VersionRecord captures an immutable published configuration version.
type VersionRecord struct {
	Version     int       `json:"version"`
	SHA256      string    `json:"sha256"`
	Author      string    `json:"author"`
	Note        string    `json:"note,omitempty"`
	PublishedAt time.Time `json:"published_at"`
	Config      Config    `json:"config"`
}

// ValidationError describes a single configuration validation failure.
type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Error implements the error interface.
func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// ValidationErrors collects one or more validation failures.
type ValidationErrors []ValidationError

// Error implements the error interface.
func (e ValidationErrors) Error() string {
	if len(e) == 0 {
		return "validation failed"
	}
	parts := make([]string, len(e))
	for i, err := range e {
		parts[i] = err.Error()
	}
	return fmt.Sprintf("routing config invalid (%d error(s)): %s", len(e), strings.Join(parts, "; "))
}

// Clone returns a deep copy of Config so callers cannot mutate store state.
func (c Config) Clone() Config {
	out := Config{
		Capacity: CapacityMatrix{
			Voice: cloneCapacityRule(c.Capacity.Voice),
			Chat:  cloneCapacityRule(c.Capacity.Chat),
			Email: cloneCapacityRule(c.Capacity.Email),
		},
	}
	if c.Skills != nil {
		out.Skills = make([]Skill, len(c.Skills))
		copy(out.Skills, c.Skills)
	}
	if c.Languages != nil {
		out.Languages = make([]Language, len(c.Languages))
		copy(out.Languages, c.Languages)
	}
	if c.WrapUpCodes != nil {
		out.WrapUpCodes = make([]WrapUpCode, len(c.WrapUpCodes))
		copy(out.WrapUpCodes, c.WrapUpCodes)
	}
	if c.Queues != nil {
		out.Queues = make([]VirtualQueue, len(c.Queues))
		for i, q := range c.Queues {
			qc := q
			if q.RequiredSkills != nil {
				qc.RequiredSkills = append([]string(nil), q.RequiredSkills...)
			}
			if q.Languages != nil {
				qc.Languages = append([]string(nil), q.Languages...)
			}
			if q.WrapUpCodes != nil {
				qc.WrapUpCodes = append([]string(nil), q.WrapUpCodes...)
			}
			if q.Rings != nil {
				qc.Rings = make([]RingRule, len(q.Rings))
				for j, r := range q.Rings {
					rc := r
					if r.RequiredSkills != nil {
						rc.RequiredSkills = append([]string(nil), r.RequiredSkills...)
					}
					if r.RelaxSkills != nil {
						rc.RelaxSkills = append([]string(nil), r.RelaxSkills...)
					}
					qc.Rings[j] = rc
				}
			}
			out.Queues[i] = qc
		}
	}
	if c.ScheduleGroups != nil {
		out.ScheduleGroups = make([]ScheduleGroup, len(c.ScheduleGroups))
		for i, sg := range c.ScheduleGroups {
			sc := sg
			if sg.Cantons != nil {
				sc.Cantons = append([]string(nil), sg.Cantons...)
			}
			if sg.BusinessHours != nil {
				sc.BusinessHours = append([]BusinessHoursWindow(nil), sg.BusinessHours...)
			}
			if sg.CustomHolidays != nil {
				sc.CustomHolidays = append([]Holiday(nil), sg.CustomHolidays...)
			}
			out.ScheduleGroups[i] = sc
		}
	}
	if c.EmergencyGroups != nil {
		out.EmergencyGroups = make([]EmergencyGroup, len(c.EmergencyGroups))
		for i, eg := range c.EmergencyGroups {
			ec := eg
			if eg.QueueIDs != nil {
				ec.QueueIDs = append([]string(nil), eg.QueueIDs...)
			}
			out.EmergencyGroups[i] = ec
		}
	}
	return out
}

func cloneCapacityRule(r ChannelCapacityRule) ChannelCapacityRule {
	out := r
	if r.InterruptibleBy != nil {
		out.InterruptibleBy = append([]string(nil), r.InterruptibleBy...)
	}
	return out
}

// DefaultCapacityMatrix returns the standard HelvetiaTel concurrency matrix:
// 1 voice call (non-interruptible), 3 chats (interruptible by voice),
// or 5 emails (interruptible by voice and chat).
func DefaultCapacityMatrix() CapacityMatrix {
	return CapacityMatrix{
		Voice: ChannelCapacityRule{
			MaxConcurrent:    1,
			Interruptible:    false,
			InterruptibleBy:  []string{},
			ReserveForUrgent: 0,
		},
		Chat: ChannelCapacityRule{
			MaxConcurrent:    3,
			Interruptible:    true,
			InterruptibleBy:  []string{"voice"},
			ReserveForUrgent: 0,
		},
		Email: ChannelCapacityRule{
			MaxConcurrent:    5,
			Interruptible:    true,
			InterruptibleBy:  []string{"voice", "chat"},
			ReserveForUrgent: 1,
		},
	}
}
