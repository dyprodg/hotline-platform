package acd

import (
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
)

const timeRFC3339 = time.RFC3339

// Engine is a deterministic, event-driven live ACD engine.
type Engine struct {
	mu sync.Mutex

	simNow time.Time
	clock  func() time.Time
	rng    *rand.Rand
	bus    *opsbus.Bus

	alertDelay       time.Duration
	defaultACW       int
	defaultAHT       int
	eventSeq         uint64
	ixSeq            uint64
	cmdSeq           uint64
	auditSeq         uint64
	supSeq           uint64
	heap             eventHeap
	agents           map[string]*api.Agent
	interactions     map[string]*api.Interaction
	queues           map[string]QueueSpec
	emergency        map[string]bool
	metrics          map[string]AgentMetrics
	preferred        map[string]PreferredRecord
	supervisions     map[string]SupervisionSession
	acwUntil         map[string]time.Time
	idempotency      map[string]api.CommandResult
	ixRequiredSkills map[string][]string
	real             *realism
}

// New constructs a deterministic Engine with injected clock, seeded RNG, and opsbus.Bus.
func New(opts Options) *Engine {
	start := opts.StartTime
	if start.IsZero() {
		start = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	}
	bus := opts.Bus
	if bus == nil {
		bus = opsbus.New(opsbus.WithClock(func() time.Time { return start }))
	}
	acw := opts.DefaultACWSec
	if acw <= 0 {
		acw = 10
	}
	aht := opts.DefaultAHTSec
	if aht <= 0 {
		aht = 180
	}

	e := &Engine{
		simNow:           start,
		clock:            opts.Clock,
		rng:              rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x9e3779b97f4a7c15)),
		bus:              bus,
		alertDelay:       opts.AlertDelay,
		defaultACW:       acw,
		defaultAHT:       aht,
		agents:           make(map[string]*api.Agent),
		interactions:     make(map[string]*api.Interaction),
		queues:           make(map[string]QueueSpec),
		emergency:        make(map[string]bool),
		metrics:          make(map[string]AgentMetrics),
		preferred:        make(map[string]PreferredRecord),
		supervisions:     make(map[string]SupervisionSession),
		acwUntil:         make(map[string]time.Time),
		idempotency:      make(map[string]api.CommandResult),
		ixRequiredSkills: make(map[string][]string),
	}
	for k, v := range opts.PredictiveMetrics {
		e.metrics[k] = v
	}
	for k, v := range opts.PreferredHistory {
		e.preferred[k] = v
	}
	if opts.Realism != nil {
		e.real = newRealism(*opts.Realism, opts.Seed)
	}
	heap.Init(&e.heap)
	return e
}

// Bus returns the underlying opsbus.Bus used to publish events.
func (e *Engine) Bus() *opsbus.Bus {
	return e.bus
}

// Now returns the current engine clock timestamp.
func (e *Engine) Now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.nowLocked()
}

func (e *Engine) nowLocked() time.Time {
	if e.clock != nil {
		return e.clock()
	}
	return e.simNow
}

func (e *Engine) defaultAHTSec() int {
	return e.defaultAHT
}

// RegisterQueue registers or replaces a virtual queue specification.
func (e *Engine) RegisterQueue(spec QueueSpec) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if spec.Method == "" {
		spec.Method = api.MethodRingRouting
	}
	if len(spec.RingRules) == 0 && spec.Method == api.MethodRingRouting {
		spec.RingRules = DefaultRingRules()
	}
	e.queues[spec.ID] = spec
}

// RegisterAgent registers or replaces an agent in the live engine.
func (e *Engine) RegisterAgent(a api.Agent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := cloneAgent(&a)
	if cp.Kind == "" {
		cp.Kind = api.AgentKindHuman
	}
	if cp.Presence == "" {
		cp.Presence = api.PresenceOnQueue
	}
	if cp.Since.IsZero() {
		cp.Since = e.nowLocked()
	}
	if cp.Capacity == nil {
		if cp.Kind == api.AgentKindAI {
			cp.Capacity = DefaultAICapacity()
		} else {
			cp.Capacity = DefaultHumanCapacity()
		}
	}
	if cp.Queues != nil {
		sort.Strings(cp.Queues)
	}
	e.refreshAgentRoutingLocked(cp)
	e.agents[cp.ID] = cp
}

