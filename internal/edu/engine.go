package edu

import (
	"crypto/rand"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxSessions   = 10000
	maxReplyChars = 2000

	// repeatXPPercent is what passing a scenario again earns.
	repeatXPPercent = 10
	// streakXPPercent is the bonus per passed call in a row after the
	// first, up to maxStreakXPPercent.
	streakXPPercent    = 10
	maxStreakXPPercent = 50
	// outOfOrderPenalty is what a blocked action costs in compliance.
	outOfOrderPenalty = 25

	// One level of a difficulty override changes the patience a wrong step
	// costs and the target time by these shares.
	difficultyPatiencePercent = 30
	difficultyTargetPercent   = 10
	minTargetSeconds          = 30
)

// learnerIDRE allows pseudonyms and keeps names and e-mail addresses with
// spaces, dots or @ out of the learning records.
var learnerIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// Clock tells the time. Tests inject one they can move.
type Clock interface{ Now() time.Time }

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// StepRef points at a step of a quest.
type StepRef struct {
	QuestID string `json:"quest_id"`
	StepID  string `json:"step_id"`
}

// ProgressDelta is what one passed quiz or call changed.
type ProgressDelta struct {
	XPAwarded             int       `json:"xp_awarded"`
	CompletedSteps        []StepRef `json:"completed_steps"`
	CompletedQuests       []string  `json:"completed_quests"`
	UnlockedBossScenarios []string  `json:"unlocked_boss_scenarios"`
}

// TurnResult is the answer to one step of the learner.
type TurnResult struct {
	Session       PracticeSession `json:"session"`
	CallerReply   string          `json:"caller_reply"`
	TurnCompleted bool            `json:"turn_completed"`
	ActionResult  ActionResult    `json:"action_result,omitempty"`
	Hint          string          `json:"hint,omitempty"` // after a wrong step
}

// AnswerResult is the grade of one quiz answer.
type AnswerResult struct {
	QuestionID   string `json:"question_id"`
	Answer       int    `json:"answer"`
	CorrectIndex int    `json:"correct_index"`
	Correct      bool   `json:"correct"`
	Explanation  string `json:"explanation"`
}

// QuizResult is the grade of a quiz.
type QuizResult struct {
	WBTID        string         `json:"wbt_id"`
	ScorePercent int            `json:"score_percent"`
	PassPercent  int            `json:"pass_percent"`
	Passed       bool           `json:"passed"`
	Answers      []AnswerResult `json:"answers"`
	Delta        ProgressDelta  `json:"delta"`
}

// FinishResult is the outcome of a finished call.
type FinishResult struct {
	Session   PracticeSession `json:"session"`
	Scorecard Scorecard       `json:"scorecard"`
	Delta     ProgressDelta   `json:"delta"`
	Progress  LearnerProgress `json:"progress"`
	// Missions are what the call has assigned; empty after a clean call.
	Missions []AssignedMission `json:"missions"`
}

// turnLog is how the learner did in one turn.
type turnLog struct {
	misses    int
	completed bool
	worded    bool
}

// session is a PracticeSession with the state of the engine.
type session struct {
	PracticeSession
	pack     *Pack // snapshot of the start, read-only
	scenario Scenario
	profile  TemperProfile

	active       time.Duration
	learning     time.Duration
	activeSince  time.Time // zero while the call timer stands still
	pausedAt     time.Time
	pausePassed  bool // the module of the current pause was passed
	turns        []turnLog
	accepted     map[string]bool // action codes done
	hasViolation bool
	silence      silence

	notes      map[int]turnNote // by the index of the agent's line
	sandboxGen int              // resets of the sandbox when the call began
}

// turnNote is how the engine judged one line of the agent.
type turnNote struct {
	stepID    string
	completed bool
	result    ActionResult
	hint      string
}

func (s *session) activeTime(now time.Time) time.Duration {
	if s.activeSince.IsZero() {
		return s.active
	}
	return s.active + max(0, now.Sub(s.activeSince))
}

func (s *session) stopTimer(now time.Time) {
	s.active = s.activeTime(now)
	s.activeSince = time.Time{}
}

func (s *session) say(speaker Speaker, text, action string, now time.Time) {
	s.Transcript = append(s.Transcript, TranscriptEntry{Speaker: speaker, Text: text, ActionCode: action,
		AtSecond: int(s.activeTime(now) / time.Second)})
}

