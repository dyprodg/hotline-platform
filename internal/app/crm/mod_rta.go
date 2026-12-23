package crm

// /v1/rta/*: real-time adherence. Agents are shown by name by default
// (?pseudonymize=1 switches to stable pseudonyms). The plan is a rolling
// shift pattern per agent that also drives the agents' presence in the
// live ACD, with a few deterministic human deviations (late login, late
// return from break, unscheduled aux, early logout). The observed ACD
// states are the actual track; excuses and adjustment requests land in the
// hash-chained RTA journal.

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/rta"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

const (
	shiftCycle   = 9 * time.Hour // 8.5 h shift and a 30 min handover
	historySpan  = 6 * time.Hour
	maxRTAWindow = 12 * time.Hour
	keepActual   = 14 * time.Hour
)

// planBlock is one block of the shift pattern, relative to shift start.
type planBlock struct {
	from, to time.Duration
	kind     wfm.ActivityKind
}

func basePattern(written, training bool) []planBlock {
	work := wfm.ActivityOnQueue
	if written {
		work = wfm.ActivityWritten
	}
	h := time.Hour
	m := time.Minute
	p := []planBlock{
		{0, 2 * h, work},
		{2 * h, 2*h + 15*m, wfm.ActivityBreak},
		{2*h + 15*m, 4 * h, work},
		{4 * h, 4*h + 30*m, wfm.ActivityLunch},
	}
	if training {
		p = append(p, planBlock{4*h + 30*m, 5 * h, work}, planBlock{5 * h, 5*h + 30*m, wfm.ActivityTraining},
			planBlock{5*h + 30*m, 6*h + 30*m, work})
	} else {
		p = append(p, planBlock{4*h + 30*m, 6*h + 30*m, work})
	}
	return append(p,
		planBlock{6*h + 30*m, 6*h + 45*m, wfm.ActivityBreak},
		planBlock{6*h + 45*m, 8*h + 30*m, work},
	)
}

// deviation is how a person departs from the plan, deterministically.
type deviation struct {
	lateLogin, lateReturn, earlyLogout time.Duration
	// auxAt starts an unscheduled 12-minute aux break, relative to shift start.
	auxAt time.Duration
}

type rtaAgent struct {
	seedAgent
	offset  time.Duration
	pattern []planBlock
	dev     deviation
	written bool
}

type actualState struct {
	presence opsapi.Presence
	start    time.Time
}

type rtaModule struct {
	eng    *rta.Engine
	acd    *acdModule
	now    func() time.Time
	anchor time.Time
	agents []rtaAgent

	mu       sync.Mutex
	closed   map[string][]rta.ActualSlice
	open     map[string]actualState
	desired  map[string]opsapi.Presence
	pending  map[string]bool
	lastTrim time.Time
}

func newRTAModule(now func() time.Time, acdMod *acdModule, start time.Time) *rtaModule {
	m := &rtaModule{
		eng:     rta.NewEngine(rta.WithClock(now)),
		acd:     acdMod,
		now:     now,
		anchor:  start.Truncate(time.Hour).Add(-4 * time.Hour),
		closed:  map[string][]rta.ActualSlice{},
		open:    map[string]actualState{},
		desired: map[string]opsapi.Presence{},
		pending: map[string]bool{},
	}
	human := 0
	for _, a := range seedAgents {
		if a.ai {
			acdMod.eng.Apply(opsapi.Command{Type: opsapi.CmdAgentSetPresence, AgentIDs: []string{a.id},
				Args: map[string]any{"presence": string(opsapi.PresenceOnQueue)}, Reason: "AI agent always on queue"})
			continue
		}
		i := human
		human++
		written := a.pg == "pg_written"
		ra := rtaAgent{seedAgent: a, offset: time.Duration(i*23) * time.Minute, pattern: basePattern(written, i%4 == 0), written: written}
		switch i % 6 {
		case 2:
			ra.dev.lateReturn = 5 * time.Minute
		case 4:
			ra.dev.lateReturn = 90 * time.Second
		}
		if i%7 == 5 {
			ra.dev.lateLogin = 8 * time.Minute
		}
		if i%9 == 3 {
			ra.dev.earlyLogout = 10 * time.Minute
		}
		if i%5 == 1 {
			ra.dev.auxAt = 3*time.Hour + 10*time.Minute
		}
		m.agents = append(m.agents, ra)
		_ = m.eng.SetAgent(rta.AgentProfile{ID: a.id, Name: a.name, TeamID: a.team, PlanningGroupID: a.pg})
	}
	m.seedHistory(start)
	return m
}

