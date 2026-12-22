package acd

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

type routeOutcome struct {
	agent     *api.Agent
	ring      int
	score     float64
	reason    string
	decisions []api.Decision
}

// selectAgent evaluates eligible agents for ix according to spec.Method and
// returns the winning agent (or nil) along with explainable Decision trace entries.
func (e *Engine) selectAgentLocked(ix *api.Interaction, spec QueueSpec, now time.Time) routeOutcome {
	waitSec := math.Max(0, now.Sub(ix.EnqueuedAt).Seconds())
	score := InteractionScore(ix.BasePriority, waitSec, AgingConfig{
		EverySec: spec.AgingEverySec,
		Step:     spec.AgingStep,
		Max:      spec.AgingMax,
	})

	method := spec.Method
	if method == "" {
		method = api.MethodRingRouting
	}

	reqSkills := e.requiredSkillsLocked(ix, spec)

	switch method {
	case api.MethodAllSkillsMatching:
		return e.selectAllSkillsLocked(ix, reqSkills, score, now, "all_skills_matching", 1)

	case api.MethodBestAvailable:
		return e.selectBestAvailableLocked(ix, reqSkills, score, now, "best_available", 1)

	case api.MethodRingRouting:
		return e.selectRingRoutingLocked(ix, spec, reqSkills, waitSec, score, now)

	case api.MethodPredictive:
		return e.selectPredictiveLocked(ix, spec, reqSkills, score, now)

	case api.MethodPreferredAgent:
		return e.selectPreferredAgentLocked(ix, spec, reqSkills, waitSec, score, now)

	default:
		return e.selectRingRoutingLocked(ix, spec, reqSkills, waitSec, score, now)
	}
}

func (e *Engine) requiredSkillsLocked(ix *api.Interaction, spec QueueSpec) []string {
	if req := e.ixRequiredSkills[ix.ID]; len(req) > 0 {
		return req
	}
	if len(spec.RequiredSkills) > 0 {
		return spec.RequiredSkills
	}
	return nil
}

