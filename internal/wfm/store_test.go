package wfm

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// scheduledOn sums the agents on the queue of a planning group over the
// intervals of a day.
func scheduledOn(w WeekSchedule, pg, day string) int {
	var sum int
	for _, iv := range w.Intervals {
		if iv.PlanningGroupID == pg && iv.Day == day {
			sum += iv.ScheduledOnQueue
		}
	}
	return sum
}

// onQueueIntervals counts the intervals of a shift spent on the queue.
func onQueueIntervals(s Shift) int {
	var n int
	for _, act := range activities(s, ActivityOnQueue) {
		n += (act.EndMin - act.StartMin) / IntervalMin
	}
	return n
}

func TestSnapshotIsComplete(t *testing.T) {
	s := NewStore()
	snap, err := s.Snapshot(1, "Tuesday")
	if err != nil {
		t.Fatal(err)
	}
	if snap.WeekOffset != 1 || snap.Day != "tuesday" || !slices.Equal(snap.Days, Days) || s.ActiveWeek() != 1 {
		t.Errorf("header: week %d, day %q, days %v, active week %d", snap.WeekOffset, snap.Day, snap.Days, s.ActiveWeek())
	}
	if len(snap.Skills) != 14 || len(snap.VirtualQueues) != 8 || len(snap.PlanningGroups) != 4 || len(snap.WorkPlans) != 4 ||
		len(snap.Teams) != 5 || len(snap.Agents) != 56 || len(snap.Incidents) != 5 {
		t.Errorf("layers: %d skills, %d queues, %d groups, %d plans, %d teams, %d agents, %d incidents",
			len(snap.Skills), len(snap.VirtualQueues), len(snap.PlanningGroups), len(snap.WorkPlans), len(snap.Teams), len(snap.Agents), len(snap.Incidents))
	}
	// The schedule is narrowed to the day, the rest covers the week.
	if !slices.Equal(snap.Schedule.Days, []string{"tuesday"}) || len(snap.Schedule.Intervals) != 4*48 || len(snap.Schedule.Agents) != 56 {
		t.Errorf("schedule: days %v, %d intervals, %d agents", snap.Schedule.Days, len(snap.Schedule.Intervals), len(snap.Schedule.Agents))
	}
	for _, a := range snap.Schedule.Agents {
		if len(a.Shifts) != 1 || a.Shifts[0].Day != "tuesday" {
			t.Fatalf("%s: shifts %+v, want Tuesday only", a.AgentID, a.Shifts)
		}
	}
	if len(snap.Heatmap) != 4*6 {
		t.Fatalf("%d heatmap rows, want 4 planning groups x 6 days", len(snap.Heatmap))
	}
	var cells int
	for _, row := range snap.Heatmap {
		want := 48
		if row.Day == "saturday" {
			want = 20
		}
		if len(row.Cells) != want {
			t.Errorf("heatmap %s %s has %d cells, want %d", row.PlanningGroupID, row.Day, len(row.Cells), want)
		}
		for _, c := range row.Cells {
			cells++
			if c.NetDelta != c.Scheduled-c.RequiredNet || c.Status == "" || c.Time != clock(c.StartMin) {
				t.Fatalf("heatmap cell %+v", c)
			}
		}
	}
	if cells != 1040 || snap.KPI.Intervals != 1040 || !snap.ArG.Compliant || snap.ArG.WeekOffset != 1 ||
		!reflect.DeepEqual(snap.KPI, snap.Schedule.Summary) || !reflect.DeepEqual(snap.ArG, snap.Schedule.ArG) {
		t.Errorf("week figures: %d cells, KPI %+v", cells, snap.KPI)
	}
	// An empty day gives the whole week.
	week, err := s.Snapshot(0, "")
	if err != nil {
		t.Fatal(err)
	}
	if week.Day != "" || len(week.Schedule.Intervals) != 1040 || !reflect.DeepEqual(week.Schedule, GenerateSchedule(0)) || s.ActiveWeek() != 0 {
		t.Error("a snapshot without a day must carry the optimised schedule of the whole week")
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"skills"`, `"virtual_queues"`, `"planning_groups"`, `"work_plans"`, `"agents"`, `"incidents"`,
		`"schedule"`, `"heatmap"`, `"arg"`, `"kpi"`, `"week_offset"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("snapshot JSON lacks the key %s", key)
		}
	}
	if strings.Contains(string(raw), "null") {
		i := strings.Index(string(raw), "null")
		t.Errorf("snapshot JSON carries a null near %q", raw[max(0, i-60):i+4])
	}
	for _, bad := range []struct {
		week int
		day  string
	}{{-1, "monday"}, {MaxWeekOffset + 1, "monday"}, {0, "sunday"}, {0, "someday"}} {
		if _, err := s.Snapshot(bad.week, bad.day); !errors.Is(err, ErrInvalid) {
			t.Errorf("Snapshot(%d, %q) = %v, want ErrInvalid", bad.week, bad.day, err)
		}
	}
	if s.ActiveWeek() != 0 {
		t.Error("a rejected snapshot changed the active week")
	}
}