// shiftStart is the start of the shift cycle that contains t.
func (a rtaAgent) shiftStart(anchor, t time.Time) time.Time {
	base := anchor.Add(a.offset)
	d := t.Sub(base)
	k := d / shiftCycle
	if d < 0 && d%shiftCycle != 0 {
		k-- // floor, not truncation
	}
	return base.Add(k * shiftCycle)
}

// plannedAt is the planned activity at t ("" outside a shift).
func (a rtaAgent) plannedAt(anchor, t time.Time) wfm.ActivityKind {
	rel := t.Sub(a.shiftStart(anchor, t))
	for _, b := range a.pattern {
		if rel >= b.from && rel < b.to {
			return b.kind
		}
	}
	return ""
}

func presenceFor(kind wfm.ActivityKind) opsapi.Presence {
	switch kind {
	case wfm.ActivityOnQueue, wfm.ActivityWritten:
		return opsapi.PresenceOnQueue
	case wfm.ActivityBreak:
		return opsapi.PresenceBreak
	case wfm.ActivityLunch:
		return opsapi.PresenceMeal
	case wfm.ActivityTraining:
		return opsapi.PresenceTraining
	case wfm.ActivityMeeting:
		return opsapi.PresenceMeeting
	default:
		return opsapi.PresenceOffline
	}
}

// actualAt is what the person does at t: the plan bent by their habits.
func (a rtaAgent) actualAt(anchor, t time.Time) opsapi.Presence {
	planned := a.plannedAt(anchor, t)
	rel := t.Sub(a.shiftStart(anchor, t))
	if a.dev.auxAt > 0 && rel >= a.dev.auxAt && rel < a.dev.auxAt+12*time.Minute && planned == wfm.ActivityOnQueue {
		return opsapi.PresenceBreak
	}
	if rta.IsProductiveActivity(planned) {
		if a.dev.lateLogin > 0 && a.plannedAt(anchor, t.Add(-a.dev.lateLogin)) == "" {
			return opsapi.PresenceOffline
		}
		if a.dev.lateReturn > 0 {
			switch prev := a.plannedAt(anchor, t.Add(-a.dev.lateReturn)); prev {
			case wfm.ActivityBreak, wfm.ActivityLunch:
				return presenceFor(prev)
			}
		}
		if a.dev.earlyLogout > 0 && a.plannedAt(anchor, t.Add(a.dev.earlyLogout)) == "" {
			return opsapi.PresenceOffline
		}
	}
	return presenceFor(planned)
}

// plannedSlices is the plan in [from, to).
func (a rtaAgent) plannedSlices(anchor, from, to time.Time) []rta.PlannedSlice {
	var out []rta.PlannedSlice
	for cs := a.shiftStart(anchor, from); cs.Before(to); cs = cs.Add(shiftCycle) {
		for _, b := range a.pattern {
			s, e := cs.Add(b.from), cs.Add(b.to)
			if e.After(from) && s.Before(to) {
				out = append(out, rta.PlannedSlice{Start: s, End: e, Activity: b.kind})
			}
		}
	}
	return out
}

