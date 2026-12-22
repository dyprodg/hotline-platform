package wfm

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// testWeeks covers the four weeks the store plans plus weeks outside them,
// so the rotations are also exercised before week 0 and beyond a full cycle.
var testWeeks = []int{0, 1, 2, 3, -1, 4, 5, 6}

func agentWeek(t *testing.T, w WeekSchedule, id string) AgentWeek {
	t.Helper()
	for _, a := range w.Agents {
		if a.AgentID == id {
			return a
		}
	}
	t.Fatalf("agent %s is not in the schedule", id)
	return AgentWeek{}
}

func shiftOn(a AgentWeek, day string) (Shift, bool) {
	for _, s := range a.Shifts {
		if s.Day == day {
			return s, true
		}
	}
	return Shift{}, false
}

func activities(s Shift, kind ActivityKind) []Activity {
	return filter(s.Activities, func(a Activity) bool { return a.Kind == kind })
}

func interval(t *testing.T, w WeekSchedule, pg, day, at string) IntervalStaffing {
	t.Helper()
	for _, iv := range w.Intervals {
		if iv.PlanningGroupID == pg && iv.Day == day && iv.Time == at {
			return iv
		}
	}
	t.Fatalf("no interval for %s %s %s", pg, day, at)
	return IntervalStaffing{}
}

func TestEveryGeneratedWeekIsCompleteAndArGCompliant(t *testing.T) {
	for _, week := range testWeeks {
		w := GenerateSchedule(week)
		if w.WeekOffset != week || !w.Optimized || !slices.Equal(w.Days, Days) || w.IntervalMin != 15 {
			t.Errorf("week %d: header %d %v %v %d", week, w.WeekOffset, w.Optimized, w.Days, w.IntervalMin)
		}
		if len(w.Agents) != 56 {
			t.Errorf("week %d: %d agents scheduled, want 56", week, len(w.Agents))
		}
		if len(w.Intervals) != 4*260 {
			t.Errorf("week %d: %d intervals, want 4 planning groups x 260", week, len(w.Intervals))
		}
		perDay := map[string]int{}
		for _, iv := range w.Intervals {
			perDay[iv.PlanningGroupID+"/"+iv.Day]++
		}
		for key, n := range perDay {
			want := 48
			if strings.HasSuffix(key, "/saturday") {
				want = 20
			}
			if n != want {
				t.Errorf("week %d: %s has %d intervals, want %d", week, key, n, want)
			}
		}
		if !w.ArG.Compliant || len(w.ArG.Violations) != 0 || w.Summary.ArGViolations != 0 {
			t.Errorf("week %d: ArG violations: %+v", week, w.ArG.Violations)
		}
		if len(w.ArG.Rules) != 4 || w.ArG.Checked < 500 {
			t.Errorf("week %d: audit ran %d checks over %d rules", week, w.ArG.Checked, len(w.ArG.Rules))
		}
		for _, r := range w.ArG.Rules {
			if r.Checked == 0 || r.Violations != 0 {
				t.Errorf("week %d: rule %s checked %d times with %d violations", week, r.Rule, r.Checked, r.Violations)
			}
		}
	}
}

func TestRotationsFollowTheWeek(t *testing.T) {
	want := map[string][]string{
		// Three-week rotation, offset 0, 1 and 2.
		"zh-tech-01": {"07:00-16:00 early", "08:30-17:30 mid", "10:00-19:00 late", "07:00-16:00 early"},
		"zh-tech-02": {"08:30-17:30 mid", "10:00-19:00 late", "07:00-16:00 early", "08:30-17:30 mid"},
		"zh-tech-03": {"10:00-19:00 late", "07:00-16:00 early", "08:30-17:30 mid", "10:00-19:00 late"},
		// Two-week rotation, offset 0 and 1.
		"ls-romandie-01": {"07:30-16:30 early", "09:30-18:30 late", "07:30-16:30 early", "09:30-18:30 late"},
		"ls-romandie-02": {"09:30-18:30 late", "07:30-16:30 early", "09:30-18:30 late", "07:30-16:30 early"},
		// Fixed plans.
		"ch-vip-l2-01": {"08:00-17:00 day", "08:00-17:00 day", "08:00-17:00 day", "08:00-17:00 day"},
		"zh-tech-11":   {"08:00-13:00 morning", "08:00-13:00 morning", "08:00-13:00 morning", "08:00-13:00 morning"},
	}
	for week := 0; week <= MaxWeekOffset; week++ {
		w := GenerateSchedule(week)
		for id, shifts := range want {
			a := agentWeek(t, w, id)
			// Monday is never a compensation day in these weeks for the
			// agents above unless they have Saturday duty; take a regular day.
			var regular Shift
			for _, s := range a.Shifts {
				if s.Kind == ShiftRegular {
					regular = s
					break
				}
			}
			if got := regular.Start + "-" + regular.End + " " + a.RotationLabel; got != shifts[week] {
				t.Errorf("week %d: %s works %s, want %s", week, id, got, shifts[week])
			}
		}
	}
}

func TestWeeklyHoursStayWithinTheWorkPlan(t *testing.T) {
	m := DefaultModel()
	for _, week := range testWeeks {
		w := GenerateSchedule(week)
		for _, a := range w.Agents {
			plan := m.WorkPlans[m.planIndex(a.WorkPlanID)]
			_, saturday := shiftOn(a, "saturday")
			var want float64
			switch {
			case a.WorkPlanID == WPParttime60:
				want = 25
			case saturday:
				want = 42 // four full days, a half day and the Saturday
			default:
				want = 41.25
			}
			if a.PaidHours != want || a.PaidMin != int(want*60) {
				t.Errorf("week %d: %s has %.2f paid hours, want %.2f", week, a.AgentID, a.PaidHours, want)
			}
			if a.PaidHours > plan.WeeklyHours+0.01 || a.PaidHours > 42.01 {
				t.Errorf("week %d: %s works %.2f h, above the plan (%.1f h) or 42 h", week, a.AgentID, a.PaidHours, plan.WeeklyHours)
			}
		}
	}
}