func TestStoreHandsOutCopies(t *testing.T) {
	s := NewStore()
	snap, _ := s.Snapshot(0, "monday")
	snap.Agents[0].Skills["lang:de"] = 1
	snap.VirtualQueues[0].Rings[0].MinProficiency = 1
	snap.PlanningGroups[0].VirtualQueues[0] = "x"
	snap.Incidents[0].Active = true
	m := s.Model()
	m.Agents[1].Skills["tech_fiber"] = 1
	agent, _ := s.UpdateAgentSkills("zh-tech-03", map[string]int{})
	agent.Skills["lang:de"] = 1
	vq, _ := s.UpdateVirtualQueue(VQFiberTechDE, VirtualQueuePatch{})
	vq.Rings[0].RequiredSkills[0] = "x"
	pg, _ := s.UpdatePlanningGroup(PGTechVoice, PlanningGroupPatch{})
	pg.VirtualQueues[0] = "x"
	if !reflect.DeepEqual(s.Model(), DefaultModel()) {
		t.Fatal("changing a returned value changed the store")
	}
}

func TestUpdateAgentSkills(t *testing.T) {
	s := NewStore()
	// Reto Brunner: German 5, English 3, fiber 5, TV 4, onboarding 3.
	a, err := s.UpdateAgentSkills("zh-tech-01", map[string]int{"tech_tv": 2, "lang:it": 4, "onboarding": 0})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"lang:de": 5, "lang:en": 3, "tech_fiber": 5, "tech_tv": 2, "lang:it": 4}
	if !reflect.DeepEqual(a.Skills, want) {
		t.Errorf("skills = %v, want %v", a.Skills, want)
	}
	m := s.Model()
	if !reflect.DeepEqual(m.Agents[0].Skills, want) {
		t.Errorf("stored skills = %v", m.Agents[0].Skills)
	}
	// The new skills count in routing at once: he no longer is a TV expert,
	// but he now covers Italian fiber calls.
	req := RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30"}
	res, err := s.SimulateRouting(req)
	if err != nil || slices.Contains(res.Rings[0].MatchedAgentIDs, "zh-tech-01") {
		t.Errorf("zh-tech-01 still matches ring 1 with TV 2: %+v, %v", res.Rings, err)
	}
	req.ExtraSkills = []string{"lang:it"}
	res, err = s.SimulateRouting(req)
	if err != nil || res.MatchedRing != 2 || res.SelectedAgent.AgentID != "zh-tech-01" {
		t.Errorf("want zh-tech-01 in ring 2 for an Italian fiber call, got %+v, %v", res, err)
	}
	for name, c := range map[string]struct {
		id     string
		skills map[string]int
		want   error
	}{
		"unknown agent": {"zh-tech-99", map[string]int{"billing": 3}, ErrNotFound},
		"unknown skill": {"zh-tech-01", map[string]int{"billing": 3, "lang:xx": 3}, ErrInvalid},
		"too high":      {"zh-tech-01", map[string]int{"billing": 6}, ErrInvalid},
		"negative":      {"zh-tech-01", map[string]int{"billing": 3, "dunning": -1}, ErrInvalid},
	} {
		if _, err := s.UpdateAgentSkills(c.id, c.skills); !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", name, err, c.want)
		}
	}
	m = s.Model()
	if !reflect.DeepEqual(m.Agents[0].Skills, want) {
		t.Errorf("a rejected update changed the skills: %v", m.Agents[0].Skills)
	}
}

