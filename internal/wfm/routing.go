package wfm

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// MaxBusyRate is the highest busy rate a routing simulation accepts.
const MaxBusyRate = 0.95

// NotRouted is the estimated wait of a contact no agent can take.
const NotRouted = -1

// SimulateRouting routes one contact through the bullseye rings of a
// virtual queue of the seeded model, against the optimised schedule of the
// requested week. A request that cannot be answered gives a result with
// Routed false and the cause in Reason.
func SimulateRouting(req RoutingSimRequest) RoutingSimResult {
	m := DefaultModel()
	res, err := m.Route(m.Schedule(ScheduleOptions{WeekOffset: req.WeekOffset, Optimize: true}), req)
	if err != nil {
		return RoutingSimResult{Request: req, Rings: []RingEvaluation{}, EstimatedWaitSec: NotRouted, Reason: err.Error()}
	}
	return res
}

// candidate is an agent who is on the queue at the simulated moment.
type candidate struct {
	agent *WFMAgent
	// freeIn is 0 for an idle agent, otherwise the seconds until the
	// current conversation ends.
	freeIn int
}

// Route simulates how the bullseye rings of a queue route one contact at a
// moment of the given schedule.
//
// The contact waits in ring 1 first. Every ring looks at the agents who
// are on the queue and meet its skills: an idle one takes the contact at
// once, a busy one takes it if the conversation ends while the ring is
// active. Otherwise the contact moves on to the next, wider ring. The last
// ring never ends; it also brings in the agents of the overflow queue.
//
// Agents on a break, at lunch, in training, in a meeting or absent are not
// considered. Agents in a written block work the written queue only, and
// the written queue is worked by nobody else.
func (m *Model) Route(sched WeekSchedule, req RoutingSimRequest) (RoutingSimResult, error) {
	res := RoutingSimResult{Request: req, Rings: []RingEvaluation{}, EstimatedWaitSec: NotRouted}
	qi := m.vqIndex(req.VQID)
	if qi < 0 {
		return res, fmt.Errorf("%w: virtual queue %q", ErrNotFound, req.VQID)
	}
	q := &m.VirtualQueues[qi]
	day := dayIndex(req.Day)
	if day < 0 {
		return res, fmt.Errorf("%w: day %q: want monday to saturday", ErrInvalid, req.Day)
	}
	minute, err := parseClock(req.Time)
	if err != nil {
		return res, err
	}
	if math.IsNaN(req.BusyRate) || req.BusyRate < 0 || req.BusyRate > MaxBusyRate {
		return res, fmt.Errorf("%w: busy_rate must be between 0 and %.2f", ErrInvalid, MaxBusyRate)
	}
	for _, id := range req.ExtraSkills {
		if m.skillIndex(id) < 0 {
			return res, fmt.Errorf("%w: skill %q", ErrNotFound, id)
		}
	}
	if len(q.Rings) == 0 {
		return res, fmt.Errorf("%w: virtual queue %s has no rings", ErrInvalid, q.ID)
	}

	pool := m.onQueue(sched, q, day, minute, req)
	res.OnQueueAgents = len(pool)
	for _, c := range pool {
		if c.freeIn > 0 {
			res.BusyAgents++
		}
	}
	if len(pool) == 0 {
		res.Reason = fmt.Sprintf("Nobody is on the queue for %s on %s at %s.", q.ID, Days[day], req.Time)
		return res, nil
	}

	for i := range q.Rings {
		ring := &q.Rings[i]
		last := i == len(q.Rings)-1
		eval, matched := evaluateRing(q.ID, ring, req.ExtraSkills, pool)
		pick, wait, ok := choose(matched, ring, last)
		if last && ring.OverflowVQ != "" && (!ok || wait > ring.FromSec) {
			// Nobody of the home queue is free when the last ring opens:
			// the overflow queue joins.
			m.routeWithOverflow(&res, req, pool, ring, eval, matched)
			break
		}
		if ok {
			res.Rings = append(res.Rings, selected(eval, wait, ring))
			res.finish(pick, eval, wait, "")
			break
		}
		res.Rings = append(res.Rings, eval)
	}
	if !res.Routed {
		res.Reason = fmt.Sprintf("No agent on the queue has the skills for %s, not even in the last ring.", q.ID)
	}
	return res, nil
}

