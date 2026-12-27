package edu

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"slices"
	"time"
)

const (
	maxRecordings           = 2000
	maxRecordingsPerLearner = 50
	maxMissions             = 5000

	// rubricHitScore is the result from which a criterion counts as a hit;
	// the scorecard on the desk shows it green from the same value.
	rubricHitScore = 80
	// lowPatiencePercent of the patience at the start is the line below
	// which a call assigns a mission, even when it was resolved.
	lowPatiencePercent = 50
)

// Verdict is how one line of the agent was judged.
type Verdict string

// Verdicts. Lines of the caller have none.
const (
	VerdictHit  Verdict = "hit"
	VerdictMiss Verdict = "miss"
)

// RecordedTurn is one line of a recorded call with its calibration.
type RecordedTurn struct {
	Speaker    Speaker      `json:"speaker"`
	Text       string       `json:"text"`
	ActionCode string       `json:"action_code,omitempty"`
	AtSecond   int          `json:"at_second"` // active call time
	StepID     string       `json:"step_id,omitempty"`
	Verdict    Verdict      `json:"verdict,omitempty"`
	Result     ActionResult `json:"action_result,omitempty"`
	Hint       string       `json:"hint,omitempty"`    // after a miss
	WBTIDs     []string     `json:"wbt_ids,omitempty"` // lessons that help, after a miss
}

// RubricItemKind says what a rubric item is about.
type RubricItemKind string

// Rubric item kinds.
const (
	ItemStep      RubricItemKind = "step"
	ItemCriterion RubricItemKind = "criterion"
	ItemAction    RubricItemKind = "action"
)

// RubricItem is one thing the call was measured on.
type RubricItem struct {
	Kind   RubricItemKind `json:"kind"`
	ID     string         `json:"id"`
	Label  string         `json:"label"`
	Score  int            `json:"score"` // 0 to 100
	WBTIDs []string       `json:"wbt_ids,omitempty"`
}