func TestSaturdayDutyRotatesOneInThree(t *testing.T) {
	m := DefaultModel()
	worked := map[string][]int{}
	for week := 0; week < 6; week++ {
		w := GenerateSchedule(week)
		var onDuty int
		for _, a := range w.Agents {
			sat, ok := shiftOn(a, "saturday")
			if !ok {
				continue
			}
			onDuty++
			worked[a.AgentID] = append(worked[a.AgentID], week)
			agent := m.Agents[m.agentIndex(a.AgentID)]
			if !agent.SaturdayTurnus || a.WorkPlanID != WPFulltimeRotation3W || !a.SaturdayAllowed || a.PriorSaturdays != 0 {
				t.Errorf("week %d: %s works on Saturday outside the rotation", week, a.AgentID)
			}
			if sat.Kind != ShiftSaturday || sat.Start != "08:00" || sat.End != "13:00" || sat.PaidMin != 300 {
				t.Errorf("week %d: %s has Saturday shift %+v", week, a.AgentID, sat)
			}
			// The Saturday is made up for by exactly one half day of four hours.
			half := filter(a.Shifts, func(s Shift) bool { return s.Kind == ShiftHalfDay })
			if len(half) != 1 || half[0].EndMin-half[0].StartMin != 240 || half[0].Day == "saturday" {
				t.Errorf("week %d: %s has compensation shifts %+v", week, a.AgentID, half)
			}
			if len(a.Shifts) != 6 {
				t.Errorf("week %d: %s works %d days in a Saturday week, want 6", week, a.AgentID, len(a.Shifts))
			}
		}
		if onDuty < 8 || onDuty > 12 {
			t.Errorf("week %d: %d agents on Saturday duty, want about a third of the rotation", week, onDuty)
		}
		// Agents without Saturday duty have no half day.
		for _, a := range w.Agents {
			if _, ok := shiftOn(a, "saturday"); !ok && slices.ContainsFunc(a.Shifts, func(s Shift) bool { return s.Kind != ShiftRegular }) {
				t.Errorf("week %d: %s has a special shift without Saturday duty", week, a.AgentID)
			}
		}
	}
	var inRotation int
	for _, a := range m.Agents {
		if !a.SaturdayTurnus {
			if len(worked[a.ID]) != 0 {
				t.Errorf("%s is not in the rotation but worked Saturdays %v", a.ID, worked[a.ID])
			}
			continue
		}
		inRotation++
		weeks := worked[a.ID]
		if len(weeks) != 2 || weeks[1]-weeks[0] != 3 {
			t.Errorf("%s worked the Saturdays of weeks %v, want exactly one in three", a.ID, weeks)
		}
	}
	if inRotation != 27 {
		t.Errorf("%d agents in the Saturday rotation, want 27", inRotation)
	}
}

func TestShiftsAreTiledWithBreaksLunchAndWrittenBlocks(t *testing.T) {
	for _, week := range testWeeks[:4] {
		w := GenerateSchedule(week)
		for _, a := range w.Agents {
			for _, s := range a.Shifts {
				where := a.AgentID + " " + s.Day
				// Activities tile the shift without gap or overlap.
				at := s.StartMin
				for _, act := range s.Activities {
					if act.StartMin != at || act.EndMin <= act.StartMin || act.Start != clock(act.StartMin) || act.End != clock(act.EndMin) {
						t.Fatalf("week %d: %s: activity %+v does not continue at %s", week, where, act, clock(at))
					}
					if act.Paid != (act.Kind != ActivityLunch) {
						t.Errorf("week %d: %s: only the lunch is unpaid: %+v", week, where, act)
					}
					at = act.EndMin
				}
				if at != s.EndMin {
					t.Fatalf("week %d: %s: activities end at %s, shift at %s", week, where, clock(at), s.End)
				}
				lunch, breaks, written := activities(s, ActivityLunch), activities(s, ActivityBreak), activities(s, ActivityWritten)
				full := s.EndMin-s.StartMin > 6*60
				if full {
					if len(lunch) != 1 || lunch[0].EndMin-lunch[0].StartMin != 45 || lunch[0].StartMin < 11*60+30 || lunch[0].EndMin > 13*60+45 {
						t.Errorf("week %d: %s: lunch %+v is not 45 minutes between 11:30 and 13:45", week, where, lunch)
					}
					if len(breaks) != 2 || breaks[0].EndMin > lunch[0].StartMin || breaks[1].StartMin < lunch[0].EndMin {
						t.Errorf("week %d: %s: want one break before and one after lunch, got %+v", week, where, breaks)
					}
					if s.PaidMin != s.EndMin-s.StartMin-45 {
						t.Errorf("week %d: %s: paid minutes %d", week, where, s.PaidMin)
					}
				} else if len(lunch) != 0 || len(breaks) != 1 || s.PaidMin != s.EndMin-s.StartMin {
					t.Errorf("week %d: %s: a short shift has one paid break and no lunch, got %+v", week, where, s.Activities)
				}
				for _, b := range breaks {
					if b.EndMin-b.StartMin != 15 || b.StartMin < s.StartMin+30 || b.EndMin > s.EndMin-15 {
						t.Errorf("week %d: %s: break %+v is not 15 minutes away from the ends of the shift", week, where, b)
					}
				}
				wantWritten := 0
				if a.WorkPlanID == WPOmniRotation2W {
					wantWritten = 1
				}
				if len(written) != wantWritten || wantWritten == 1 && written[0].EndMin-written[0].StartMin != 90 {
					t.Errorf("week %d: %s: written blocks %+v, want %d of 90 minutes", week, where, written, wantWritten)
				}
			}
		}
	}
}