func (s *session) view(now time.Time) PracticeSession {
	v := s.PracticeSession
	v.ActiveSeconds = int(s.activeTime(now) / time.Second)
	learning := s.learning
	if s.State == StatePausedLearning {
		learning += max(0, now.Sub(s.pausedAt))
	}
	v.LearningSeconds = int(learning / time.Second)
	v.NextSilenceAt = s.nextSilenceAt()
	v.Transcript = slices.Clone(s.Transcript)
	v.Actions = append([]ActionRecord{}, s.Actions...)
	if s.HintCard != nil {
		h := *s.HintCard
		v.HintCard = &h
	}
	if s.FinishedAt != nil {
		t := *s.FinishedAt
		v.FinishedAt = &t
	}
	if s.Scorecard != nil {
		c := s.Scorecard.clone()
		v.Scorecard = &c
	}
	return v
}

func (c Scorecard) clone() Scorecard {
	c.Criteria = append([]CriterionScore{}, c.Criteria...)
	c.Violations = append([]ActionRecord{}, c.Violations...)
	c.Coaching = append([]string{}, c.Coaching...)
	return c
}

// learnerKey separates the progress of a learner by pack.
type learnerKey struct{ learnerID, packID string }

// progress is what is stored of a learner; mastery and unlocks are derived
// from the current pack, so they follow an edit of a quest.
type progress struct {
	xp, streak, bestStreak int
	finished, passed       int
	wbts                   map[string]bool
	scenarios              map[string]bool
	best                   map[string]int
	steps                  map[string]map[string]bool // quest -> step
	quests                 map[string]bool
}

func newProgress() *progress {
	return &progress{wbts: map[string]bool{}, scenarios: map[string]bool{}, best: map[string]int{},
		steps: map[string]map[string]bool{}, quests: map[string]bool{}}
}

func (p *progress) mastery(q Quest) int {
	sum := 0
	for _, s := range q.Steps {
		if p.steps[q.ID][s.ID] {
			sum += s.MasteryWeight
		}
	}
	return sum
}

func (p *progress) bossOpen(q Quest) bool {
	for _, id := range q.BossUnlock.RequiredStepIDs {
		if !p.steps[q.ID][id] {
			return false
		}
	}
	return p.mastery(q) >= q.BossUnlock.MinMastery
}

// openBosses returns the boss scenarios the learner may take, in pack order.
func (p *progress) openBosses(pack *Pack) []string {
	out := []string{}
	for _, q := range pack.Quests {
		if !p.bossOpen(q) {
			continue
		}
		for _, s := range q.Steps {
			if s.Kind == StepBossCall && !slices.Contains(out, s.ScenarioID) {
				out = append(out, s.ScenarioID)
			}
		}
	}
	return out
}

// complete marks the quest steps that done accepts, adds up the XP of
// quests that are now complete and reports what changed.
func (p *progress) complete(pack *Pack, xp int, done func(QuestStep) bool) ProgressDelta {
	before := p.openBosses(pack)
	d := ProgressDelta{XPAwarded: xp, CompletedSteps: []StepRef{}, CompletedQuests: []string{}, UnlockedBossScenarios: []string{}}
	for _, q := range pack.Quests {
		bossOpen := p.bossOpen(q) // as it was when the call started
		for _, s := range q.Steps {
			if p.steps[q.ID][s.ID] || !done(s) || (s.Kind == StepBossCall && !bossOpen) {
				continue
			}
			if p.steps[q.ID] == nil {
				p.steps[q.ID] = map[string]bool{}
			}
			p.steps[q.ID][s.ID] = true
			d.CompletedSteps = append(d.CompletedSteps, StepRef{QuestID: q.ID, StepID: s.ID})
		}
		if !p.quests[q.ID] && !slices.ContainsFunc(q.Steps, func(s QuestStep) bool { return !p.steps[q.ID][s.ID] }) {
			p.quests[q.ID] = true
			d.CompletedQuests = append(d.CompletedQuests, q.ID)
			d.XPAwarded += q.XPReward
		}
	}
	for _, id := range p.openBosses(pack) {
		if !slices.Contains(before, id) {
			d.UnlockedBossScenarios = append(d.UnlockedBossScenarios, id)
		}
	}
	p.xp += d.XPAwarded
	return d
}

func sortedKeys[V any](m map[string]V) []string {
	return append([]string{}, slices.Sorted(maps.Keys(m))...)
}

