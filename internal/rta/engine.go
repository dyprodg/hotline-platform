package rta

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// Option configures an Engine instance.
type Option func(*Engine)

// WithTolerance sets the grace period before an out-of-adherence interval
// opens an exception. Negative durations are ignored.
func WithTolerance(d time.Duration) Option {
	return func(e *Engine) {
		if d >= 0 {
			e.tolerance = d
		}
	}
}

// WithClock overrides the clock used for timestamps in audit records and
// adjustment requests.
func WithClock(fn func() time.Time) Option {
	return func(e *Engine) {
		if fn != nil {
			e.now = fn
		}
	}
}

// Engine tracks agent schedules, actual ACD timelines, adherence exceptions,
// excused overrides, adjustment requests, and a hash-chained audit journal.
type Engine struct {
	mu          sync.RWMutex
	tolerance   time.Duration
	now         func() time.Time
	agents      map[string]AgentProfile
	planned     map[string][]PlannedSlice
	actual      map[string][]ActualSlice
	exceptions  map[string]Exception
	excuses     map[string]excuseEntry
	adjustments map[string]AdjustmentRequest
	adjOrder    []string
	nextAdjSeq  uint64
	audit       []AuditRecord
}

type excuseEntry struct {
	reasonCode ReasonCode
	note       string
	excusedBy  string
	excusedAt  time.Time
}

