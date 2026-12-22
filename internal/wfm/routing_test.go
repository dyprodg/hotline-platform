package wfm

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func route(t *testing.T, req RoutingSimRequest) RoutingSimResult {
	t.Helper()
	m := DefaultModel()
	res, err := m.Route(m.Schedule(ScheduleOptions{WeekOffset: req.WeekOffset, Optimize: true}), req)
	if err != nil {
		t.Fatalf("Route(%+v): %v", req, err)
	}
	checkRouting(t, res)
	return res
}

// checkRouting verifies what has to hold for every routing result.
func checkRouting(t *testing.T, res RoutingSimResult) {
	t.Helper()
	if !res.Routed {
		if res.SelectedAgent != nil || res.MatchedRing != 0 || res.EstimatedWaitSec != NotRouted || res.OverflowedToVQ != "" || res.Reason == "" {
			t.Errorf("unrouted contact carries a result: %+v", res)
		}
		return
	}
	if res.SelectedAgent == nil || len(res.Rings) == 0 || res.Reason == "" {
		t.Fatalf("routed contact without agent, rings or reason: %+v", res)
	}
	var wait, selected int
	for i, r := range res.Rings {
		wait += r.WaitAddedSec
		if r.MatchedAgents != len(r.MatchedAgentIDs) || r.IdleAgents > r.MatchedAgents {
			t.Errorf("ring %d: counts do not match the ids: %+v", r.Ring, r)
		}
		if r.Selected {
			selected++
			if r.SkippedReason != "" || r.Ring != res.MatchedRing || !slices.Contains(r.MatchedAgentIDs, res.SelectedAgent.AgentID) {
				t.Errorf("selected ring is inconsistent: %+v", r)
			}
			if r.Overflow != (res.OverflowedToVQ != "") || r.Overflow && r.VQID != res.OverflowedToVQ {
				t.Errorf("overflow flag and queue disagree: %+v / %q", r, res.OverflowedToVQ)
			}
			continue
		}
		if r.SkippedReason == "" {
			t.Errorf("ring %d was skipped without a reason", r.Ring)
		}
		if i > 0 && r.Ring < res.Rings[i-1].Ring {
			t.Errorf("rings are out of order: %+v", res.Rings)
		}
	}
	if selected != 1 || wait != res.EstimatedWaitSec {
		t.Errorf("%d rings selected; waits add up to %d, estimate is %d", selected, wait, res.EstimatedWaitSec)
	}
	if res.SelectedAgent.FreeInSec > res.EstimatedWaitSec {
		t.Errorf("agent is free in %d s but takes the contact after %d s", res.SelectedAgent.FreeInSec, res.EstimatedWaitSec)
	}
	var score int
	for _, s := range res.SelectedAgent.Skills {
		score += s.Proficiency
	}
	if score != res.SelectedAgent.Score || len(res.SelectedAgent.Skills) == 0 {
		t.Errorf("score %d does not match the skills %v", res.SelectedAgent.Score, res.SelectedAgent.Skills)
	}
}