func (p *progress) view(learnerID string, pack *Pack) LearnerProgress {
	v := LearnerProgress{LearnerID: learnerID, PackID: pack.ID, XP: p.xp, Streak: p.streak, BestStreak: p.bestStreak,
		SessionsFinished: p.finished, SessionsPassed: p.passed,
		PassedWBTs: sortedKeys(p.wbts), PassedScenarios: sortedKeys(p.scenarios), BestScores: maps.Clone(p.best),
		CompletedSteps: map[string][]string{}, CompletedQuests: sortedKeys(p.quests),
		Mastery: map[string]int{}, UnlockedBossScenarios: p.openBosses(pack)}
	for _, q := range pack.Quests {
		v.Mastery[q.ID] = p.mastery(q)
		v.CompletedSteps[q.ID] = sortedKeys(p.steps[q.ID])
	}
	return v
}

// Engine runs practice calls and keeps the progress of the learners. The
// scripted caller is deterministic: the same steps always give the same
// call and the same score. It is safe for concurrent use.
type Engine struct {
	store *Store
	clock Clock

	mu       sync.Mutex
	sessions map[string]*session
	order    []string // session ids, oldest first
	progress map[learnerKey]*progress

	sandboxes      map[string]*sandbox
	sandboxOrder   []string
	recordings     map[string]*Recording
	recordingOrder []string
	missions       []*AssignedMission // oldest first
	aptitude       map[string]map[string]aptitudeAnswer
	campaigns      []Campaign
	desks          map[learnerKey]*desk
	aliasKey       []byte // makes the names on the board; new on every start
}

// NewEngine returns an engine on a store. A nil clock is the wall clock.
func NewEngine(store *Store, clock Clock) *Engine {
	if clock == nil {
		clock = systemClock{}
	}
	e := &Engine{store: store, clock: clock, sessions: map[string]*session{}, progress: map[learnerKey]*progress{},
		sandboxes: map[string]*sandbox{}, recordings: map[string]*Recording{}, aptitude: map[string]map[string]aptitudeAnswer{},
		desks: map[learnerKey]*desk{}, aliasKey: []byte(rand.Text())}
	e.seedCampaigns()
	return e
}

func find[T any](items []T, match func(T) bool) (T, bool) {
	if i := slices.IndexFunc(items, match); i >= 0 {
		return items[i], true
	}
	var zero T
	return zero, false
}

func checkLearner(id string) error {
	if !learnerIDRE.MatchString(id) {
		return fmt.Errorf("%w: learner id must be a pseudonym of 1 to 64 letters, digits, - or _", ErrInvalid)
	}
	return nil
}

// StartOptions change how a scenario is played. An empty value keeps what
// the scenario and its persona say.
type StartOptions struct {
	Temper   Temper
	Language Language
	// Difficulty makes the caller more or less patient and the target time
	// shorter or longer; script, rubric and XP stay the same. Boss calls are
	// the graded finals: they take no override, and no other call becomes one.
	Difficulty Difficulty
	// SandboxID plays the call on the copy of the learner's sandbox.
	SandboxID string
	// Mode says how the learner answers; empty is ModeText.
	Mode CallMode
}

// StartSession starts a practice call. Temper and language are optional:
// empty values take those of the persona. A boss call returns ErrLocked
// until the learner has unlocked it.
func (e *Engine) StartSession(learnerID, packID, scenarioID string, temperOverride Temper, langOverride Language) (PracticeSession, error) {
	return e.StartSessionWith(learnerID, packID, scenarioID, StartOptions{Temper: temperOverride, Language: langOverride})
}

// withDifficulty returns scenario and temper profile adjusted to a level.
func withDifficulty(scn Scenario, profile TemperProfile, want Difficulty) (Scenario, TemperProfile, error) {
	if want == "" || want == scn.Difficulty {
		return scn, profile, nil
	}
	levels := []Difficulty{DifficultyBeginner, DifficultyIntermediate, DifficultyAdvanced}
	from, to := slices.Index(levels, scn.Difficulty), slices.Index(levels, want)
	if from < 0 {
		return scn, profile, fmt.Errorf("%w: a boss call has a fixed difficulty", ErrInvalid)
	}
	if to < 0 {
		return scn, profile, fmt.Errorf("%w: difficulty must be beginner, intermediate or advanced, not %q", ErrInvalid, want)
	}
	shift := to - from
	scn.Difficulty = want
	scn.TargetSeconds = max(minTargetSeconds, scn.TargetSeconds*(100-shift*difficultyTargetPercent)/100)
	profile.PatienceLoss = min(100, max(1, profile.PatienceLoss*(100+shift*difficultyPatiencePercent)/100))
	return scn, profile, nil
}

