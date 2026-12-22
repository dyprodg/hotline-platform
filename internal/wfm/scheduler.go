package wfm

import (
	"math"
	"slices"
	"sort"
)

// Sources of an absence.
const absenceManual = "manual"

// asaCapSec caps the predicted speed of answer of an interval that the
// schedule cannot carry, where Erlang C gives an infinite wait.
const asaCapSec = 3600

// ScheduleOptions selects the week and carries the overrides of the day-to-
// day business.
type ScheduleOptions struct {
	WeekOffset int
	// Optimize places lunches, breaks, written blocks and compensation
	// half days where they cost the least coverage. Without it they sit at
	// fixed times, as a baseline to compare with.
	Optimize bool
	Absences []Absence
	Blocks   []IntradayBlock
}

// GenerateSchedule computes the optimised Monday-to-Saturday schedule of the
// seeded model for a week. Weeks count from 0; the three-week and two-week
// rotations repeat every six weeks.
func GenerateSchedule(weekOffset int) WeekSchedule {
	m := DefaultModel()
	return m.Schedule(ScheduleOptions{WeekOffset: weekOffset, Optimize: true})
}

// dayPlan is the working day of one agent on the planning grid.
type dayPlan struct {
	start, end int
	kind       ShiftKind
	absence    ActivityKind
	reason     string
	source     string
	// lunchMin is the unpaid part of the shift; lunchAt is where the
	// lunch was placed, -1 if there is none.
	lunchMin int
	lunchAt  int
	slots    [slotsPerDay]ActivityKind
	notes    [slotsPerDay]string
}

func (d *dayPlan) has() bool { return d.end > d.start }

// freeStarts lists the start minutes between from and to at which a block
// of the given length fits into time that is still on the queue.
func (d *dayPlan) freeStarts(from, to, length int) []int {
	var out []int
	from = max(from, d.start)
	if rem := from % IntervalMin; rem != 0 {
		from += IntervalMin - rem
	}
	for c := from; c <= to && c+length <= d.end; c += IntervalMin {
		free := true
		for s := slotOf(c); s < slotOf(c+length); s++ {
			if d.slots[s] != ActivityOnQueue {
				free = false
				break
			}
		}
		if free {
			out = append(out, c)
		}
	}
	return out
}

type agentPlan struct {
	agent *WFMAgent
	plan  *WorkPlan
	pg    int
	phase int
	days  [numDays]dayPlan
}

// solver holds the state of one schedule run.
type solver struct {
	m    *Model
	opts ScheduleOptions
	dem  demand
	// written is the index of the written planning group, -1 if none.
	written int
	plans   []agentPlan
	// cov counts the agents on the queue per planning group, day and slot.
	cov [][numDays][slotsPerDay]int
}

// Schedule computes the schedule of a week for the model: the forecast with
// the active incidents, every agent's rotated shift, the placement of
// breaks, the staffing of every interval, the ArG audit and the key figures.
//
// The solver plans the full roster against the forecast. Absences and
// intraday blocks are deviations from that plan: they are laid over it
// afterwards and show up as gaps in the staffing, but they never move the
// breaks or the days off of anybody else.
func (m *Model) Schedule(opts ScheduleOptions) WeekSchedule {
	s := &solver{m: m, opts: opts, dem: m.forecast(), written: m.writtenPG()}
	s.baseShifts()
	s.compensateSaturdays()
	s.initSlots()
	for d := range numDays {
		s.placeDay(d)
	}
	s.applyAbsences()
	s.applyBlocks()
	return s.result()
}

// saturdayDuty reports whether the agent works on the Saturday of a week.
func saturdayDuty(a *WFMAgent, p *WorkPlan, week int) bool {
	sat := p.Saturday
	return sat != nil && a.SaturdayTurnus && sat.EveryNWeeks > 0 &&
		floorMod(week+a.RotationOffset, sat.EveryNWeeks) == sat.RotationWeek
}