func TestLunchesAreStaggered(t *testing.T) {
	w := GenerateSchedule(0)
	for _, day := range Days[:5] {
		starts := map[int]int{}
		var total int
		for _, a := range w.Agents {
			if s, ok := shiftOn(a, day); ok {
				for _, l := range activities(s, ActivityLunch) {
					starts[l.StartMin]++
					total++
				}
			}
		}
		if len(starts) < 6 {
			t.Errorf("%s: lunches start in %d waves only: %v", day, len(starts), starts)
		}
		for at, n := range starts {
			if at%15 != 0 || n > total/3 {
				t.Errorf("%s: %d of %d lunches start at %s", day, n, total, clock(at))
			}
		}
	}
}

func TestIntervalsMatchTheActivities(t *testing.T) {
	m := DefaultModel()
	m.Incidents[m.incidentIndex(IncidentFluWave)].Active = true
	w := m.Schedule(ScheduleOptions{
		WeekOffset: 1, Optimize: true,
		Absences: []Absence{{AgentID: "zh-tech-01", Day: "monday", Kind: ActivityTraining, Reason: "Fiber course"}},
		Blocks:   []IntradayBlock{{AgentID: "bs-mobile-01", Day: "tuesday", StartMin: 600, EndMin: 720, Kind: ActivityMeeting, Note: "Team meeting"}},
	})
	// Count who is on the queue from the activities alone.
	count := map[string]int{}
	for _, a := range w.Agents {
		for _, s := range a.Shifts {
			for _, act := range s.Activities {
				group := ""
				switch act.Kind {
				case ActivityOnQueue:
					group = a.PlanningGroupID
				case ActivityWritten:
					group = PGWrittenBackoffice
				default:
					continue
				}
				for minute := act.StartMin; minute < act.EndMin; minute += 15 {
					count[group+"/"+s.Day+"/"+clock(minute)]++
				}
			}
		}
	}
	for _, iv := range w.Intervals {
		key := iv.PlanningGroupID + "/" + iv.Day + "/" + iv.Time
		pg := m.PlanningGroups[m.pgIndex(iv.PlanningGroupID)]
		if iv.ScheduledOnQueue != count[key] {
			t.Fatalf("%s: %d scheduled, activities say %d", key, iv.ScheduledOnQueue, count[key])
		}
		if iv.NetDelta != iv.ScheduledOnQueue-iv.RequiredNet || iv.RequiredGross < iv.RequiredNet ||
			iv.RequiredGross != RequiredGrossAgents(iv.RequiredNet, pg.ShrinkagePct) {
			t.Errorf("%s: net %d, gross %d, scheduled %d, delta %d", key, iv.RequiredNet, iv.RequiredGross, iv.ScheduledOnQueue, iv.NetDelta)
		}
		wantStatus := StatusOptimal
		switch {
		case iv.NetDelta < 0:
			wantStatus = StatusUnderstaffed
		case iv.NetDelta > max(1, int(math.Ceil(0.15*float64(iv.RequiredNet)))):
			wantStatus = StatusOverstaffed
		}
		if iv.Status != wantStatus {
			t.Errorf("%s: status %s, want %s", key, iv.Status, wantStatus)
		}
		if iv.PredictedSLPct < 0 || iv.PredictedSLPct > 100 || iv.OccupancyPct < 0 || iv.OccupancyPct > 100 ||
			iv.PredictedASASec < 0 || iv.PredictedASASec > asaCapSec || iv.Offered < 0 {
			t.Errorf("%s: figures out of range: %+v", key, iv)
		}
		// Meeting the net requirement means meeting the service level.
		if iv.Offered > 0 && iv.NetDelta >= 0 && iv.PredictedSLPct < pg.ServiceLevelPct-0.05 {
			t.Errorf("%s: staffed to requirement but predicted service level is %.1f %%", key, iv.PredictedSLPct)
		}
		if iv.Offered > 0 && iv.NetDelta < 0 && iv.PredictedSLPct >= pg.ServiceLevelPct && iv.OccupancyPct <= pg.MaxOccupancyPct {
			t.Errorf("%s: understaffed although service level and occupancy are fine: %+v", key, iv)
		}
	}
}