// StartSessionWith is StartSession with every option.
func (e *Engine) StartSessionWith(learnerID, packID, scenarioID string, opts StartOptions) (PracticeSession, error) {
	if err := checkLearner(learnerID); err != nil {
		return PracticeSession{}, err
	}
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return PracticeSession{}, err
	}
	mode := opts.Mode
	if mode == "" {
		mode = ModeText
	}
	if !validEnum(mode) {
		return PracticeSession{}, fmt.Errorf("%w: mode must be text or live, not %q", ErrInvalid, mode)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	var box *sandbox
	if opts.SandboxID != "" {
		if box, err = e.sandboxFor(opts.SandboxID, learnerID, packID); err != nil {
			return PracticeSession{}, err
		}
		pack = box.pack
	}
	scn, ok := find(pack.Scenarios, func(s Scenario) bool { return s.ID == scenarioID })
	if !ok {
		return PracticeSession{}, fmt.Errorf("%w: scenario %q", ErrNotFound, scenarioID)
	}
	persona, _ := find(pack.Personas, func(p Persona) bool { return p.ID == scn.PersonaID }) // the store holds valid packs only
	temper, lang := persona.Temper, persona.Language
	if opts.Temper != "" {
		temper = opts.Temper
	}
	if opts.Language != "" {
		lang = opts.Language
	}
	profile, ok := find(pack.TemperProfiles, func(t TemperProfile) bool { return t.Temper == temper })
	if !ok {
		return PracticeSession{}, fmt.Errorf("%w: the pack has no temper %q", ErrInvalid, temper)
	}
	if !slices.Contains(pack.Languages, lang) {
		return PracticeSession{}, fmt.Errorf("%w: the pack has no language %q", ErrInvalid, lang)
	}
	if scn, profile, err = withDifficulty(scn, profile, opts.Difficulty); err != nil {
		return PracticeSession{}, err
	}
	if scn.Difficulty == DifficultyBoss && !slices.Contains(e.learner(learnerID, packID).openBosses(pack), scn.ID) {
		return PracticeSession{}, fmt.Errorf("%w: boss call %q opens when its quest is mastered", ErrLocked, scn.ID)
	}
	if err := e.makeRoom(); err != nil {
		return PracticeSession{}, err
	}
	now := e.clock.Now()
	s := &session{
		PracticeSession: PracticeSession{ID: "eds_" + rand.Text(), LearnerID: learnerID, PackID: pack.ID, PackVersion: pack.Version,
			ScenarioID: scn.ID, State: StateActive, Language: lang, Temper: temper, Difficulty: scn.Difficulty, Patience: profile.StartPatience,
			TurnsTotal: len(scn.Turns), TargetSeconds: scn.TargetSeconds, StartedAt: now, SandboxID: opts.SandboxID, Mode: mode},
		pack: pack, scenario: scn, profile: profile, activeSince: now,
		turns: make([]turnLog, len(scn.Turns)), accepted: map[string]bool{}, notes: map[int]turnNote{},
	}
	if box != nil {
		s.sandboxGen = box.ResetCount
		box.State.Calls++
	}
	s.say(SpeakerCaller, profile.OpeningLine.In(lang)+" "+scn.Opening.In(lang), "", now)
	e.sessions[s.ID] = s
	e.order = append(e.order, s.ID)
	e.deskCall(s, true)
	return s.view(now), nil
}

// makeRoom forgets the oldest finished call when the memory limit is
// reached. A running call is never dropped.
func (e *Engine) makeRoom() error {
	if len(e.sessions) < maxSessions {
		return nil
	}
	i := slices.IndexFunc(e.order, func(id string) bool { return e.sessions[id].State == StateFinished })
	if i < 0 {
		return fmt.Errorf("%w: %d practice calls are running, the maximum", ErrConflict, maxSessions)
	}
	delete(e.sessions, e.order[i])
	e.order = slices.Delete(e.order, i, i+1)
	return nil
}

// learner returns the stored progress, or an empty one that is not stored.
func (e *Engine) learner(learnerID, packID string) *progress {
	if p, ok := e.progress[learnerKey{learnerID, packID}]; ok {
		return p
	}
	return newProgress()
}

// record returns the progress to write to.
func (e *Engine) record(learnerID, packID string) *progress {
	p := e.learner(learnerID, packID)
	e.progress[learnerKey{learnerID, packID}] = p
	return p
}