// RecordingInfo is a recording in a list.
type RecordingInfo struct {
	ID            string     `json:"id"`
	PackID        string     `json:"pack_id"`
	PackVersion   string     `json:"pack_version"`
	ScenarioID    string     `json:"scenario_id"`
	Title         Text       `json:"title"`
	Mode          CallMode   `json:"mode"`
	Language      Language   `json:"language"`
	Temper        Temper     `json:"temper"`
	Difficulty    Difficulty `json:"difficulty"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    time.Time  `json:"finished_at"`
	ActiveSeconds int        `json:"active_seconds"`
	TargetSeconds int        `json:"target_seconds"`
	Patience      int        `json:"patience"` // at the end
	EndReason     EndReason  `json:"end_reason,omitempty"`
	Score         int        `json:"score"`
	PassScore     int        `json:"pass_score"`
	Passed        bool       `json:"passed"`
}

// Recording is the transcript of a finished practice call with its grading.
// It holds what was written or understood, never sound.
type Recording struct {
	RecordingInfo
	Turns  []RecordedTurn `json:"turns"`
	Hits   []RubricItem   `json:"rubric_hits"`
	Misses []RubricItem   `json:"rubric_misses"`
	// Coaching sums up what to do better in the next call.
	Coaching []string `json:"coaching"`

	learnerID string
}

func (r *Recording) clone() Recording {
	c := *r
	c.Turns = slices.Clone(r.Turns)
	c.Hits, c.Misses = slices.Clone(r.Hits), slices.Clone(r.Misses)
	c.Coaching = slices.Clone(r.Coaching)
	return c
}

// lessonsFor returns the modules of a call, the ones about a critical
// policy first when the miss is about compliance.
func lessonsFor(pack *Pack, scn Scenario, compliance bool) []string {
	ids := slices.Clone(scn.WBTIDs)
	if !compliance {
		return ids
	}
	rank := func(id string) int {
		m, err := pack.module(id)
		if err != nil {
			return 0
		}
		n := 0
		for _, p := range pack.Policies {
			if p.Severity == SeverityCritical && slices.Contains(scn.PolicyIDs, p.ID) && slices.Contains(m.PolicyIDs, p.ID) {
				n--
			}
		}
		return n
	}
	slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return ids
}

// keepRecording saves a graded call. The caller holds the lock.
func (e *Engine) keepRecording(s *session, now time.Time) *Recording {
	card := s.Scorecard
	lessons := lessonsFor(s.pack, s.scenario, false)
	rec := &Recording{learnerID: s.LearnerID, Hits: []RubricItem{}, Misses: []RubricItem{},
		Coaching: append([]string{}, card.Coaching...),
		RecordingInfo: RecordingInfo{ID: "edr_" + rand.Text(), PackID: s.PackID, PackVersion: s.PackVersion, ScenarioID: s.ScenarioID,
			Title: s.scenario.Title, Mode: s.Mode, Language: s.Language, Temper: s.Temper, Difficulty: s.Difficulty,
			StartedAt: s.StartedAt, FinishedAt: now, ActiveSeconds: int(s.active / time.Second), TargetSeconds: s.TargetSeconds,
			Patience: s.Patience, EndReason: s.EndReason, Score: card.Score, PassScore: card.PassScore, Passed: card.Passed}}
	for i, t := range s.Transcript {
		r := RecordedTurn{Speaker: t.Speaker, Text: t.Text, ActionCode: t.ActionCode, AtSecond: t.AtSecond}
		if n, ok := s.notes[i]; ok {
			r.StepID, r.Result, r.Verdict = n.stepID, n.result, VerdictHit
			if !n.completed {
				blocked := n.result == ActionForbidden || n.result == ActionOutOfOrder
				r.Verdict, r.Hint, r.WBTIDs = VerdictMiss, n.hint, lessonsFor(s.pack, s.scenario, blocked)
			}
		}
		rec.Turns = append(rec.Turns, r)
	}
	add := func(item RubricItem) {
		if item.Score >= rubricHitScore {
			rec.Hits = append(rec.Hits, item)
			return
		}
		if item.WBTIDs == nil {
			item.WBTIDs = lessons
		}
		rec.Misses = append(rec.Misses, item)
	}
	for i, t := range s.scenario.Turns {
		item := RubricItem{Kind: ItemStep, ID: t.ID, Label: t.Hint.In(s.Language)}
		switch log := s.turns[i]; {
		case log.completed && log.misses == 0:
			item.Score = 100
		case log.completed:
			item.Score = 50
		}
		add(item)
	}
	for _, c := range card.Criteria {
		add(RubricItem{Kind: ItemCriterion, ID: c.ID, Label: c.Label, Score: c.Score})
	}
	for _, v := range card.Violations {
		a, _ := find(s.pack.Actions, func(a CRMAction) bool { return a.Code == v.Code })
		add(RubricItem{Kind: ItemAction, ID: v.Code, Label: a.Label.In(s.Language), WBTIDs: lessonsFor(s.pack, s.scenario, true)})
	}

	own := func(id string) bool { return e.recordings[id].learnerID == s.LearnerID }
	count := 0
	for _, r := range e.recordings {
		if r.learnerID == s.LearnerID {
			count++
		}
	}
	drop := -1
	switch {
	case count >= maxRecordingsPerLearner:
		drop = slices.IndexFunc(e.recordingOrder, own)
	case len(e.recordings) >= maxRecordings:
		drop = 0
	}
	if drop >= 0 {
		delete(e.recordings, e.recordingOrder[drop])
		e.recordingOrder = slices.Delete(e.recordingOrder, drop, drop+1)
	}
	e.recordings[rec.ID] = rec
	e.recordingOrder = append(e.recordingOrder, rec.ID)
	return rec
}

// Recordings lists the recorded calls of a learner, newest first. An empty
// pack id lists those of every pack.
func (e *Engine) Recordings(learnerID, packID string) ([]RecordingInfo, error) {
	if err := checkLearner(learnerID); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []RecordingInfo{}
	for _, id := range slices.Backward(e.recordingOrder) {
		if r := e.recordings[id]; r.learnerID == learnerID && (packID == "" || r.PackID == packID) {
			out = append(out, r.RecordingInfo)
		}
	}
	return out, nil
}

// GetRecording returns a recorded call. Its id is random, only the learner
// gets to know it, and it works as the key.
func (e *Engine) GetRecording(id string) (Recording, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.recordings[id]
	if !ok {
		return Recording{}, fmt.Errorf("%w: recording %q", ErrNotFound, id)
	}
	return r.clone(), nil
}

// MissionReason is why a mission was assigned.
type MissionReason string

// Mission reasons.
const (
	ReasonForbiddenAction MissionReason = "forbidden_action"
	ReasonOutOfOrder      MissionReason = "out_of_order"
	ReasonMissedRubric    MissionReason = "missed_rubric"
	ReasonLowPatience     MissionReason = "low_patience"
	ReasonDeadAir         MissionReason = "dead_air"
	ReasonTimeOverrun     MissionReason = "time_overrun"
)

// MissionPriority orders missions.
type MissionPriority string

// Priorities, most urgent first.
const (
	PriorityHigh   MissionPriority = "high"
	PriorityMedium MissionPriority = "medium"
	PriorityLow    MissionPriority = "low"
)

func (p MissionPriority) rank() int {
	return slices.Index([]MissionPriority{PriorityHigh, PriorityMedium, PriorityLow}, p)
}

// MissionStatus is the state of a mission.
type MissionStatus string

// Mission states.
const (
	MissionOpen      MissionStatus = "open"
	MissionCompleted MissionStatus = "completed"
)

// MissionEvidence says what completed a mission.
type MissionEvidence string

// Evidence. A mission is done when its lesson or call was passed, or when
// the learner says so; the difference stays visible.
const (
	EvidencePassed MissionEvidence = "passed"
	EvidenceSelf   MissionEvidence = "self_reported"
)

// AssignedMission is a targeted exercise a call has led to: the lesson
// WBTID when it is set, else the call ScenarioID once more.
type AssignedMission struct {
	ID          string          `json:"id"`
	PackID      string          `json:"pack_id"`
	RecordingID string          `json:"recording_id"` // the latest call that led to it
	Reason      MissionReason   `json:"reason"`
	Priority    MissionPriority `json:"priority"`
	Details     []string        `json:"details"` // the missed items
	ScenarioID  string          `json:"scenario_id"`
	WBTID       string          `json:"wbt_id,omitempty"`
	Status      MissionStatus   `json:"status"`
	Evidence    MissionEvidence `json:"evidence,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`

	learnerID string
}