func TestRing1TakesTheContactWhenAnExpertIsIdle(t *testing.T) {
	res := route(t, RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30"})
	if !res.Routed || res.MatchedRing != 1 || res.EstimatedWaitSec != 0 || res.OverflowedToVQ != "" || len(res.Rings) != 1 || res.BusyAgents != 0 {
		t.Fatalf("want ring 1 at once, got %+v", res)
	}
	ring := res.Rings[0]
	if ring.MinProficiency != 4 || !slices.Equal(ring.RequiredSkills, []string{"lang:de", "tech_fiber", "tech_tv"}) || ring.MatchedAgents < 3 {
		t.Errorf("ring 1 = %+v", ring)
	}
	// The best skilled expert wins: Sandra Frei has 5 in all three skills.
	if res.SelectedAgent.AgentID != "zh-tech-10" || res.SelectedAgent.Score != 15 {
		t.Errorf("selected %+v, want zh-tech-10 with score 15", res.SelectedAgent)
	}
	m := DefaultModel()
	for _, id := range ring.MatchedAgentIDs {
		a := m.Agents[m.agentIndex(id)]
		if a.Skills["lang:de"] < 4 || a.Skills["tech_fiber"] < 4 || a.Skills["tech_tv"] < 4 {
			t.Errorf("%s matched ring 1 with %v", id, a.Skills)
		}
	}
}

func TestExtraSkillPushesTheContactToAWiderRing(t *testing.T) {
	// Nobody is an expert in German, fiber, TV and Italian at once; ring 2
	// drops TV and asks for proficiency 2 only.
	res := route(t, RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30", ExtraSkills: []string{"lang:it"}})
	if res.MatchedRing != 2 || res.EstimatedWaitSec != 20 || len(res.Rings) != 2 {
		t.Fatalf("want ring 2 after 20 s, got %+v", res)
	}
	first, second := res.Rings[0], res.Rings[1]
	if first.MatchedAgents != 0 || first.WaitAddedSec != 20 || !strings.Contains(first.SkippedReason, "proficiency 4") ||
		!slices.Equal(first.RequiredSkills, []string{"lang:de", "tech_fiber", "tech_tv", "lang:it"}) {
		t.Errorf("ring 1 = %+v", first)
	}
	if !slices.Equal(second.RequiredSkills, []string{"lang:de", "tech_fiber", "lang:it"}) || second.MinProficiency != 2 {
		t.Errorf("ring 2 = %+v", second)
	}
	if res.SelectedAgent.AgentID != "ch-vip-l2-04" {
		t.Errorf("selected %s, want the Italian-speaking second-level agent", res.SelectedAgent.AgentID)
	}
	// An extra skill that is required anyway changes nothing.
	same := route(t, RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30", ExtraSkills: []string{"tech_fiber", "tech_fiber"}})
	if same.MatchedRing != 1 || len(same.Rings[0].RequiredSkills) != 3 {
		t.Errorf("a repeated skill changed the routing: %+v", same.Rings[0])
	}
}

func TestLastRingOverflowsToTheBackupQueue(t *testing.T) {
	// Saturday of week 1: no second-level agent works, but the VIP desk,
	// the backup queue of the escalation queue, has one.
	res := route(t, RoutingSimRequest{VQID: VQL2Escalation, Day: "saturday", Time: "10:00", WeekOffset: 1})
	if !res.Routed || res.MatchedRing != 3 || res.OverflowedToVQ != VQBusinessVIP || res.EstimatedWaitSec != 60 {
		t.Fatalf("want an overflow to the VIP desk after 60 s, got %+v", res)
	}
	if len(res.Rings) != 4 {
		t.Fatalf("want rings 1, 2, 3 and the overflow step, got %d", len(res.Rings))
	}
	for i, wantWait := range []int{20, 40, 0} {
		r := res.Rings[i]
		if r.Ring != i+1 || r.VQID != VQL2Escalation || r.Overflow || r.Selected || r.MatchedAgents != 0 || r.WaitAddedSec != wantWait {
			t.Errorf("home ring %d = %+v", i+1, r)
		}
	}
	over := res.Rings[3]
	if over.Ring != 3 || over.VQID != VQBusinessVIP || !over.Overflow || !over.Selected || over.MinProficiency != 1 ||
		!slices.Equal(over.RequiredSkills, []string{"business_vip"}) || over.FromSec != 60 {
		t.Errorf("overflow step = %+v", over)
	}
	if res.SelectedAgent.AgentID != "ch-vip-l2-10" || !strings.Contains(res.Reason, "overflowed to "+VQBusinessVIP) {
		t.Errorf("selected %+v, reason %q", res.SelectedAgent, res.Reason)
	}
	// The written inbox has no backup queue: three rings at most.
	written := route(t, RoutingSimRequest{VQID: VQWrittenInbox, Day: "wednesday", Time: "15:00", ExtraSkills: []string{"lang:en"}})
	if len(written.Rings) != 3 || written.Routed || written.Rings[2].SkippedReason == "" {
		t.Errorf("written inbox with an impossible skill: %+v", written)
	}
}

func TestBusyAgentsDelayTheContact(t *testing.T) {
	// Ring 1: an expert finishes the call while the ring is still active.
	res := route(t, RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30", BusyRate: 0.95})
	if res.BusyAgents < res.OnQueueAgents*8/10 || res.MatchedRing != 1 || res.EstimatedWaitSec <= 0 || res.EstimatedWaitSec >= 20 ||
		res.SelectedAgent.FreeInSec != res.EstimatedWaitSec || res.Rings[0].IdleAgents != 0 {
		t.Errorf("want a busy expert to take the contact within ring 1, got %+v", res)
	}
	// Evening, everybody busy: the contact waits through all rings.
	late := route(t, RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "18:45", BusyRate: 0.95})
	if late.MatchedRing != 3 || late.EstimatedWaitSec <= 60 || late.BusyAgents != late.OnQueueAgents {
		t.Fatalf("want ring 3 after more than a minute, got %+v", late)
	}
	if !strings.Contains(late.Rings[0].SkippedReason, "busy") || late.Rings[0].WaitAddedSec != 20 || late.Rings[1].WaitAddedSec != 40 {
		t.Errorf("rings 1 and 2 should be skipped as busy: %+v", late.Rings[:2])
	}
	// The overflow queue was asked and had nobody: it is listed, not selected.
	if last := late.Rings[len(late.Rings)-1]; !last.Overflow || last.Selected || last.VQID != VQL2Escalation {
		t.Errorf("overflow step = %+v", last)
	}
	// A busy home queue loses to an idle agent of the backup queue.
	over := route(t, RoutingSimRequest{VQID: VQRetention, Day: "monday", Time: "07:15", BusyRate: 0.8})
	if over.OverflowedToVQ != VQMobileBillingDE || over.EstimatedWaitSec != 60 || over.SelectedAgent.FreeInSec != 0 {
		t.Errorf("want an overflow to an idle billing agent after 60 s, got %+v", over)
	}
	if home := over.Rings[2]; home.MatchedAgents == 0 || !strings.Contains(home.SkippedReason, "overflow") {
		t.Errorf("home ring 3 = %+v", home)
	}
	// More busy agents never make the contact wait less.
	prev := 0
	for _, rate := range []float64{0, 0.3, 0.6, 0.8, 0.9, 0.95} {
		r := route(t, RoutingSimRequest{VQID: VQMobileBillingDE, Day: "tuesday", Time: "17:45", BusyRate: rate})
		if r.EstimatedWaitSec < prev {
			t.Errorf("busy rate %.2f: wait fell from %d to %d s", rate, prev, r.EstimatedWaitSec)
		}
		prev = r.EstimatedWaitSec
	}
}

func TestRoutingIsDeterministic(t *testing.T) {
	req := RoutingSimRequest{VQID: VQFrOmni, Day: "thursday", Time: "11:10", WeekOffset: 2, BusyRate: 0.7, ExtraSkills: []string{"billing"}}
	a, b := route(t, req), route(t, req)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("the same request gave two different answers")
	}
	if !reflect.DeepEqual(a, SimulateRouting(req)) {
		t.Fatal("SimulateRouting differs from Route on the seeded model")
	}
	// Another moment draws another set of busy agents.
	req.Time = "11:25"
	if c := route(t, req); c.BusyAgents == a.BusyAgents && reflect.DeepEqual(c.Rings, a.Rings) {
		t.Error("the busy agents do not depend on the time")
	}
}

func TestHashIsSpreadEvenly(t *testing.T) {
	var buckets [10]int
	m := DefaultModel()
	for _, a := range m.Agents {
		for _, day := range Days {
			for minute := gridStart; minute < gridEnd; minute += 15 {
				buckets[int(hash01(a.ID, "0", day, clock(minute), "busy")*10)]++
			}
		}
	}
	total := len(m.Agents) * len(Days) * slotsPerDay
	for i, n := range buckets {
		if n < total/10*9/10 || n > total/10*11/10 {
			t.Errorf("bucket %d holds %d of %d draws", i, n, total)
		}
	}
	if hash01("a", "bc") == hash01("ab", "c") {
		t.Error("the parts of a key run into each other")
	}
}

func TestOnlyAgentsOnTheQueueAreRouted(t *testing.T) {
	m := DefaultModel()
	w := m.Schedule(ScheduleOptions{WeekOffset: 0, Optimize: true})
	doing := func(id, day string, minute int) ActivityKind {
		for i := range w.Agents {
			if w.Agents[i].AgentID == id {
				return activityAt(&w.Agents[i], day, minute)
			}
		}
		return ""
	}
	seen := map[ActivityKind]bool{}
	for _, day := range []string{"monday", "wednesday", "saturday"} {
		for minute := 7 * 60; minute < 19*60; minute += 20 {
			for _, a := range w.Agents {
				seen[doing(a.AgentID, day, minute)] = true
			}
			var live, written []string
			for _, q := range m.VirtualQueues {
				res, err := m.Route(w, RoutingSimRequest{VQID: q.ID, Day: day, Time: clock(minute), BusyRate: 0.5})
				if err != nil {
					t.Fatal(err)
				}
				checkRouting(t, res)
				for _, r := range res.Rings {
					for _, id := range r.MatchedAgentIDs {
						kind := doing(id, day, minute)
						backOffice := m.Agents[m.agentIndex(id)].PlanningGroupID == PGWrittenBackoffice
						if q.WrittenOnly() {
							written = append(written, id)
							if kind != ActivityWritten && (kind != ActivityOnQueue || !backOffice) {
								t.Fatalf("%s %s: %s works the written inbox while %q", day, clock(minute), id, kind)
							}
						} else {
							live = append(live, id)
							if kind != ActivityOnQueue || backOffice {
								t.Fatalf("%s %s: %s is routed a live contact of %s while %q", day, clock(minute), id, q.ID, kind)
							}
						}
					}
				}
			}
			for _, id := range written {
				if slices.Contains(live, id) {
					t.Fatalf("%s %s: %s works the written inbox and a live queue at once", day, clock(minute), id)
				}
			}
		}
	}
	// The sweep really met agents in every state that has to be left out.
	for _, kind := range []ActivityKind{ActivityOnQueue, ActivityBreak, ActivityLunch, ActivityWritten, ""} {
		if !seen[kind] {
			t.Errorf("the sweep never met an agent in state %q", kind)
		}
	}
}

func TestAbsentAndBlockedAgentsAreNotRouted(t *testing.T) {
	m := DefaultModel()
	req := RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30"}
	// The expert who would take the contact is sick, in training, or in a meeting.
	for name, opts := range map[string]ScheduleOptions{
		"sick":     {Optimize: true, Absences: []Absence{{AgentID: "zh-tech-10", Day: "monday", Kind: ActivitySick}}},
		"training": {Optimize: true, Absences: []Absence{{AgentID: "zh-tech-10", Day: "monday", Kind: ActivityTraining}}},
		"meeting":  {Optimize: true, Blocks: []IntradayBlock{{AgentID: "zh-tech-10", Day: "monday", StartMin: 540, EndMin: 600, Kind: ActivityMeeting}}},
		"written":  {Optimize: true, Blocks: []IntradayBlock{{AgentID: "zh-tech-10", Day: "monday", StartMin: 540, EndMin: 600, Kind: ActivityWritten}}},
	} {
		res, err := m.Route(m.Schedule(opts), req)
		if err != nil {
			t.Fatal(err)
		}
		checkRouting(t, res)
		if res.SelectedAgent.AgentID == "zh-tech-10" || slices.Contains(res.Rings[0].MatchedAgentIDs, "zh-tech-10") {
			t.Errorf("%s: zh-tech-10 was still routed", name)
		}
		if res.MatchedRing != 1 {
			t.Errorf("%s: another expert should take the contact in ring 1, got ring %d", name, res.MatchedRing)
		}
	}
}

func TestNobodyOnTheQueue(t *testing.T) {
	for _, req := range []RoutingSimRequest{
		{VQID: VQItOmni, Day: "saturday", Time: "18:00"},
		{VQID: VQFiberTechDE, Day: "monday", Time: "06:30"},
		{VQID: VQWrittenInbox, Day: "saturday", Time: "09:00"},
	} {
		res := route(t, req)
		if res.Routed || res.OnQueueAgents != 0 || len(res.Rings) != 0 || !strings.Contains(res.Reason, "Nobody is on the queue") {
			t.Errorf("%+v: want nobody on the queue, got %+v", req, res)
		}
	}
}

func TestRoutingRejectsBadRequests(t *testing.T) {
	m := DefaultModel()
	w := m.Schedule(ScheduleOptions{Optimize: true})
	ok := RoutingSimRequest{VQID: VQFiberTechDE, Day: "monday", Time: "09:30"}
	for name, c := range map[string]struct {
		change func(*RoutingSimRequest)
		want   error
	}{
		"unknown queue":  {func(r *RoutingSimRequest) { r.VQID = "VQ_NONE" }, ErrNotFound},
		"sunday":         {func(r *RoutingSimRequest) { r.Day = "sunday" }, ErrInvalid},
		"no day":         {func(r *RoutingSimRequest) { r.Day = "" }, ErrInvalid},
		"bad time":       {func(r *RoutingSimRequest) { r.Time = "9:30" }, ErrInvalid},
		"late time":      {func(r *RoutingSimRequest) { r.Time = "24:00" }, ErrInvalid},
		"word as time":   {func(r *RoutingSimRequest) { r.Time = "noon!" }, ErrInvalid},
		"busy rate high": {func(r *RoutingSimRequest) { r.BusyRate = 0.96 }, ErrInvalid},
		"busy rate low":  {func(r *RoutingSimRequest) { r.BusyRate = -0.1 }, ErrInvalid},
		"unknown skill":  {func(r *RoutingSimRequest) { r.ExtraSkills = []string{"lang:xx"} }, ErrNotFound},
	} {
		req := ok
		c.change(&req)
		res, err := m.Route(w, req)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", name, err, c.want)
		}
		if res.Routed || res.EstimatedWaitSec != NotRouted || res.Rings == nil {
			t.Errorf("%s: a rejected request must not carry a result: %+v", name, res)
		}
		// The convenience function reports the cause instead of an error.
		if simple := SimulateRouting(req); simple.Routed || simple.Reason == "" || simple.Rings == nil {
			t.Errorf("%s: SimulateRouting = %+v", name, simple)
		}
	}
	// Day names are case-insensitive, 0.95 is the highest busy rate.
	req := ok
	req.Day, req.BusyRate = " Monday ", MaxBusyRate
	if _, err := m.Route(w, req); err != nil {
		t.Errorf("valid request rejected: %v", err)
	}
}