// session finds a call and checks that it is in the wanted state.
func (e *Engine) session(id string, want SessionState) (*session, error) {
	s, ok := e.sessions[id]
	if !ok {
		return nil, fmt.Errorf("%w: session %q", ErrNotFound, id)
	}
	if s.State != want {
		return nil, fmt.Errorf("%w: session is %s, not %s", ErrConflict, s.State, want)
	}
	return s, nil
}

// GetSession returns a call with its timers up to now.
func (e *Engine) GetSession(sessionID string) (PracticeSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.sessions[sessionID]
	if !ok {
		return PracticeSession{}, fmt.Errorf("%w: session %q", ErrNotFound, sessionID)
	}
	return s.view(e.clock.Now()), nil
}

// Progress returns what a learner has reached in a pack. A learner without
// a finished call or quiz has empty progress, not an error.
func (e *Engine) Progress(learnerID, packID string) (LearnerProgress, error) {
	if err := checkLearner(learnerID); err != nil {
		return LearnerProgress{}, err
	}
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return LearnerProgress{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.learner(learnerID, packID).view(learnerID, pack), nil
}

// normalize makes reply and keywords comparable: lower case, straight
// apostrophes, single spaces.
func normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.ReplaceAll(s, "’", "'"))), " ")
}

func mentions(reply string, stems []string) bool {
	reply = normalize(reply)
	return slices.ContainsFunc(stems, func(k string) bool { return strings.Contains(reply, normalize(k)) })
}

// SendTurn takes what the agent says, does, or both, and returns the answer
// of the caller. The expected action completes a turn; an action done early
// in the call counts for a later turn. A turn without an expected action is
// completed by its wording. A wrong step costs patience and repeats the
// turn; at patience 0 the caller hangs up.
func (e *Engine) SendTurn(sessionID, agentReply, actionCode string) (TurnResult, error) {
	return e.SendTurnIn(sessionID, agentReply, actionCode, "")
}

// SendTurnIn is SendTurn with the mode the step was made in. A call with one
// spoken step counts as live; an empty mode changes nothing.
func (e *Engine) SendTurnIn(sessionID, agentReply, actionCode string, mode CallMode) (TurnResult, error) {
	if mode != "" && !validEnum(mode) {
		return TurnResult{}, fmt.Errorf("%w: mode must be text or live, not %q", ErrInvalid, mode)
	}
	agentReply, actionCode = strings.TrimSpace(agentReply), strings.TrimSpace(actionCode)
	switch {
	case agentReply == "" && actionCode == "":
		return TurnResult{}, fmt.Errorf("%w: say something or take an action", ErrInvalid)
	case utf8.RuneCountInString(agentReply) > maxReplyChars:
		return TurnResult{}, fmt.Errorf("%w: reply is longer than %d characters", ErrInvalid, maxReplyChars)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StateActive)
	if err != nil {
		return TurnResult{}, err
	}
	if s.CallEnded {
		return TurnResult{}, fmt.Errorf("%w: the call has ended, finish the session", ErrConflict)
	}
	turn, log := s.scenario.Turns[s.TurnIndex], &s.turns[s.TurnIndex]
	var result ActionResult
	if actionCode != "" {
		if result, err = s.act(actionCode, turn.ID); err != nil {
			return TurnResult{}, err
		}
	}
	now := e.clock.Now()
	s.endBreak(now)
	s.heard(now)
	if mode == ModeLive {
		s.Mode = ModeLive
	}
	if b, ok := e.sandboxes[s.SandboxID]; ok && result == ActionAccepted {
		b.record(s, actionCode, now)
	}
	line := len(s.Transcript)
	s.say(SpeakerAgent, agentReply, actionCode, now)

	worded := mentions(agentReply, turn.Keywords.In(s.Language))
	log.worded = log.worded || worded
	completed := worded
	if turn.ExpectedAction != "" {
		completed = s.accepted[turn.ExpectedAction]
	}
	if result == ActionForbidden || result == ActionOutOfOrder {
		completed = false
	}

	out := TurnResult{TurnCompleted: completed, ActionResult: result}
	switch {
	case completed:
		log.completed = true
		s.Patience = min(100, s.Patience+s.profile.PatienceRecovery)
		out.CallerReply = turn.CallerOnSuccess.In(s.Language)
		s.TurnIndex++
	default:
		log.misses++
		s.Patience = max(0, s.Patience-s.profile.PatienceLoss)
		reply := turn.CallerOnMiss
		if result == ActionForbidden {
			reply = s.scenario.ViolationReply
		}
		out.CallerReply = s.profile.IrritationLine.In(s.Language) + " " + reply.In(s.Language)
		out.Hint = turn.Hint.In(s.Language)
	}
	s.notes[line] = turnNote{stepID: turn.ID, completed: completed, result: result, hint: out.Hint}
	s.say(SpeakerCaller, out.CallerReply, "", now)
	switch {
	case s.TurnIndex == s.TurnsTotal:
		s.endCall(EndResolved, now)
	case s.Patience == 0:
		s.endCall(EndCallerHungUp, now)
	}
	out.Session = s.view(now)
	return out, nil
}