// absenceIndex merges manual absences with the sick lists of the active
// incidents. A manual entry wins over an incident.
func (s *solver) absenceIndex() map[string]map[int]Absence {
	out := map[string]map[int]Absence{}
	put := func(a Absence, day int) {
		if out[a.AgentID] == nil {
			out[a.AgentID] = map[int]Absence{}
		}
		if _, taken := out[a.AgentID][day]; !taken {
			out[a.AgentID][day] = a
		}
	}
	for _, a := range s.opts.Absences {
		if d := dayIndex(a.Day); d >= 0 && absenceKind(a.Kind) {
			a.Day, a.Source = Days[d], absenceManual
			put(a, d)
		}
	}
	for i := range s.m.Incidents {
		in := &s.m.Incidents[i]
		if !in.Active {
			continue
		}
		for _, id := range in.SickAgents {
			for d := range numDays {
				if in.covers(d, 12*60) {
					put(Absence{AgentID: id, Day: Days[d], Kind: ActivitySick, Reason: in.Name, Source: in.ID}, d)
				}
			}
		}
	}
	return out
}

// baseShifts gives every agent the shift window of the rotation week.
func (s *solver) baseShifts() {
	for i := range s.m.Agents {
		a := &s.m.Agents[i]
		pi, gi := s.m.planIndex(a.WorkPlanID), s.m.pgIndex(a.PlanningGroupID)
		if pi < 0 || gi < 0 || len(s.m.WorkPlans[pi].Rotation) == 0 {
			continue
		}
		p := &s.m.WorkPlans[pi]
		ap := agentPlan{agent: a, plan: p, pg: gi, phase: floorMod(s.opts.WeekOffset+a.RotationOffset, len(p.Rotation))}
		pat := p.Rotation[ap.phase]
		for _, name := range p.Days {
			if d := dayIndex(name); d >= 0 && onGrid(pat.StartMin, pat.EndMin) {
				ap.days[d] = dayPlan{start: pat.StartMin, end: pat.EndMin, kind: ShiftRegular}
			}
		}
		if saturdayDuty(a, p, s.opts.WeekOffset) && onGrid(p.Saturday.StartMin, p.Saturday.EndMin) {
			ap.days[saturday] = dayPlan{start: p.Saturday.StartMin, end: p.Saturday.EndMin, kind: ShiftSaturday}
		}
		for d := range numDays {
			ap.days[d].lunchAt = -1
		}
		s.plans = append(s.plans, ap)
	}
}

// onGrid reports whether a shift lies on the planning grid. Validate
// rejects work plans that do not; a model that was never validated simply
// gets no shift from them.
func onGrid(start, end int) bool {
	return start >= gridStart && end <= gridEnd && start < end && start%IntervalMin == 0 && end%IntervalMin == 0
}

// windowCoverage counts the agents per slot as if everyone were on the
// queue for the whole shift.
func (s *solver) windowCoverage() {
	s.cov = make([][numDays][slotsPerDay]int, len(s.m.PlanningGroups))
	for i := range s.plans {
		ap := &s.plans[i]
		for d := range numDays {
			if dp := &ap.days[d]; dp.has() {
				for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
					s.cov[ap.pg][d][slot]++
				}
			}
		}
	}
}

// penalty is the price of one interval with cov agents where req are
// needed. It is convex: the second missing agent costs more than the first,
// and taking an agent out of a slim surplus costs more than out of a wide
// one. The solver therefore spreads absences evenly and keeps them away
// from the intervals that are short already.
func penalty(cov, req int) float64 {
	if cov < req {
		short := float64(req - cov)
		return 1 + 100*short*short
	}
	return 1 / float64(1+cov-req)
}

// moveCost is the change of the total penalty when the agent leaves the
// queue for length minutes from start. A written block moves the agent to
// the written planning group, which gains what the home group loses.
func (s *solver) moveCost(ap *agentPlan, d, start, length int, kind ActivityKind) float64 {
	toWritten := kind == ActivityWritten && s.written >= 0
	if toWritten && s.written == ap.pg {
		return 0
	}
	var cost float64
	for slot := slotOf(start); slot < slotOf(start+length); slot++ {
		c, r := s.cov[ap.pg][d][slot], s.dem.required[ap.pg][d][slot]
		cost += penalty(c-1, r) - penalty(c, r)
		if toWritten {
			c, r = s.cov[s.written][d][slot], s.dem.required[s.written][d][slot]
			cost += penalty(c+1, r) - penalty(c, r)
		}
	}
	return cost
}