func TestForecastHasTwoPeaksAndAWeekdayCurve(t *testing.T) {
	w := GenerateSchedule(0)
	for _, pg := range []string{PGTechVoice, PGCommercialOmni, PGRetentionVIP} {
		for _, day := range Days[:5] {
			var morning, afternoon IntervalStaffing
			for _, iv := range w.Intervals {
				if iv.PlanningGroupID != pg || iv.Day != day {
					continue
				}
				if iv.Offered > morning.Offered {
					morning = iv
				}
				if iv.StartMin >= 12*60+30 && iv.Offered > afternoon.Offered {
					afternoon = iv
				}
			}
			noon := interval(t, w, pg, day, "12:15")
			if morning.Time != "09:30" || afternoon.Time != "14:30" {
				t.Errorf("%s %s: peaks at %s and %s, want 09:30 and 14:30", pg, day, morning.Time, afternoon.Time)
			}
			if afternoon.Offered >= morning.Offered || noon.Offered >= afternoon.Offered {
				t.Errorf("%s %s: want morning peak > afternoon peak > lunch dip, got %.1f %.1f %.1f",
					pg, day, morning.Offered, afternoon.Offered, noon.Offered)
			}
		}
	}
	perDay := map[string]float64{}
	for _, f := range w.Forecast {
		perDay[f.VirtualQueueID+"/"+f.Day] = f.Offered
	}
	if len(w.Forecast) != 8*6 {
		t.Errorf("%d forecast rows, want 8 queues x 6 days", len(w.Forecast))
	}
	m := DefaultModel()
	for _, q := range m.VirtualQueues {
		mon, wed, fri, sat := perDay[q.ID+"/monday"], perDay[q.ID+"/wednesday"], perDay[q.ID+"/friday"], perDay[q.ID+"/saturday"]
		if mon <= wed || wed <= fri || sat >= fri/4 {
			t.Errorf("%s: volumes Mon %.0f, Wed %.0f, Fri %.0f, Sat %.0f do not follow the weekday curve", q.ID, mon, wed, fri, sat)
		}
		if math.Abs(mon-q.DailyVolume*1.22) > 0.1 || math.Abs(sat-q.DailyVolume*q.SaturdayFactor) > 0.1 {
			t.Errorf("%s: Monday %.1f and Saturday %.1f do not match the daily volume %.0f", q.ID, mon, sat, q.DailyVolume)
		}
	}
	if perDay[VQWrittenInbox+"/saturday"] != 0 || perDay[VQBusinessVIP+"/saturday"] != 0 || perDay[VQFiberTechDE+"/saturday"] == 0 {
		t.Error("written inbox and VIP desk are closed on Saturday, fiber support is open")
	}
	// The sum of the intervals of a planning group is the sum of its queues.
	var intervals, queues float64
	for _, iv := range w.Intervals {
		if iv.PlanningGroupID == PGCommercialOmni && iv.Day == "tuesday" {
			intervals += iv.Offered
		}
	}
	for _, id := range []string{VQMobileBillingDE, VQFrOmni, VQItOmni} {
		queues += perDay[id+"/tuesday"]
	}
	if math.Abs(intervals-queues) > 0.5 {
		t.Errorf("commercial Tuesday: intervals sum to %.1f, queues to %.1f", intervals, queues)
	}
}

func TestSolverBeatsFixedBreakTimes(t *testing.T) {
	for week := 0; week <= MaxWeekOffset; week++ {
		m := DefaultModel()
		fixed := m.Schedule(ScheduleOptions{WeekOffset: week})
		solved := m.Schedule(ScheduleOptions{WeekOffset: week, Optimize: true})
		if fixed.Optimized || !solved.Optimized {
			t.Fatal("Optimized flag is wrong")
		}
		f, s := fixed.Summary, solved.Summary
		if s.DeficitAgentHours >= f.DeficitAgentHours*0.6 || s.UnderstaffedIntervals >= f.UnderstaffedIntervals ||
			s.PeakDeficit > f.PeakDeficit || s.PredictedSLPct <= f.PredictedSLPct {
			t.Errorf("week %d: solver %.1f deficit hours, %d understaffed, peak %d, SL %.1f; fixed %.1f, %d, %d, %.1f",
				week, s.DeficitAgentHours, s.UnderstaffedIntervals, s.PeakDeficit, s.PredictedSLPct,
				f.DeficitAgentHours, f.UnderstaffedIntervals, f.PeakDeficit, f.PredictedSLPct)
		}
		// Both place the same work: only the timing differs.
		if f.PaidHours != s.PaidHours || f.OnQueueHours != s.OnQueueHours || !fixed.ArG.Compliant {
			t.Errorf("week %d: fixed and solved schedule differ in hours or the fixed one breaks the ArG", week)
		}
		// A healthy baseline: most intervals are covered.
		if s.UnderstaffedIntervals > s.Intervals/5 || s.PredictedSLPct < 85 || s.PeakDeficit > 6 {
			t.Errorf("week %d: baseline looks unhealthy: %+v", week, s)
		}
	}
}

func TestSummaryAddsUp(t *testing.T) {
	w := GenerateSchedule(2)
	s := w.Summary
	if s.Intervals != 1040 || s.UnderstaffedIntervals+s.OptimalIntervals+s.OverstaffedIntervals != s.Intervals {
		t.Errorf("interval counts do not add up: %+v", s)
	}
	if len(s.PlanningGroups) != 4 || s.AgentsScheduled != 56 || s.AgentsAbsent != 0 || len(s.ActiveIncidents) != 0 {
		t.Errorf("summary header: %+v", s)
	}
	var offered, deficit float64
	var under, peak int
	for _, g := range s.PlanningGroups {
		if g.Intervals != 260 {
			t.Errorf("%s has %d intervals", g.PlanningGroupID, g.Intervals)
		}
		offered += g.Offered
		deficit += g.DeficitAgentHours
		under += g.UnderstaffedIntervals
		peak = max(peak, g.PeakDeficit)
	}
	if math.Abs(offered-s.Offered) > 0.5 || deficit != s.DeficitAgentHours || under != s.UnderstaffedIntervals || peak != s.PeakDeficit {
		t.Errorf("planning groups do not add up to the total: %+v", s)
	}
	if s.PeakDeficit > 0 && !strings.HasPrefix(s.PeakDeficitAt, "PG_") {
		t.Errorf("peak deficit is not located: %q", s.PeakDeficitAt)
	}
	var paid float64
	for _, a := range w.Agents {
		paid += a.PaidHours
	}
	if math.Abs(paid-s.PaidHours) > 0.1 || s.OnQueueHours >= s.PaidHours || s.ShrinkagePct <= 0 || s.ShrinkagePct > 15 {
		t.Errorf("hours: paid %.1f (agents %.1f), on queue %.1f, shrinkage %.1f", s.PaidHours, paid, s.OnQueueHours, s.ShrinkagePct)
	}
}

