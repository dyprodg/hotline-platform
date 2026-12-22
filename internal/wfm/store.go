package wfm

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Store is the in-memory state of the WFM page: the model, the incidents
// that are switched on and the absences and intraday blocks per week. All
// methods are safe for concurrent use and hand out copies, so a caller can
// never change the state by accident.
//
// The store keeps no schedule. Every answer is computed from the model and
// the overrides, so the same state always shows the same schedule.
//
// One week is the active week: the one last asked for with Snapshot or
// GenerateSchedule. MarkAgentAbsence, AddIntradayBlock and the figures of
// ToggleIncident refer to it. Incidents and changes to the model apply to
// every week.
type Store struct {
	mu    sync.Mutex
	model Model
	week  int
	// baseline holds the weeks that were generated without the solver.
	baseline map[int]bool
	absences map[int][]Absence
	blocks   map[int][]IntradayBlock
}

// NewStore returns a store with the seeded model, no active incident and
// week 0 as the active week.
func NewStore() *Store {
	s := &Store{}
	s.reset()
	return s
}

func (s *Store) reset() {
	s.model = DefaultModel()
	s.week = 0
	s.baseline = map[int]bool{}
	s.absences = map[int][]Absence{}
	s.blocks = map[int][]IntradayBlock{}
}

// Reset puts the store back into the seeded state: default model, no
// incident, no absence, no intraday block, active week 0.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reset()
}

// Model returns a copy of the current model.
func (s *Store) Model() Model {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model.Clone()
}

// ActiveWeek returns the week absences and intraday blocks apply to.
func (s *Store) ActiveWeek() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.week
}

func checkWeek(week int) error {
	if week < 0 || week > MaxWeekOffset {
		return fmt.Errorf("%w: week_offset %d: want 0 to %d", ErrInvalid, week, MaxWeekOffset)
	}
	return nil
}

// checkDay returns the canonical name of a day.
func checkDay(day string) (string, error) {
	d := dayIndex(day)
	if d < 0 {
		return "", fmt.Errorf("%w: day %q: want monday to saturday", ErrInvalid, day)
	}
	return Days[d], nil
}

// schedule computes the schedule of a week from the current state. The
// caller holds the lock.
func (s *Store) schedule(week int) WeekSchedule {
	return s.model.Schedule(ScheduleOptions{
		WeekOffset: week,
		Optimize:   !s.baseline[week],
		Absences:   s.absences[week],
		Blocks:     s.blocks[week],
	})
}