func TestUpdateVirtualQueue(t *testing.T) {
	s := NewStore()
	before, _ := s.Snapshot(0, "")
	q, err := s.UpdateVirtualQueue(VQFiberTechDE, VirtualQueuePatch{
		Name: ptr("Fiber desk"), AHTSec: ptr(600), ServiceLevelPct: ptr(85.0), ServiceLevelSec: ptr(30),
		Priority: ptr(6), DailyVolume: ptr(700.0), SaturdayFactor: ptr(0.2),
	})
	if err != nil {
		t.Fatal(err)
	}
	if q.Name != "Fiber desk" || q.AHTSec != 600 || q.ServiceLevelPct != 85 || q.ServiceLevelSec != 30 || q.Priority != 6 ||
		q.DailyVolume != 700 || q.SaturdayFactor != 0.2 || len(q.Rings) != 3 || q.ID != VQFiberTechDE {
		t.Errorf("patched queue = %+v", q)
	}
	after, _ := s.Snapshot(0, "")
	b, a := interval(t, before.Schedule, PGTechVoice, "wednesday", "09:30"), interval(t, after.Schedule, PGTechVoice, "wednesday", "09:30")
	if a.Offered <= b.Offered || a.AHTSec <= b.AHTSec || a.RequiredNet <= b.RequiredNet {
		t.Errorf("more volume and a longer handle time should need more agents: %+v -> %+v", b, a)
	}
	// New rings: two instead of three.
	rings := []BullseyeRing{
		{Ring: 1, FromSec: 0, ToSec: 30, MinProficiency: 3, RequiredSkills: []string{"lang:de", "tech_fiber"}},
		{Ring: 2, FromSec: 30, ToSec: 0, MinProficiency: 1, RequiredSkills: []string{"tech_fiber"}, OverflowVQ: VQMobileBillingDE},
	}
	q, err = s.UpdateVirtualQueue(VQFiberTechDE, VirtualQueuePatch{Rings: &rings})
	if err != nil || len(q.Rings) != 2 || q.Rings[1].OverflowVQ != VQMobileBillingDE || q.AHTSec != 600 {
		t.Fatalf("ring patch: %+v, %v", q, err)
	}
	rings[0].RequiredSkills[0] = "x" // the store took a copy
	res, err := s.SimulateRouting(RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30", ExtraSkills: []string{"lang:it"}})
	if err != nil || len(res.Rings) == 0 || res.Rings[0].ToSec != 30 || res.Rings[0].MinProficiency != 3 {
		t.Errorf("routing does not use the new rings: %+v, %v", res.Rings, err)
	}
	state := s.Model()
	for name, patch := range map[string]VirtualQueuePatch{
		"zero handle time":   {AHTSec: ptr(0)},
		"service level 0":    {ServiceLevelPct: ptr(0.0)},
		"service level 101":  {ServiceLevelPct: ptr(101.0)},
		"threshold 0":        {ServiceLevelSec: ptr(0)},
		"priority 0":         {Priority: ptr(0)},
		"negative volume":    {DailyVolume: ptr(-1.0)},
		"saturday factor 2":  {SaturdayFactor: ptr(2.0)},
		"no rings":           {Rings: &[]BullseyeRing{}},
		"unknown ring skill": {Rings: &[]BullseyeRing{{Ring: 1, MinProficiency: 1, RequiredSkills: []string{"lang:xx"}}}},
		"overflow to itself": {Rings: &[]BullseyeRing{{Ring: 1, MinProficiency: 1, RequiredSkills: []string{"lang:de"}, OverflowVQ: VQFiberTechDE}}},
		"gap between rings": {Rings: &[]BullseyeRing{
			{Ring: 1, FromSec: 0, ToSec: 20, MinProficiency: 4, RequiredSkills: []string{"lang:de"}},
			{Ring: 2, FromSec: 40, ToSec: 0, MinProficiency: 1, RequiredSkills: []string{"lang:de"}},
		}},
		// One bad field rejects the whole patch.
		"good and bad": {Name: ptr("Renamed"), AHTSec: ptr(-5)},
	} {
		if _, err := s.UpdateVirtualQueue(VQFiberTechDE, patch); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.UpdateVirtualQueue("VQ_NONE", VirtualQueuePatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown queue: error %v, want ErrNotFound", err)
	}
	if !reflect.DeepEqual(s.Model(), state) {
		t.Error("a rejected patch changed the model")
	}
}

func TestUpdatePlanningGroup(t *testing.T) {
	s := NewStore()
	before, _ := s.Snapshot(0, "")
	g, err := s.UpdatePlanningGroup(PGTechVoice, PlanningGroupPatch{
		Name: ptr("Tech"), ShrinkagePct: ptr(40.0), ServiceLevelPct: ptr(90.0), ServiceLevelSec: ptr(10), MaxOccupancyPct: ptr(80.0),
	})
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Tech" || g.ShrinkagePct != 40 || g.ServiceLevelPct != 90 || g.ServiceLevelSec != 10 || g.MaxOccupancyPct != 80 ||
		!slices.Equal(g.VirtualQueues, []string{VQFiberTechDE, VQL2Escalation}) {
		t.Errorf("patched group = %+v", g)
	}
	after, _ := s.Snapshot(0, "")
	b, a := interval(t, before.Schedule, PGTechVoice, "wednesday", "09:30"), interval(t, after.Schedule, PGTechVoice, "wednesday", "09:30")
	if a.RequiredNet <= b.RequiredNet || a.RequiredGross != RequiredGrossAgents(a.RequiredNet, 40) || a.Offered != b.Offered {
		t.Errorf("a stricter target and more shrinkage should need more agents: %+v -> %+v", b, a)
	}
	// The other groups are untouched.
	if got, was := interval(t, after.Schedule, PGRetentionVIP, "wednesday", "09:30"), interval(t, before.Schedule, PGRetentionVIP, "wednesday", "09:30"); got.RequiredNet != was.RequiredNet {
		t.Errorf("the patch leaked into another group: %+v -> %+v", was, got)
	}
	state := s.Model()
	for name, patch := range map[string]PlanningGroupPatch{
		"shrinkage 95":    {ShrinkagePct: ptr(95.0)},
		"shrinkage -1":    {ShrinkagePct: ptr(-1.0)},
		"service level 0": {ServiceLevelPct: ptr(0.0)},
		"threshold -5":    {ServiceLevelSec: ptr(-5)},
		"occupancy 0":     {MaxOccupancyPct: ptr(0.0)},
		"occupancy 120":   {MaxOccupancyPct: ptr(120.0)},
	} {
		if _, err := s.UpdatePlanningGroup(PGTechVoice, patch); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.UpdatePlanningGroup("PG_NONE", PlanningGroupPatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown group: error %v, want ErrNotFound", err)
	}
	if !reflect.DeepEqual(s.Model(), state) {
		t.Error("a rejected patch changed the model")
	}
}

func TestStoreGenerateSchedule(t *testing.T) {
	s := NewStore()
	solved, err := s.GenerateSchedule(2, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(solved, GenerateSchedule(2)) || s.ActiveWeek() != 2 {
		t.Error("the store's optimised schedule differs from GenerateSchedule")
	}
	fixed, err := s.GenerateSchedule(2, false)
	if err != nil || fixed.Optimized || fixed.Summary.DeficitAgentHours <= solved.Summary.DeficitAgentHours || !fixed.ArG.Compliant {
		t.Errorf("fixed schedule: optimized %v, deficit %.1f (solved %.1f), %v", fixed.Optimized, fixed.Summary.DeficitAgentHours, solved.Summary.DeficitAgentHours, err)
	}
	// The choice sticks to the week, and only to that week.
	snap, _ := s.Snapshot(2, "")
	if snap.Schedule.Optimized || !reflect.DeepEqual(snap.Schedule, fixed) {
		t.Error("the snapshot of the week does not show the schedule that was generated")
	}
	other, _ := s.Snapshot(1, "")
	if !other.Schedule.Optimized {
		t.Error("another week lost its optimised schedule")
	}
	for _, week := range []int{-1, MaxWeekOffset + 1} {
		if _, err := s.GenerateSchedule(week, true); !errors.Is(err, ErrInvalid) {
			t.Errorf("GenerateSchedule(%d) = %v, want ErrInvalid", week, err)
		}
	}
	for week := 0; week <= MaxWeekOffset; week++ {
		w, err := s.GenerateSchedule(week, true)
		if err != nil || !w.ArG.Compliant || w.WeekOffset != week {
			t.Errorf("week %d: %v, ArG %+v", week, err, w.ArG.Violations)
		}
	}
}

func TestMarkAgentAbsence(t *testing.T) {
	s := NewStore()
	base, _ := s.GenerateSchedule(1, true)
	w, err := s.MarkAgentAbsence("zh-tech-13", "Wednesday", "sick", "Flu")
	if err != nil {
		t.Fatal(err)
	}
	sick := mustShift(t, agentWeek(t, w, "zh-tech-13"), "wednesday")
	if w.WeekOffset != 1 || sick.Absence != ActivitySick || sick.AbsenceReason != "Flu" || len(sick.Activities) != 1 || sick.Activities[0].Note != "Flu" {
		t.Errorf("sick day: %+v", sick)
	}
	if w.Summary.AgentsAbsent != 1 || len(w.Absences) != 1 || w.Absences[0] != (Absence{"zh-tech-13", "wednesday", ActivitySick, "Flu", "manual"}) {
		t.Errorf("absences: %+v", w.Absences)
	}
	// Nobody else's schedule moves: the group loses exactly the time the
	// sick agent would have spent on the queue.
	lost := onQueueIntervals(mustShift(t, agentWeek(t, base, "zh-tech-13"), "wednesday"))
	if got, was := scheduledOn(w, PGTechVoice, "wednesday"), scheduledOn(base, PGTechVoice, "wednesday"); got != was-lost || lost < 30 {
		t.Errorf("a sick agent should cost %d agent intervals on Wednesday: %d, before %d", lost, got, was)
	}
	if !w.ArG.Compliant {
		t.Errorf("ArG violations: %+v", w.ArG.Violations)
	}
	// A second call for the same day replaces the first.
	w, err = s.MarkAgentAbsence("zh-tech-13", "wednesday", "training", "Course")
	if err != nil || len(w.Absences) != 1 || w.Absences[0].Kind != ActivityTraining {
		t.Errorf("replacing an absence: %+v, %v", w.Absences, err)
	}
	if day := mustShift(t, agentWeek(t, w, "zh-tech-13"), "wednesday"); len(activities(day, ActivityLunch)) != 1 || len(activities(day, ActivityBreak)) != 2 {
		t.Errorf("training keeps the breaks: %+v", day.Activities)
	}
	for _, kind := range []string{"vacation", "meeting"} {
		if _, err := s.MarkAgentAbsence("bs-mobile-01", "friday", kind, ""); err != nil {
			t.Errorf("absence kind %s: %v", kind, err)
		}
	}
	// It applies to the active week only.
	other, _ := s.Snapshot(0, "")
	if len(other.Schedule.Absences) != 0 || !reflect.DeepEqual(other.Schedule, GenerateSchedule(0)) {
		t.Error("the absence leaked into another week")
	}
	back, _ := s.Snapshot(1, "")
	if len(back.Schedule.Absences) != 2 {
		t.Errorf("week 1 lost its absences: %+v", back.Schedule.Absences)
	}
	for name, c := range map[string]struct {
		id, day, kind string
		want          error
	}{
		"unknown agent": {"zh-tech-99", "monday", "sick", ErrNotFound},
		"unknown day":   {"zh-tech-13", "sunday", "sick", ErrInvalid},
		"unknown kind":  {"zh-tech-13", "monday", "lunch", ErrInvalid},
		"on_queue":      {"zh-tech-13", "monday", "on_queue", ErrInvalid},
		"no shift":      {"zh-tech-13", "saturday", "sick", ErrInvalid}, // expert day shift: no Saturdays
	} {
		if _, err := s.MarkAgentAbsence(c.id, c.day, c.kind, ""); !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", name, err, c.want)
		}
	}
	if after, _ := s.Snapshot(1, ""); len(after.Schedule.Absences) != 2 {
		t.Errorf("a rejected absence was stored: %+v", after.Schedule.Absences)
	}
}

func TestAddIntradayBlock(t *testing.T) {
	s := NewStore()
	base, _ := s.GenerateSchedule(0, true)
	lunch := activities(mustShift(t, agentWeek(t, base, "ch-vip-l2-05"), "monday"), ActivityLunch)[0]
	// A long meeting from 10:00 to 15:00, right across lunch and a break.
	w, err := s.AddIntradayBlock("ch-vip-l2-05", "monday", 600, 900, "meeting", "Key account review")
	if err != nil {
		t.Fatal(err)
	}
	day := mustShift(t, agentWeek(t, w, "ch-vip-l2-05"), "monday")
	if got := activities(day, ActivityLunch); len(got) != 1 || got[0] != lunch || len(activities(day, ActivityBreak)) != 2 {
		t.Errorf("the meeting must not replace lunch or breaks: %+v", day.Activities)
	}
	var meeting int
	for _, act := range day.Activities {
		inside := act.StartMin >= 600 && act.EndMin <= 900
		switch {
		case act.Kind == ActivityMeeting:
			meeting += act.EndMin - act.StartMin
			if !inside || act.Note != "Key account review" {
				t.Errorf("meeting activity %+v", act)
			}
		case inside && act.Kind == ActivityOnQueue:
			t.Errorf("the agent is still on the queue during the meeting: %+v", act)
		}
	}
	if meeting < 180 || !w.ArG.Compliant || len(w.IntradayBlocks) != 1 {
		t.Errorf("meeting of %d min, ArG %v, blocks %+v", meeting, w.ArG.Compliant, w.IntradayBlocks)
	}
	if got, was := interval(t, w, PGRetentionVIP, "monday", "10:00"), interval(t, base, PGRetentionVIP, "monday", "10:00"); got.ScheduledOnQueue != was.ScheduledOnQueue-1 {
		t.Errorf("the meeting should cost one head at 10:00: %d, before %d", got.ScheduledOnQueue, was.ScheduledOnQueue)
	}
	if aw := agentWeek(t, w, "ch-vip-l2-05"); aw.PaidHours != 41.25 {
		t.Errorf("a block must not change the paid hours: %.2f", aw.PaidHours)
	}
	// A written block moves the agent to the written planning group.
	w, err = s.AddIntradayBlock("bs-mobile-01", "tuesday", 14*60, 15*60, "written", "Backlog")
	if err != nil {
		t.Fatal(err)
	}
	if got, was := interval(t, w, PGWrittenBackoffice, "tuesday", "14:15"), interval(t, base, PGWrittenBackoffice, "tuesday", "14:15"); got.ScheduledOnQueue != was.ScheduledOnQueue+1 {
		t.Errorf("the written block should add one head to the back office: %d, before %d", got.ScheduledOnQueue, was.ScheduledOnQueue)
	}
	// Calling an omni agent back to the queue removes the written block.
	written := activities(mustShift(t, agentWeek(t, base, "ls-romandie-03"), "thursday"), ActivityWritten)[0]
	w, err = s.AddIntradayBlock("ls-romandie-03", "thursday", written.StartMin, written.EndMin, "on_queue", "Peak")
	if err != nil || len(activities(mustShift(t, agentWeek(t, w, "ls-romandie-03"), "thursday"), ActivityWritten)) != 0 {
		t.Errorf("the agent should be back on the queue: %v", err)
	}
	// A block that sticks out of the shift is cut to it.
	w, err = s.AddIntradayBlock("zh-tech-11", "friday", 12*60, 16*60, "training", "")
	if err != nil {
		t.Fatal(err)
	}
	if b := w.IntradayBlocks[len(w.IntradayBlocks)-1]; b.StartMin != 12*60 || b.EndMin != 13*60 {
		t.Errorf("block was not cut to the part-time shift: %+v", b)
	}
	if len(w.IntradayBlocks) != 4 || !w.ArG.Compliant {
		t.Errorf("%d blocks, ArG %v", len(w.IntradayBlocks), w.ArG.Compliant)
	}
	if _, err := s.MarkAgentAbsence("zh-tech-12", "monday", "sick", ""); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		id, day  string
		from, to int
		kind     string
		want     error
	}{
		"unknown agent":   {"zh-tech-99", "monday", 600, 660, "meeting", ErrNotFound},
		"unknown day":     {"zh-tech-01", "sunday", 600, 660, "meeting", ErrInvalid},
		"unknown kind":    {"zh-tech-01", "monday", 600, 660, "lunch", ErrInvalid},
		"sick as a block": {"zh-tech-01", "monday", 600, 660, "sick", ErrInvalid},
		"off the grid":    {"zh-tech-01", "monday", 600, 650, "meeting", ErrInvalid},
		"end before":      {"zh-tech-01", "monday", 660, 600, "meeting", ErrInvalid},
		"empty":           {"zh-tech-01", "monday", 600, 600, "meeting", ErrInvalid},
		"negative":        {"zh-tech-01", "monday", -15, 600, "meeting", ErrInvalid},
		"past midnight":   {"zh-tech-01", "monday", 600, 1455, "meeting", ErrInvalid},
		"outside shift":   {"zh-tech-11", "monday", 14 * 60, 15 * 60, "meeting", ErrInvalid}, // works 08:00-13:00
		"no shift":        {"zh-tech-11", "saturday", 600, 660, "meeting", ErrInvalid},
		"absent that day": {"zh-tech-12", "monday", 600, 660, "meeting", ErrInvalid},
	} {
		if _, err := s.AddIntradayBlock(c.id, c.day, c.from, c.to, c.kind, ""); !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", name, err, c.want)
		}
	}
	if after, _ := s.Snapshot(0, ""); len(after.Schedule.IntradayBlocks) != 4 {
		t.Errorf("a rejected block was stored: %d blocks", len(after.Schedule.IntradayBlocks))
	}
}

func TestToggleIncident(t *testing.T) {
	s := NewStore()
	if _, err := s.GenerateSchedule(0, true); err != nil {
		t.Fatal(err)
	}
	res, err := s.ToggleIncident(IncidentFiberOutageLugano, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incident.Active || res.Incident.ID != IncidentFiberOutageLugano || res.WeekOffset != 0 ||
		!slices.Equal(res.ActiveIncidents, []string{IncidentFiberOutageLugano}) {
		t.Errorf("result header: %+v", res)
	}
	if !reflect.DeepEqual(res.Before, GenerateSchedule(0).Summary) {
		t.Error("Before is not the summary of the undisturbed week")
	}
	if res.After.Offered <= res.Before.Offered+2000 || res.After.DeficitAgentHours <= res.Before.DeficitAgentHours+100 ||
		res.After.PredictedSLPct >= res.Before.PredictedSLPct || res.After.PeakDeficit <= res.Before.PeakDeficit ||
		!strings.Contains(res.After.PeakDeficitAt, PGTechVoice+" tuesday") {
		t.Errorf("the outage should swamp Tuesday: before %+v\nafter %+v", res.Before, res.After)
	}
	// Incidents apply to every week.
	for week := 0; week <= MaxWeekOffset; week++ {
		snap, _ := s.Snapshot(week, "tuesday")
		if !slices.Equal(snap.KPI.ActiveIncidents, []string{IncidentFiberOutageLugano}) || !snap.Incidents[0].Active || snap.Incidents[1].Active {
			t.Errorf("week %d does not show the incident", week)
		}
		if tech := interval(t, snap.Schedule, PGTechVoice, "tuesday", "09:30"); tech.Status != StatusUnderstaffed || !snap.ArG.Compliant {
			t.Errorf("week %d: Tuesday 09:30 = %+v, ArG %v", week, tech, snap.ArG.Compliant)
		}
	}
	// The flu wave marks six agents sick at once.
	if _, err := s.Snapshot(0, ""); err != nil {
		t.Fatal(err)
	}
	flu, err := s.ToggleIncident(IncidentFluWave, true)
	if err != nil || len(flu.Incident.SickAgents) != 6 || flu.After.AgentsAbsent != 6 || flu.Before.AgentsAbsent != 0 ||
		flu.After.OnQueueHours >= flu.Before.OnQueueHours || !slices.Equal(flu.ActiveIncidents, []string{IncidentFiberOutageLugano, IncidentFluWave}) {
		t.Errorf("flu wave: %+v, %v", flu, err)
	}
	if res, _ := s.SimulateRouting(RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "10:30"}); slices.ContainsFunc(res.Rings, func(r RingEvaluation) bool {
		return slices.Contains(r.MatchedAgentIDs, "zh-tech-03") || slices.Contains(r.MatchedAgentIDs, "zh-tech-09")
	}) {
		t.Error("a sick agent was offered a contact")
	}
	// Switching on twice changes nothing; switching off restores the week.
	again, _ := s.ToggleIncident(IncidentFluWave, true)
	if !reflect.DeepEqual(again.Before, again.After) || len(again.ActiveIncidents) != 2 {
		t.Error("switching an active incident on again changed the figures")
	}
	if _, err := s.ToggleIncident(IncidentFluWave, false); err != nil {
		t.Fatal(err)
	}
	off, err := s.ToggleIncident(IncidentFiberOutageLugano, false)
	if err != nil || off.Incident.Active || len(off.ActiveIncidents) != 0 || off.ActiveIncidents == nil || !reflect.DeepEqual(off.After, res.Before) {
		t.Errorf("switching off should restore the undisturbed week: %+v, %v", off.After, err)
	}
	if _, err := s.ToggleIncident("meteor_strike", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown incident: error %v, want ErrNotFound", err)
	}
	// Each of the five presets changes the week it is switched on in.
	for _, in := range DefaultModel().Incidents {
		r, err := s.ToggleIncident(in.ID, true)
		if err != nil || reflect.DeepEqual(r.Before, r.After) || r.After.DeficitAgentHours <= r.Before.DeficitAgentHours || r.After.ArGViolations != 0 {
			t.Errorf("incident %s has no effect or breaks the ArG: %+v, %v", in.ID, r.After, err)
		}
		if _, err := s.ToggleIncident(in.ID, false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreSimulateRouting(t *testing.T) {
	s := NewStore()
	req := RoutingSimRequest{VQID: VQBusinessVIP, Day: "thursday", Time: "10:00", WeekOffset: 2}
	res, err := s.SimulateRouting(req)
	if err != nil || !res.Routed || res.MatchedRing != 1 || !reflect.DeepEqual(res, SimulateRouting(req)) {
		t.Fatalf("store routing differs from the seeded model: %+v, %v", res, err)
	}
	checkRouting(t, res)
	if s.ActiveWeek() != 0 {
		t.Error("a routing simulation must not change the active week")
	}
	// Overrides of the requested week count: the chosen agent falls sick.
	if _, err := s.GenerateSchedule(2, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkAgentAbsence(res.SelectedAgent.AgentID, "thursday", "sick", ""); err != nil {
		t.Fatal(err)
	}
	next, err := s.SimulateRouting(req)
	if err != nil || !next.Routed || next.SelectedAgent.AgentID == res.SelectedAgent.AgentID ||
		slices.Contains(next.Rings[0].MatchedAgentIDs, res.SelectedAgent.AgentID) || next.OnQueueAgents != res.OnQueueAgents-1 {
		t.Errorf("the sick agent is still routed: %+v, %v", next, err)
	}
	// Another week is not affected.
	req.WeekOffset = 0
	if other, _ := s.SimulateRouting(req); !reflect.DeepEqual(other, SimulateRouting(req)) {
		t.Error("the absence leaked into another week")
	}
	for name, c := range map[string]struct {
		req  RoutingSimRequest
		want error
	}{
		"week 4":        {RoutingSimRequest{VQID: VQBusinessVIP, Day: "monday", Time: "10:00", WeekOffset: 4}, ErrInvalid},
		"week -1":       {RoutingSimRequest{VQID: VQBusinessVIP, Day: "monday", Time: "10:00", WeekOffset: -1}, ErrInvalid},
		"unknown queue": {RoutingSimRequest{VQID: "VQ_NONE", Day: "monday", Time: "10:00"}, ErrNotFound},
		"bad time":      {RoutingSimRequest{VQID: VQBusinessVIP, Day: "monday", Time: "10"}, ErrInvalid},
	} {
		got, err := s.SimulateRouting(c.req)
		if !errors.Is(err, c.want) || got.Routed || got.Rings == nil || got.EstimatedWaitSec != NotRouted {
			t.Errorf("%s: %+v, error %v, want %v", name, got, err, c.want)
		}
	}
}

func TestReset(t *testing.T) {
	s := NewStore()
	fresh, _ := s.Snapshot(0, "")
	if _, err := s.GenerateSchedule(3, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkAgentAbsence("zh-tech-01", "monday", "sick", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddIntradayBlock("zh-tech-02", "monday", 600, 660, "meeting", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ToggleIncident(IncidentBlackFriday, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAgentSkills("zh-tech-01", map[string]int{"billing": 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVirtualQueue(VQRetention, VirtualQueuePatch{AHTSec: ptr(900)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdatePlanningGroup(PGRetentionVIP, PlanningGroupPatch{ShrinkagePct: ptr(35.0)}); err != nil {
		t.Fatal(err)
	}
	s.Reset()
	if s.ActiveWeek() != 0 || !reflect.DeepEqual(s.Model(), DefaultModel()) {
		t.Fatal("Reset did not restore the seeded model and week 0")
	}
	for week := 0; week <= MaxWeekOffset; week++ {
		snap, _ := s.Snapshot(week, "")
		if !reflect.DeepEqual(snap.Schedule, GenerateSchedule(week)) {
			t.Errorf("week %d still carries overrides after Reset", week)
		}
	}
	if again, _ := s.Snapshot(0, ""); !reflect.DeepEqual(again, fresh) {
		t.Error("the snapshot after Reset differs from a fresh store")
	}
}

// TestStoreIsSafeForConcurrentUse hammers every method from many
// goroutines; the race detector does the checking.
func TestStoreIsSafeForConcurrentUse(t *testing.T) {
	s := NewStore()
	agents := DefaultModel().Agents
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				week, day := (g+i)%(MaxWeekOffset+1), Days[(g*3+i)%5]
				agent := agents[(g*7+i*5)%len(agents)].ID
				switch (g + i) % 9 {
				case 0:
					if snap, err := s.Snapshot(week, day); err != nil || !snap.ArG.Compliant {
						t.Errorf("Snapshot: %v", err)
					}
				case 1:
					if _, err := s.GenerateSchedule(week, i%2 == 0); err != nil {
						t.Errorf("GenerateSchedule: %v", err)
					}
				case 2:
					if _, err := s.UpdateAgentSkills(agent, map[string]int{"billing": 1 + i%5}); err != nil {
						t.Errorf("UpdateAgentSkills: %v", err)
					}
				case 3:
					if _, err := s.UpdateVirtualQueue(VQRetention, VirtualQueuePatch{AHTSec: ptr(400 + 10*i)}); err != nil {
						t.Errorf("UpdateVirtualQueue: %v", err)
					}
				case 4:
					if _, err := s.UpdatePlanningGroup(PGRetentionVIP, PlanningGroupPatch{ShrinkagePct: ptr(20.0 + float64(i))}); err != nil {
						t.Errorf("UpdatePlanningGroup: %v", err)
					}
				case 5:
					// The agent may be absent already or the week may change
					// under us: only the race detector judges this call.
					_, _ = s.MarkAgentAbsence(agent, day, "training", "")
				case 6:
					_, _ = s.AddIntradayBlock(agent, day, 600, 660, "meeting", "")
				case 7:
					if _, err := s.ToggleIncident(IncidentDoubleBilling, i%2 == 0); err != nil {
						t.Errorf("ToggleIncident: %v", err)
					}
				default:
					if _, err := s.SimulateRouting(RoutingSimRequest{VQID: VQFrOmni, Day: day, Time: "10:00", WeekOffset: week, BusyRate: 0.5}); err != nil {
						t.Errorf("SimulateRouting: %v", err)
					}
					_, _ = s.Model(), s.ActiveWeek()
				}
			}
		}(g)
	}
	wg.Wait()
	s.Reset()
	if snap, err := s.Snapshot(0, ""); err != nil || !reflect.DeepEqual(snap.Schedule, GenerateSchedule(0)) {
		t.Errorf("the store is not clean after Reset: %v", err)
	}
}