func TestIncidentsRaiseTheForecast(t *testing.T) {
	base := GenerateSchedule(0)
	m := DefaultModel()
	m.Incidents[m.incidentIndex(IncidentFiberOutageLugano)].Active = true
	m.Incidents[m.incidentIndex(IncidentVIPOutage)].Active = true
	w := m.Schedule(ScheduleOptions{WeekOffset: 0, Optimize: true})
	ratio := func(pg, day, at string) float64 {
		return interval(t, w, pg, day, at).Offered / interval(t, base, pg, day, at).Offered
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.02 }
	// Lugano: +350 % on technical voice for the whole Tuesday.
	for _, at := range []string{"07:00", "09:30", "14:30", "18:45"} {
		if r := ratio(PGTechVoice, "tuesday", at); !near(r, 4.5) {
			t.Errorf("tech voice Tuesday %s: volume x%.2f, want x4.5", at, r)
		}
	}
	if r := ratio(PGTechVoice, "monday", "09:30"); !near(r, 1) {
		t.Errorf("tech voice Monday must be unchanged, got x%.2f", r)
	}
	// +180 % on the Italian queue only, not on the rest of its planning group.
	volume := func(s WeekSchedule, vq, day string) float64 {
		for _, f := range s.Forecast {
			if f.VirtualQueueID == vq && f.Day == day {
				return f.Offered
			}
		}
		return 0
	}
	if r := volume(w, VQItOmni, "tuesday") / volume(base, VQItOmni, "tuesday"); !near(r, 2.8) {
		t.Errorf("Italian queue Tuesday: volume x%.2f, want x2.8", r)
	}
	if volume(w, VQFrOmni, "tuesday") != volume(base, VQFrOmni, "tuesday") {
		t.Error("the French queue must not be hit by the Lugano outage")
	}
	// Enterprise incident: Wednesday 08:00 to 14:00 only; on technical
	// voice it adds +200 %.
	for at, want := range map[string]float64{"07:45": 1, "08:00": 3, "13:45": 3, "14:00": 1} {
		if r := ratio(PGTechVoice, "wednesday", at); !near(r, want) {
			t.Errorf("tech voice Wednesday %s: volume x%.2f, want x%.0f", at, r, want)
		}
	}
	if r := ratio(PGRetentionVIP, "wednesday", "10:00"); !near(r, 4) {
		t.Errorf("retention and VIP Wednesday 10:00: volume x%.2f, want x4", r)
	}
	// More volume needs more agents and shows up as a deficit.
	if got, was := interval(t, w, PGTechVoice, "tuesday", "09:30"), interval(t, base, PGTechVoice, "tuesday", "09:30"); got.RequiredNet < 3*was.RequiredNet || got.Status != StatusUnderstaffed {
		t.Errorf("outage Tuesday 09:30: required %d (before %d), status %s", got.RequiredNet, was.RequiredNet, got.Status)
	}
	if w.Summary.DeficitAgentHours < base.Summary.DeficitAgentHours+200 || w.Summary.PredictedSLPct >= base.Summary.PredictedSLPct {
		t.Errorf("incidents should hurt: %+v", w.Summary)
	}
	if !slices.Equal(w.Summary.ActiveIncidents, []string{IncidentFiberOutageLugano, IncidentVIPOutage}) {
		t.Errorf("active incidents = %v", w.Summary.ActiveIncidents)
	}
	// Incidents change the demand, never the law.
	if !w.ArG.Compliant {
		t.Errorf("ArG violations under incidents: %+v", w.ArG.Violations)
	}
	// Two incidents on the same target add up: +350 % and +200 % give x6.5.
	m.Incidents[m.incidentIndex(IncidentVIPOutage)].Days = []string{"tuesday"}
	both := m.Schedule(ScheduleOptions{WeekOffset: 0, Optimize: true})
	if r := interval(t, both, PGTechVoice, "tuesday", "10:00").Offered / interval(t, base, PGTechVoice, "tuesday", "10:00").Offered; !near(r, 6.5) {
		t.Errorf("two incidents on Tuesday 10:00: volume x%.2f, want x6.5", r)
	}
}

func TestFluWaveMarksSixAgentsSick(t *testing.T) {
	m := DefaultModel()
	flu := &m.Incidents[m.incidentIndex(IncidentFluWave)]
	flu.Active = true
	for _, week := range []int{0, 1, 2} {
		w := m.Schedule(ScheduleOptions{WeekOffset: week, Optimize: true})
		if w.Summary.AgentsAbsent != 6 || w.Summary.AgentsScheduled != 50 {
			t.Errorf("week %d: %d absent, %d scheduled, want 6 and 50", week, w.Summary.AgentsAbsent, w.Summary.AgentsScheduled)
		}
		for _, id := range flu.SickAgents {
			a := agentWeek(t, w, id)
			for _, s := range a.Shifts {
				if s.Absence != ActivitySick || len(s.Activities) != 1 || s.Activities[0].Kind != ActivitySick || s.Worked() {
					t.Errorf("week %d: %s %s is not a sick day: %+v", week, id, s.Day, s)
				}
			}
		}
		for _, ab := range w.Absences {
			if ab.Kind != ActivitySick || ab.Source != IncidentFluWave || !slices.Contains(flu.SickAgents, ab.AgentID) {
				t.Errorf("week %d: unexpected absence %+v", week, ab)
			}
		}
		if len(w.Absences) < 30 || !w.ArG.Compliant {
			t.Errorf("week %d: %d sick days, ArG compliant %v", week, len(w.Absences), w.ArG.Compliant)
		}
		healthy := GenerateSchedule(week)
		if w.Summary.OnQueueHours >= healthy.Summary.OnQueueHours-150 || w.Summary.DeficitAgentHours <= healthy.Summary.DeficitAgentHours {
			t.Errorf("week %d: six sick agents should cost coverage: %+v", week, w.Summary)
		}
	}
}