// NewEngine creates a Real-Time Adherence engine with DefaultTolerance (60s).
func NewEngine(opts ...Option) *Engine {
	e := &Engine{
		tolerance:   DefaultTolerance,
		now:         func() time.Time { return time.Now().UTC() },
		agents:      make(map[string]AgentProfile),
		planned:     make(map[string][]PlannedSlice),
		actual:      make(map[string][]ActualSlice),
		exceptions:  make(map[string]Exception),
		excuses:     make(map[string]excuseEntry),
		adjustments: make(map[string]AdjustmentRequest),
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// Tolerance returns the configured grace period before exceptions open.
func (e *Engine) Tolerance() time.Duration {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tolerance
}

// SetAgent registers or updates an agent profile.
func (e *Engine) SetAgent(profile AgentProfile) error {
	if profile.ID == "" {
		return fmt.Errorf("%w: agent id is required", ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.agents[profile.ID] = profile
	return nil
}

// SetPlannedSchedule replaces the planned schedule slices for an agent.
func (e *Engine) SetPlannedSchedule(agentID string, slices []PlannedSlice) error {
	if agentID == "" {
		return fmt.Errorf("%w: agent id is required", ErrInvalid)
	}
	cp := make([]PlannedSlice, len(slices))
	for i, s := range slices {
		if !s.End.After(s.Start) {
			return fmt.Errorf("%w: planned slice end must be after start", ErrInvalid)
		}
		cp[i] = s
	}
	sort.Slice(cp, func(i, j int) bool {
		return cp[i].Start.Before(cp[j].Start)
	})

	e.mu.Lock()
	defer e.mu.Unlock()
	e.planned[agentID] = cp
	return nil
}

// RecordActual appends an observed ACD state slice for an agent.
func (e *Engine) RecordActual(agentID string, slice ActualSlice) error {
	if agentID == "" {
		return fmt.Errorf("%w: agent id is required", ErrInvalid)
	}
	if !slice.End.After(slice.Start) {
		return fmt.Errorf("%w: actual slice end must be after start", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	list := append(append([]ActualSlice(nil), e.actual[agentID]...), slice)
	sort.Slice(list, func(i, j int) bool {
		return list[i].Start.Before(list[j].Start)
	})
	e.actual[agentID] = list
	return nil
}

// SetActualTimeline replaces the observed ACD state slices for an agent.
func (e *Engine) SetActualTimeline(agentID string, slices []ActualSlice) error {
	if agentID == "" {
		return fmt.Errorf("%w: agent id is required", ErrInvalid)
	}
	cp := make([]ActualSlice, len(slices))
	for i, s := range slices {
		if !s.End.After(s.Start) {
			return fmt.Errorf("%w: actual slice end must be after start", ErrInvalid)
		}
		cp[i] = s
	}
	sort.Slice(cp, func(i, j int) bool {
		return cp[i].Start.Before(cp[j].Start)
	})

	e.mu.Lock()
	defer e.mu.Unlock()
	e.actual[agentID] = cp
	return nil
}

// Evaluate computes adherence, conformance, dual-track timeline, and exceptions
// for a single agent across [windowStart, windowEnd].
func (e *Engine) Evaluate(agentID string, windowStart, windowEnd time.Time) (AgentSnapshot, error) {
	if !windowEnd.After(windowStart) {
		return AgentSnapshot{}, fmt.Errorf("%w: window_end must be after window_start", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	profile, ok := e.agents[agentID]
	if !ok {
		return AgentSnapshot{}, fmt.Errorf("%w: agent %s", ErrNotFound, agentID)
	}

	return e.evaluateLocked(profile, windowStart, windowEnd, false), nil
}

func (e *Engine) evaluateLocked(
	profile AgentProfile,
	windowStart, windowEnd time.Time,
	pseudonymize bool,
) AgentSnapshot {
	planned := e.planned[profile.ID]
	actual := e.actual[profile.ID]

	aligned := intersectTimelines(planned, actual, windowStart, windowEnd)

	var (
		scheduledSec           int64
		outOfAdherenceSec      int64
		excusedSec             int64
		scheduledProductiveSec int64
		actualProductiveSec    int64
		comparison             = make([]TimelineSlice, 0, len(aligned))
		exceptions             = make([]Exception, 0)
	)

	// Identify the last scheduled shift activity timestamp so offline at shift
	// tail can be classified as early_logout.
	var lastShiftEnd time.Time
	for _, iv := range aligned {
		if IsScheduledShiftActivity(iv.planned) && iv.end.After(lastShiftEnd) {
			lastShiftEnd = iv.end
		}
	}

	var prevPlanned wfm.ActivityKind
	for _, iv := range aligned {
		dur := iv.end.Sub(iv.start)
		durSec := int64(dur / time.Second)
		if durSec <= 0 {
			continue
		}

		isScheduled := IsScheduledShiftActivity(iv.planned)
		if isScheduled {
			scheduledSec += durSec
		}
		if IsProductiveActivity(iv.planned) {
			scheduledProductiveSec += durSec
		}
		if IsProductiveActual(iv.actualPresence, iv.actualRouting) || (iv.actualPresence == api.PresenceOnQueue && iv.writtenQueue) {
			actualProductiveSec += durSec
		}

		isShiftEnd := !lastShiftEnd.IsZero() && iv.end.Equal(lastShiftEnd)
		sev := ClassifySeverity(iv.planned, prevPlanned, iv.actualPresence, iv.actualRouting, iv.writtenQueue, isShiftEnd)
		prevPlanned = iv.planned

		ts := TimelineSlice{
			Start:           iv.start,
			End:             iv.end,
			Planned:         iv.planned,
			ActualPresence:  iv.actualPresence,
			ActualRouting:   iv.actualRouting,
			Severity:        SeverityInAdherence,
			InAdherence:     true,
			DurationSeconds: durSec,
		}

		if sev != SeverityInAdherence {
			// Apply tolerance window before opening an exception.
			if dur >= e.tolerance {
				excID := makeExceptionID(profile.ID, iv.start, iv.end, sev)
				exc := Exception{
					ID:              excID,
					AgentID:         profile.ID,
					Severity:        sev,
					Start:           iv.start,
					End:             iv.end,
					DurationSec:     durSec,
					PlannedActivity: iv.planned,
					ActualPresence:  iv.actualPresence,
					ActualRouting:   iv.actualRouting,
				}
				if ex, found := e.excuses[excID]; found {
					exc.Excused = true
					exc.ReasonCode = ex.reasonCode
					exc.Note = ex.note
					exc.ExcusedBy = ex.excusedBy
					exc.ExcusedAt = ex.excusedAt
				}
				e.exceptions[excID] = exc

				ts.Severity = sev
				ts.InAdherence = exc.Excused
				ts.Excused = exc.Excused
				ts.ReasonCode = exc.ReasonCode
				ts.ExceptionID = excID

				if isScheduled {
					if exc.Excused {
						excusedSec += durSec
					} else {
						outOfAdherenceSec += durSec
					}
				}
				exceptions = append(exceptions, exc)
			}
		}

		comparison = append(comparison, ts)
	}

	metrics := CalculateMetrics(scheduledSec, outOfAdherenceSec, excusedSec, scheduledProductiveSec, actualProductiveSec)

	currentSeverity := SeverityInAdherence
	currentPresence := api.PresenceOffline
	currentRouting := api.RoutingOffQueue
	if n := len(comparison); n > 0 {
		last := comparison[n-1]
		currentSeverity = last.Severity
		currentPresence = last.ActualPresence
		currentRouting = last.ActualRouting
	}

	displayID := profile.ID
	displayName := profile.Name
	if pseudonymize {
		displayID = PseudonymizeID(profile.ID)
		displayName = PseudonymizeName(profile.ID)
		for i := range exceptions {
			exceptions[i].AgentID = displayID
		}
	}

	plannedClipped := make([]PlannedSlice, 0, len(planned))
	for _, p := range planned {
		if p.End.After(windowStart) && p.Start.Before(windowEnd) {
			plannedClipped = append(plannedClipped, PlannedSlice{
				Start:    clampTime(p.Start, windowStart, windowEnd),
				End:      clampTime(p.End, windowStart, windowEnd),
				Activity: p.Activity,
			})
		}
	}
	actualClipped := make([]ActualSlice, 0, len(actual))
	for _, a := range actual {
		if a.End.After(windowStart) && a.Start.Before(windowEnd) {
			actualClipped = append(actualClipped, ActualSlice{
				Start:        clampTime(a.Start, windowStart, windowEnd),
				End:          clampTime(a.End, windowStart, windowEnd),
				Presence:     a.Presence,
				Routing:      a.Routing,
				WrittenQueue: a.WrittenQueue,
			})
		}
	}

	return AgentSnapshot{
		AgentID:         displayID,
		Name:            displayName,
		TeamID:          profile.TeamID,
		PlanningGroupID: profile.PlanningGroupID,
		CurrentSeverity: currentSeverity,
		CurrentPresence: currentPresence,
		CurrentRouting:  currentRouting,
		Metrics:         metrics,
		Timeline: DualTrackTimeline{
			AgentID:    displayID,
			Name:       displayName,
			Planned:    plannedClipped,
			Actual:     actualClipped,
			Comparison: comparison,
		},
		Exceptions: exceptions,
	}
}

// Snapshot builds the complete adherence snapshot for all registered agents,
// including team and planning group rollups. Agents are named by default; set
// req.Pseudonymize = true for privacy mode.
func (e *Engine) Snapshot(req SnapshotRequest) (Snapshot, error) {
	if !req.WindowEnd.After(req.WindowStart) {
		return Snapshot{}, fmt.Errorf("%w: window_end must be after window_start", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	ids := make([]string, 0, len(e.agents))
	for id := range e.agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	type agg struct {
		count     int
		sched     int64
		out       int64
		excused   int64
		schedProd int64
		actProd   int64
		excCount  int
		excUsed   int
	}

	var overallAgg agg
	teamAgg := make(map[string]*agg)
	pgAgg := make(map[string]*agg)
	agents := make([]AgentSnapshot, 0, len(ids))
	openExceptions := 0

	addAgg := func(a *agg, s AgentSnapshot) {
		a.count++
		a.sched += s.Metrics.ScheduledSec
		a.out += s.Metrics.OutOfAdherenceSec
		a.excused += s.Metrics.ExcusedSec
		a.schedProd += s.Metrics.ScheduledProductiveSec
		a.actProd += s.Metrics.ActualProductiveSec
		a.excCount += len(s.Exceptions)
		for _, exc := range s.Exceptions {
			if exc.Excused {
				a.excUsed++
			}
		}
	}

	for _, id := range ids {
		s := e.evaluateLocked(e.agents[id], req.WindowStart, req.WindowEnd, req.Pseudonymize)
		agents = append(agents, s)
		addAgg(&overallAgg, s)
		for _, exc := range s.Exceptions {
			if !exc.Excused {
				openExceptions++
			}
		}
		ta := teamAgg[s.TeamID]
		if ta == nil {
			ta = &agg{}
			teamAgg[s.TeamID] = ta
		}
		addAgg(ta, s)

		pa := pgAgg[s.PlanningGroupID]
		if pa == nil {
			pa = &agg{}
			pgAgg[s.PlanningGroupID] = pa
		}
		addAgg(pa, s)
	}

	buildRollups := func(src map[string]*agg) []Rollup {
		keys := make([]string, 0, len(src))
		for k := range src {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]Rollup, 0, len(keys))
		for _, k := range keys {
			a := src[k]
			out = append(out, Rollup{
				ID:             k,
				AgentCount:     a.count,
				Metrics:        CalculateMetrics(a.sched, a.out, a.excused, a.schedProd, a.actProd),
				ExceptionCount: a.excCount,
				ExcusedCount:   a.excUsed,
			})
		}
		return out
	}

	pendingAdj := 0
	for _, r := range e.adjustments {
		if r.Status == AdjustmentPending {
			pendingAdj++
		}
	}

	return Snapshot{
		WindowStart:        req.WindowStart,
		WindowEnd:          req.WindowEnd,
		Pseudonymized:      req.Pseudonymize,
		ToleranceSec:       int64(e.tolerance / time.Second),
		Overall:            CalculateMetrics(overallAgg.sched, overallAgg.out, overallAgg.excused, overallAgg.schedProd, overallAgg.actProd),
		Agents:             agents,
		ByTeam:             buildRollups(teamAgg),
		ByPlanningGroup:    buildRollups(pgAgg),
		OpenExceptions:     openExceptions,
		PendingAdjustments: pendingAdj,
	}, nil
}

// ExcuseException excuses an open exception with a mandatory ReasonCode and
// records a hash-chained audit entry.
func (e *Engine) ExcuseException(exceptionID string, reason ReasonCode, actor string, note string) (Exception, AuditRecord, error) {
	if !reason.Valid() {
		return Exception{}, AuditRecord{}, fmt.Errorf("%w: %q", ErrInvalidReasonCode, reason)
	}
	if actor == "" {
		return Exception{}, AuditRecord{}, fmt.Errorf("%w: actor is required", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	return e.excuseLocked(exceptionID, reason, actor, note)
}

func (e *Engine) excuseLocked(exceptionID string, reason ReasonCode, actor string, note string) (Exception, AuditRecord, error) {
	exc, ok := e.exceptions[exceptionID]
	if !ok {
		return Exception{}, AuditRecord{}, fmt.Errorf("%w: exception %s", ErrNotFound, exceptionID)
	}
	if exc.Excused {
		return Exception{}, AuditRecord{}, fmt.Errorf("%w: %s", ErrAlreadyExcused, exceptionID)
	}

	now := e.now()
	e.excuses[exceptionID] = excuseEntry{
		reasonCode: reason,
		note:       note,
		excusedBy:  actor,
		excusedAt:  now,
	}
	exc.Excused = true
	exc.ReasonCode = reason
	exc.Note = note
	exc.ExcusedBy = actor
	exc.ExcusedAt = now
	e.exceptions[exceptionID] = exc

	rec := e.appendAuditLocked("exception.excused", actor, exceptionID, exc.AgentID, reason, note, now)
	return exc, rec, nil
}

// RequestAdjustment creates a pending self-adjustment request submitted by an
// agent for one of their exceptions.
func (e *Engine) RequestAdjustment(agentID, exceptionID string, reason ReasonCode, note string) (AdjustmentRequest, AuditRecord, error) {
	if !reason.Valid() {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: %q", ErrInvalidReasonCode, reason)
	}
	if agentID == "" || exceptionID == "" {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: agent_id and exception_id are required", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	exc, ok := e.exceptions[exceptionID]
	if !ok {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: exception %s", ErrNotFound, exceptionID)
	}
	if exc.AgentID != agentID {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: exception %s does not belong to agent %s", ErrInvalid, exceptionID, agentID)
	}

	e.nextAdjSeq++
	id := fmt.Sprintf("adj-%04d", e.nextAdjSeq)
	now := e.now()

	req := AdjustmentRequest{
		ID:          id,
		AgentID:     agentID,
		ExceptionID: exceptionID,
		ReasonCode:  reason,
		Note:        note,
		Status:      AdjustmentPending,
		RequestedAt: now,
	}
	e.adjustments[id] = req
	e.adjOrder = append(e.adjOrder, id)

	rec := e.appendAuditLocked("adjustment.requested", agentID, id, agentID, reason, note, now)
	return req, rec, nil
}

// ReviewAdjustment approves or rejects a pending agent adjustment request.
// Approving automatically excuses the linked exception.
func (e *Engine) ReviewAdjustment(requestID string, approve bool, supervisor string, note string) (AdjustmentRequest, AuditRecord, error) {
	if supervisor == "" {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: supervisor is required", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	req, ok := e.adjustments[requestID]
	if !ok {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: adjustment %s", ErrNotFound, requestID)
	}
	if req.Status != AdjustmentPending {
		return AdjustmentRequest{}, AuditRecord{}, fmt.Errorf("%w: %s is %s", ErrAlreadyReviewed, requestID, req.Status)
	}

	now := e.now()
	req.ReviewedBy = supervisor
	req.ReviewedAt = now
	req.ReviewNote = note

	var action string
	if approve {
		req.Status = AdjustmentApproved
		action = "adjustment.approved"
		if exc, exists := e.exceptions[req.ExceptionID]; exists && !exc.Excused {
			excNote := req.Note
			if note != "" {
				excNote = note
			}
			if _, _, err := e.excuseLocked(req.ExceptionID, req.ReasonCode, supervisor, excNote); err != nil {
				return AdjustmentRequest{}, AuditRecord{}, err
			}
		}
	} else {
		req.Status = AdjustmentRejected
		action = "adjustment.rejected"
	}

	e.adjustments[requestID] = req
	rec := e.appendAuditLocked(action, supervisor, req.ID, req.AgentID, req.ReasonCode, note, now)
	return req, rec, nil
}

// Adjustments returns all adjustment requests, or only those for agentID when
// non-empty.
func (e *Engine) Adjustments(agentID string) []AdjustmentRequest {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]AdjustmentRequest, 0, len(e.adjOrder))
	for _, id := range e.adjOrder {
		r := e.adjustments[id]
		if agentID == "" || r.AgentID == agentID {
			out = append(out, r)
		}
	}
	return out
}

// AuditLog returns a copy of the hash-chained audit trail.
func (e *Engine) AuditLog() []AuditRecord {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]AuditRecord, len(e.audit))
	copy(out, e.audit)
	return out
}

// VerifyAuditChain validates that every AuditRecord hash matches its fields and
// links to the preceding entry's hash.
func (e *Engine) VerifyAuditChain() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()

	prev := ""
	for i, r := range e.audit {
		if r.Seq != uint64(i+1) {
			return false
		}
		if r.PrevHash != prev {
			return false
		}
		if r.Hash != computeAuditHash(r) {
			return false
		}
		prev = r.Hash
	}
	return true
}

func (e *Engine) appendAuditLocked(
	action, actor, targetID, agentID string,
	reason ReasonCode,
	note string,
	ts time.Time,
) AuditRecord {
	prev := ""
	if n := len(e.audit); n > 0 {
		prev = e.audit[n-1].Hash
	}
	rec := AuditRecord{
		Seq:        uint64(len(e.audit) + 1),
		Timestamp:  ts.UTC(),
		Action:     action,
		Actor:      actor,
		TargetID:   targetID,
		AgentID:    agentID,
		ReasonCode: reason,
		Note:       note,
		PrevHash:   prev,
	}
	rec.Hash = computeAuditHash(rec)
	e.audit = append(e.audit, rec)
	return rec
}
