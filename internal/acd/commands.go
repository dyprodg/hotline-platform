package acd

import (
	"fmt"
	"sort"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Apply executes a supervisor or admin command against the live ACD engine.
// Commands with a non-empty IdempotencyKey return the cached result on repeat
// calls without mutating state or publishing duplicate events. Commands with
// DryRun=true validate targets and compute an Erlang-C Impact preview without
// mutating state.
func (e *Engine) Apply(cmd api.Command) api.CommandResult {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !cmd.DryRun && cmd.IdempotencyKey != "" {
		if prev, ok := e.idempotency[cmd.IdempotencyKey]; ok {
			return cloneCommandResult(prev)
		}
	}

	if cmd.DryRun {
		res := e.previewCommandLocked(cmd)
		res.Impact = e.computeImpact(cmd)
		return res
	}

	e.cmdSeq++
	e.auditSeq++
	res := api.CommandResult{
		ID:       fmt.Sprintf("cmd-%06d", e.cmdSeq),
		Applied:  []string{},
		AuditSeq: e.auditSeq,
	}

	var events []api.OpsEvent
	switch cmd.Type {
	case api.CmdAgentSetPresence:
		events = e.cmdAgentSetPresenceLocked(cmd, &res)
	case api.CmdAgentForceLogoff:
		events = e.cmdAgentForceLogoffLocked(cmd, &res)
	case api.CmdAgentQueueAssign:
		events = e.cmdAgentQueueAssignLocked(cmd, &res)
	case api.CmdAgentQueueRemove:
		events = e.cmdAgentQueueRemoveLocked(cmd, &res)
	case api.CmdAgentSetProficiency:
		events = e.cmdAgentSetProficiencyLocked(cmd, &res)
	case api.CmdInteractionTransfer:
		events = e.cmdInteractionTransferLocked(cmd, &res)
	case api.CmdInteractionSetPrio:
		e.cmdInteractionSetPrioLocked(cmd, &res)
	case api.CmdInteractionEnd:
		events = e.cmdInteractionEndLocked(cmd, &res)
	case api.CmdSupervisionStart:
		events = e.cmdSupervisionStartLocked(cmd, &res)
	case api.CmdSupervisionStop:
		events = e.cmdSupervisionStopLocked(cmd, &res)
	case api.CmdQueueSetEmergency:
		events = e.cmdQueueSetEmergencyLocked(cmd, &res)
	default:
		res.Rejected = append(res.Rejected, api.Rejection{
			ID:      string(cmd.Type),
			Code:    "unknown_command",
			Message: fmt.Sprintf("unsupported command type %q", cmd.Type),
		})
	}

	events = append(events, api.OpsEvent{
		Kind: api.EventCommandApplied,
		ID:   res.ID,
		Data: map[string]any{
			"type":      string(cmd.Type),
			"applied":   append([]string(nil), res.Applied...),
			"audit_seq": res.AuditSeq,
			"reason":    cmd.Reason,
		},
	})

	routeEvents := e.routeAllLocked(e.nowLocked())
	events = append(events, routeEvents...)

	if len(events) > 0 {
		e.bus.Publish(events...)
	}

	if cmd.IdempotencyKey != "" {
		e.idempotency[cmd.IdempotencyKey] = cloneCommandResult(res)
	}
	return res
}

func (e *Engine) previewCommandLocked(cmd api.Command) api.CommandResult {
	res := api.CommandResult{
		ID:      fmt.Sprintf("dryrun-%06d", e.cmdSeq+1),
		Applied: []string{},
	}
	switch cmd.Type {
	case api.CmdAgentSetPresence:
		target := api.Presence(argString(cmd.Args, "presence"))
		if !target.Valid() {
			res.Rejected = append(res.Rejected, api.Rejection{ID: string(target), Code: "invalid_presence", Message: "invalid presence value"})
			return res
		}
		for _, id := range cmd.AgentIDs {
			if _, ok := e.agents[id]; !ok {
				res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
				continue
			}
			res.Applied = append(res.Applied, id)
		}
	case api.CmdAgentForceLogoff, api.CmdAgentQueueAssign, api.CmdAgentQueueRemove, api.CmdAgentSetProficiency:
		for _, id := range cmd.AgentIDs {
			if _, ok := e.agents[id]; !ok {
				res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
				continue
			}
			res.Applied = append(res.Applied, id)
		}
	case api.CmdInteractionTransfer, api.CmdInteractionSetPrio, api.CmdInteractionEnd, api.CmdSupervisionStart, api.CmdSupervisionStop:
		if _, ok := e.interactions[cmd.InteractionID]; !ok {
			res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "interaction not found"})
			return res
		}
		res.Applied = append(res.Applied, cmd.InteractionID)
	case api.CmdQueueSetEmergency:
		vqID := argString(cmd.Args, "vq_id", "queue_id")
		if vqID == "" {
			res.Rejected = append(res.Rejected, api.Rejection{ID: "", Code: "invalid_args", Message: "vq_id is required"})
			return res
		}
		res.Applied = append(res.Applied, vqID)
	default:
		res.Rejected = append(res.Rejected, api.Rejection{ID: string(cmd.Type), Code: "unknown_command", Message: "unsupported command type"})
	}
	return res
}

func (e *Engine) cmdAgentSetPresenceLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	target := api.Presence(argString(cmd.Args, "presence"))
	if !target.Valid() {
		res.Rejected = append(res.Rejected, api.Rejection{
			ID:      string(target),
			Code:    "invalid_presence",
			Message: fmt.Sprintf("invalid presence %q", target),
		})
		return nil
	}
	now := e.nowLocked()
	var events []api.OpsEvent
	for _, id := range cmd.AgentIDs {
		a, ok := e.agents[id]
		if !ok {
			res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
			continue
		}
		a.Presence = target
		a.Since = now
		e.refreshAgentRoutingLocked(a)
		res.Applied = append(res.Applied, id)
		events = append(events, api.OpsEvent{
			Kind:     api.EventAgentStateChanged,
			ID:       a.ID,
			Presence: a.Presence,
			Routing:  a.Routing,
			Since:    a.Since.UTC().Format(timeRFC3339),
		})
	}
	return events
}

func (e *Engine) cmdAgentForceLogoffLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	now := e.nowLocked()
	var events []api.OpsEvent
	for _, id := range cmd.AgentIDs {
		a, ok := e.agents[id]
		if !ok {
			res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
			continue
		}
		activeIDs := append([]string(nil), a.Interactions...)
		a.Interactions = []string{}
		a.Presence = api.PresenceOffline
		a.Routing = api.RoutingOffQueue
		a.Since = now
		delete(e.acwUntil, a.ID)

		for _, ixID := range activeIDs {
			ix, ok := e.interactions[ixID]
			if !ok {
				continue
			}
			if ix.State == api.StateEnded || ix.State == api.StateAbandoned {
				continue
			}
			ix.AgentID = ""
			ix.State = api.StateQueued
			ix.Ring = 1
			ix.Trace = append(ix.Trace, api.Decision{
				Timestamp: now,
				Ring:      1,
				AgentID:   a.ID,
				Accepted:  false,
				Reason:    fmt.Sprintf("requeued: agent %s forced logoff", a.ID),
			})
			events = append(events, api.OpsEvent{
				Kind:       api.EventInteractionQueued,
				ID:         ix.ID,
				VQID:       ix.VQID,
				Channel:    ix.Channel,
				Priority:   ix.BasePriority,
				CustomerID: ix.CustomerID,
				Language:   ix.Language,
				Why:        "agent_force_logoff",
			})
			e.scheduleRingExpansionsLocked(ix, now)
		}

		res.Applied = append(res.Applied, id)
		events = append(events, api.OpsEvent{
			Kind:     api.EventAgentStateChanged,
			ID:       a.ID,
			Presence: a.Presence,
			Routing:  a.Routing,
			Since:    a.Since.UTC().Format(timeRFC3339),
			Why:      "force_logoff",
		})
	}
	return events
}

func (e *Engine) cmdAgentQueueAssignLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	vqID := argString(cmd.Args, "vq_id", "queue_id")
	if vqID == "" {
		res.Rejected = append(res.Rejected, api.Rejection{ID: "", Code: "invalid_args", Message: "vq_id is required"})
		return nil
	}
	var events []api.OpsEvent
	for _, id := range cmd.AgentIDs {
		a, ok := e.agents[id]
		if !ok {
			res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
			continue
		}
		if !containsString(a.Queues, vqID) {
			a.Queues = append(a.Queues, vqID)
			sort.Strings(a.Queues)
		}
		res.Applied = append(res.Applied, id)
		events = append(events, api.OpsEvent{
			Kind: api.EventAgentQueueMembershipChanged,
			ID:   a.ID,
			VQID: vqID,
			Data: map[string]any{"action": "assign", "queues": append([]string(nil), a.Queues...)},
		})
	}
	return events
}

func (e *Engine) cmdAgentQueueRemoveLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	vqID := argString(cmd.Args, "vq_id", "queue_id")
	if vqID == "" {
		res.Rejected = append(res.Rejected, api.Rejection{ID: "", Code: "invalid_args", Message: "vq_id is required"})
		return nil
	}
	var events []api.OpsEvent
	for _, id := range cmd.AgentIDs {
		a, ok := e.agents[id]
		if !ok {
			res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
			continue
		}
		a.Queues = removeString(a.Queues, vqID)
		res.Applied = append(res.Applied, id)
		events = append(events, api.OpsEvent{
			Kind: api.EventAgentQueueMembershipChanged,
			ID:   a.ID,
			VQID: vqID,
			Data: map[string]any{"action": "remove", "queues": append([]string(nil), a.Queues...)},
		})
	}
	return events
}

func (e *Engine) cmdAgentSetProficiencyLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	skill := argString(cmd.Args, "skill", "skill_id")
	if skill == "" {
		res.Rejected = append(res.Rejected, api.Rejection{ID: "", Code: "invalid_args", Message: "skill is required"})
		return nil
	}
	level, ok := argInt(cmd.Args, "level", "proficiency")
	if !ok || level < 0 || level > 5 {
		res.Rejected = append(res.Rejected, api.Rejection{ID: skill, Code: "invalid_level", Message: "proficiency must be 0..5"})
		return nil
	}
	var events []api.OpsEvent
	for _, id := range cmd.AgentIDs {
		a, exists := e.agents[id]
		if !exists {
			res.Rejected = append(res.Rejected, api.Rejection{ID: id, Code: "not_found", Message: "agent not found"})
			continue
		}
		if a.Skills == nil {
			a.Skills = make(map[string]int)
		}
		a.Skills[skill] = level
		res.Applied = append(res.Applied, id)
		events = append(events, api.OpsEvent{
			Kind: api.EventAgentSkillChanged,
			ID:   a.ID,
			Data: map[string]any{"skill": skill, "level": level},
		})
	}
	return events
}