func TestAbsencesAndIntradayBlocks(t *testing.T) {
	m := DefaultModel()
	base := m.Schedule(ScheduleOptions{WeekOffset: 0, Optimize: true})
	lunch := activities(mustShift(t, agentWeek(t, base, "ch-vip-l2-01"), "wednesday"), ActivityLunch)[0]
	w := m.Schedule(ScheduleOptions{
		WeekOffset: 0, Optimize: true,
		Absences: []Absence{
			{AgentID: "zh-tech-13", Day: "Monday", Kind: ActivityTraining, Reason: "XGS-PON course"},
			{AgentID: "zh-tech-14", Day: "tuesday", Kind: ActivityVacation, Reason: "Holiday"},
			{AgentID: "zh-tech-11", Day: "saturday", Kind: ActivitySick}, // no shift: ignored
		},
		Blocks: []IntradayBlock{
			// A meeting right across the lunch: the lunch stays.
			{AgentID: "ch-vip-l2-01", Day: "wednesday", StartMin: lunch.StartMin - 30, EndMin: lunch.EndMin + 30, Kind: ActivityMeeting, Note: "Incident review"},
			// An omni agent is called back to the queue for the whole day.
			{AgentID: "ls-romandie-01", Day: "thursday", StartMin: 0, EndMin: 1440, Kind: ActivityOnQueue},
			// A block on a vacation day is ignored.
			{AgentID: "zh-tech-14", Day: "tuesday", StartMin: 600, EndMin: 660, Kind: ActivityMeeting},
		},
	})
	if !w.ArG.Compliant {
		t.Fatalf("overrides broke the ArG: %+v", w.ArG.Violations)
	}
	training := mustShift(t, agentWeek(t, w, "zh-tech-13"), "monday")
	if training.Absence != ActivityTraining || !training.Worked() || len(activities(training, ActivityOnQueue)) != 0 ||
		len(activities(training, ActivityLunch)) != 1 || len(activities(training, ActivityBreak)) != 2 {
		t.Errorf("training day keeps lunch and breaks and leaves the queue: %+v", training.Activities)
	}
	for _, act := range activities(training, ActivityTraining) {
		if act.Note != "XGS-PON course" {
			t.Errorf("training activity lacks its reason: %+v", act)
		}
	}
	vacation := mustShift(t, agentWeek(t, w, "zh-tech-14"), "tuesday")
	if vacation.Absence != ActivityVacation || vacation.Worked() || len(vacation.Activities) != 1 || vacation.PaidMin != 495 {
		t.Errorf("vacation day: %+v", vacation)
	}
	if len(w.Absences) != 2 || w.Summary.AgentsAbsent != 2 || w.Absences[0].Source != absenceManual {
		t.Errorf("absences: %+v", w.Absences)
	}
	meeting := mustShift(t, agentWeek(t, w, "ch-vip-l2-01"), "wednesday")
	if got := activities(meeting, ActivityLunch); len(got) != 1 || got[0] != lunch {
		t.Errorf("the meeting replaced the lunch: %+v", meeting.Activities)
	}
	if got := activities(meeting, ActivityMeeting); len(got) != 2 || got[0].EndMin != lunch.StartMin || got[1].StartMin != lunch.EndMin || got[0].Note != "Incident review" {
		t.Errorf("the meeting should wrap around the lunch: %+v", got)
	}
	recalled := mustShift(t, agentWeek(t, w, "ls-romandie-01"), "thursday")
	if len(activities(recalled, ActivityWritten)) != 0 || len(activities(recalled, ActivityLunch)) != 1 || len(activities(recalled, ActivityBreak)) != 2 {
		t.Errorf("recalled agent should lose the written block but keep the breaks: %+v", recalled.Activities)
	}
	// The group loses exactly the time the agent in training would have
	// spent on the queue.
	lost := onQueueIntervals(mustShift(t, agentWeek(t, base, "zh-tech-13"), "monday"))
	if got, was := scheduledOn(w, PGTechVoice, "monday"), scheduledOn(base, PGTechVoice, "monday"); got != was-lost || lost < 30 {
		t.Errorf("training should cost %d agent intervals on Monday: %d, before %d", lost, got, was)
	}
	if len(w.IntradayBlocks) != 3 {
		t.Errorf("%d intraday blocks reported, want 3", len(w.IntradayBlocks))
	}
}

func mustShift(t *testing.T, a AgentWeek, day string) Shift {
	t.Helper()
	s, ok := shiftOn(a, day)
	if !ok {
		t.Fatalf("%s has no shift on %s", a.AgentID, day)
	}
	return s
}