// SetAgentMetrics stores synthetic historical KPIs for simulated predictive routing.
func (e *Engine) SetAgentMetrics(agentID string, m AgentMetrics) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.metrics[agentID] = m
}

// SetPreferredAgent records the last agent who served a customer.
func (e *Engine) SetPreferredAgent(customerID, agentID string, servedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.preferred[customerID] = PreferredRecord{AgentID: agentID, ServedAt: servedAt}
}

// Enqueue admits a new interaction into a virtual queue, records it, emits
// interaction.created + interaction.queued, schedules ring/fallback timers, and
// attempts immediate routing.
func (e *Engine) Enqueue(req EnqueueRequest) api.Interaction {
	e.mu.Lock()
	defer e.mu.Unlock()
	ix, events := e.enqueueLocked(req)
	e.bus.Publish(events...)
	return *cloneInteraction(ix)
}

func (e *Engine) enqueueLocked(req EnqueueRequest) (*api.Interaction, []api.OpsEvent) {
	now := e.nowLocked()
	id := req.ID
	if id == "" {
		e.ixSeq++
		id = fmt.Sprintf("i-%06d", e.ixSeq)
	}
	ch := req.Channel
	if ch == "" {
		ch = api.ChannelVoice
	}
	ix := &api.Interaction{
		ID:           id,
		Channel:      ch,
		CustomerID:   req.CustomerID,
		Language:     req.Language,
		VQID:         req.VQID,
		State:        api.StateQueued,
		BasePriority: req.BasePriority,
		Ring:         1,
		EnqueuedAt:   now,
		FlowID:       req.FlowID,
		FlowVersion:  req.FlowVersion,
		Mood:         req.Mood,
	}
	if len(req.Attributes) > 0 {
		ix.Attributes = make(map[string]string, len(req.Attributes))
		for k, v := range req.Attributes {
			ix.Attributes[k] = v
		}
	}
	if len(req.RequiredSkills) > 0 {
		e.ixRequiredSkills[ix.ID] = append([]string(nil), req.RequiredSkills...)
	}
	e.interactions[ix.ID] = ix

	events := []api.OpsEvent{
		{
			Kind:       api.EventInteractionCreated,
			ID:         ix.ID,
			VQID:       ix.VQID,
			Channel:    ix.Channel,
			Priority:   ix.BasePriority,
			CustomerID: ix.CustomerID,
			Language:   ix.Language,
		},
		{
			Kind:       api.EventInteractionQueued,
			ID:         ix.ID,
			VQID:       ix.VQID,
			Channel:    ix.Channel,
			Priority:   ix.BasePriority,
			CustomerID: ix.CustomerID,
			Language:   ix.Language,
		},
	}

	if e.real != nil {
		e.realOnEnqueueLocked(ix, req, now)
	}
	e.scheduleRingExpansionsLocked(ix, now)
	events = append(events, e.routeAllLocked(now)...)
	return ix, events
}

// AdvanceBy advances the internal simulation clock by d and processes all due
// scheduled events in deterministic order.
func (e *Engine) AdvanceBy(d time.Duration) {
	e.mu.Lock()
	target := e.nowLocked().Add(d)
	e.advanceToLocked(target)
	e.mu.Unlock()
}

// AdvanceTo advances the internal simulation clock to target and processes all
// due scheduled events in deterministic order.
func (e *Engine) AdvanceTo(target time.Time) {
	e.mu.Lock()
	e.advanceToLocked(target)
	e.mu.Unlock()
}