// seedHistory writes the actual track of the hours before the service
// started, minute by minute from the habits, and puts every agent into the
// presence the plan wants now.
func (m *rtaModule) seedHistory(start time.Time) {
	for _, a := range m.agents {
		from := start.Add(-historySpan)
		cur := a.actualAt(m.anchor, from)
		segStart := from
		for t := from.Add(time.Minute); t.Before(start); t = t.Add(time.Minute) {
			if p := a.actualAt(m.anchor, t); p != cur {
				m.closed[a.id] = append(m.closed[a.id], m.slice(a, cur, segStart, t))
				cur, segStart = p, t
			}
		}
		m.open[a.id] = actualState{presence: cur, start: segStart}
		m.desired[a.id] = cur
		m.acd.eng.Apply(opsapi.Command{Type: opsapi.CmdAgentSetPresence, AgentIDs: []string{a.id},
			Args: map[string]any{"presence": string(cur)}, Reason: "shift plan"})
	}
	m.lastTrim = start
}

func (m *rtaModule) slice(a rtaAgent, p opsapi.Presence, from, to time.Time) rta.ActualSlice {
	routing := opsapi.RoutingOffQueue
	if p == opsapi.PresenceOnQueue {
		routing = opsapi.RoutingIdle
	}
	return rta.ActualSlice{Start: from, End: to, Presence: p, Routing: routing, WrittenQueue: a.written && p == opsapi.PresenceOnQueue}
}

// applySchedule moves agents to the presence their plan and habits want
// when that changes. Someone in a call finishes it first. A supervisor
// override holds until the next change of the plan.
func (m *rtaModule) applySchedule(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.agents {
		want := a.actualAt(m.anchor, now)
		if want != m.desired[a.id] {
			m.desired[a.id] = want
			m.pending[a.id] = true
		}
		if !m.pending[a.id] {
			continue
		}
		cur, ok := m.acd.eng.Agent(a.id)
		if !ok {
			continue
		}
		if cur.Presence == want {
			m.pending[a.id] = false
			continue
		}
		if len(cur.Interactions) > 0 || cur.Routing == opsapi.RoutingACW {
			continue // finish the contact first
		}
		m.acd.eng.Apply(opsapi.Command{Type: opsapi.CmdAgentSetPresence, AgentIDs: []string{a.id},
			Args: map[string]any{"presence": string(want)}, Reason: "shift plan"})
		m.pending[a.id] = false
	}
}

// observe records presence changes of the live agents as the actual track.
func (m *rtaModule) observe(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.agents {
		cur, ok := m.acd.eng.Agent(a.id)
		if !ok {
			continue
		}
		o := m.open[a.id]
		if cur.Presence != o.presence {
			if now.After(o.start) {
				m.closed[a.id] = append(m.closed[a.id], m.slice(a, o.presence, o.start, now))
			}
			m.open[a.id] = actualState{presence: cur.Presence, start: now}
		}
	}
	if now.Sub(m.lastTrim) > time.Minute {
		m.lastTrim = now
		cut := now.Add(-keepActual)
		for id, list := range m.closed {
			i := 0
			for i < len(list) && list[i].End.Before(cut) {
				i++
			}
			if i > 0 {
				m.closed[id] = append([]rta.ActualSlice(nil), list[i:]...)
			}
		}
	}
}

// sync hands the plan and the actual track (open slice up to now) to the
// RTA engine before an evaluation.
func (m *rtaModule) sync(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.agents {
		_ = m.eng.SetPlannedSchedule(a.id, a.plannedSlices(m.anchor, now.Add(-keepActual), now.Add(3*time.Hour)))
		list := append([]rta.ActualSlice(nil), m.closed[a.id]...)
		if o := m.open[a.id]; now.After(o.start) {
			list = append(list, m.slice(a, o.presence, o.start, now))
		}
		_ = m.eng.SetActualTimeline(a.id, list)
	}
}

func (s *Service) routesRTA(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/rta/snapshot", s.rtaSnapshot)
	mux.HandleFunc("GET /v1/rta/reason-codes", s.rtaReasonCodes)
	mux.HandleFunc("POST /v1/rta/exceptions/{id}/excuse", s.rtaExcuse)
	mux.HandleFunc("GET /v1/rta/adjustments", s.rtaAdjustments)
	mux.HandleFunc("POST /v1/rta/adjustments", s.rtaRequestAdjustment)
	mux.HandleFunc("POST /v1/rta/adjustments/{id}/review", s.rtaReview)
	mux.HandleFunc("GET /v1/rta/audit", s.rtaAudit)
}