// Snapshot returns everything the WFM page shows: the four layers of the
// model, teams, agents, incidents, the schedule, the forecast heatmap, the
// ArG report and the key figures. It makes weekOffset the active week.
//
// With a day, Schedule carries the shifts and intervals of that day only;
// with an empty day it carries the whole week. Heatmap, ArG report and key
// figures always cover the whole week.
func (s *Store) Snapshot(weekOffset int, day string) (Snapshot, error) {
	if err := checkWeek(weekOffset); err != nil {
		return Snapshot{}, err
	}
	if strings.TrimSpace(day) != "" {
		canonical, err := checkDay(day)
		if err != nil {
			return Snapshot{}, err
		}
		day = canonical
	} else {
		day = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.week = weekOffset
	sched := s.schedule(weekOffset)
	m := s.model.Clone()
	snap := Snapshot{
		WeekOffset:     weekOffset,
		Day:            day,
		Days:           slices.Clone(Days),
		Skills:         m.Skills,
		VirtualQueues:  m.VirtualQueues,
		PlanningGroups: m.PlanningGroups,
		WorkPlans:      m.WorkPlans,
		Teams:          m.Teams,
		Agents:         m.Agents,
		Incidents:      m.Incidents,
		Heatmap:        heatmap(sched),
		ArG:            sched.ArG,
		KPI:            sched.Summary,
		Schedule:       sched,
	}
	if day != "" {
		snap.Schedule = sched.FilterDay(day)
	}
	return snap, nil
}

// heatmap folds the intervals of a week into one row per planning group and
// day.
func heatmap(w WeekSchedule) []HeatmapRow {
	var rows []HeatmapRow
	for _, iv := range w.Intervals {
		if n := len(rows); n == 0 || rows[n-1].PlanningGroupID != iv.PlanningGroupID || rows[n-1].Day != iv.Day {
			rows = append(rows, HeatmapRow{PlanningGroupID: iv.PlanningGroupID, Day: iv.Day})
		}
		row := &rows[len(rows)-1]
		row.Cells = append(row.Cells, HeatmapCell{
			Time: iv.Time, StartMin: iv.StartMin, Offered: iv.Offered, RequiredNet: iv.RequiredNet,
			Scheduled: iv.ScheduledOnQueue, NetDelta: iv.NetDelta, Status: iv.Status,
		})
	}
	return rows
}

// GenerateSchedule computes the schedule of a week and makes it the active
// week. With optimize the deficit-aware solver staggers lunches, breaks,
// written blocks and compensation half days; without it they sit at fixed
// times. The choice sticks to the week until the next call.
func (s *Store) GenerateSchedule(weekOffset int, optimize bool) (WeekSchedule, error) {
	if err := checkWeek(weekOffset); err != nil {
		return WeekSchedule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.week = weekOffset
	s.baseline[weekOffset] = !optimize
	return s.schedule(weekOffset), nil
}

// UpdateAgentSkills sets proficiencies of an agent. Skills that are not
// named keep their value; proficiency 0 takes a skill away.
func (s *Store) UpdateAgentSkills(agentID string, skills map[string]int) (WFMAgent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.model.agentIndex(agentID)
	if i < 0 {
		return WFMAgent{}, fmt.Errorf("%w: agent %q", ErrNotFound, agentID)
	}
	for _, id := range sortedKeys(skills) {
		if s.model.skillIndex(id) < 0 {
			return WFMAgent{}, fmt.Errorf("%w: unknown skill %q", ErrInvalid, id)
		}
		if lvl := skills[id]; lvl < 0 || lvl > MaxProficiency {
			return WFMAgent{}, fmt.Errorf("%w: skill %q: proficiency %d: want 0 to %d", ErrInvalid, id, lvl, MaxProficiency)
		}
	}
	a := &s.model.Agents[i]
	for id, lvl := range skills {
		if lvl == 0 {
			delete(a.Skills, id)
			continue
		}
		a.Skills[id] = lvl
	}
	return cloneAgent(a), nil
}

// UpdateVirtualQueue changes a virtual queue. The patch is applied as a
// whole or not at all.
func (s *Store) UpdateVirtualQueue(vqID string, patch VirtualQueuePatch) (VirtualQueue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.model.Clone()
	i := next.vqIndex(vqID)
	if i < 0 {
		return VirtualQueue{}, fmt.Errorf("%w: virtual queue %q", ErrNotFound, vqID)
	}
	q := &next.VirtualQueues[i]
	if patch.Name != nil {
		q.Name = *patch.Name
	}
	if patch.ServiceLevelPct != nil {
		q.ServiceLevelPct = *patch.ServiceLevelPct
	}
	if patch.ServiceLevelSec != nil {
		q.ServiceLevelSec = *patch.ServiceLevelSec
	}
	if patch.Priority != nil {
		q.Priority = *patch.Priority
	}
	if patch.AHTSec != nil {
		q.AHTSec = *patch.AHTSec
	}
	if patch.DailyVolume != nil {
		q.DailyVolume = *patch.DailyVolume
	}
	if patch.SaturdayFactor != nil {
		q.SaturdayFactor = *patch.SaturdayFactor
	}
	if patch.Rings != nil {
		q.Rings = cloneRings(*patch.Rings)
	}
	if err := next.Validate(); err != nil {
		return VirtualQueue{}, err
	}
	s.model = next
	return cloneVQ(&s.model.VirtualQueues[i]), nil
}

// UpdatePlanningGroup changes a planning group. The patch is applied as a
// whole or not at all.
func (s *Store) UpdatePlanningGroup(pgID string, patch PlanningGroupPatch) (PlanningGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.model.Clone()
	i := next.pgIndex(pgID)
	if i < 0 {
		return PlanningGroup{}, fmt.Errorf("%w: planning group %q", ErrNotFound, pgID)
	}
	g := &next.PlanningGroups[i]
	if patch.Name != nil {
		g.Name = *patch.Name
	}
	if patch.ShrinkagePct != nil {
		g.ShrinkagePct = *patch.ShrinkagePct
	}
	if patch.ServiceLevelPct != nil {
		g.ServiceLevelPct = *patch.ServiceLevelPct
	}
	if patch.ServiceLevelSec != nil {
		g.ServiceLevelSec = *patch.ServiceLevelSec
	}
	if patch.MaxOccupancyPct != nil {
		g.MaxOccupancyPct = *patch.MaxOccupancyPct
	}
	if err := next.Validate(); err != nil {
		return PlanningGroup{}, err
	}
	s.model = next
	return clonePG(&s.model.PlanningGroups[i]), nil
}

// shiftOn returns the shift of an agent on a day of the active week.
func (s *Store) shiftOn(agentID, day string) (Shift, error) {
	if s.model.agentIndex(agentID) < 0 {
		return Shift{}, fmt.Errorf("%w: agent %q", ErrNotFound, agentID)
	}
	sched := s.schedule(s.week)
	for _, aw := range sched.Agents {
		if aw.AgentID != agentID {
			continue
		}
		for _, sh := range aw.Shifts {
			if sh.Day == day {
				return sh, nil
			}
		}
	}
	return Shift{}, fmt.Errorf("%w: agent %s has no shift on %s in week %d", ErrInvalid, agentID, day, s.week)
}

// MarkAgentAbsence takes an agent off the queue for a whole day of the
// active week. Kind is sick, vacation, training or meeting. Training and
// meetings keep the statutory breaks; a second call for the same day
// replaces the first.
func (s *Store) MarkAgentAbsence(agentID, day, kind, reason string) (WeekSchedule, error) {
	day, err := checkDay(day)
	if err != nil {
		return WeekSchedule{}, err
	}
	k := ActivityKind(strings.ToLower(strings.TrimSpace(kind)))
	if !absenceKind(k) {
		return WeekSchedule{}, fmt.Errorf("%w: absence kind %q: want sick, vacation, training or meeting", ErrInvalid, kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.shiftOn(agentID, day); err != nil {
		return WeekSchedule{}, err
	}
	rest := filter(s.absences[s.week], func(a Absence) bool { return a.AgentID != agentID || a.Day != day })
	s.absences[s.week] = append(rest, Absence{AgentID: agentID, Day: day, Kind: k, Reason: reason, Source: absenceManual})
	return s.schedule(s.week), nil
}

// AddIntradayBlock overrides a part of a shift in the active week. Kind is
// meeting, training, break, written or on_queue; the last one calls an
// agent back to the queue. Times are minutes after midnight on the
// 15-minute grid. The block is cut to the shift and never replaces a
// statutory break or lunch.
func (s *Store) AddIntradayBlock(agentID, day string, startMin, endMin int, kind, note string) (WeekSchedule, error) {
	day, err := checkDay(day)
	if err != nil {
		return WeekSchedule{}, err
	}
	k := ActivityKind(strings.ToLower(strings.TrimSpace(kind)))
	if !blockKind(k) {
		return WeekSchedule{}, fmt.Errorf("%w: block kind %q: want meeting, training, break, written or on_queue", ErrInvalid, kind)
	}
	if startMin < 0 || endMin > minutesDay || startMin >= endMin || startMin%IntervalMin != 0 || endMin%IntervalMin != 0 {
		return WeekSchedule{}, fmt.Errorf("%w: block %d-%d: want start before end, both multiples of %d minutes",
			ErrInvalid, startMin, endMin, IntervalMin)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sh, err := s.shiftOn(agentID, day)
	if err != nil {
		return WeekSchedule{}, err
	}
	if sh.Absence != "" {
		return WeekSchedule{}, fmt.Errorf("%w: agent %s is absent on %s (%s)", ErrInvalid, agentID, day, sh.Absence)
	}
	if endMin <= sh.StartMin || startMin >= sh.EndMin {
		return WeekSchedule{}, fmt.Errorf("%w: block %s-%s lies outside the shift %s-%s of agent %s",
			ErrInvalid, clock(startMin), clock(endMin), sh.Start, sh.End, agentID)
	}
	s.blocks[s.week] = append(s.blocks[s.week], IntradayBlock{
		AgentID: agentID, Day: day, StartMin: max(startMin, sh.StartMin), EndMin: min(endMin, sh.EndMin), Kind: k, Note: note,
	})
	return s.schedule(s.week), nil
}

// ToggleIncident switches an incident preset on or off. The result carries
// the key figures of the active week before and after, so the effect can be
// shown at once.
func (s *Store) ToggleIncident(incidentID string, active bool) (IncidentResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.model.incidentIndex(incidentID)
	if i < 0 {
		return IncidentResult{}, fmt.Errorf("%w: incident %q", ErrNotFound, incidentID)
	}
	res := IncidentResult{WeekOffset: s.week, Before: s.schedule(s.week).Summary}
	s.model.Incidents[i].Active = active
	res.After = s.schedule(s.week).Summary
	res.Incident = cloneIncident(&s.model.Incidents[i])
	res.ActiveIncidents = s.model.ActiveIncidents()
	return res, nil
}

// SimulateRouting routes one contact through the bullseye rings against the
// schedule of the requested week, with every absence, intraday block and
// incident that is in effect.
func (s *Store) SimulateRouting(req RoutingSimRequest) (RoutingSimResult, error) {
	if err := checkWeek(req.WeekOffset); err != nil {
		return RoutingSimResult{Request: req, Rings: []RingEvaluation{}, EstimatedWaitSec: NotRouted}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model.Route(s.schedule(req.WeekOffset), req)
}