// eligibleAgentsLocked returns all agents that are ON_QUEUE, members of ix.VQID,
// and have remaining capacity on ix.Channel, sorted deterministically by ID.
func (e *Engine) eligibleAgentsLocked(ix *api.Interaction) []*api.Agent {
	out := make([]*api.Agent, 0)
	for _, a := range e.agents {
		if a.Presence != api.PresenceOnQueue {
			continue
		}
		if !containsString(a.Queues, ix.VQID) {
			continue
		}
		if !e.agentHasCapacityLocked(a, ix.Channel) {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) agentHasCapacityLocked(a *api.Agent, ch api.Channel) bool {
	limit := AgentCapacity(a, ch)
	if limit <= 0 {
		return false
	}
	used := 0
	for _, ixID := range a.Interactions {
		ix, ok := e.interactions[ixID]
		if !ok {
			continue
		}
		if ix.Channel == ch && (ix.State == api.StateAlerting || ix.State == api.StateConnected) {
			used++
		}
	}
	return used < limit
}

func matchesAllSkills(a *api.Agent, reqSkills []string, minLevel int) bool {
	for _, skill := range reqSkills {
		level := a.Skills[skill]
		if level < minLevel {
			return false
		}
	}
	return true
}

func avgProficiency(a *api.Agent, reqSkills []string) float64 {
	if len(reqSkills) > 0 {
		sum := 0.0
		for _, s := range reqSkills {
			sum += float64(a.Skills[s])
		}
		return sum / float64(len(reqSkills))
	}
	if len(a.Skills) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range a.Skills {
		sum += float64(v)
	}
	return sum / float64(len(a.Skills))
}

func (e *Engine) selectAllSkillsLocked(
	ix *api.Interaction,
	reqSkills []string,
	score float64,
	now time.Time,
	label string,
	ring int,
) routeOutcome {
	candidates := e.eligibleAgentsLocked(ix)
	var matching []*api.Agent
	for _, a := range candidates {
		if matchesAllSkills(a, reqSkills, 1) {
			matching = append(matching, a)
		}
	}
	if len(matching) == 0 {
		reason := fmt.Sprintf("%s: no available agent with matching skills and capacity", label)
		return routeOutcome{
			ring:   ring,
			score:  score,
			reason: reason,
			decisions: []api.Decision{{
				Timestamp: now,
				Ring:      ring,
				Score:     round2(score),
				Accepted:  false,
				Reason:    reason,
			}},
		}
	}

	sort.Slice(matching, func(i, j int) bool {
		return agentIdleBefore(matching[i], matching[j], now)
	})
	winner := matching[0]
	idleSec := formatIdleSec(winner, now)
	reason := fmt.Sprintf("%s: longest idle %s (id=%s)", label, idleSec, winner.ID)
	return routeOutcome{
		agent:  winner,
		ring:   ring,
		score:  score,
		reason: reason,
		decisions: []api.Decision{{
			Timestamp: now,
			Ring:      ring,
			AgentID:   winner.ID,
			Score:     round2(score),
			Accepted:  true,
			Reason:    reason,
		}},
	}
}

func (e *Engine) selectBestAvailableLocked(
	ix *api.Interaction,
	reqSkills []string,
	score float64,
	now time.Time,
	label string,
	ring int,
) routeOutcome {
	candidates := e.eligibleAgentsLocked(ix)
	if len(candidates) == 0 {
		reason := fmt.Sprintf("%s: no available agent with capacity", label)
		return routeOutcome{
			ring:   ring,
			score:  score,
			reason: reason,
			decisions: []api.Decision{{
				Timestamp: now,
				Ring:      ring,
				Score:     round2(score),
				Accepted:  false,
				Reason:    reason,
			}},
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		pi := avgProficiency(candidates[i], reqSkills)
		pj := avgProficiency(candidates[j], reqSkills)
		if math.Abs(pi-pj) > 1e-9 {
			return pi > pj
		}
		return agentIdleBefore(candidates[i], candidates[j], now)
	})
	winner := candidates[0]
	prof := avgProficiency(winner, reqSkills)
	idleSec := formatIdleSec(winner, now)
	reason := fmt.Sprintf("%s: avg_prof=%.2f, idle %s (id=%s)", label, prof, idleSec, winner.ID)
	return routeOutcome{
		agent:  winner,
		ring:   ring,
		score:  score,
		reason: reason,
		decisions: []api.Decision{{
			Timestamp: now,
			Ring:      ring,
			AgentID:   winner.ID,
			Score:     round2(score),
			Accepted:  true,
			Reason:    reason,
		}},
	}
}

func activeRingRule(rules []RingRule, waitSec float64) RingRule {
	if len(rules) == 0 {
		rules = DefaultRingRules()
	}
	active := rules[0]
	for _, r := range rules {
		if waitSec >= float64(r.AfterWaitSec) {
			active = r
		}
	}
	return active
}

func (e *Engine) selectRingRoutingLocked(
	ix *api.Interaction,
	spec QueueSpec,
	reqSkills []string,
	waitSec float64,
	score float64,
	now time.Time,
) routeOutcome {
	rules := spec.RingRules
	if len(rules) == 0 {
		rules = DefaultRingRules()
	}
	rule := activeRingRule(rules, waitSec)
	if rule.Ring > ix.Ring {
		ix.Ring = rule.Ring
	}

	candidates := e.eligibleAgentsLocked(ix)
	var matching []*api.Agent
	for _, a := range candidates {
		if rule.MinSkill <= 0 {
			matching = append(matching, a)
			continue
		}
		if len(reqSkills) > 0 {
			if matchesAllSkills(a, reqSkills, rule.MinSkill) {
				matching = append(matching, a)
			}
			continue
		}
		// Without explicit required skills, check if agent has any skill >= MinSkill.
		if maxSkill(a) >= rule.MinSkill {
			matching = append(matching, a)
		}
	}

	if len(matching) == 0 {
		reason := fmt.Sprintf("ring_routing R%d: no available agent with skill>=%d", rule.Ring, rule.MinSkill)
		return routeOutcome{
			ring:   rule.Ring,
			score:  score,
			reason: reason,
			decisions: []api.Decision{{
				Timestamp: now,
				Ring:      rule.Ring,
				Score:     round2(score),
				Accepted:  false,
				Reason:    reason,
			}},
		}
	}

	sort.Slice(matching, func(i, j int) bool {
		pi := avgProficiency(matching[i], reqSkills)
		pj := avgProficiency(matching[j], reqSkills)
		if math.Abs(pi-pj) > 1e-9 {
			return pi > pj
		}
		return agentIdleBefore(matching[i], matching[j], now)
	})

	winner := matching[0]
	prof := avgProficiency(winner, reqSkills)
	idleSec := formatIdleSec(winner, now)
	reason := fmt.Sprintf("ring_routing R%d: skill>=%d, avg_prof=%.2f, idle %s", rule.Ring, rule.MinSkill, prof, idleSec)
	return routeOutcome{
		agent:  winner,
		ring:   rule.Ring,
		score:  score,
		reason: reason,
		decisions: []api.Decision{{
			Timestamp: now,
			Ring:      rule.Ring,
			AgentID:   winner.ID,
			Score:     round2(score),
			Accepted:  true,
			Reason:    reason,
		}},
	}
}

func maxSkill(a *api.Agent) int {
	best := 0
	for _, v := range a.Skills {
		if v > best {
			best = v
		}
	}
	return best
}

func (e *Engine) selectPredictiveLocked(
	ix *api.Interaction,
	spec QueueSpec,
	reqSkills []string,
	score float64,
	now time.Time,
) routeOutcome {
	candidates := e.eligibleAgentsLocked(ix)
	if len(candidates) == 0 {
		reason := "predictive (simulated): no available agent with capacity"
		return routeOutcome{
			ring:   1,
			score:  score,
			reason: reason,
			decisions: []api.Decision{{
				Timestamp: now,
				Ring:      1,
				Score:     round2(score),
				Accepted:  false,
				Reason:    reason,
			}},
		}
	}

	w := DefaultPredictiveWeights()
	if spec.PredictiveWeights != nil {
		w = *spec.PredictiveWeights
	}

	type scored struct {
		agent  *api.Agent
		pScore float64
		m      AgentMetrics
		idleN  float64
	}

	items := make([]scored, 0, len(candidates))
	for _, a := range candidates {
		m, ok := e.metrics[a.ID]
		if !ok {
			// Deterministic synthetic fallback derived from proficiency.
			profNorm := math.Min(1, avgProficiency(a, reqSkills)/5.0)
			m = AgentMetrics{
				FCR:     0.65 + 0.25*profNorm,
				AHTNorm: 0.60 - 0.30*profNorm,
				CSAT:    0.70 + 0.20*profNorm,
			}
		}
		idleSec := idleDuration(a, now).Seconds()
		if idleSec > 600 {
			idleSec = 600
		}
		idleNorm := idleSec / 600.0
		ps := w.FCR*m.FCR + w.AHT*(1-m.AHTNorm) + w.CSAT*m.CSAT + w.Idle*idleNorm
		items = append(items, scored{agent: a, pScore: ps, m: m, idleN: idleNorm})
	}

	sort.Slice(items, func(i, j int) bool {
		if math.Abs(items[i].pScore-items[j].pScore) > 1e-9 {
			return items[i].pScore > items[j].pScore
		}
		return agentIdleBefore(items[i].agent, items[j].agent, now)
	})

	best := items[0]
	reason := fmt.Sprintf("predictive (simulated): weight_score=%.3f fcr=%.2f aht_n=%.2f csat=%.2f idle_n=%.2f",
		best.pScore, best.m.FCR, best.m.AHTNorm, best.m.CSAT, best.idleN)
	return routeOutcome{
		agent:  best.agent,
		ring:   1,
		score:  best.pScore,
		reason: reason,
		decisions: []api.Decision{{
			Timestamp: now,
			Ring:      1,
			AgentID:   best.agent.ID,
			Score:     round2(best.pScore),
			Accepted:  true,
			Reason:    reason,
		}},
	}
}

func (e *Engine) selectPreferredAgentLocked(
	ix *api.Interaction,
	spec QueueSpec,
	reqSkills []string,
	waitSec float64,
	score float64,
	now time.Time,
) routeOutcome {
	window := spec.PreferredWindow
	if window <= 0 {
		window = 7 * 24 * time.Hour
	}
	fallbackWait := spec.PreferredWaitSec
	if fallbackWait <= 0 {
		fallbackWait = 15
	}
	fallbackMethod := spec.FallbackMethod
	if fallbackMethod == "" {
		fallbackMethod = api.MethodBestAvailable
	}

	var decisions []api.Decision
	rec, hasPref := e.preferred[ix.CustomerID]
	if hasPref && now.Sub(rec.ServedAt) <= window {
		if a, ok := e.agents[rec.AgentID]; ok &&
			a.Presence == api.PresenceOnQueue &&
			containsString(a.Queues, ix.VQID) &&
			e.agentHasCapacityLocked(a, ix.Channel) {
			reason := fmt.Sprintf("preferred_agent: matched last agent %s within window", a.ID)
			return routeOutcome{
				agent:  a,
				ring:   1,
				score:  score,
				reason: reason,
				decisions: []api.Decision{{
					Timestamp: now,
					Ring:      1,
					AgentID:   a.ID,
					Score:     round2(score),
					Accepted:  true,
					Reason:    reason,
				}},
			}
		}

		if waitSec < float64(fallbackWait) {
			reason := fmt.Sprintf("preferred_agent: waiting for %s (fallback in %ds)", rec.AgentID, fallbackWait-int(waitSec))
			return routeOutcome{
				ring:   1,
				score:  score,
				reason: reason,
				decisions: []api.Decision{{
					Timestamp: now,
					Ring:      1,
					AgentID:   rec.AgentID,
					Score:     round2(score),
					Accepted:  false,
					Reason:    reason,
				}},
			}
		}

		decisions = append(decisions, api.Decision{
			Timestamp: now,
			Ring:      1,
			AgentID:   rec.AgentID,
			Score:     round2(score),
			Accepted:  false,
			Reason:    fmt.Sprintf("preferred_agent: %s unavailable after %ds, falling back to %s", rec.AgentID, fallbackWait, fallbackMethod),
		})
	} else {
		decisions = append(decisions, api.Decision{
			Timestamp: now,
			Ring:      1,
			Score:     round2(score),
			Accepted:  false,
			Reason:    fmt.Sprintf("preferred_agent: no recent agent in window, falling back to %s", fallbackMethod),
		})
	}

	var fb routeOutcome
	switch fallbackMethod {
	case api.MethodAllSkillsMatching:
		fb = e.selectAllSkillsLocked(ix, reqSkills, score, now, "preferred_fallback(all_skills_matching)", 2)
	case api.MethodRingRouting:
		fb = e.selectRingRoutingLocked(ix, spec, reqSkills, waitSec, score, now)
	case api.MethodPredictive:
		fb = e.selectPredictiveLocked(ix, spec, reqSkills, score, now)
	default:
		fb = e.selectBestAvailableLocked(ix, reqSkills, score, now, "preferred_fallback(best_available)", 2)
	}
	fb.decisions = append(decisions, fb.decisions...)
	return fb
}

func formatIdleSec(a *api.Agent, now time.Time) string {
	if a.LastACDEnd.IsZero() {
		return "max"
	}
	d := idleDuration(a, now)
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