func (e *Engine) advanceToLocked(target time.Time) {
	for e.heap.Len() > 0 && !e.heap[0].at.After(target) {
		ev := heap.Pop(&e.heap).(scheduledEvent)
		if e.clock == nil && ev.at.After(e.simNow) {
			e.simNow = ev.at
		}
		events := e.handleEventLocked(ev)
		if len(events) > 0 {
			e.bus.Publish(events...)
		}
	}
	if e.clock == nil && target.After(e.simNow) {
		e.simNow = target
	}
	if events := e.routeAllLocked(e.nowLocked()); len(events) > 0 {
		e.bus.Publish(events...)
	}
}

func (e *Engine) handleEventLocked(ev scheduledEvent) []api.OpsEvent {
	var events []api.OpsEvent
	switch ev.kind {
	case evRingExpand:
		ix, ok := e.interactions[ev.interactionID]
		if !ok || ix.State != api.StateQueued {
			return nil
		}
		if ev.ring > ix.Ring {
			ix.Ring = ev.ring
			events = append(events, api.OpsEvent{
				Kind: api.EventInteractionRingChanged,
				ID:   ix.ID,
				VQID: ix.VQID,
				Ring: ix.Ring,
			})
		}
		events = append(events, e.routeAllLocked(ev.at)...)

	case evPreferredFallback:
		ix, ok := e.interactions[ev.interactionID]
		if !ok || ix.State != api.StateQueued {
			return nil
		}
		events = append(events, e.routeAllLocked(ev.at)...)

	case evAnswer:
		ix, ok := e.interactions[ev.interactionID]
		if !ok || ix.State != api.StateAlerting || ix.AgentID != ev.agentID {
			return nil
		}
		a, ok := e.agents[ev.agentID]
		if !ok {
			return nil
		}
		ix.State = api.StateConnected
		e.refreshAgentRoutingLocked(a)
		events = append(events,
			api.OpsEvent{
				Kind:    api.EventInteractionAnswered,
				ID:      ix.ID,
				VQID:    ix.VQID,
				AgentID: a.ID,
			},
			api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       a.ID,
				Presence: a.Presence,
				Routing:  a.Routing,
				Since:    ev.at.UTC().Format(timeRFC3339),
			},
		)
		e.scheduleCompletionLocked(ix, a, ev.at)

	case evComplete:
		ix, ok := e.interactions[ev.interactionID]
		if !ok || ix.State != api.StateConnected || ix.AgentID != ev.agentID {
			return nil
		}
		a, ok := e.agents[ev.agentID]
		if !ok {
			return nil
		}
		a.Interactions = removeString(a.Interactions, ix.ID)
		a.LastACDEnd = ev.at
		a.Since = ev.at
		ix.State = api.StateEnded
		e.preferred[ix.CustomerID] = PreferredRecord{AgentID: a.ID, ServedAt: ev.at}
		delete(e.supervisions, ix.ID)

		spec := e.queueSpec(ix.VQID)
		acwSec := spec.ACWSec
		if acwSec <= 0 {
			acwSec = e.defaultACW
		}
		acwScheduled := false
		if acwSec > 0 && a.Presence == api.PresenceOnQueue && len(a.Interactions) == 0 {
			e.acwUntil[a.ID] = ev.at.Add(time.Duration(acwSec) * time.Second)
			e.pushEventLocked(ev.at.Add(time.Duration(acwSec)*time.Second), evACWEnd, "", a.ID, 0)
			acwScheduled = true
		}
		if e.real != nil {
			events = append(events, e.realOnCompleteLocked(ix, a, ev.at, acwScheduled)...)
		}
		e.refreshAgentRoutingLocked(a)
		events = append(events,
			api.OpsEvent{
				Kind:    api.EventInteractionEnded,
				ID:      ix.ID,
				VQID:    ix.VQID,
				AgentID: a.ID,
			},
			api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       a.ID,
				Presence: a.Presence,
				Routing:  a.Routing,
				Since:    a.Since.UTC().Format(timeRFC3339),
			},
		)
		events = append(events, e.routeAllLocked(ev.at)...)

	case evAbandon, evRepeatCall:
		events = append(events, e.realHandleEventLocked(ev)...)

	case evACWEnd:
		a, ok := e.agents[ev.agentID]
		if !ok {
			return nil
		}
		until, exists := e.acwUntil[a.ID]
		if !exists || ev.at.Before(until) {
			return nil
		}
		delete(e.acwUntil, a.ID)
		a.Since = ev.at
		e.refreshAgentRoutingLocked(a)
		if e.real != nil {
			events = append(events, e.realOnACWEndLocked(a, ev.at)...)
		}
		events = append(events, api.OpsEvent{
			Kind:     api.EventAgentStateChanged,
			ID:       a.ID,
			Presence: a.Presence,
			Routing:  a.Routing,
			Since:    a.Since.UTC().Format(timeRFC3339),
		})
		events = append(events, e.routeAllLocked(ev.at)...)
	}
	return events
}

