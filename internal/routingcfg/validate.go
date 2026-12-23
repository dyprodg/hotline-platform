package routingcfg

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

var validRoutingMethods = map[api.RoutingMethod]bool{
	api.MethodAllSkillsMatching: true,
	api.MethodBestAvailable:     true,
	api.MethodRingRouting:       true,
	api.MethodPredictive:        true,
	api.MethodPreferredAgent:    true,
}

var validChannels = map[api.Channel]bool{
	api.ChannelVoice:  true,
	api.ChannelChat:   true,
	api.ChannelMail:   true,
	api.ChannelPortal: true,
}

var validCapacityChannels = map[string]bool{
	"voice": true,
	"chat":  true,
	"email": true,
}

// Validate performs strict validation on cfg and returns ValidationErrors if any
// rule is violated. Checks include:
//   - unique, non-empty IDs across all entity collections
//   - valid references for skills, languages, wrap-up codes, schedule groups,
//     emergency groups, and queue overflow targets (no self-overflow)
//   - non-negative SLA / ACW / aging targets and SLA percentage in [0, 100]
//   - Ring-Routing thresholds strictly increasing, contiguous ring numbers from 1,
//     proficiency in [0, 5], and known skill references
//   - valid timezones, cantons, holiday dates, and non-overlapping schedule windows
//   - positive capacity limits and valid interruption targets
func Validate(cfg Config) error {
	var errs ValidationErrors
	add := func(field, format string, args ...any) {
		errs = append(errs, ValidationError{
			Field:   field,
			Message: fmt.Sprintf(format, args...),
		})
	}

	// 1. Skills.
	skills := make(map[string]bool, len(cfg.Skills))
	for i, s := range cfg.Skills {
		id := strings.TrimSpace(s.ID)
		if id == "" {
			add(fmt.Sprintf("skills[%d].id", i), "must not be empty")
			continue
		}
		if skills[id] {
			add(fmt.Sprintf("skills[%d].id", i), "duplicate skill %q", id)
			continue
		}
		if strings.TrimSpace(s.Name) == "" {
			add(fmt.Sprintf("skills[%d].name", i), "must not be empty")
		}
		skills[id] = true
	}

	// 2. Languages.
	langs := make(map[string]bool, len(cfg.Languages))
	for i, l := range cfg.Languages {
		code := strings.TrimSpace(l.Code)
		if code == "" {
			add(fmt.Sprintf("languages[%d].code", i), "must not be empty")
			continue
		}
		if langs[code] {
			add(fmt.Sprintf("languages[%d].code", i), "duplicate language %q", code)
			continue
		}
		if strings.TrimSpace(l.Name) == "" {
			add(fmt.Sprintf("languages[%d].name", i), "must not be empty")
		}
		langs[code] = true
	}

	// 3. Wrap-up codes.
	wrapUps := make(map[string]bool, len(cfg.WrapUpCodes))
	for i, w := range cfg.WrapUpCodes {
		id := strings.TrimSpace(w.ID)
		if id == "" {
			add(fmt.Sprintf("wrap_up_codes[%d].id", i), "must not be empty")
			continue
		}
		if wrapUps[id] {
			add(fmt.Sprintf("wrap_up_codes[%d].id", i), "duplicate wrap-up code %q", id)
			continue
		}
		if strings.TrimSpace(w.Name) == "" {
			add(fmt.Sprintf("wrap_up_codes[%d].name", i), "must not be empty")
		}
		wrapUps[id] = true
	}

	// 4. Schedule groups (collect IDs first, validate windows/holidays).
	schedGroups := make(map[string]bool, len(cfg.ScheduleGroups))
	for i, sg := range cfg.ScheduleGroups {
		prefix := fmt.Sprintf("schedule_groups[%d]", i)
		id := strings.TrimSpace(sg.ID)
		if id == "" {
			add(prefix+".id", "must not be empty")
			continue
		}
		if schedGroups[id] {
			add(prefix+".id", "duplicate schedule group %q", id)
			continue
		}
		schedGroups[id] = true

		if strings.TrimSpace(sg.Name) == "" {
			add(prefix+".name", "must not be empty")
		}
		if strings.TrimSpace(sg.Timezone) == "" {
			add(prefix+".timezone", "must not be empty")
		} else if _, err := time.LoadLocation(sg.Timezone); err != nil {
			add(prefix+".timezone", "invalid timezone %q: %v", sg.Timezone, err)
		}
		for j, c := range sg.Cantons {
			if !IsValidCanton(c) {
				add(fmt.Sprintf("%s.cantons[%d]", prefix, j), "unknown Swiss canton %q", c)
			}
		}
		for j, h := range sg.CustomHolidays {
			hp := fmt.Sprintf("%s.custom_holidays[%d]", prefix, j)
			if _, err := time.Parse("2006-01-02", h.Date); err != nil {
				add(hp+".date", "invalid date %q (expected YYYY-MM-DD)", h.Date)
			}
			if h.Canton != "" && !IsValidCanton(h.Canton) {
				add(hp+".canton", "unknown Swiss canton %q", h.Canton)
			}
			if strings.TrimSpace(h.Name) == "" {
				add(hp+".name", "must not be empty")
			}
		}
		validateScheduleWindows(prefix, sg.BusinessHours, add)
	}

	// 5. Emergency groups (collect IDs first; validate queue refs after queue IDs are collected).
	emgGroups := make(map[string]bool, len(cfg.EmergencyGroups))
	for i, eg := range cfg.EmergencyGroups {
		prefix := fmt.Sprintf("emergency_groups[%d]", i)
		id := strings.TrimSpace(eg.ID)
		if id == "" {
			add(prefix+".id", "must not be empty")
			continue
		}
		if emgGroups[id] {
			add(prefix+".id", "duplicate emergency group %q", id)
			continue
		}
		emgGroups[id] = true
		if strings.TrimSpace(eg.Name) == "" {
			add(prefix+".name", "must not be empty")
		}
		if eg.Scope != "global" && eg.Scope != "queue" {
			add(prefix+".scope", "must be \"global\" or \"queue\", got %q", eg.Scope)
		}
	}

	// 6. Queue IDs first so overflow and emergency refs can be validated.
	queueIDs := make(map[string]bool, len(cfg.Queues))
	for i, q := range cfg.Queues {
		prefix := fmt.Sprintf("queues[%d]", i)
		id := strings.TrimSpace(q.ID)
		if id == "" {
			add(prefix+".id", "must not be empty")
			continue
		}
		if queueIDs[id] {
			add(prefix+".id", "duplicate queue %q", id)
			continue
		}
		queueIDs[id] = true
	}

	// 7. Full queue validation.
	for i, q := range cfg.Queues {
		prefix := fmt.Sprintf("queues[%d]", i)
		if strings.TrimSpace(q.Name) == "" {
			add(prefix+".name", "must not be empty")
		}
		if !validChannels[q.Channel] {
			add(prefix+".channel", "unsupported channel %q", q.Channel)
		}
		if !validRoutingMethods[q.Method] {
			add(prefix+".method", "unsupported routing method %q", q.Method)
		}
		if q.SLTargetPct < 0 || q.SLTargetPct > 100 {
			add(prefix+".sl_target_pct", "must be between 0 and 100, got %.2f", q.SLTargetPct)
		}
		if q.SLTargetSec < 0 {
			add(prefix+".sl_target_sec", "must not be negative, got %d", q.SLTargetSec)
		}
		if q.ACWSec < 0 {
			add(prefix+".acw_sec", "must not be negative, got %d", q.ACWSec)
		}
		if q.Aging.EverySec < 0 {
			add(prefix+".aging.every_sec", "must not be negative, got %d", q.Aging.EverySec)
		}
		if q.Aging.Step < 0 {
			add(prefix+".aging.step", "must not be negative, got %d", q.Aging.Step)
		}
		if q.Aging.Max < 0 {
			add(prefix+".aging.max", "must not be negative, got %d", q.Aging.Max)
		}
		for j, s := range q.RequiredSkills {
			if !skills[s] {
				add(fmt.Sprintf("%s.required_skills[%d]", prefix, j), "unknown skill %q", s)
			}
		}
		for j, l := range q.Languages {
			if !langs[l] {
				add(fmt.Sprintf("%s.languages[%d]", prefix, j), "unknown language %q", l)
			}
		}
		for j, w := range q.WrapUpCodes {
			if !wrapUps[w] {
				add(fmt.Sprintf("%s.wrap_up_codes[%d]", prefix, j), "unknown wrap-up code %q", w)
			}
		}
		if q.ScheduleGroup != "" && !schedGroups[q.ScheduleGroup] {
			add(prefix+".schedule_group", "unknown schedule group %q", q.ScheduleGroup)
		}
		if q.EmergencyGroup != "" && !emgGroups[q.EmergencyGroup] {
			add(prefix+".emergency_group", "unknown emergency group %q", q.EmergencyGroup)
		}
		if q.OverflowVQ != "" {
			if q.OverflowVQ == q.ID {
				add(prefix+".overflow_vq", "queue %q cannot overflow to itself", q.ID)
			} else if !queueIDs[q.OverflowVQ] {
				add(prefix+".overflow_vq", "unknown overflow queue %q", q.OverflowVQ)
			}
		}

		// Ring-Routing checks.
		if q.Method == api.MethodRingRouting && len(q.Rings) == 0 {
			add(prefix+".rings", "ring_routing requires at least one ring rule")
		}
		if len(q.Rings) > 6 {
			add(prefix+".rings", "at most 6 rings are supported, got %d", len(q.Rings))
		}
		prevThreshold := -1
		for j, r := range q.Rings {
			rp := fmt.Sprintf("%s.rings[%d]", prefix, j)
			expectedRing := j + 1
			if r.Ring != expectedRing {
				add(rp+".ring", "expected ring number %d, got %d", expectedRing, r.Ring)
			}
			if r.WaitThresholdSec < 0 {
				add(rp+".wait_threshold_sec", "must not be negative, got %d", r.WaitThresholdSec)
			}
			if j == 0 && r.WaitThresholdSec != 0 {
				add(rp+".wait_threshold_sec", "ring 1 must start at threshold 0, got %d", r.WaitThresholdSec)
			}
			if j > 0 && r.WaitThresholdSec <= prevThreshold {
				add(rp+".wait_threshold_sec", "threshold %d must be greater than previous ring threshold %d", r.WaitThresholdSec, prevThreshold)
			}
			prevThreshold = r.WaitThresholdSec
			if r.MinProficiency < 0 || r.MinProficiency > 5 {
				add(rp+".min_proficiency", "must be between 0 and 5, got %d", r.MinProficiency)
			}
			for k, s := range r.RequiredSkills {
				if !skills[s] {
					add(fmt.Sprintf("%s.required_skills[%d]", rp, k), "unknown skill %q", s)
				}
			}
			for k, s := range r.RelaxSkills {
				if !skills[s] {
					add(fmt.Sprintf("%s.relax_skills[%d]", rp, k), "unknown skill %q", s)
				}
			}
		}
	}

	// 8. Validate emergency group queue references and schedule group emergency references.
	for i, sg := range cfg.ScheduleGroups {
		if sg.EmergencyGroup != "" && !emgGroups[sg.EmergencyGroup] {
			add(fmt.Sprintf("schedule_groups[%d].emergency_group", i), "unknown emergency group %q", sg.EmergencyGroup)
		}
	}
	for i, eg := range cfg.EmergencyGroups {
		prefix := fmt.Sprintf("emergency_groups[%d]", i)
		if eg.Scope == "queue" && len(eg.QueueIDs) == 0 {
			add(prefix+".queue_ids", "queue-scoped emergency group must reference at least one queue")
		}
		for j, qid := range eg.QueueIDs {
			if !queueIDs[qid] {
				add(fmt.Sprintf("%s.queue_ids[%d]", prefix, j), "unknown queue %q", qid)
			}
		}
	}

	// 9. Capacity matrix validation.
	validateCapacityRule("capacity.voice", cfg.Capacity.Voice, add)
	validateCapacityRule("capacity.chat", cfg.Capacity.Chat, add)
	validateCapacityRule("capacity.email", cfg.Capacity.Email, add)

	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateCapacityRule(prefix string, r ChannelCapacityRule, add func(string, string, ...any)) {
	if r.MaxConcurrent <= 0 {
		add(prefix+".max_concurrent", "must be positive, got %d", r.MaxConcurrent)
	}
	if r.ReserveForUrgent < 0 {
		add(prefix+".reserve_for_urgent", "must not be negative, got %d", r.ReserveForUrgent)
	}
	if r.ReserveForUrgent > r.MaxConcurrent {
		add(prefix+".reserve_for_urgent", "cannot exceed max_concurrent (%d > %d)", r.ReserveForUrgent, r.MaxConcurrent)
	}
	for i, ch := range r.InterruptibleBy {
		if !validCapacityChannels[ch] {
			add(fmt.Sprintf("%s.interruptible_by[%d]", prefix, i), "unknown channel %q", ch)
		}
		if !r.Interruptible {
			add(fmt.Sprintf("%s.interruptible_by[%d]", prefix, i), "cannot specify interruptible_by when interruptible is false")
		}
	}
}

func validateScheduleWindows(prefix string, windows []BusinessHoursWindow, add func(string, string, ...any)) {
	type parsedWindow struct {
		idx   int
		start int
		end   int
	}
	byDay := make(map[time.Weekday][]parsedWindow)
	for i, w := range windows {
		wp := fmt.Sprintf("%s.business_hours[%d]", prefix, i)
		if w.Weekday < time.Sunday || w.Weekday > time.Saturday {
			add(wp+".weekday", "invalid weekday %d", w.Weekday)
			continue
		}
		startMin, okStart := parseClockMinutes(w.Start, false)
		if !okStart {
			add(wp+".start", "invalid time %q (expected HH:MM)", w.Start)
		}
		endMin, okEnd := parseClockMinutes(w.End, true)
		if !okEnd {
			add(wp+".end", "invalid time %q (expected HH:MM or 24:00)", w.End)
		}
		if !okStart || !okEnd {
			continue
		}
		if endMin <= startMin {
			add(wp, "window end %q must be after start %q", w.End, w.Start)
			continue
		}
		byDay[w.Weekday] = append(byDay[w.Weekday], parsedWindow{
			idx:   i,
			start: startMin,
			end:   endMin,
		})
	}

	for day, list := range byDay {
		sort.Slice(list, func(i, j int) bool {
			if list[i].start != list[j].start {
				return list[i].start < list[j].start
			}
			return list[i].end < list[j].end
		})
		for i := 1; i < len(list); i++ {
			if list[i].start < list[i-1].end {
				add(
					fmt.Sprintf("%s.business_hours[%d]", prefix, list[i].idx),
					"overlapping schedule window on %s", day.String(),
				)
			}
		}
	}
}

func parseClockMinutes(s string, allow2400 bool) (int, bool) {
	if allow2400 && s == "24:00" {
		return 24 * 60, true
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, false
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, false
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}