// TakeBreak stops the call timer, or lets it run again. The desk uses it
// while an aptitude question is open, so that the question can never cost
// points in the call. The next step ends a break by itself.
func (e *Engine) TakeBreak(sessionID string, on bool) (PracticeSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StateActive)
	if err != nil {
		return PracticeSession{}, err
	}
	now := e.clock.Now()
	switch {
	case s.CallEnded:
		// The timer stands still already.
	case on:
		s.stopTimer(now)
		s.OnBreak = true
	default:
		s.endBreak(now)
	}
	return s.view(now), nil
}

func (s *session) endBreak(now time.Time) {
	if s.OnBreak {
		s.OnBreak, s.activeSince = false, now
		s.heard(now)
	}
}

func (s *session) endCall(reason EndReason, now time.Time) {
	s.CallEnded, s.EndReason = true, reason
	s.stopTimer(now)
}

// act runs an action in the simulated CRM. A forbidden or out-of-order
// action is recorded and blocked.
func (s *session) act(code, turnID string) (ActionResult, error) {
	a, ok := find(s.pack.Actions, func(a CRMAction) bool { return a.Code == code })
	if !ok {
		return "", fmt.Errorf("%w: action %q is not in the pack", ErrInvalid, code)
	}
	result := ActionAccepted
	switch {
	case slices.Contains(s.scenario.ForbiddenActions, code):
		result = ActionForbidden
		s.hasViolation = true
	case slices.ContainsFunc(a.RequiresActions, func(r string) bool { return !s.accepted[r] }):
		result = ActionOutOfOrder
	default:
		s.accepted[code] = true
	}
	s.Actions = append(s.Actions, ActionRecord{Code: code, TurnID: turnID, Result: result})
	return result, nil
}

func (p *Pack) module(id string) (WBTModule, error) {
	m, ok := find(p.WBTModules, func(m WBTModule) bool { return m.ID == id })
	if !ok {
		return WBTModule{}, fmt.Errorf("%w: WBT module %q", ErrNotFound, id)
	}
	return m, nil
}

// PauseForLearning puts the caller on hold and opens a module of the pack.
// The call timer stands still until ResumeSession.
func (e *Engine) PauseForLearning(sessionID, wbtID string) (PracticeSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StateActive)
	if err != nil {
		return PracticeSession{}, err
	}
	if s.CallEnded {
		return PracticeSession{}, fmt.Errorf("%w: the call has ended, finish the session", ErrConflict)
	}
	if _, err := s.pack.module(wbtID); err != nil {
		return PracticeSession{}, err
	}
	now := e.clock.Now()
	s.stopTimer(now)
	s.OnBreak = false
	s.State, s.PausedWBTID, s.pausedAt, s.pausePassed = StatePausedLearning, wbtID, now, false
	return s.view(now), nil
}

// SubmitWBTQuiz grades the quiz of the module the call is paused for.
// answers holds one zero-based option per question. A failed quiz can be
// repeated; the first pass of a module earns its XP.
func (e *Engine) SubmitWBTQuiz(sessionID, wbtID string, answers []int) (QuizResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StatePausedLearning)
	if err != nil {
		return QuizResult{}, err
	}
	if wbtID != s.PausedWBTID {
		return QuizResult{}, fmt.Errorf("%w: the call is paused for module %q", ErrConflict, s.PausedWBTID)
	}
	m, err := s.pack.module(wbtID)
	if err != nil {
		return QuizResult{}, err
	}
	res, err := grade(m, answers, s.Language)
	if err != nil {
		return QuizResult{}, err
	}
	if res.Passed {
		s.pausePassed = true
		res.Delta = e.passModule(s.LearnerID, s.pack, m)
	}
	return res, nil
}