// routeAllLocked orders all queued interactions by score (desc), EnqueuedAt (asc),
// then ID (asc), and tries to assign each to an eligible agent.
func (e *Engine) routeAllLocked(now time.Time) []api.OpsEvent {
	queued := make([]*api.Interaction, 0)
	for _, ix := range e.interactions {
		if ix.State == api.StateQueued {
			queued = append(queued, ix)
		}
	}
	if len(queued) == 0 {
		return nil
	}

	scores := make(map[string]float64, len(queued))
	for _, ix := range queued {
		spec := e.queueSpec(ix.VQID)
		waitSec := math.Max(0, now.Sub(ix.EnqueuedAt).Seconds())
		scores[ix.ID] = InteractionScore(ix.BasePriority, waitSec, AgingConfig{
			EverySec: spec.AgingEverySec,
			Step:     spec.AgingStep,
			Max:      spec.AgingMax,
		})
	}

	sort.Slice(queued, func(i, j int) bool {
		return interactionBefore(queued[i], scores[queued[i].ID], queued[j], scores[queued[j].ID])
	})

	var events []api.OpsEvent
	for _, ix := range queued {
		spec := e.queueSpec(ix.VQID)
		res := e.selectAgentLocked(ix, spec, now)
		if e.real != nil {
			ix.Trace = appendDedupedDecisions(ix.Trace, res.decisions)
		} else {
			ix.Trace = append(ix.Trace, res.decisions...)
		}
		if res.agent == nil {
			continue
		}

		a := res.agent
		ix.AgentID = a.ID
		ix.Ring = res.ring
		a.Interactions = append(a.Interactions, ix.ID)
		a.Since = now
		delete(e.acwUntil, a.ID)

		waitedMs := now.Sub(ix.EnqueuedAt).Milliseconds()
		if waitedMs < 0 {
			waitedMs = 0
		}

		if e.alertDelay > 0 {
			ix.State = api.StateAlerting
			e.pushEventLocked(now.Add(e.alertDelay), evAnswer, ix.ID, a.ID, ix.Ring)
		} else {
			ix.State = api.StateConnected
			e.scheduleCompletionLocked(ix, a, now)
		}
		e.refreshAgentRoutingLocked(a)
		if e.real != nil {
			e.realOnAssignLocked(ix, a, now, waitedMs)
		}

		events = append(events,
			api.OpsEvent{
				Kind:     api.EventInteractionAssigned,
				ID:       ix.ID,
				VQID:     ix.VQID,
				AgentID:  a.ID,
				Ring:     ix.Ring,
				WaitedMs: waitedMs,
				Why:      res.reason,
			},
			api.OpsEvent{
				Kind:     api.EventAgentStateChanged,
				ID:       a.ID,
				Presence: a.Presence,
				Routing:  a.Routing,
				Since:    a.Since.UTC().Format(timeRFC3339),
			},
		)
	}
	return events
}

func (e *Engine) scheduleRingExpansionsLocked(ix *api.Interaction, enqueuedAt time.Time) {
	spec := e.queueSpec(ix.VQID)
	switch spec.Method {
	case api.MethodRingRouting, "":
		rules := spec.RingRules
		if len(rules) == 0 {
			rules = DefaultRingRules()
		}
		for _, r := range rules {
			if r.AfterWaitSec > 0 {
				e.pushEventLocked(enqueuedAt.Add(time.Duration(r.AfterWaitSec)*time.Second), evRingExpand, ix.ID, "", r.Ring)
			}
		}
	case api.MethodPreferredAgent:
		fb := spec.PreferredWaitSec
		if fb <= 0 {
			fb = 15
		}
		e.pushEventLocked(enqueuedAt.Add(time.Duration(fb)*time.Second), evPreferredFallback, ix.ID, "", 2)
	}
}