// pick returns the candidate start with the lowest cost. Equal costs, and
// every candidate when the solver is off, go to the one nearest to the
// nominal time.
func (s *solver) pick(ap *agentPlan, d int, cands []int, length int, kind ActivityKind, nominal int) (int, bool) {
	if len(cands) == 0 {
		return 0, false
	}
	const eps = 1e-9
	dist := func(c int) int { return max(c-nominal, nominal-c) }
	best, bestCost := cands[0], math.Inf(1)
	for _, c := range cands {
		var cost float64
		if s.opts.Optimize {
			cost = s.moveCost(ap, d, c, length, kind)
		}
		if cost < bestCost-eps || cost <= bestCost+eps && dist(c) < dist(best) {
			best, bestCost = c, cost
		}
	}
	return best, true
}

// set writes an activity into the slots and keeps the coverage in step.
func (s *solver) set(ap *agentPlan, d, start, length int, kind ActivityKind, note string) {
	dp := &ap.days[d]
	for slot := slotOf(start); slot < slotOf(start+length); slot++ {
		s.count(ap, d, slot, -1)
		dp.slots[slot], dp.notes[slot] = kind, note
		s.count(ap, d, slot, 1)
	}
}

// count adds delta to the coverage the slot's activity contributes to.
func (s *solver) count(ap *agentPlan, d, slot, delta int) {
	switch ap.days[d].slots[slot] {
	case ActivityOnQueue:
		s.cov[ap.pg][d][slot] += delta
	case ActivityWritten:
		if s.written >= 0 {
			s.cov[s.written][d][slot] += delta
		}
	default:
	}
}

// compensateSaturdays shortens one weekday shift of every agent on Saturday
// duty to a half day, so the week stays within the weekly cap. The solver
// takes the half day where the group can spare the agent best.
func (s *solver) compensateSaturdays() {
	s.windowCoverage()
	for i := range s.plans {
		ap := &s.plans[i]
		sat := ap.plan.Saturday
		if !ap.days[saturday].has() || sat == nil || sat.CompensationMin <= 0 {
			continue
		}
		type option struct{ day, start, end int }
		var best option
		found, bestCost := false, math.Inf(1)
		for d := range saturday {
			dp := &ap.days[d]
			if !dp.has() || dp.end-dp.start <= sat.CompensationMin {
				continue
			}
			for _, o := range []option{{d, dp.start, dp.start + sat.CompensationMin}, {d, dp.end - sat.CompensationMin, dp.end}} {
				// Baseline: the morning of the middle of the week.
				cost := float64(max(d-2, 2-d)*10) + float64(o.start-dp.start)
				if s.opts.Optimize {
					cost = 0
					for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
						if m := minuteOf(slot); m < o.start || m >= o.end {
							c, r := s.cov[ap.pg][d][slot], s.dem.required[ap.pg][d][slot]
							cost += penalty(c-1, r) - penalty(c, r)
						}
					}
				}
				if cost < bestCost-1e-9 {
					best, bestCost, found = o, cost, true
				}
			}
		}
		if !found {
			continue
		}
		dp := &ap.days[best.day]
		for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
			if m := minuteOf(slot); m < best.start || m >= best.end {
				s.cov[ap.pg][best.day][slot]--
			}
		}
		dp.start, dp.end, dp.kind = best.start, best.end, ShiftHalfDay
	}
}

// initSlots puts every agent on the queue for the whole shift.
func (s *solver) initSlots() {
	for i := range s.plans {
		ap := &s.plans[i]
		for d := range numDays {
			dp := &ap.days[d]
			if !dp.has() {
				continue
			}
			for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
				dp.slots[slot] = ActivityOnQueue
			}
		}
	}
	s.windowCoverage()
}

// A shift of more than six hours carries the lunch and all the breaks of
// the work plan; a shorter one has a single short break.
const fullShiftMin = 6 * 60

func needsLunch(ap *agentPlan, dp *dayPlan) bool {
	return ap.plan.LunchMin > 0 && dp.end-dp.start > fullShiftMin
}

func breakCount(ap *agentPlan, dp *dayPlan) int {
	if dp.end-dp.start > fullShiftMin {
		return ap.plan.PaidBreaks
	}
	return min(ap.plan.PaidBreaks, 1)
}