// SubmitStandaloneWBT grades the quiz of a module taken outside a call. It
// counts exactly like a quiz in a paused call: the first pass earns the XP
// of the module and completes its quest steps. Explanations come in the
// default language of the pack.
func (e *Engine) SubmitStandaloneWBT(learnerID, packID, wbtID string, answers []int) (QuizResult, error) {
	if err := checkLearner(learnerID); err != nil {
		return QuizResult{}, err
	}
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return QuizResult{}, err
	}
	m, err := pack.module(wbtID)
	if err != nil {
		return QuizResult{}, err
	}
	res, err := grade(m, answers, pack.DefaultLanguage)
	if err != nil {
		return QuizResult{}, err
	}
	if res.Passed {
		e.mu.Lock()
		defer e.mu.Unlock()
		res.Delta = e.passModule(learnerID, pack, m)
	}
	return res, nil
}

// passModule records a passed module; only the first pass earns its XP.
func (e *Engine) passModule(learnerID string, pack *Pack, m WBTModule) ProgressDelta {
	p := e.record(learnerID, pack.ID)
	xp := m.XPReward
	if p.wbts[m.ID] {
		xp = 0
	}
	p.wbts[m.ID] = true
	e.modulePassed(learnerKey{learnerID, pack.ID}, m.ID)
	return p.complete(pack, xp, func(q QuestStep) bool { return q.Kind == StepWBT && q.WBTID == m.ID })
}

func grade(m WBTModule, answers []int, lang Language) (QuizResult, error) {
	if len(answers) != len(m.Quiz) {
		return QuizResult{}, fmt.Errorf("%w: %d answers for %d questions", ErrInvalid, len(answers), len(m.Quiz))
	}
	res := QuizResult{WBTID: m.ID, PassPercent: m.PassPercent,
		Delta: ProgressDelta{CompletedSteps: []StepRef{}, CompletedQuests: []string{}, UnlockedBossScenarios: []string{}}}
	right := 0
	for i, q := range m.Quiz {
		a := answers[i]
		if a < 0 || a >= len(q.Options) {
			return QuizResult{}, fmt.Errorf("%w: answer %d is not an option of question %q", ErrInvalid, a, q.ID)
		}
		if a == q.CorrectIndex {
			right++
		}
		res.Answers = append(res.Answers, AnswerResult{QuestionID: q.ID, Answer: a, CorrectIndex: q.CorrectIndex,
			Correct: a == q.CorrectIndex, Explanation: q.Explanation.In(lang)})
	}
	res.ScorePercent = 100 * right / len(m.Quiz)
	res.Passed = res.ScorePercent >= m.PassPercent
	return res, nil
}

// ResumeSession takes the caller off hold. The call timer goes on, and when
// the quiz was passed the hint card of the module is on the screen. The
// call is marked as helped; that is information, it does not cost points.
func (e *Engine) ResumeSession(sessionID string) (PracticeSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StatePausedLearning)
	if err != nil {
		return PracticeSession{}, err
	}
	now := e.clock.Now()
	if s.pausePassed {
		m, err := s.pack.module(s.PausedWBTID)
		if err != nil {
			return PracticeSession{}, err
		}
		s.HintCard = &HintCard{WBTID: m.ID, Title: m.Title.In(s.Language), Text: m.HintCard.In(s.Language)}
	}
	s.learning += max(0, now.Sub(s.pausedAt))
	s.State, s.PausedWBTID, s.UsedLearningAid, s.activeSince = StateActive, "", true, now
	s.heard(now)
	return s.view(now), nil
}