// routeWithOverflow settles the last ring of a queue that has a backup
// queue: the widest ring of the backup queue is added, and the contact goes
// to whoever is free first. The home queue wins a tie.
func (m *Model) routeWithOverflow(res *RoutingSimResult, req RoutingSimRequest, pool []candidate,
	ring *BullseyeRing, eval RingEvaluation, matched []candidate,
) {
	pick, wait, ok := choose(matched, ring, true)
	oi := m.vqIndex(ring.OverflowVQ)
	if oi < 0 || len(m.VirtualQueues[oi].Rings) == 0 {
		res.Rings = append(res.Rings, eval)
		if ok {
			res.Rings[len(res.Rings)-1] = selected(eval, wait, ring)
			res.finish(pick, eval, wait, "")
		}
		return
	}
	backup := &m.VirtualQueues[oi]
	widest := backup.Rings[len(backup.Rings)-1]
	widest.Ring, widest.FromSec, widest.ToSec = ring.Ring, ring.FromSec, 0
	over, overMatched := evaluateRing(backup.ID, &widest, req.ExtraSkills, pool)
	over.Overflow = true
	overPick, overWait, overOK := choose(overMatched, &widest, true)
	switch {
	case overOK && (!ok || overWait < wait):
		eval.SkippedReason = skipReason(eval, ring, matched, true)
		res.Rings = append(res.Rings, eval, selected(over, overWait, ring))
		res.finish(overPick, over, overWait, backup.ID)
	case ok:
		if overOK {
			over.SkippedReason = "The home queue has an agent free at least as soon."
		}
		res.Rings = append(res.Rings, selected(eval, wait, ring), over)
		res.finish(pick, eval, wait, "")
	default:
		res.Rings = append(res.Rings, eval, over)
	}
}

// finish records the agent who takes the contact.
func (r *RoutingSimResult) finish(pick candidate, eval RingEvaluation, wait int, overflow string) {
	routed := RoutedAgent{
		AgentID: pick.agent.ID, Name: pick.agent.Name, TeamID: pick.agent.TeamID,
		PlanningGroupID: pick.agent.PlanningGroupID, FreeInSec: pick.freeIn,
		Skills: []AgentSkill{},
	}
	for _, id := range eval.RequiredSkills {
		routed.Skills = append(routed.Skills, AgentSkill{SkillID: id, Proficiency: pick.agent.Skills[id]})
		routed.Score += pick.agent.Skills[id]
	}
	r.Routed, r.SelectedAgent, r.MatchedRing = true, &routed, eval.Ring
	r.OverflowedToVQ, r.EstimatedWaitSec = overflow, wait
	via := "Ring " + strconv.Itoa(eval.Ring)
	if overflow != "" {
		via += " overflowed to " + overflow + " and"
	}
	r.Reason = fmt.Sprintf("%s routed the contact to %s after %d s.", via, routed.Name, wait)
}

// selected marks a ring as the one that took the contact.
func selected(eval RingEvaluation, wait int, ring *BullseyeRing) RingEvaluation {
	eval.Selected, eval.SkippedReason = true, ""
	eval.WaitAddedSec = max(0, wait-ring.FromSec)
	return eval
}

// onQueue lists the agents who can take contacts of the queue at the given
// moment, in the order of the roster. Who of them is busy, and for how much
// longer, follows from a hash of agent, week, day and time.
func (m *Model) onQueue(sched WeekSchedule, q *VirtualQueue, day, minute int, req RoutingSimRequest) []candidate {
	written := m.writtenPG()
	var pool []candidate
	for i := range sched.Agents {
		aw := &sched.Agents[i]
		ai := m.agentIndex(aw.AgentID)
		if ai < 0 {
			continue
		}
		a := &m.Agents[ai]
		kind := activityAt(aw, Days[day], minute)
		backOffice := written >= 0 && m.PlanningGroups[written].ID == a.PlanningGroupID
		worksWritten := kind == ActivityWritten || kind == ActivityOnQueue && backOffice
		worksLive := kind == ActivityOnQueue && !backOffice
		if q.WrittenOnly() && !worksWritten || !q.WrittenOnly() && !worksLive {
			continue
		}
		c := candidate{agent: a}
		key := []string{a.ID, strconv.Itoa(sched.WeekOffset), Days[day], strconv.Itoa(minute)}
		if hash01(append(key, "busy")...) < req.BusyRate {
			c.freeIn = 1 + int(hash01(append(key, "remaining")...)*float64(q.AHTSec))
		}
		pool = append(pool, c)
	}
	return pool
}