// placeDay places lunch, written block and breaks of everyone who works on
// the day. The long blocks go first, because they are the hardest to fit;
// each kind is placed for all agents before the next kind starts, so the
// staggering takes the whole team into account.
func (s *solver) placeDay(d int) {
	var working []*agentPlan
	for i := range s.plans {
		if s.plans[i].days[d].has() {
			working = append(working, &s.plans[i])
		}
	}
	// Agents with the fewest possible lunch waves choose first.
	lunch := map[*agentPlan][]int{}
	for _, ap := range working {
		if dp := &ap.days[d]; needsLunch(ap, dp) {
			lunch[ap] = lunchStarts(ap, dp)
		}
	}
	byChoice := slices.Clone(working)
	sort.SliceStable(byChoice, func(i, j int) bool { return len(lunch[byChoice[i]]) < len(lunch[byChoice[j]]) })
	for _, ap := range byChoice {
		if start, ok := s.pick(ap, d, lunch[ap], ap.plan.LunchMin, ActivityLunch, 12*60); ok {
			s.set(ap, d, start, ap.plan.LunchMin, ActivityLunch, "")
			ap.days[d].lunchAt, ap.days[d].lunchMin = start, ap.plan.LunchMin
		}
	}
	for _, ap := range working {
		dp := &ap.days[d]
		length := ap.plan.WrittenBlockMin
		if length <= 0 || dp.kind != ShiftRegular {
			continue
		}
		nominal := dp.start + 60
		if dp.lunchAt >= 0 {
			nominal = dp.lunchAt + dp.lunchMin
		}
		if start, ok := s.pick(ap, d, dp.freeStarts(dp.start, dp.end-length, length), length, ActivityWritten, nominal); ok {
			s.set(ap, d, start, length, ActivityWritten, "")
		}
	}
	for b := range 2 {
		for _, ap := range working {
			dp := &ap.days[d]
			if b >= breakCount(ap, dp) {
				continue
			}
			length := ap.plan.PaidBreakMin
			cands, nominal := breakStarts(ap, dp, b, length)
			if start, ok := s.pick(ap, d, cands, length, ActivityBreak, nominal); ok {
				s.set(ap, d, start, length, ActivityBreak, "")
			}
		}
	}
}

// applyAbsences lays the whole-day absences over the finished plan. A sick
// or vacation day replaces the shift as a whole. Training and meetings are
// work: they take the time on the queue and the written block, while lunch
// and breaks stay where they were.
func (s *solver) applyAbsences() {
	absent := s.absenceIndex()
	for i := range s.plans {
		ap := &s.plans[i]
		for d := range numDays {
			dp := &ap.days[d]
			ab, ok := absent[ap.agent.ID][d]
			if !ok || !dp.has() {
				continue
			}
			dp.absence, dp.reason, dp.source = ab.Kind, ab.Reason, ab.Source
			away := ab.Kind == ActivitySick || ab.Kind == ActivityVacation
			for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
				if k := dp.slots[slot]; away || k == ActivityOnQueue || k == ActivityWritten {
					dp.slots[slot], dp.notes[slot] = ab.Kind, ab.Reason
				}
			}
		}
	}
}

// Lunch waves start every 15 minutes between 11:30 and 13:00, so the last
// 45-minute lunch ends at 13:45.
const (
	lunchFirst = 11*60 + 30
	lunchLast  = 13*60 + 45
)

// lunchStarts lists the lunch waves an agent can take: inside the lunch
// window and at least two and a half hours into the shift, with two hours
// of work left after it.
func lunchStarts(ap *agentPlan, dp *dayPlan) []int {
	length := ap.plan.LunchMin
	cands := dp.freeStarts(max(lunchFirst, dp.start+150), min(lunchLast-length, dp.end-length-120), length)
	if len(cands) == 0 {
		cands = dp.freeStarts(dp.start+120, dp.end-length-120, length)
	}
	return cands
}

// breakStarts lists the possible starts of short break b and its nominal
// time. With a lunch, the first break lies in the morning part and the
// second in the afternoon part of the shift, each well away from the lunch
// and from the ends of the shift. If a written block fills that window, the
// window widens step by step.
func breakStarts(ap *agentPlan, dp *dayPlan, b, length int) ([]int, int) {
	var windows [][2]int
	var nominal int
	switch {
	case dp.lunchAt < 0 || breakCount(ap, dp) < 2:
		nominal = dp.start + (dp.end-dp.start)/2/IntervalMin*IntervalMin
		windows = [][2]int{{dp.start + 60, dp.end - 75}}
	case b == 0:
		nominal = dp.start + 120
		windows = [][2]int{{dp.start + 75, dp.lunchAt - 45}, {dp.start + 30, dp.lunchAt - length}}
	default:
		after := dp.lunchAt + dp.lunchMin
		nominal = after + 150
		windows = [][2]int{{after + 60, dp.end - 60}, {after + 15, dp.end - 30}}
	}
	windows = append(windows, [2]int{dp.start + 15, dp.end - 30})
	for _, w := range windows {
		if cands := dp.freeStarts(w[0], w[1], length); len(cands) > 0 {
			return cands, nominal
		}
	}
	return nil, nominal
}