func (e *Engine) scheduleCompletionLocked(ix *api.Interaction, a *api.Agent, start time.Time) {
	spec := e.queueSpec(ix.VQID)
	aht := float64(spec.AHTSec)
	if aht <= 0 {
		aht = float64(e.defaultAHT)
	}
	// Adjust handle time gently by average proficiency (higher skill -> faster).
	prof := avgProficiency(a, e.requiredSkillsLocked(ix, spec))
	factor := 1.0 - (prof-3.0)*0.05
	if factor < 0.7 {
		factor = 0.7
	}
	if factor > 1.3 {
		factor = 1.3
	}
	// Deterministic lognormal draw around adjusted mean.
	const sigma = 0.35
	mu := math.Log(aht*factor) - 0.5*sigma*sigma
	durSec := math.Exp(mu + sigma*e.rng.NormFloat64())
	if durSec < 5 {
		durSec = 5
	}
	dur := time.Duration(durSec * float64(time.Second))
	e.pushEventLocked(start.Add(dur), evComplete, ix.ID, a.ID, ix.Ring)
}

func (e *Engine) pushEventLocked(at time.Time, kind eventKind, ixID, agentID string, ring int) {
	e.eventSeq++
	heap.Push(&e.heap, scheduledEvent{
		at:            at,
		seq:           e.eventSeq,
		kind:          kind,
		interactionID: ixID,
		agentID:       agentID,
		ring:          ring,
	})
}

func (e *Engine) refreshAgentRoutingLocked(a *api.Agent) {
	if a.Presence != api.PresenceOnQueue {
		a.Routing = api.RoutingOffQueue
		return
	}
	hasAlerting := false
	hasConnected := false
	for _, ixID := range a.Interactions {
		ix, ok := e.interactions[ixID]
		if !ok {
			continue
		}
		switch ix.State {
		case api.StateConnected:
			hasConnected = true
		case api.StateAlerting:
			hasAlerting = true
		}
	}
	switch {
	case hasConnected:
		a.Routing = api.RoutingInteracting
	case hasAlerting:
		a.Routing = api.RoutingAlerting
	case !e.acwUntil[a.ID].IsZero():
		a.Routing = api.RoutingACW
	default:
		a.Routing = api.RoutingIdle
	}
}

func (e *Engine) queueSpec(vqID string) QueueSpec {
	if spec, ok := e.queues[vqID]; ok {
		return spec
	}
	return QueueSpec{
		QueueConfig: api.QueueConfig{
			ID:          vqID,
			Name:        vqID,
			Method:      api.MethodRingRouting,
			SLTargetPct: 80,
			SLTargetSec: 20,
			ACWSec:      e.defaultACW,
		},
		RingRules: DefaultRingRules(),
		AHTSec:    e.defaultAHT,
	}
}

func (e *Engine) activeAgentCountLocked(vqID string) int {
	n := 0
	for _, a := range e.agents {
		if a.Presence == api.PresenceOnQueue && containsString(a.Queues, vqID) {
			n++
		}
	}
	return n
}

// Agent returns a copy of the specified agent.
func (e *Engine) Agent(id string) (api.Agent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.agents[id]
	if !ok {
		return api.Agent{}, false
	}
	return *cloneAgent(a), true
}