func (e *Engine) cmdInteractionTransferLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	ix, ok := e.interactions[cmd.InteractionID]
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "interaction not found"})
		return nil
	}
	if ix.State == api.StateEnded || ix.State == api.StateAbandoned {
		res.Rejected = append(res.Rejected, api.Rejection{ID: ix.ID, Code: "invalid_state", Message: "cannot transfer ended interaction"})
		return nil
	}

	targetVQ := argString(cmd.Args, "vq_id", "queue_id")
	targetAgentID := argString(cmd.Args, "agent_id")
	if targetVQ == "" && targetAgentID == "" {
		res.Rejected = append(res.Rejected, api.Rejection{ID: ix.ID, Code: "invalid_args", Message: "vq_id or agent_id is required"})
		return nil
	}

	now := e.nowLocked()
	var events []api.OpsEvent

	// Detach from previous agent if assigned.
	if ix.AgentID != "" {
		if prev, exists := e.agents[ix.AgentID]; exists {
			prev.Interactions = removeString(prev.Interactions, ix.ID)
			prev.LastACDEnd = now
			prev.Since = now
			e.refreshAgentRoutingLocked(prev)
			events = append(events, api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       prev.ID,
				Presence: prev.Presence,
				Routing:  prev.Routing,
				Since:    prev.Since.UTC().Format(timeRFC3339),
			})
		}
		ix.AgentID = ""
	}

	if targetAgentID != "" {
		targetAgent, exists := e.agents[targetAgentID]
		if !exists {
			res.Rejected = append(res.Rejected, api.Rejection{ID: targetAgentID, Code: "not_found", Message: "target agent not found"})
			return nil
		}
		if !e.agentHasCapacityLocked(targetAgent, ix.Channel) {
			res.Rejected = append(res.Rejected, api.Rejection{ID: targetAgentID, Code: "at_capacity", Message: "target agent has no channel capacity"})
			return nil
		}
		ix.AgentID = targetAgent.ID
		ix.State = api.StateConnected
		if targetVQ != "" {
			ix.VQID = targetVQ
		}
		targetAgent.Interactions = append(targetAgent.Interactions, ix.ID)
		targetAgent.Since = now
		e.refreshAgentRoutingLocked(targetAgent)
		ix.Trace = append(ix.Trace, api.Decision{
			Timestamp: now,
			Ring:      ix.Ring,
			AgentID:   targetAgent.ID,
			Accepted:  true,
			Reason:    fmt.Sprintf("transferred by supervisor to agent %s", targetAgent.ID),
		})
		res.Applied = append(res.Applied, ix.ID)
		events = append(events,
			api.OpsEvent{
				Kind:    api.EventInteractionTransferred,
				ID:      ix.ID,
				VQID:    ix.VQID,
				AgentID: targetAgent.ID,
				Why:     cmd.Reason,
			},
			api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       targetAgent.ID,
				Presence: targetAgent.Presence,
				Routing:  targetAgent.Routing,
				Since:    targetAgent.Since.UTC().Format(timeRFC3339),
			},
		)
		return events
	}

	ix.VQID = targetVQ
	ix.State = api.StateQueued
	ix.Ring = 1
	ix.EnqueuedAt = now
	ix.Trace = append(ix.Trace, api.Decision{
		Timestamp: now,
		Ring:      1,
		Accepted:  false,
		Reason:    fmt.Sprintf("transferred by supervisor to queue %s", targetVQ),
	})
	e.scheduleRingExpansionsLocked(ix, now)
	res.Applied = append(res.Applied, ix.ID)
	events = append(events, api.OpsEvent{
		Kind: api.EventInteractionTransferred,
		ID:   ix.ID,
		VQID: ix.VQID,
		Why:  cmd.Reason,
	})
	return events
}

func (e *Engine) cmdInteractionSetPrioLocked(cmd api.Command, res *api.CommandResult) {
	ix, ok := e.interactions[cmd.InteractionID]
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "interaction not found"})
		return
	}
	prio, ok := argInt(cmd.Args, "priority", "base_priority")
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: ix.ID, Code: "invalid_args", Message: "priority is required"})
		return
	}
	ix.BasePriority = prio
	ix.Trace = append(ix.Trace, api.Decision{
		Timestamp: e.nowLocked(),
		Ring:      ix.Ring,
		Accepted:  false,
		Reason:    fmt.Sprintf("priority set to %d by supervisor", prio),
	})
	res.Applied = append(res.Applied, ix.ID)
}

func (e *Engine) cmdInteractionEndLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	ix, ok := e.interactions[cmd.InteractionID]
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "interaction not found"})
		return nil
	}
	now := e.nowLocked()
	var events []api.OpsEvent
	if ix.AgentID != "" {
		if a, exists := e.agents[ix.AgentID]; exists {
			a.Interactions = removeString(a.Interactions, ix.ID)
			a.LastACDEnd = now
			a.Since = now
			e.refreshAgentRoutingLocked(a)
			events = append(events, api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       a.ID,
				Presence: a.Presence,
				Routing:  a.Routing,
				Since:    a.Since.UTC().Format(timeRFC3339),
			})
		}
		e.preferred[ix.CustomerID] = PreferredRecord{AgentID: ix.AgentID, ServedAt: now}
	}
	ix.State = api.StateEnded
	if e.real != nil {
		e.realOnSupervisorEndLocked(ix)
	}
	ix.Trace = append(ix.Trace, api.Decision{
		Timestamp: now,
		Ring:      ix.Ring,
		AgentID:   ix.AgentID,
		Accepted:  false,
		Reason:    "ended by supervisor",
	})
	delete(e.supervisions, ix.ID)
	res.Applied = append(res.Applied, ix.ID)
	events = append(events, api.OpsEvent{
		Kind:    api.EventInteractionEnded,
		ID:      ix.ID,
		VQID:    ix.VQID,
		AgentID: ix.AgentID,
		Why:     cmd.Reason,
	})
	return events
}