// applyBlocks lays the intraday blocks over the plan. A block never
// replaces a statutory break or lunch and does not touch a day the agent is
// absent.
func (s *solver) applyBlocks() {
	for _, b := range s.opts.Blocks {
		d := dayIndex(b.Day)
		i := slices.IndexFunc(s.plans, func(ap agentPlan) bool { return ap.agent.ID == b.AgentID })
		if d < 0 || i < 0 {
			continue
		}
		ap := &s.plans[i]
		dp := &ap.days[d]
		if !dp.has() || dp.absence != "" || !blockKind(b.Kind) {
			continue
		}
		from, to := max(b.StartMin, dp.start), min(b.EndMin, dp.end)
		for m := from; m < to; m += IntervalMin {
			if k := dp.slots[slotOf(m)]; k != ActivityBreak && k != ActivityLunch {
				s.set(ap, d, m, IntervalMin, b.Kind, b.Note)
			}
		}
	}
}

// blockKind reports whether an activity can be laid over a shift as an
// intraday block.
func blockKind(k ActivityKind) bool {
	switch k {
	case ActivityMeeting, ActivityTraining, ActivityBreak, ActivityWritten, ActivityOnQueue:
		return true
	default:
		return false
	}
}

// absenceKind reports whether an activity can take a whole day.
func absenceKind(k ActivityKind) bool {
	switch k {
	case ActivitySick, ActivityVacation, ActivityTraining, ActivityMeeting:
		return true
	default:
		return false
	}
}

// recount rebuilds the coverage from the activities. The schedule that is
// handed out is always evaluated against what the agents really do.
func (s *solver) recount() {
	s.cov = make([][numDays][slotsPerDay]int, len(s.m.PlanningGroups))
	for i := range s.plans {
		ap := &s.plans[i]
		for d := range numDays {
			if dp := &ap.days[d]; dp.has() {
				for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
					s.count(ap, d, slot, 1)
				}
			}
		}
	}
}

// staffingStatus classifies an interval. A surplus of one agent, or of up
// to 15 percent, still counts as optimal.
func staffingStatus(scheduled, required int) string {
	delta := scheduled - required
	switch {
	case delta < 0:
		return StatusUnderstaffed
	case delta > max(1, int(math.Ceil(0.15*float64(required)))):
		return StatusOverstaffed
	default:
		return StatusOptimal
	}
}

func (s *solver) result() WeekSchedule {
	s.recount()
	w := WeekSchedule{
		WeekOffset:     s.opts.WeekOffset,
		Optimized:      s.opts.Optimize,
		Days:           slices.Clone(Days),
		IntervalMin:    IntervalMin,
		Agents:         make([]AgentWeek, 0, len(s.plans)),
		Absences:       []Absence{},
		IntradayBlocks: append([]IntradayBlock{}, s.opts.Blocks...),
	}
	for i := range s.plans {
		aw, absences := s.agentWeek(&s.plans[i])
		w.Agents = append(w.Agents, aw)
		w.Absences = append(w.Absences, absences...)
	}
	for g := range s.m.PlanningGroups {
		pg := &s.m.PlanningGroups[g]
		for d := range numDays {
			open, closed := openWindow(d)
			for minute := open; minute < closed; minute += IntervalMin {
				w.Intervals = append(w.Intervals, s.interval(pg, g, d, minute, (minute-open)/IntervalMin))
			}
		}
	}
	for qi := range s.m.VirtualQueues {
		for d := range numDays {
			w.Forecast = append(w.Forecast, VQDayForecast{
				VirtualQueueID: s.m.VirtualQueues[qi].ID, Day: Days[d], Offered: round1(s.dem.vqDay[qi][d]),
			})
		}
	}
	w.ArG = AuditArG(w)
	w.Summary = s.summary(&w)
	return w
}