func (s *Service) failRTA(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rta.ErrNotFound):
		writeError(w, http.StatusNotFound, api.ErrNotFound, "not found")
	case errors.Is(err, rta.ErrAlreadyExcused), errors.Is(err, rta.ErrAlreadyReviewed):
		writeError(w, http.StatusConflict, api.ErrConflict, err.Error())
	case errors.Is(err, rta.ErrInvalid), errors.Is(err, rta.ErrInvalidReasonCode):
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
	default:
		s.log.Error("rta request failed", "err", logSafe(err.Error()))
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
	}
}

// rtaSnapshot evaluates the last ?hours= (default 6, max 12). Agents are
// named unless ?pseudonymize=1.
func (s *Service) rtaSnapshot(w http.ResponseWriter, r *http.Request) {
	m := s.v4.rta
	now := s.now()
	hours := 6
	if v := r.URL.Query().Get("hours"); v != "" {
		h, err := strconv.Atoi(v)
		if err != nil || h < 1 || time.Duration(h)*time.Hour > maxRTAWindow {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "hours must be 1..12")
			return
		}
		hours = h
	}
	pseudo := r.URL.Query().Get("pseudonymize")
	m.sync(now)
	snap, err := m.eng.Snapshot(rta.SnapshotRequest{
		WindowStart: now.Add(-time.Duration(hours) * time.Hour), WindowEnd: now,
		Pseudonymize: pseudo == "1" || pseudo == "true",
	})
	if err != nil {
		s.failRTA(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Service) rtaReasonCodes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, rta.AllReasonCodes)
}

func (s *Service) rtaExcuse(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		ReasonCode rta.ReasonCode `json:"reason_code"`
		Note       string         `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Note) > 300 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "note is too long")
		return
	}
	exc, rec, err := s.v4.rta.eng.ExcuseException(r.PathValue("id"), body.ReasonCode, actorName(r), body.Note)
	if err != nil {
		s.failRTA(w, err)
		return
	}
	s.v4.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventAdherenceExcused, ID: exc.ID, AgentID: exc.AgentID,
		Why: string(exc.ReasonCode), Data: map[string]any{"severity": string(exc.Severity), "duration_sec": exc.DurationSec}})
	writeJSON(w, http.StatusOK, map[string]any{"exception": exc, "audit": rec})
}

func (s *Service) rtaAdjustments(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.rta.eng.Adjustments(r.URL.Query().Get("agent_id")))
}

// rtaRequestAdjustment is the agent's own request to correct an exception
// (from the desk); a supervisor reviews it.
func (s *Service) rtaRequestAdjustment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AgentID     string         `json:"agent_id"`
		ExceptionID string         `json:"exception_id"`
		ReasonCode  rta.ReasonCode `json:"reason_code"`
		Note        string         `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Note) > 300 || !slices.ContainsFunc(s.v4.rta.agents, func(a rtaAgent) bool { return a.id == body.AgentID }) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown agent or note too long")
		return
	}
	req, rec, err := s.v4.rta.eng.RequestAdjustment(body.AgentID, body.ExceptionID, body.ReasonCode, body.Note)
	if err != nil {
		s.failRTA(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"adjustment": req, "audit": rec})
}

func (s *Service) rtaReview(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Note) > 300 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "note is too long")
		return
	}
	req, rec, err := s.v4.rta.eng.ReviewAdjustment(r.PathValue("id"), body.Approve, actorName(r), body.Note)
	if err != nil {
		s.failRTA(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"adjustment": req, "audit": rec})
}

func (s *Service) rtaAudit(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"records": s.v4.rta.eng.AuditLog(), "chain_valid": s.v4.rta.eng.VerifyAuditChain()})
}