// activityAt returns what the agent does at a minute of a day, or "" when
// the agent is not at work.
func activityAt(aw *AgentWeek, day string, minute int) ActivityKind {
	for i := range aw.Shifts {
		sh := &aw.Shifts[i]
		if sh.Day != day || minute < sh.StartMin || minute >= sh.EndMin {
			continue
		}
		for _, act := range sh.Activities {
			if minute >= act.StartMin && minute < act.EndMin {
				return act.Kind
			}
		}
	}
	return ""
}

// evaluateRing finds the agents of the pool who meet the skills of a ring.
func evaluateRing(vqID string, ring *BullseyeRing, extra []string, pool []candidate) (RingEvaluation, []candidate) {
	required := slices.Clone(ring.RequiredSkills)
	for _, id := range extra {
		if !slices.Contains(required, id) {
			required = append(required, id)
		}
	}
	eval := RingEvaluation{
		Ring: ring.Ring, VQID: vqID, FromSec: ring.FromSec, ToSec: ring.ToSec,
		MinProficiency: ring.MinProficiency, RequiredSkills: required, MatchedAgentIDs: []string{},
	}
	var matched []candidate
	for _, c := range pool {
		ok := true
		for _, id := range required {
			if c.agent.Skills[id] < ring.MinProficiency {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		matched = append(matched, c)
		eval.MatchedAgentIDs = append(eval.MatchedAgentIDs, c.agent.ID)
		if c.freeIn == 0 {
			eval.IdleAgents++
		}
	}
	eval.MatchedAgents = len(matched)
	eval.SkippedReason = skipReason(eval, ring, matched, false)
	if ring.ToSec > ring.FromSec {
		eval.WaitAddedSec = ring.ToSec - ring.FromSec
	}
	return eval, matched
}

// skipReason says why a ring did not take the contact.
func skipReason(eval RingEvaluation, ring *BullseyeRing, matched []candidate, overflowed bool) string {
	switch {
	case len(matched) == 0:
		return fmt.Sprintf("No agent on the queue has %s at proficiency %d or higher.",
			strings.Join(eval.RequiredSkills, ", "), ring.MinProficiency)
	case overflowed:
		return "All matching agents are busy; the overflow queue has an agent free sooner."
	default:
		next := matched[0].freeIn
		for _, c := range matched {
			next = min(next, c.freeIn)
		}
		return fmt.Sprintf("All matching agents (%d) are busy for longer than the ring lasts; the next one is free in %d s.",
			len(matched), next)
	}
}

// score is the sum of the agent's proficiencies in the given skills.
func score(a *WFMAgent, skills []string) int {
	var sum int
	for _, id := range skills {
		sum += a.Skills[id]
	}
	return sum
}

// choose picks the agent of a ring who takes the contact and the wait until
// then. An idle agent takes it when the ring opens; the best skilled one
// wins. A busy agent takes it when the conversation ends, provided the ring
// is still active then; the one who is free first wins.
func choose(matched []candidate, ring *BullseyeRing, last bool) (candidate, int, bool) {
	if len(matched) == 0 {
		return candidate{}, 0, false
	}
	skills := ring.RequiredSkills
	best := slices.MinFunc(matched, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(max(a.freeIn, ring.FromSec), max(b.freeIn, ring.FromSec)),
			cmp.Compare(score(b.agent, skills), score(a.agent, skills)),
			cmp.Compare(a.agent.ID, b.agent.ID),
		)
	})
	wait := max(best.freeIn, ring.FromSec)
	if !last && wait >= ring.ToSec {
		return candidate{}, 0, false
	}
	return best, wait, true
}