func (s *solver) interval(pg *PlanningGroup, g, d, minute, index int) IntervalStaffing {
	slot := slotOf(minute)
	offered, aht := s.dem.offered[g][d][slot], s.dem.aht[g][d][slot]
	required, scheduled := s.dem.required[g][d][slot], s.cov[g][d][slot]
	return IntervalStaffing{
		PlanningGroupID:  pg.ID,
		Day:              Days[d],
		Index:            index,
		Time:             clock(minute),
		StartMin:         minute,
		Offered:          round2(offered),
		AHTSec:           round1(aht),
		RequiredNet:      required,
		RequiredGross:    RequiredGrossAgents(required, pg.ShrinkagePct),
		ScheduledOnQueue: scheduled,
		NetDelta:         scheduled - required,
		PredictedSLPct:   round1(100 * ServiceLevel(scheduled, offered, aht, intervalSec, float64(pg.ServiceLevelSec))),
		PredictedASASec:  round1(math.Min(asaCapSec, ASA(scheduled, offered, aht, intervalSec))),
		OccupancyPct:     round1(100 * Occupancy(scheduled, offered, aht, intervalSec)),
		Status:           staffingStatus(scheduled, required),
	}
}

// agentWeek turns the grid of one agent into shifts and activities.
func (s *solver) agentWeek(ap *agentPlan) (AgentWeek, []Absence) {
	aw := AgentWeek{
		AgentID:         ap.agent.ID,
		Name:            ap.agent.Name,
		TeamID:          ap.agent.TeamID,
		PlanningGroupID: ap.agent.PlanningGroupID,
		WorkPlanID:      ap.plan.ID,
		RotationWeek:    ap.phase,
		RotationLabel:   ap.plan.Rotation[ap.phase].Label,
		ContractMin:     int(math.Round(ap.plan.WeeklyHours * 60)),
		SaturdayAllowed: ap.plan.Saturday != nil && ap.agent.SaturdayTurnus,
		Shifts:          []Shift{},
	}
	if sat := ap.plan.Saturday; sat != nil {
		for back := 1; back < sat.EveryNWeeks; back++ {
			if saturdayDuty(ap.agent, ap.plan, s.opts.WeekOffset-back) {
				aw.PriorSaturdays++
			}
		}
	}
	var absences []Absence
	first := true
	for d := range numDays {
		dp := &ap.days[d]
		if !dp.has() {
			continue
		}
		if first {
			aw.RestBeforeWeekMin = s.restBeforeWeek(ap, d, dp.start)
			first = false
		}
		sh := Shift{
			Day: Days[d], Kind: dp.kind,
			Start: clock(dp.start), End: clock(dp.end), StartMin: dp.start, EndMin: dp.end,
			PaidMin: dp.end - dp.start - dp.lunchMin,
			Absence: dp.absence, AbsenceReason: dp.reason,
		}
		for slot := slotOf(dp.start); slot < slotOf(dp.end); slot++ {
			kind, note, minute := dp.slots[slot], dp.notes[slot], minuteOf(slot)
			if n := len(sh.Activities); n > 0 && sh.Activities[n-1].Kind == kind && sh.Activities[n-1].Note == note {
				sh.Activities[n-1].EndMin = minute + IntervalMin
				sh.Activities[n-1].End = clock(minute + IntervalMin)
				continue
			}
			sh.Activities = append(sh.Activities, Activity{
				Kind: kind, Start: clock(minute), End: clock(minute + IntervalMin),
				StartMin: minute, EndMin: minute + IntervalMin, Paid: kind != ActivityLunch, Note: note,
			})
		}
		if dp.absence != "" {
			absences = append(absences, Absence{AgentID: ap.agent.ID, Day: Days[d], Kind: dp.absence, Reason: dp.reason, Source: dp.source})
		}
		aw.PaidMin += sh.PaidMin
		aw.Shifts = append(aw.Shifts, sh)
	}
	aw.PaidHours = round2(float64(aw.PaidMin) / 60)
	return aw, absences
}

// restBeforeWeek returns the minutes between the end of the last shift of
// the week before and the first shift of this week.
func (s *solver) restBeforeWeek(ap *agentPlan, firstDay, firstStart int) int {
	prev := s.opts.WeekOffset - 1
	pat := ap.plan.Rotation[floorMod(prev+ap.agent.RotationOffset, len(ap.plan.Rotation))]
	lastDay, lastEnd := -1, 0
	for _, name := range ap.plan.Days {
		if d := dayIndex(name); d > lastDay {
			lastDay, lastEnd = d, pat.EndMin
		}
	}
	if saturdayDuty(ap.agent, ap.plan, prev) {
		lastDay, lastEnd = saturday, ap.plan.Saturday.EndMin
	}
	if lastDay < 0 {
		return 7 * minutesDay
	}
	return (7-lastDay+firstDay)*minutesDay - lastEnd + firstStart
}

