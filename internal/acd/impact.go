package acd

import (
	"math"
	"sort"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

const impactIntervalSec = 3600.0 // 1 hour interval for offered rate

// computeImpact calculates the Erlang-C SLA and EWT impact preview for a
// dry-run command without mutating engine state.
func (e *Engine) computeImpact(cmd api.Command) *api.Impact {
	agentDeltas := make(map[string]int)
	affected := make(map[string]struct{})

	switch cmd.Type {
	case api.CmdAgentQueueAssign:
		vqID := argString(cmd.Args, "vq_id", "queue_id")
		if vqID == "" {
			return &api.Impact{Queues: []api.QueueImpact{}}
		}
		affected[vqID] = struct{}{}
		for _, id := range cmd.AgentIDs {
			a, ok := e.agents[id]
			if !ok {
				continue
			}
			if !containsString(a.Queues, vqID) && a.Presence == api.PresenceOnQueue {
				agentDeltas[vqID]++
			}
		}

	case api.CmdAgentQueueRemove:
		vqID := argString(cmd.Args, "vq_id", "queue_id")
		if vqID == "" {
			return &api.Impact{Queues: []api.QueueImpact{}}
		}
		affected[vqID] = struct{}{}
		for _, id := range cmd.AgentIDs {
			a, ok := e.agents[id]
			if !ok {
				continue
			}
			if containsString(a.Queues, vqID) && a.Presence == api.PresenceOnQueue {
				agentDeltas[vqID]--
			}
		}

	case api.CmdAgentForceLogoff:
		for _, id := range cmd.AgentIDs {
			a, ok := e.agents[id]
			if !ok || a.Presence != api.PresenceOnQueue {
				continue
			}
			for _, q := range a.Queues {
				affected[q] = struct{}{}
				agentDeltas[q]--
			}
		}

	case api.CmdAgentSetPresence:
		target := api.Presence(argString(cmd.Args, "presence"))
		if !target.Valid() {
			return &api.Impact{Queues: []api.QueueImpact{}}
		}
		for _, id := range cmd.AgentIDs {
			a, ok := e.agents[id]
			if !ok {
				continue
			}
			wasOn := a.Presence == api.PresenceOnQueue
			nowOn := target == api.PresenceOnQueue
			if wasOn == nowOn {
				continue
			}
			delta := -1
			if nowOn {
				delta = 1
			}
			for _, q := range a.Queues {
				affected[q] = struct{}{}
				agentDeltas[q] += delta
			}
		}

	default:
		return &api.Impact{Queues: []api.QueueImpact{}}
	}

	// Support optional bulk move convenience: if args["from_vq_id"] is provided
	// on agent.queue_assign, also preview removing those agents from from_vq_id.
	if fromVQ := argString(cmd.Args, "from_vq_id", "source_vq_id"); fromVQ != "" && cmd.Type == api.CmdAgentQueueAssign {
		affected[fromVQ] = struct{}{}
		for _, id := range cmd.AgentIDs {
			a, ok := e.agents[id]
			if !ok {
				continue
			}
			if containsString(a.Queues, fromVQ) && a.Presence == api.PresenceOnQueue {
				agentDeltas[fromVQ]--
			}
		}
	}

	vqIDs := make([]string, 0, len(affected))
	for q := range affected {
		vqIDs = append(vqIDs, q)
	}
	sort.Strings(vqIDs)

	out := make([]api.QueueImpact, 0, len(vqIDs))
	for _, vqID := range vqIDs {
		spec := e.queueSpec(vqID)
		beforeAgents := e.activeAgentCountLocked(vqID)
		afterAgents := max(0, beforeAgents+agentDeltas[vqID])

		offered := spec.OfferedPerHour
		if offered <= 0 {
			// Estimate offered load from current waiting + active interactions if not configured.
			offered = float64(max(1, e.queueLoadEstimateLocked(vqID))) * 12.0
		}
		aht := float64(spec.AHTSec)
		if aht <= 0 {
			aht = float64(e.defaultAHTSec())
		}
		targetSec := float64(spec.SLTargetSec)
		if targetSec <= 0 {
			targetSec = 20
		}

		beforeSL := wfm.ServiceLevel(beforeAgents, offered, aht, impactIntervalSec, targetSec) * 100
		afterSL := wfm.ServiceLevel(afterAgents, offered, aht, impactIntervalSec, targetSec) * 100
		beforeEWT := capEWTSec(wfm.ASA(beforeAgents, offered, aht, impactIntervalSec))
		afterEWT := capEWTSec(wfm.ASA(afterAgents, offered, aht, impactIntervalSec))

		out = append(out, api.QueueImpact{
			VQID:        vqID,
			BeforeSLPct: round2(beforeSL),
			AfterSLPct:  round2(afterSL),
			DeltaSLPct:  round2(afterSL - beforeSL),
			BeforeEWT:   beforeEWT,
			AfterEWT:    afterEWT,
		})
	}

	return &api.Impact{Queues: out}
}

func (e *Engine) queueLoadEstimateLocked(vqID string) int {
	n := 0
	for _, ix := range e.interactions {
		if ix.VQID == vqID && (ix.State == api.StateQueued || ix.State == api.StateAlerting || ix.State == api.StateConnected) {
			n++
		}
	}
	return n
}

func capEWTSec(asa float64) int {
	if math.IsInf(asa, 1) || math.IsNaN(asa) {
		return 3600
	}
	if asa < 0 {
		return 0
	}
	return int(math.Round(asa))
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