// FinishSession ends the call, grades it and updates the progress.
//
// Metrics, 0 to 100 each:
//   - resolution: completed turns of all turns
//   - process: turns with an expected action; 100 when right at once, 50
//     after a wrong step, 0 when missed (without such turns: resolution)
//   - communication: turns with keywords that were well worded (without
//     such turns: resolution)
//   - compliance: 100, minus 25 per out-of-order action, 0 after a
//     forbidden one
//   - efficiency: 100 up to the target time, falling to 0 at twice the
//     target; 0 when the call was not resolved
//
// A call without a completed turn scores 0. A call passes when it is
// resolved, reaches the pass score and has no forbidden action; a forbidden
// action also caps the score below the pass score.
//
// The call is kept as a Recording, and what went wrong becomes missions.
//
// The first pass of a scenario earns its XP, a repeat a tenth of it; a
// streak of passed calls adds up to half on top.
func (e *Engine) FinishSession(sessionID string) (FinishResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StateActive)
	if err != nil {
		return FinishResult{}, err
	}
	now := e.clock.Now()
	s.stopTimer(now)
	s.OnBreak = false
	card := s.score()
	s.State, s.FinishedAt, s.Scorecard = StateFinished, &now, &card

	p := e.record(s.LearnerID, s.PackID)
	p.finished++
	p.best[s.ScenarioID] = max(p.best[s.ScenarioID], card.Score)
	xp := 0
	if card.Passed {
		p.passed++
		p.streak++
		p.bestStreak = max(p.bestStreak, p.streak)
		xp = s.scenario.XPReward
		if p.scenarios[s.ScenarioID] {
			xp = xp * repeatXPPercent / 100
		}
		xp += xp * min((p.streak-1)*streakXPPercent, maxStreakXPPercent) / 100
		p.scenarios[s.ScenarioID] = true
	} else {
		p.streak = 0
	}
	delta := p.complete(s.pack, xp, func(q QuestStep) bool {
		return card.Passed && q.Kind != StepWBT && q.ScenarioID == s.ScenarioID && card.Score >= q.MinScore
	})
	if card.Passed {
		e.callPassed(learnerKey{s.LearnerID, s.PackID}, s.ScenarioID)
	}
	rec := e.keepRecording(s, now)
	assigned := e.assignMissions(s, rec)
	s.RecordingID = rec.ID
	e.deskCall(s, false)
	return FinishResult{Session: s.view(now), Scorecard: card.clone(), Delta: delta, Progress: p.view(s.LearnerID, s.pack),
		Missions: assigned}, nil
}

// share is a percentage that falls back when there is nothing to measure.
func share(points, count, fallback int) int {
	if count == 0 {
		return fallback
	}
	return points / count
}

func (s *session) score() Scorecard {
	rubric, _ := find(s.pack.QARubrics, func(r QARubric) bool { return r.ID == s.scenario.RubricID })
	card := Scorecard{RubricID: rubric.ID, PassScore: rubric.PassScore, Violations: []ActionRecord{}, Coaching: []string{}}

	if s.EndReason == EndSilence {
		card.Coaching = append(card.Coaching, silenceCoaching.In(s.Language))
	}
	var actionTurns, actionPoints, wordTurns, wordPoints int
	for i, t := range s.scenario.Turns {
		log := s.turns[i]
		if !log.completed || log.misses > 0 {
			card.Coaching = append(card.Coaching, t.Hint.In(s.Language))
		}
		if t.ExpectedAction != "" {
			actionTurns++
			switch {
			case log.completed && log.misses == 0:
				actionPoints += 100
			case log.completed:
				actionPoints += 50
			}
		}
		if !t.Keywords.IsZero() {
			wordTurns++
			if log.worded {
				wordPoints += 100
			}
		}
	}
	compliance := 100
	for _, a := range s.Actions {
		switch a.Result {
		case ActionAccepted:
			continue
		case ActionOutOfOrder:
			compliance -= outOfOrderPenalty
		case ActionForbidden:
			compliance = 0
		}
		card.Violations = append(card.Violations, a)
	}
	resolved := s.TurnIndex == s.TurnsTotal
	efficiency := 0
	if resolved {
		over := int(s.active/time.Second) - s.scenario.TargetSeconds
		efficiency = min(100, max(0, 100-100*over/s.scenario.TargetSeconds))
	}
	resolution := 100 * s.TurnIndex / s.TurnsTotal
	metrics := map[Metric]int{
		MetricResolution:    resolution,
		MetricProcess:       share(actionPoints, actionTurns, resolution),
		MetricCommunication: share(wordPoints, wordTurns, resolution),
		MetricCompliance:    max(0, compliance),
		MetricEfficiency:    efficiency,
	}
	if s.TurnIndex == 0 {
		clear(metrics)
	}
	sum := 0
	for _, c := range rubric.Criteria {
		sum += c.Weight * metrics[c.Metric]
		card.Criteria = append(card.Criteria, CriterionScore{ID: c.ID, Label: c.Label.In(s.Language), Metric: c.Metric,
			Weight: c.Weight, Score: metrics[c.Metric]})
	}
	card.Score = (sum + 50) / 100
	if s.hasViolation {
		card.Score = min(card.Score, rubric.PassScore-1)
	}
	card.Passed = resolved && card.Score >= rubric.PassScore
	return card
}