func (s *solver) summary(w *WeekSchedule) ScheduleSummary {
	sum := ScheduleSummary{
		ArGViolations:   len(w.ArG.Violations),
		ActiveIncidents: s.m.ActiveIncidents(),
		PlanningGroups:  make([]PlanningGroupSummary, len(s.m.PlanningGroups)),
	}
	for g := range s.m.PlanningGroups {
		sum.PlanningGroups[g].PlanningGroupID = s.m.PlanningGroups[g].ID
	}
	var sl, asa, occ float64
	groupSL := make([]float64, len(sum.PlanningGroups))
	groupASA := make([]float64, len(sum.PlanningGroups))
	groupOcc := make([]float64, len(sum.PlanningGroups))
	for _, iv := range w.Intervals {
		g := s.m.pgIndex(iv.PlanningGroupID)
		ps := &sum.PlanningGroups[g]
		ps.Intervals++
		ps.Offered += iv.Offered
		switch iv.Status {
		case StatusUnderstaffed:
			ps.UnderstaffedIntervals++
		case StatusOverstaffed:
			ps.OverstaffedIntervals++
		default:
			ps.OptimalIntervals++
		}
		if short := -iv.NetDelta; short > 0 {
			ps.DeficitAgentHours += float64(short) * IntervalMin / 60
			ps.PeakDeficit = max(ps.PeakDeficit, short)
			if short > sum.PeakDeficit {
				sum.PeakDeficit = short
				sum.PeakDeficitAt = iv.PlanningGroupID + " " + iv.Day + " " + iv.Time
			}
		}
		groupSL[g] += iv.Offered * iv.PredictedSLPct
		groupASA[g] += iv.Offered * iv.PredictedASASec
		groupOcc[g] += iv.Offered * iv.OccupancyPct
	}
	for g := range sum.PlanningGroups {
		ps := &sum.PlanningGroups[g]
		sum.Intervals += ps.Intervals
		sum.Offered += ps.Offered
		sum.UnderstaffedIntervals += ps.UnderstaffedIntervals
		sum.OptimalIntervals += ps.OptimalIntervals
		sum.OverstaffedIntervals += ps.OverstaffedIntervals
		sum.DeficitAgentHours += ps.DeficitAgentHours
		sl, asa, occ = sl+groupSL[g], asa+groupASA[g], occ+groupOcc[g]
		if ps.Offered > 0 {
			ps.PredictedSLPct = round1(groupSL[g] / ps.Offered)
			ps.PredictedASASec = round1(groupASA[g] / ps.Offered)
			ps.OccupancyPct = round1(groupOcc[g] / ps.Offered)
		}
		ps.Offered = round1(ps.Offered)
	}
	if sum.Offered > 0 {
		sum.PredictedSLPct = round1(sl / sum.Offered)
		sum.PredictedASASec = round1(asa / sum.Offered)
		sum.OccupancyPct = round1(occ / sum.Offered)
	}
	sum.Offered = round1(sum.Offered)

	var paid, productive, onQueue int
	for _, aw := range w.Agents {
		worked, absent := false, false
		for _, sh := range aw.Shifts {
			worked = worked || sh.Worked()
			absent = absent || sh.Absence != ""
			if !sh.Worked() {
				continue
			}
			paid += sh.PaidMin
			for _, act := range sh.Activities {
				switch act.Kind {
				case ActivityOnQueue:
					onQueue += act.EndMin - act.StartMin
					productive += act.EndMin - act.StartMin
				case ActivityWritten:
					productive += act.EndMin - act.StartMin
				default:
				}
			}
		}
		if worked {
			sum.AgentsScheduled++
		}
		if absent {
			sum.AgentsAbsent++
		}
	}
	sum.PaidHours = round1(float64(paid) / 60)
	sum.OnQueueHours = round1(float64(onQueue) / 60)
	if paid > 0 {
		sum.ShrinkagePct = round1(100 * (1 - float64(productive)/float64(paid)))
	}
	return sum
}
