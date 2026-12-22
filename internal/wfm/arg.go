package wfm

import "fmt"

// Limits of the Swiss labour law (Arbeitsgesetz, ArG) and its ordinance as
// the audit applies them.
const (
	// minDailyRestMin is the daily rest between two shifts (ArG art. 15a).
	minDailyRestMin = 11 * 60
	// maxWeeklyHours is the weekly cap this employer works to. It lies
	// below the legal maximum of 45 hours (ArG art. 9).
	maxWeeklyHours = 42.0
	// hoursTolerance absorbs rounding when minutes are turned into hours.
	hoursTolerance = 0.01
)

// requiredBreakMin returns the break a shift of the given length needs
// (ArG art. 15): a quarter of an hour for more than five and a half hours,
// half an hour for more than seven and an hour for more than nine.
func requiredBreakMin(shiftMin int) int {
	switch {
	case shiftMin > 9*60:
		return 60
	case shiftMin > 7*60:
		return 30
	case shiftMin > 5*60+30:
		return 15
	default:
		return 0
	}
}

// AuditArG checks a week against four rules of the Swiss labour law:
//
//   - min_daily_rest_11h: at least 11 hours lie between the end of a shift
//     and the start of the next one, including the shift before the week.
//   - max_weekly_hours_42h: the paid hours of the week stay within 42
//     hours and within the hours of the work plan.
//   - mandatory_breaks: a shift of more than 5.5, 7 or 9 hours has breaks
//     of at least 15, 30 or 60 minutes.
//   - saturday_rotation: only agents in the Saturday rotation work on a
//     Saturday, at most one Saturday per rotation, and the week with the
//     Saturday stays within the weekly cap.
//
// Days on which an agent is sick or on vacation are not working days: they
// need no break and do not count for the daily rest.
func AuditArG(w WeekSchedule) ArGReport {
	rules := []ArGRuleResult{
		{Rule: RuleDailyRest, Description: "At least 11 hours of rest between two shifts"},
		{Rule: RuleWeeklyHours, Description: "Paid hours within 42 hours a week and within the work plan"},
		{Rule: RuleMandatoryBreaks, Description: "Breaks of 15, 30 or 60 minutes for shifts over 5.5, 7 or 9 hours"},
		{Rule: RuleSaturday, Description: "Saturday duty at most once per rotation and within the weekly cap"},
	}
	report := ArGReport{WeekOffset: w.WeekOffset, Violations: []ArGViolation{}}
	check := func(rule int, ok bool, a *AgentWeek, day, format string, args ...any) {
		rules[rule].Checked++
		if ok {
			return
		}
		rules[rule].Violations++
		report.Violations = append(report.Violations, ArGViolation{
			Rule: rules[rule].Rule, AgentID: a.AgentID, AgentName: a.Name, Day: day, Detail: fmt.Sprintf(format, args...),
		})
	}
	for i := range w.Agents {
		a := &w.Agents[i]
		if len(a.Shifts) == 0 {
			continue
		}
		prevEnd, prevDay := 0, ""
		for _, sh := range a.Shifts {
			if !sh.Worked() {
				continue
			}
			d := dayIndex(sh.Day)
			start := d*minutesDay + sh.StartMin
			if prevDay == "" {
				check(0, a.RestBeforeWeekMin >= minDailyRestMin, a, sh.Day,
					"only %.1f h of rest after the last shift of the week before", float64(a.RestBeforeWeekMin)/60)
			} else {
				check(0, start-prevEnd >= minDailyRestMin, a, sh.Day,
					"only %.1f h of rest after the shift on %s", float64(start-prevEnd)/60, prevDay)
			}
			prevEnd, prevDay = d*minutesDay+sh.EndMin, sh.Day

			var breaks int
			for _, act := range sh.Activities {
				if act.Kind == ActivityBreak || act.Kind == ActivityLunch {
					breaks += act.EndMin - act.StartMin
				}
			}
			need := requiredBreakMin(sh.EndMin - sh.StartMin)
			check(2, breaks >= need, a, sh.Day,
				"shift of %.2f h has %d min of breaks, %d min are required", float64(sh.EndMin-sh.StartMin)/60, breaks, need)
		}

		hours := float64(a.PaidMin) / 60
		limit := min(maxWeeklyHours, float64(a.ContractMin)/60)
		check(1, hours <= limit+hoursTolerance, a, "", "%.2f paid hours exceed the cap of %.2f h", hours, limit)

		for _, sh := range a.Shifts {
			if sh.Day != Days[saturday] {
				continue
			}
			switch {
			case !a.SaturdayAllowed:
				check(3, false, a, sh.Day, "works on Saturday without being in the Saturday rotation")
			case a.PriorSaturdays > 0:
				check(3, false, a, sh.Day, "works on Saturday although %d of the Saturdays before were worked too", a.PriorSaturdays)
			default:
				check(3, hours <= maxWeeklyHours+hoursTolerance, a, sh.Day,
					"week with Saturday duty has %.2f paid hours, more than %.0f h", hours, maxWeeklyHours)
			}
		}
	}
	for _, r := range rules {
		report.Checked += r.Checked
	}
	report.Rules = rules
	report.Compliant = len(report.Violations) == 0
	return report
}