func (e *Engine) cmdSupervisionStartLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	ix, ok := e.interactions[cmd.InteractionID]
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "interaction not found"})
		return nil
	}
	mode := SupervisionMode(argString(cmd.Args, "mode"))
	if !mode.Valid() {
		res.Rejected = append(res.Rejected, api.Rejection{
			ID:      string(mode),
			Code:    "invalid_mode",
			Message: fmt.Sprintf("mode must be monitor, coach, or barge (got %q)", mode),
		})
		return nil
	}
	supID := argString(cmd.Args, "supervisor_id")
	if supID == "" {
		supID = "supervisor"
	}
	now := e.nowLocked()
	e.supSeq++
	sess := SupervisionSession{
		ID:             fmt.Sprintf("sup-%06d", e.supSeq),
		InteractionID:  ix.ID,
		SupervisorID:   supID,
		Mode:           mode,
		VisibleToAgent: mode == SupervisionCoach || mode == SupervisionBarge,
		StartedAt:      now,
	}
	e.supervisions[ix.ID] = sess
	res.Applied = append(res.Applied, ix.ID)
	return []api.OpsEvent{{
		Kind:    api.EventSupervisionStarted,
		ID:      ix.ID,
		AgentID: ix.AgentID,
		Data: map[string]any{
			"session_id":       sess.ID,
			"supervisor_id":    sess.SupervisorID,
			"mode":             string(sess.Mode),
			"visible_to_agent": sess.VisibleToAgent,
		},
	}}
}

func (e *Engine) cmdSupervisionStopLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	sess, ok := e.supervisions[cmd.InteractionID]
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: cmd.InteractionID, Code: "not_found", Message: "no active supervision session"})
		return nil
	}
	delete(e.supervisions, cmd.InteractionID)
	res.Applied = append(res.Applied, cmd.InteractionID)
	return []api.OpsEvent{{
		Kind: api.EventSupervisionStopped,
		ID:   cmd.InteractionID,
		Data: map[string]any{
			"session_id":    sess.ID,
			"supervisor_id": sess.SupervisorID,
			"mode":          string(sess.Mode),
		},
	}}
}

func (e *Engine) cmdQueueSetEmergencyLocked(cmd api.Command, res *api.CommandResult) []api.OpsEvent {
	vqID := argString(cmd.Args, "vq_id", "queue_id")
	if vqID == "" {
		res.Rejected = append(res.Rejected, api.Rejection{ID: "", Code: "invalid_args", Message: "vq_id is required"})
		return nil
	}
	active, ok := argBool(cmd.Args, "active", "emergency")
	if !ok {
		res.Rejected = append(res.Rejected, api.Rejection{ID: vqID, Code: "invalid_args", Message: "active boolean is required"})
		return nil
	}
	e.emergency[vqID] = active
	res.Applied = append(res.Applied, vqID)
	return []api.OpsEvent{{
		Kind: api.EventQueueEmergencyChanged,
		VQID: vqID,
		Data: map[string]any{"active": active, "reason": cmd.Reason},
	}}
}

func cloneCommandResult(r api.CommandResult) api.CommandResult {
	out := r
	if r.Applied != nil {
		out.Applied = append([]string(nil), r.Applied...)
	}
	if r.Rejected != nil {
		out.Rejected = append([]api.Rejection(nil), r.Rejected...)
	}
	if r.Impact != nil {
		qs := make([]api.QueueImpact, len(r.Impact.Queues))
		copy(qs, r.Impact.Queues)
		out.Impact = &api.Impact{Queues: qs}
	}
	return out
}

func argString(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func argInt(args map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := args[k]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case int:
			return n, true
		case int64:
			return int(n), true
		case float64:
			return int(n), true
		}
	}
	return 0, false
}

func argBool(args map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		v, ok := args[k]
		if !ok {
			continue
		}
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}