func (m *AssignedMission) view() AssignedMission {
	v := *m
	v.Details = slices.Clone(m.Details)
	if m.CompletedAt != nil {
		t := *m.CompletedAt
		v.CompletedAt = &t
	}
	return v
}

func (m *AssignedMission) of(key learnerKey) bool {
	return m.learnerID == key.learnerID && m.PackID == key.packID
}

func (m *AssignedMission) complete(evidence MissionEvidence, now time.Time) {
	m.Status, m.Evidence, m.CompletedAt = MissionCompleted, evidence, &now
}

// assignMissions turns what went wrong in a call into missions. A mission
// that is still open is not assigned twice; it points at the new call.
func (e *Engine) assignMissions(s *session, rec *Recording) []AssignedMission {
	out := []AssignedMission{}
	assign := func(reason MissionReason, priority MissionPriority, wbtID string, details []string) {
		i := slices.IndexFunc(e.missions, func(m *AssignedMission) bool {
			return m.of(learnerKey{s.LearnerID, s.PackID}) && m.Status == MissionOpen && m.Reason == reason &&
				m.ScenarioID == s.ScenarioID && m.WBTID == wbtID
		})
		if i >= 0 {
			m := e.missions[i]
			m.RecordingID, m.Details = rec.ID, details
			out = append(out, m.view())
			return
		}
		m := &AssignedMission{ID: "msn_" + rand.Text(), learnerID: s.LearnerID, PackID: s.PackID, RecordingID: rec.ID, Reason: reason,
			Priority: priority, Details: details, ScenarioID: s.ScenarioID, WBTID: wbtID, Status: MissionOpen, CreatedAt: rec.FinishedAt}
		if len(e.missions) >= maxMissions {
			e.missions = slices.Delete(e.missions, 0, 1)
		}
		e.missions = append(e.missions, m)
		out = append(out, m.view())
	}
	first := func(ids []string) string {
		if len(ids) == 0 {
			return ""
		}
		return ids[0]
	}

	blocked := map[ActionResult][]string{}
	for _, v := range s.Scorecard.Violations {
		a, _ := find(s.pack.Actions, func(a CRMAction) bool { return a.Code == v.Code })
		if label := a.Label.In(s.Language); !slices.Contains(blocked[v.Result], label) {
			blocked[v.Result] = append(blocked[v.Result], label)
		}
	}
	compliance := first(lessonsFor(s.pack, s.scenario, true))
	if d := blocked[ActionForbidden]; d != nil {
		assign(ReasonForbiddenAction, PriorityHigh, compliance, d)
	}
	if d := blocked[ActionOutOfOrder]; d != nil {
		assign(ReasonOutOfOrder, PriorityHigh, compliance, d)
	}
	var missed []string
	for _, item := range rec.Misses {
		if item.Kind == ItemStep {
			missed = append(missed, item.Label)
		}
	}
	if missed != nil {
		priority := PriorityMedium
		if !s.Scorecard.Passed {
			priority = PriorityHigh
		}
		assign(ReasonMissedRubric, priority, first(rec.Misses[0].WBTIDs), missed)
	}
	switch {
	case s.EndReason == EndSilence: // instead of low patience: the same call once more
		assign(ReasonDeadAir, PriorityHigh, "", []string{silenceCoaching.In(s.Language)})
	case s.EndReason == EndCallerHungUp || 100*s.Patience < lowPatiencePercent*s.profile.StartPatience:
		assign(ReasonLowPatience, PriorityMedium, "", []string{fmt.Sprintf("%d %%", s.Patience)})
	}
	if over := rec.ActiveSeconds - s.TargetSeconds; over > 0 {
		assign(ReasonTimeOverrun, PriorityLow, "", []string{fmt.Sprintf("+%d s", over)})
	}
	return out
}