// Agents returns sorted copies of all agents.
func (e *Engine) Agents() []api.Agent {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]api.Agent, 0, len(e.agents))
	for _, a := range e.agents {
		out = append(out, *cloneAgent(a))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Interaction returns a copy of the specified interaction.
func (e *Engine) Interaction(id string) (api.Interaction, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ix, ok := e.interactions[id]
	if !ok {
		return api.Interaction{}, false
	}
	return *cloneInteraction(ix), true
}

// Trace returns a copy of the explainable Decision trace for an interaction.
func (e *Engine) Trace(interactionID string) ([]api.Decision, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ix, ok := e.interactions[interactionID]
	if !ok {
		return nil, false
	}
	out := make([]api.Decision, len(ix.Trace))
	copy(out, ix.Trace)
	return out, true
}

// Supervision returns the active supervision session for an interaction, if any.
func (e *Engine) Supervision(interactionID string) (SupervisionSession, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.supervisions[interactionID]
	return s, ok
}

// QueueEmergency reports whether emergency mode is active for a queue.
func (e *Engine) QueueEmergency(vqID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.emergency[vqID]
}

// Snapshot returns a deterministic point-in-time snapshot of engine state.
func (e *Engine) Snapshot() api.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.nowLocked()
	agents := make([]api.Agent, 0, len(e.agents))
	for _, a := range e.agents {
		agents = append(agents, *cloneAgent(a))
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].ID < agents[j].ID })

	ixs := make([]api.Interaction, 0, len(e.interactions))
	for _, ix := range e.interactions {
		ixs = append(ixs, *cloneInteraction(ix))
	}
	sort.Slice(ixs, func(i, j int) bool { return ixs[i].ID < ixs[j].ID })

	qIDs := make([]string, 0, len(e.queues))
	for q := range e.queues {
		qIDs = append(qIDs, q)
	}
	sort.Strings(qIDs)

	qStats := make([]api.QueueStats, 0, len(qIDs))
	for _, q := range qIDs {
		waiting := 0
		var longestWait int64
		for _, ix := range e.interactions {
			if ix.VQID == q && ix.State == api.StateQueued {
				waiting++
				wm := now.Sub(ix.EnqueuedAt).Milliseconds()
				if wm > longestWait {
					longestWait = wm
				}
			}
		}
		active := 0
		idle := 0
		for _, a := range e.agents {
			if a.Presence == api.PresenceOnQueue && containsString(a.Queues, q) {
				active++
				if a.Routing == api.RoutingIdle {
					idle++
				}
			}
		}
		heat := math.Min(1.0, float64(waiting)/10.0+float64(longestWait)/120000.0)
		slPct := 80.0
		if e.real != nil {
			slPct = e.real.serviceLevel(q)
		}
		qStats = append(qStats, api.QueueStats{
			VQID:          q,
			Waiting:       waiting,
			LongestWaitMs: longestWait,
			SLPct:         slPct,
			Heat:          round2(heat),
			ActiveAgents:  active,
			IdleAgents:    idle,
			Emergency:     e.emergency[q],
		})
	}

	return api.Snapshot{
		Seq:          e.bus.Seq(),
		ServerTime:   now,
		SimTime:      now,
		Agents:       agents,
		Interactions: ixs,
		Queues:       qStats,
	}
}

func cloneAgent(a *api.Agent) *api.Agent {
	cp := *a
	if a.Queues != nil {
		cp.Queues = append([]string(nil), a.Queues...)
	}
	if a.Interactions != nil {
		cp.Interactions = append([]string(nil), a.Interactions...)
	}
	if a.Skills != nil {
		cp.Skills = make(map[string]int, len(a.Skills))
		for k, v := range a.Skills {
			cp.Skills[k] = v
		}
	}
	if a.Capacity != nil {
		cp.Capacity = make(map[string]int, len(a.Capacity))
		for k, v := range a.Capacity {
			cp.Capacity[k] = v
		}
	}
	return &cp
}

func cloneInteraction(ix *api.Interaction) *api.Interaction {
	cp := *ix
	if ix.Attributes != nil {
		cp.Attributes = make(map[string]string, len(ix.Attributes))
		for k, v := range ix.Attributes {
			cp.Attributes[k] = v
		}
	}
	if ix.Trace != nil {
		cp.Trace = append([]api.Decision(nil), ix.Trace...)
	}
	return &cp
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func removeString(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