func TestScheduleIsDeterministicAndSerialisable(t *testing.T) {
	m := DefaultModel()
	for i := range m.Incidents {
		m.Incidents[i].Active = true
	}
	opts := ScheduleOptions{WeekOffset: 3, Optimize: true}
	a, b := m.Schedule(opts), m.Schedule(opts)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two runs of the same schedule differ")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("schedule with every incident does not serialise: %v", err)
	}
	var back WeekSchedule
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, back) {
		t.Fatal("schedule changed in a JSON round trip")
	}
	for _, key := range []string{`"week_offset"`, `"scheduled_on_queue"`, `"required_net"`, `"required_gross"`, `"net_delta"`,
		`"predicted_sl_pct"`, `"predicted_asa_sec"`, `"occupancy_pct"`, `"status"`, `"arg"`, `"summary"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("JSON lacks the key %s", key)
		}
	}
	// The model itself is never changed by scheduling.
	fresh := DefaultModel()
	for i := range fresh.Incidents {
		fresh.Incidents[i].Active = true
	}
	if !reflect.DeepEqual(m, fresh) {
		t.Fatal("scheduling changed the model")
	}
}

func TestFilterDay(t *testing.T) {
	w := GenerateSchedule(0)
	day := w.FilterDay("saturday")
	if !slices.Equal(day.Days, []string{"saturday"}) || len(day.Intervals) != 4*20 || len(day.Forecast) != 8 || len(day.Agents) != 56 {
		t.Errorf("filtered schedule: days %v, %d intervals, %d forecast rows, %d agents", day.Days, len(day.Intervals), len(day.Forecast), len(day.Agents))
	}
	var shifts int
	for _, a := range day.Agents {
		for _, s := range a.Shifts {
			shifts++
			if s.Day != "saturday" {
				t.Errorf("%s still carries a shift on %s", a.AgentID, s.Day)
			}
		}
	}
	if shifts == 0 || !reflect.DeepEqual(day.Summary, w.Summary) || !reflect.DeepEqual(day.ArG, w.ArG) {
		t.Error("the filter must keep Saturday shifts and the figures of the whole week")
	}
	if len(w.Days) != 6 || len(w.Intervals) != 1040 {
		t.Error("filtering changed the original")
	}
}

// brokenWeek builds a schedule by hand that breaks every rule once.
func brokenWeek() WeekSchedule {
	act := func(kind ActivityKind, from, to int) Activity {
		return Activity{Kind: kind, StartMin: from, EndMin: to, Paid: kind != ActivityLunch}
	}
	shift := func(day string, from, to int, acts ...Activity) Shift {
		return Shift{Day: day, Kind: ShiftRegular, StartMin: from, EndMin: to, PaidMin: to - from, Activities: acts}
	}
	return WeekSchedule{Agents: []AgentWeek{
		{ // Late shift followed by an early one: 9 hours of rest.
			AgentID: "a-rest", Name: "Rest", ContractMin: 2520, PaidMin: 960, RestBeforeWeekMin: 3000,
			Shifts: []Shift{
				shift("monday", 840, 1320, act(ActivityOnQueue, 840, 1080), act(ActivityLunch, 1080, 1110), act(ActivityOnQueue, 1110, 1320)),
				shift("tuesday", 420, 900, act(ActivityOnQueue, 420, 660), act(ActivityLunch, 660, 690), act(ActivityOnQueue, 690, 900)),
			},
		},
		{ // Came out of a shift ten hours before the week began.
			AgentID: "a-before", Name: "Before", ContractMin: 2520, PaidMin: 300, RestBeforeWeekMin: 600,
			Shifts: []Shift{shift("monday", 480, 780, act(ActivityOnQueue, 480, 780))},
		},
		{ // 43 paid hours.
			AgentID: "a-hours", Name: "Hours", ContractMin: 2520, PaidMin: 2580, RestBeforeWeekMin: 3000,
			Shifts: []Shift{shift("monday", 480, 780, act(ActivityOnQueue, 480, 780))},
		},
		{ // Part-timer above the contract, below 42 hours.
			AgentID: "a-part", Name: "Part", ContractMin: 1512, PaidMin: 1560, RestBeforeWeekMin: 3000,
			Shifts: []Shift{shift("monday", 480, 780, act(ActivityOnQueue, 480, 780))},
		},
		{ // Three shifts without enough break: 6 h with none, 8 h with 15 min, 9.5 h with 45 min.
			AgentID: "a-breaks", Name: "Breaks", ContractMin: 2520, PaidMin: 1400, RestBeforeWeekMin: 3000,
			Shifts: []Shift{
				shift("monday", 480, 840, act(ActivityOnQueue, 480, 840)),
				shift("tuesday", 480, 960, act(ActivityOnQueue, 480, 700), act(ActivityBreak, 700, 715), act(ActivityOnQueue, 715, 960)),
				shift("wednesday", 480, 1050, act(ActivityOnQueue, 480, 720), act(ActivityLunch, 720, 765), act(ActivityOnQueue, 765, 1050)),
				// Sick on Thursday: not a working day, needs no break.
				{Day: "thursday", StartMin: 480, EndMin: 1020, PaidMin: 495, Absence: ActivitySick, Activities: []Activity{act(ActivitySick, 480, 1020)}},
			},
		},
		{ // On Saturday duty without being in the rotation.
			AgentID: "a-sat", Name: "Saturday", ContractMin: 2520, PaidMin: 300, RestBeforeWeekMin: 3000,
			Shifts: []Shift{shift("saturday", 480, 780, act(ActivityOnQueue, 480, 630), act(ActivityBreak, 630, 645), act(ActivityOnQueue, 645, 780))},
		},
		{ // Second Saturday in a row.
			AgentID: "a-again", Name: "Again", ContractMin: 2520, PaidMin: 300, RestBeforeWeekMin: 3000, SaturdayAllowed: true, PriorSaturdays: 1,
			Shifts: []Shift{shift("saturday", 480, 780, act(ActivityOnQueue, 480, 630), act(ActivityBreak, 630, 645), act(ActivityOnQueue, 645, 780))},
		},
		{ // Saturday duty on top of a full week: 46.25 hours.
			AgentID: "a-full", Name: "Full", ContractMin: 2520, PaidMin: 2775, RestBeforeWeekMin: 3000, SaturdayAllowed: true,
			Shifts: []Shift{shift("saturday", 480, 780, act(ActivityOnQueue, 480, 630), act(ActivityBreak, 630, 645), act(ActivityOnQueue, 645, 780))},
		},
	}}
}

func TestAuditArGFindsEveryKindOfViolation(t *testing.T) {
	report := AuditArG(brokenWeek())
	if report.Compliant {
		t.Fatal("a broken week passed the audit")
	}
	got := map[string][]string{}
	for _, v := range report.Violations {
		got[v.Rule] = append(got[v.Rule], v.AgentID+"/"+v.Day)
		if v.Detail == "" || v.AgentName == "" {
			t.Errorf("violation without detail: %+v", v)
		}
	}
	want := map[string][]string{
		RuleDailyRest:       {"a-rest/tuesday", "a-before/monday"},
		RuleWeeklyHours:     {"a-hours/", "a-part/", "a-full/"},
		RuleMandatoryBreaks: {"a-breaks/monday", "a-breaks/tuesday", "a-breaks/wednesday"},
		RuleSaturday:        {"a-sat/saturday", "a-again/saturday", "a-full/saturday"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("violations = %v\nwant %v", got, want)
	}
	for _, r := range report.Rules {
		if r.Violations != len(want[r.Rule]) || r.Checked < r.Violations || r.Description == "" {
			t.Errorf("rule %+v, want %d violations", r, len(want[r.Rule]))
		}
	}
	for shiftMin, want := range map[int]int{300: 0, 330: 0, 331: 15, 420: 15, 421: 30, 540: 30, 541: 60, 600: 60} {
		if got := requiredBreakMin(shiftMin); got != want {
			t.Errorf("requiredBreakMin(%d) = %d, want %d", shiftMin, got, want)
		}
	}
}

func TestAuditArGChecksRestAndBreaksOfRealShifts(t *testing.T) {
	for _, week := range testWeeks {
		w := GenerateSchedule(week)
		for _, a := range w.Agents {
			if a.RestBeforeWeekMin < 11*60 {
				t.Errorf("week %d: %s has only %d min of rest before the week", week, a.AgentID, a.RestBeforeWeekMin)
			}
			prevEnd := -1
			for _, s := range a.Shifts {
				start := dayIndex(s.Day)*1440 + s.StartMin
				if prevEnd >= 0 && start-prevEnd < 11*60 {
					t.Errorf("week %d: %s has %d min of rest before %s", week, a.AgentID, start-prevEnd, s.Day)
				}
				prevEnd = dayIndex(s.Day)*1440 + s.EndMin
				var breaks int
				for _, act := range s.Activities {
					if act.Kind == ActivityBreak || act.Kind == ActivityLunch {
						breaks += act.EndMin - act.StartMin
					}
				}
				if breaks < requiredBreakMin(s.EndMin-s.StartMin) {
					t.Errorf("week %d: %s %s has %d min of breaks", week, a.AgentID, s.Day, breaks)
				}
			}
		}
	}
	// A late Friday and an early Monday across the week boundary still
	// leave far more than eleven hours.
	late := agentWeek(t, GenerateSchedule(1), "zh-tech-03") // late in week 0, early in week 1
	if late.RestBeforeWeekMin != (7-4)*1440-19*60+7*60 {
		t.Errorf("rest before the week = %d min", late.RestBeforeWeekMin)
	}
	// After Saturday duty the rest runs from Saturday 13:00.
	duty := agentWeek(t, GenerateSchedule(1), "zh-tech-01") // Saturday duty in week 0, mid in week 1
	if duty.RestBeforeWeekMin != 2*1440-13*60+8*60+30 {
		t.Errorf("rest after Saturday duty = %d min", duty.RestBeforeWeekMin)
	}
}

// A model that was never validated must not bring the scheduler down.
func TestSchedulerSurvivesBrokenModels(t *testing.T) {
	empty := Model{}
	w := empty.Schedule(ScheduleOptions{Optimize: true})
	if len(w.Agents) != 0 || len(w.Intervals) != 0 || !w.ArG.Compliant {
		t.Errorf("empty model: %d agents, %d intervals", len(w.Agents), len(w.Intervals))
	}
	if _, err := empty.Route(w, RoutingSimRequest{VQID: "x", Day: "monday", Time: "10:00"}); err == nil {
		t.Error("routing on an empty model must fail")
	}

	m := DefaultModel()
	m.WorkPlans[0].Rotation[0].StartMin, m.WorkPlans[0].Rotation[0].EndMin = 5*60, 23*60 // off the grid
	m.WorkPlans[1].Rotation = nil
	m.Agents[20].PlanningGroupID = "PG_NONE"
	m.Agents[21].WorkPlanID = "WP_NONE"
	m.PlanningGroups[2].VirtualQueues = append(m.PlanningGroups[2].VirtualQueues, "VQ_NONE")
	m.VirtualQueues[0].PlanningGroupID = "PG_NONE"
	m.VirtualQueues[1].Rings = nil
	if m.Validate() == nil {
		t.Fatal("the broken model passed validation")
	}
	w = m.Schedule(ScheduleOptions{
		WeekOffset: 0, Optimize: true,
		Absences: []Absence{{AgentID: "nobody", Day: "monday", Kind: ActivitySick}, {AgentID: "zh-tech-13", Day: "someday", Kind: ActivitySick},
			{AgentID: "zh-tech-13", Day: "monday", Kind: ActivityLunch}},
		Blocks: []IntradayBlock{{AgentID: "nobody", Day: "monday", StartMin: 600, EndMin: 660, Kind: ActivityMeeting},
			{AgentID: "zh-tech-13", Day: "monday", StartMin: 607, EndMin: 652, Kind: ActivityMeeting},
			{AgentID: "zh-tech-14", Day: "monday", StartMin: 600, EndMin: 660, Kind: ActivitySick}},
	})
	if len(w.Agents) >= 56 || len(w.Agents) < 40 || len(w.Absences) != 0 {
		t.Errorf("broken model: %d agents scheduled, absences %+v", len(w.Agents), w.Absences)
	}
	if _, err := json.Marshal(w); err != nil {
		t.Errorf("schedule of a broken model does not serialise: %v", err)
	}
	for _, q := range m.VirtualQueues {
		if res, err := m.Route(w, RoutingSimRequest{VQID: q.ID, Day: "monday", Time: "10:00", BusyRate: 0.5}); err == nil {
			checkRouting(t, res)
		}
	}
}