// modulePassed completes the missions a passed lesson settles and takes an
// agent out of training. The caller holds the lock.
func (e *Engine) modulePassed(key learnerKey, wbtID string) {
	now := e.clock.Now()
	for _, m := range e.missions {
		if m.of(key) && m.Status == MissionOpen && m.WBTID == wbtID {
			m.complete(EvidencePassed, now)
		}
	}
	e.trained(key, wbtID, now)
}

// callPassed completes the missions that ask for a call to be repeated.
// It runs before the missions of the same call are assigned.
func (e *Engine) callPassed(key learnerKey, scenarioID string) {
	now := e.clock.Now()
	for _, m := range e.missions {
		if m.of(key) && m.Status == MissionOpen && m.WBTID == "" && m.ScenarioID == scenarioID {
			m.complete(EvidencePassed, now)
		}
	}
}

// Missions lists the missions of a learner: open ones first, by priority
// and then in the order they were assigned; after them the completed ones,
// the latest first.
func (e *Engine) Missions(learnerID, packID string) ([]AssignedMission, error) {
	if err := checkLearner(learnerID); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.missionsOf(learnerID, packID), nil
}

func (e *Engine) missionsOf(learnerID, packID string) []AssignedMission {
	out := []AssignedMission{}
	for _, m := range e.missions {
		if m.learnerID == learnerID && (packID == "" || m.PackID == packID) {
			out = append(out, m.view())
		}
	}
	slices.SortStableFunc(out, func(a, b AssignedMission) int {
		if a.Status != b.Status {
			return cmp.Compare(b.Status, a.Status) // "open" before "completed"
		}
		if a.Status == MissionCompleted {
			return b.CompletedAt.Compare(*a.CompletedAt)
		}
		return cmp.Compare(a.Priority.rank(), b.Priority.rank())
	})
	return out
}

// CompleteMission lets the learner mark an open mission as done. Passing
// the lesson or the call does it without asking.
func (e *Engine) CompleteMission(learnerID, missionID string) (AssignedMission, error) {
	if err := checkLearner(learnerID); err != nil {
		return AssignedMission{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	i := slices.IndexFunc(e.missions, func(m *AssignedMission) bool { return m.ID == missionID && m.learnerID == learnerID })
	if i < 0 {
		return AssignedMission{}, fmt.Errorf("%w: mission %q", ErrNotFound, missionID)
	}
	m := e.missions[i]
	if m.Status == MissionOpen {
		m.complete(EvidenceSelf, e.clock.Now())
	}
	return m.view(), nil
}
