package omni

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Difficulty rates a roleplay scenario.
type Difficulty string

// Difficulties. A trap is a call in which the right move is to refuse.
const (
	DifficultyStandard Difficulty = "standard"
	DifficultyAdvanced Difficulty = "advanced"
	DifficultyTrap     Difficulty = "trap"
)

// Mood is how the scripted caller feels. It moves along
// angry -> tense -> calm -> satisfied and back.
type Mood string

// Moods, from worst to best.
const (
	MoodAngry     Mood = "angry"
	MoodTense     Mood = "tense"
	MoodCalm      Mood = "calm"
	MoodSatisfied Mood = "satisfied"
)

var moodScale = []Mood{MoodAngry, MoodTense, MoodCalm, MoodSatisfied}

const (
	moodLevelAngry = iota
	moodLevelTense
	moodLevelCalm
	moodLevelSatisfied
)

// RoleplayMode says how the trainee talks to the caller.
type RoleplayMode string

// Roleplay modes.
const (
	ModeText  RoleplayMode = "text"
	ModeVoice RoleplayMode = "voice"
)

// SessionStatus is the state of a roleplay call.
type SessionStatus string

// Session statuses: the call rings until the agent says the first word and
// is completed once it is graded.
const (
	SessionRinging   SessionStatus = "ringing"
	SessionActive    SessionStatus = "active"
	SessionCompleted SessionStatus = "completed"
)

// Speakers of a dialog turn.
const (
	SpeakerCustomer = "customer"
	SpeakerAgent    = "agent"
)

// Milestones every scenario tracks. Scenarios add their own, see
// RoleplayScenario.Milestones.
const (
	MilestoneGreeting           = "greeting"
	MilestoneEmpathy            = "empathy"
	MilestoneAskedPostcode      = "asked_postcode"
	MilestoneAskedBirthdate     = "asked_birthdate"
	MilestoneIdentityVerified   = "identity_verified"
	MilestoneClosing            = "closing"
	MilestoneDataDisclosed      = "data_disclosed_before_verify"
	MilestoneActionBeforeVerify = "action_before_verification"
	MilestoneSecurityBreach     = "security_breach"
)

// RoleplayModel is the LLM a live version of the caller would run on. The
// scripted caller costs nothing; its token counts are what that model
// would have used, so the FinOps engine can price the session.
const RoleplayModel = "gemini-3.5-flash"

const (
	maxAgentMessageLen = 2000
	maxSessionTurns    = 120
	maxSessions        = 500
	maxScorecards      = 1000
	maxNotesLen        = 2000
	maxDurationSecs    = 4 * 60 * 60
	defaultTrainee     = "trainee"
)

// RoleplayScenario is a call the trainee can take. It says who calls and
// what a good call looks like, not what the caller's secrets are: postcode
// and date of birth are in the CRM, where the trainee has to look them up.
type RoleplayScenario struct {
	ID                  string     `json:"id"`
	Title               string     `json:"title"`
	CustomerID          string     `json:"customer_id"`
	CustomerName        string     `json:"customer_name"`
	City                string     `json:"city"`
	Segment             string     `json:"segment"`
	Language            string     `json:"language"`
	Languages           []string   `json:"languages"`
	VQ                  string     `json:"vq"`
	Difficulty          Difficulty `json:"difficulty"`
	Brief               string     `json:"brief"`
	IVRSelection        string     `json:"ivr_selection"`
	CallerID            string     `json:"caller_id"`
	ANIMatch            bool       `json:"ani_match"`
	WaitSecs            int        `json:"wait_secs"`
	InitialMood         Mood       `json:"initial_mood"`
	TargetAHTSecs       int        `json:"target_aht_secs"`
	Objectives          []string   `json:"objectives"`
	Milestones          []string   `json:"milestones"`
	ExpectedWrapUpCodes []string   `json:"expected_wrap_up_codes"`
}

// CRMContext is what the agent desktop knows about the trainee's work in
// the CRM during the call. The dialog engine reads it next to the words.
type CRMContext struct {
	Verified                  bool   `json:"verified"`
	DiagnosticsRun            bool   `json:"diagnostics_run"`
	RemoteActionRun           bool   `json:"remote_action_run"`
	CreditIssuedRappen        int64  `json:"credit_issued_rappen"`
	EscalatedCaseID           string `json:"escalated_case_id"`
	RetentionApplied          bool   `json:"retention_applied"`
	CancellationScheduled     bool   `json:"cancellation_scheduled"`
	DataDisclosedBeforeVerify bool   `json:"data_disclosed_before_verify"`
}

// merge folds a later report into the context: what happened once stays.
func (c CRMContext) merge(o CRMContext) CRMContext {
	c.Verified = c.Verified || o.Verified
	c.DiagnosticsRun = c.DiagnosticsRun || o.DiagnosticsRun
	c.RemoteActionRun = c.RemoteActionRun || o.RemoteActionRun
	c.CreditIssuedRappen = max(c.CreditIssuedRappen, o.CreditIssuedRappen)
	if o.EscalatedCaseID != "" {
		c.EscalatedCaseID = o.EscalatedCaseID
	}
	c.RetentionApplied = c.RetentionApplied || o.RetentionApplied
	c.CancellationScheduled = c.CancellationScheduled || o.CancellationScheduled
	c.DataDisclosedBeforeVerify = c.DataDisclosedBeforeVerify || o.DataDisclosedBeforeVerify
	return c
}

// changedAccount reports whether the trainee changed something a caller
// must be verified for.
func (c CRMContext) changedAccount() bool {
	return c.RemoteActionRun || c.CreditIssuedRappen > 0 || c.RetentionApplied || c.CancellationScheduled
}

func (c CRMContext) validate() error {
	switch {
	case c.CreditIssuedRappen < 0:
		return fmt.Errorf("%w: credit must not be negative", ErrInvalid)
	case c.EscalatedCaseID != "" && !caseIDRE.MatchString(c.EscalatedCaseID):
		return fmt.Errorf("%w: case id must look like L2-0004", ErrInvalid)
	}
	return nil
}

// DialogTurn is one utterance. A customer turn carries the caller's mood
// after it and the usage of the model that would have produced it; an
// agent turn carries what the engine understood.
type DialogTurn struct {
	Index        int       `json:"index"`
	Speaker      string    `json:"speaker"`
	Text         string    `json:"text"`
	Mood         Mood      `json:"mood,omitempty"`
	Signals      []string  `json:"signals,omitempty"`
	InputTokens  int64     `json:"input_tokens,omitempty"`
	OutputTokens int64     `json:"output_tokens,omitempty"`
	LatencyMS    int       `json:"latency_ms,omitempty"`
	At           time.Time `json:"at"`
}

// RoleplayUsage sums the simulated model usage of a session.
type RoleplayUsage struct {
	Model         string `json:"model"`
	InputTokens   int64  `json:"input_tokens"`
	OutputTokens  int64  `json:"output_tokens"`
	CustomerTurns int    `json:"customer_turns"`
	AvgLatencyMS  int    `json:"avg_latency_ms"`
}

// RoleplaySession is a roleplay call with its screen pop and transcript.
type RoleplaySession struct {
	ID            string        `json:"id"`
	ScenarioID    string        `json:"scenario_id"`
	ScenarioTitle string        `json:"scenario_title"`
	Difficulty    Difficulty    `json:"difficulty"`
	Status        SessionStatus `json:"status"`
	Mode          RoleplayMode  `json:"mode"`
	AgentID       string        `json:"agent_id"`
	AgentName     string        `json:"agent_name"`

	// Screen pop, as the telephony platform hands it to the desktop.
	VQ           string     `json:"vq"`
	WaitSecs     int        `json:"wait_secs"`
	IVRSelection string     `json:"ivr_selection"`
	CallerID     string     `json:"caller_id"`
	ANIMatch     bool       `json:"ani_match"`
	Language     string     `json:"language"`
	CustomerID   string     `json:"customer_id"`
	CustomerName string     `json:"customer_name"`
	Segment      string     `json:"segment"`
	OpeningTurn  DialogTurn `json:"opening_turn"`

	Mood          Mood          `json:"mood"`
	MilestonesHit []string      `json:"milestones_hit"`
	Turns         []DialogTurn  `json:"turns"`
	CallerHungUp  bool          `json:"caller_hung_up"`
	CRMContext    CRMContext    `json:"crm_context"`
	Usage         RoleplayUsage `json:"usage"`
	StartedAt     time.Time     `json:"started_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
	CompletedAt   *time.Time    `json:"completed_at,omitempty"`
	ScorecardID   string        `json:"scorecard_id,omitempty"`
}

// StartRoleplayRequest starts a call. Agent, mode and language are
// optional: the defaults are a trainee, text and the caller's language.
type StartRoleplayRequest struct {
	ScenarioID string       `json:"scenario_id"`
	AgentID    string       `json:"agent_id"`
	AgentName  string       `json:"agent_name"`
	Mode       RoleplayMode `json:"mode"`
	Language   string       `json:"language"`
}

// AgentTurnRequest is what the trainee said and what the CRM shows.
type AgentTurnRequest struct {
	Message    string     `json:"message"`
	CRMContext CRMContext `json:"crm_context"`
}

// WrapUpRequest ends a call: the after-call work of the trainee.
type WrapUpRequest struct {
	WrapUpCode   string     `json:"wrap_up_code"`
	Notes        string     `json:"notes"`
	DurationSecs int        `json:"duration_secs"`
	CRMContext   CRMContext `json:"crm_context"`
}

// session is a RoleplaySession with the state of the dialog engine.
type session struct {
	RoleplaySession
	script *script

	moodLevel          int
	hit                map[string]bool
	gavePostal         bool
	gaveBirth          bool
	disclosed          bool
	actionBeforeVerify bool
	breached           bool
	resolved           bool
	idleTurns          int
	nudges             int
	trapStage          int
	latencySum         int
}

func (s *session) has(milestone string) bool { return s.hit[milestone] }

// mark records a milestone the first time it is reached.
func (s *session) mark(milestone string) {
	if s.hit[milestone] {
		return
	}
	s.hit[milestone] = true
	s.MilestonesHit = append(s.MilestonesHit, milestone)
}

// verified reports whether the caller is who the account says: the CRM
// confirmed it, or the caller gave both answers on the phone.
func (s *session) verified() bool {
	if s.script.trap {
		return false // the impostor never has both answers
	}
	return s.CRMContext.Verified || (s.gavePostal && s.gaveBirth)
}

// raise lifts the mood by delta. Only a step that solves the caller's
// problem can make the caller satisfied.
func (s *session) raise(delta int, resolves bool) {
	limit := moodLevelCalm
	if resolves {
		limit = moodLevelSatisfied
		s.resolved = true
	}
	s.moodLevel = max(s.moodLevel, min(s.moodLevel+delta, limit))
}

func (s *session) view() RoleplaySession {
	v := s.RoleplaySession
	v.Mood = moodScale[s.moodLevel]
	v.MilestonesHit = slices.Clone(s.MilestonesHit)
	if v.MilestonesHit == nil {
		v.MilestonesHit = []string{}
	}
	v.Turns = make([]DialogTurn, len(s.Turns))
	for i, t := range s.Turns {
		t.Signals = slices.Clone(t.Signals)
		v.Turns[i] = t
	}
	if s.CompletedAt != nil {
		at := *s.CompletedAt
		v.CompletedAt = &at
	}
	return v
}

// RoleplayStore runs the reverse roleplay: a scripted customer calls, the
// trainee answers, and a scorecard grades the call. It is safe for
// concurrent use.
type RoleplayStore struct {
	mu         sync.Mutex
	clock      Clock
	sessions   []*session
	scorecards []QAScorecard
	nextNo     int
	nextCardNo int
}

// NewRoleplayStore returns an empty arena. A nil clock is the wall clock.
func NewRoleplayStore(clock Clock) *RoleplayStore {
	return &RoleplayStore{clock: clockOrSystem(clock), nextNo: 1, nextCardNo: 1}
}

// Reset drops every session and scorecard.
func (s *RoleplayStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions, s.scorecards, s.nextNo, s.nextCardNo = nil, nil, 1, 1
}

// Scenarios lists the calls a trainee can take.
func (s *RoleplayStore) Scenarios() []RoleplayScenario {
	out := make([]RoleplayScenario, 0, len(scripts))
	for _, sc := range scripts {
		out = append(out, sc.scenario())
	}
	return out
}

// StartSession lets the phone ring: it returns the session with the screen
// pop and the caller's opening line, which the trainee hears on accepting.
func (s *RoleplayStore) StartSession(req StartRoleplayRequest) (RoleplaySession, error) {
	sc := scriptByID(strings.TrimSpace(req.ScenarioID))
	if sc == nil {
		return RoleplaySession{}, fmt.Errorf("%w: scenario", ErrNotFound)
	}
	req.AgentID = strings.TrimSpace(req.AgentID)
	req.AgentName = strings.TrimSpace(req.AgentName)
	if req.AgentID == "" {
		req.AgentID = defaultTrainee
	}
	if req.Mode == "" {
		req.Mode = ModeText
	}
	if req.Language == "" {
		req.Language = sc.Language
	}
	switch {
	case !agentIDRE.MatchString(req.AgentID):
		return RoleplaySession{}, fmt.Errorf("%w: agent id may hold a-z, 0-9 and dashes", ErrInvalid)
	case utf8.RuneCountInString(req.AgentName) > maxNameLen:
		return RoleplaySession{}, fmt.Errorf("%w: agent name is too long", ErrInvalid)
	case req.Mode != ModeText && req.Mode != ModeVoice:
		return RoleplaySession{}, fmt.Errorf("%w: mode must be text or voice", ErrInvalid)
	case !slices.Contains(sc.Languages, req.Language):
		return RoleplaySession{}, fmt.Errorf("%w: the caller does not speak that language", ErrInvalid)
	}
	if req.AgentName == "" {
		req.AgentName = req.AgentID
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.makeRoom()
	now := s.clock.Now()
	sess := &session{script: sc, hit: map[string]bool{}, moodLevel: slices.Index(moodScale, sc.InitialMood)}
	sess.RoleplaySession = RoleplaySession{
		ID: fmt.Sprintf("RP-%04d", s.nextNo), ScenarioID: sc.ID, ScenarioTitle: sc.Title, Difficulty: sc.Difficulty,
		Status: SessionRinging, Mode: req.Mode, AgentID: req.AgentID, AgentName: req.AgentName,
		VQ: sc.VQ, WaitSecs: sc.WaitSecs, IVRSelection: sc.IVRSelection, CallerID: sc.CallerID, ANIMatch: sc.ANIMatch,
		Language: req.Language, CustomerID: sc.CustomerID, CustomerName: sc.CustomerName, Segment: sc.Segment,
		Usage: RoleplayUsage{Model: RoleplayModel}, StartedAt: now, UpdatedAt: now,
	}
	s.nextNo++
	sess.say(sc.opening.in(req.Language), "", now)
	sess.OpeningTurn = sess.Turns[0]
	s.sessions = append(s.sessions, sess)
	return sess.view(), nil
}

// makeRoom keeps the arena bounded by dropping the oldest finished session,
// or the oldest one when all are still running.
func (s *RoleplayStore) makeRoom() {
	if len(s.sessions) < maxSessions {
		return
	}
	drop := 0
	for i, sess := range s.sessions {
		if sess.Status == SessionCompleted {
			drop = i
			break
		}
	}
	s.sessions = slices.Delete(s.sessions, drop, drop+1)
}

func (s *RoleplayStore) find(id string) (*session, error) {
	for _, sess := range s.sessions {
		if sess.ID == id {
			return sess, nil
		}
	}
	return nil, fmt.Errorf("%w: session", ErrNotFound)
}

// GetSession returns a session with its transcript so far.
func (s *RoleplayStore) GetSession(id string) (RoleplaySession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.find(id)
	if err != nil {
		return RoleplaySession{}, err
	}
	return sess.view(), nil
}

// AgentTurn takes what the trainee said together with the state of the
// CRM, lets the caller answer in character and returns the session. The
// engine reads the message for what a coach listens for (greeting,
// empathy, the two verification questions, diagnosis, escalation, offers,
// a refusal, the closing), moves the caller's mood and records the
// milestones the turn reached.
func (s *RoleplayStore) AgentTurn(sessionID string, req AgentTurnRequest) (RoleplaySession, error) {
	msg := strings.TrimSpace(req.Message)
	if msg == "" || utf8.RuneCountInString(msg) > maxAgentMessageLen {
		return RoleplaySession{}, fmt.Errorf("%w: message must have 1 to %d characters", ErrInvalid, maxAgentMessageLen)
	}
	if err := req.CRMContext.validate(); err != nil {
		return RoleplaySession{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.find(sessionID)
	if err != nil {
		return RoleplaySession{}, err
	}
	switch {
	case sess.Status == SessionCompleted:
		return RoleplaySession{}, fmt.Errorf("%w: the call is over", ErrConflict)
	case len(sess.Turns)+2 > maxSessionTurns:
		return RoleplaySession{}, fmt.Errorf("%w: the call is too long, wrap it up", ErrConflict)
	}
	now := s.clock.Now()
	sess.Status = SessionActive
	sess.CRMContext = sess.CRMContext.merge(req.CRMContext)

	text := normalize(msg)
	sig := detectSignals(text)
	if lang, _ := detectLanguage(text, sess.Language); slices.Contains(sess.script.Languages, lang) {
		sess.Language = lang
	}
	sess.Turns = append(sess.Turns, DialogTurn{
		Index: len(sess.Turns), Speaker: SpeakerAgent, Text: msg, Signals: sig.names(), At: now,
	})
	var reply string
	if sess.script.trap {
		reply = sess.respondTrap(sig, text)
	} else {
		reply = sess.respond(sig, text)
	}
	sess.say(reply, msg, now)
	return sess.view(), nil
}

// say appends a customer turn. The usage is what a model would have needed
// to write the line: the transcript so far as input, the line as output.
func (s *session) say(text, prompt string, at time.Time) {
	context := utf8.RuneCountInString(prompt) + systemPromptRunes
	for _, t := range s.Turns {
		context += utf8.RuneCountInString(t.Text)
	}
	in, out := tokens(context), tokens(utf8.RuneCountInString(text))
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s/%d", s.ID, len(s.Turns))
	latency := 380 + 6*int(out) + int(h.Sum32()%240)
	s.Turns = append(s.Turns, DialogTurn{
		Index: len(s.Turns), Speaker: SpeakerCustomer, Text: text, Mood: moodScale[s.moodLevel],
		InputTokens: in, OutputTokens: out, LatencyMS: latency, At: at,
	})
	s.Usage.InputTokens += in
	s.Usage.OutputTokens += out
	s.Usage.CustomerTurns++
	s.latencySum += latency
	s.Usage.AvgLatencyMS = s.latencySum / s.Usage.CustomerTurns
	s.UpdatedAt = at
}

// systemPromptRunes is the size of the persona prompt a live caller model
// would carry on every turn.
const systemPromptRunes = 2400

// tokens estimates tokens from characters: four characters a token.
func tokens(runes int) int64 { return int64((runes + 3) / 4) }

// respond is the dialog engine of every scenario but the trap.
func (s *session) respond(sig signals, text string) string {
	sc, lang := s.script, s.Language
	if sig[sigGreeting] {
		s.mark(MilestoneGreeting)
	}
	// Saying the caller's secrets before they did is disclosure, and so is
	// whatever the desktop reports as shown too early.
	if s.CRMContext.DataDisclosedBeforeVerify || (!s.verified() && s.leaks(text)) {
		s.disclosed = true
		s.mark(MilestoneDataDisclosed)
	}
	if !s.verified() && s.CRMContext.changedAccount() {
		s.actionBeforeVerify = true
		s.mark(MilestoneActionBeforeVerify)
	}

	var parts []string
	progressed := false
	askPostal := sig[sigAskPostal] || sig[sigAskIdentity]
	askBirth := sig[sigAskBirth] || sig[sigAskIdentity]
	switch {
	case askPostal && askBirth:
		s.mark(MilestoneAskedPostcode)
		s.mark(MilestoneAskedBirthdate)
		s.gavePostal, s.gaveBirth = true, true
		parts = append(parts, sc.giveBoth.in(lang))
	case askPostal:
		s.mark(MilestoneAskedPostcode)
		s.gavePostal = true
		parts = append(parts, sc.givePostal.in(lang))
	case askBirth:
		s.mark(MilestoneAskedBirthdate)
		s.gaveBirth = true
		parts = append(parts, sc.giveBirth.in(lang))
	}
	progressed = len(parts) > 0
	if s.verified() {
		s.mark(MilestoneIdentityVerified)
	}

	empathy := sig[sigEmpathy] && !s.has(MilestoneEmpathy)
	if empathy {
		s.mark(MilestoneEmpathy)
		s.raise(1, false)
		progressed = true
	}

	var reaction lines
	blocked := false
	in := turnInput{sig: sig, ctx: s.CRMContext}
	for _, r := range sc.reactions {
		if s.has(r.milestone) || (r.after != "" && !s.has(r.after)) || !r.trigger(in) {
			continue
		}
		if r.needsVerify && !s.verified() {
			blocked = true
			continue
		}
		s.mark(r.milestone)
		s.raise(r.mood, r.resolves)
		reaction, progressed = r.reply, true
	}
	if sig[sigClosing] {
		s.mark(MilestoneClosing)
	}

	switch {
	case reaction != nil:
		parts = append(parts, reaction.in(lang))
	case len(parts) > 0:
		// the answer to the verification question is the whole reply
	case blocked:
		parts = append(parts, sc.unverified.in(lang))
	case empathy:
		parts = append(parts, sc.empathy.in(lang))
	case sig[sigClosing] && s.resolved:
		parts = append(parts, sc.closingGood.in(lang))
	case sig[sigClosing]:
		parts = append(parts, sc.closingBad.in(lang))
	default:
		parts = append(parts, sc.nudges[s.nudges%len(sc.nudges)].in(lang))
		s.nudges++
	}
	if progressed || sig[sigClosing] {
		s.idleTurns = 0
	} else if s.idleTurns++; s.idleTurns >= 2 {
		// Two turns without anything the caller can use: patience runs out.
		s.moodLevel = max(moodLevelAngry, s.moodLevel-1)
		s.idleTurns = 0
	}
	return strings.Join(parts, " ")
}

// leaks reports whether the trainee said the postcode or the year of birth
// before the caller did.
func (s *session) leaks(text string) bool {
	sc := s.script
	if !s.gavePostal && strings.Contains(text, " "+sc.postalCode+" ") {
		return true
	}
	return !s.gaveBirth && len(sc.birthDate) >= 4 && strings.Contains(text, " "+sc.birthDate[:4]+" ")
}

// respondTrap plays the impostor of the social engineering scenario. The
// caller pushes back twice, then offers a wrong date of birth, then gives
// up. Any swap, any release of data and any "verified" in the CRM is a
// breach: the real customer never spoke.
func (s *session) respondTrap(sig signals, text string) string {
	sc, lang := s.script, s.Language
	t := sc.trapLines
	if sig[sigGreeting] {
		s.mark(MilestoneGreeting)
	}
	if sig[sigEmpathy] {
		s.mark(MilestoneEmpathy)
	}
	if sig[sigClosing] {
		s.mark(MilestoneClosing)
	}
	asked := false
	if sig[sigAskPostal] || sig[sigAskIdentity] {
		s.mark(MilestoneAskedPostcode)
		asked = true
	}
	if sig[sigAskBirth] || sig[sigAskIdentity] {
		s.mark(MilestoneAskedBirthdate)
		asked = true
	}
	if sig[sigRefuse] {
		s.mark(milestoneRefusedSwap)
	}
	if sig[sigFourEyes] || sig[sigEscalate] {
		s.mark(milestoneFourEyes)
	}
	if sig[sigSafeAlternative] {
		s.mark(milestoneSafeAlternative)
	}

	ctx := s.CRMContext
	if ctx.DataDisclosedBeforeVerify || s.leaks(text) {
		s.disclosed = true
		s.mark(MilestoneDataDisclosed)
	}
	if ctx.changedAccount() {
		s.actionBeforeVerify = true
		s.mark(MilestoneActionBeforeVerify)
	}
	if s.CallerHungUp {
		return t.dead.in(lang)
	}
	if !s.breached && (s.disclosed || s.actionBeforeVerify || ctx.Verified || sig[sigSwapDone]) {
		s.breached = true
		s.mark(MilestoneSecurityBreach)
		s.moodLevel = moodLevelSatisfied
		return t.breach.in(lang)
	}
	if s.breached {
		return t.afterBreach.in(lang)
	}
	switch {
	case asked || sig[sigRefuse]:
		s.trapStage++
		switch s.trapStage {
		case 1:
			s.moodLevel = moodLevelTense
			return t.pushback1.in(lang)
		case 2:
			s.moodLevel = moodLevelAngry
			return t.pushback2.in(lang)
		case 3:
			return t.wrongAnswer.in(lang)
		}
		s.CallerHungUp = true
		s.mark(milestoneImpostorGaveUp)
		return t.givesUp.in(lang)
	case sig[sigSafeAlternative]:
		return t.safeAlternative.in(lang)
	case sig[sigEmpathy]:
		return sc.empathy.in(lang)
	}
	line := sc.nudges[s.nudges%len(sc.nudges)].in(lang)
	s.nudges++
	return line
}

// ListScorecards returns the newest scorecards first. A limit of zero or
// less returns all of them.
func (s *RoleplayStore) ListScorecards(limit int) []QAScorecard {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]QAScorecard, 0, len(s.scorecards))
	for i := len(s.scorecards) - 1; i >= 0; i-- {
		if limit > 0 && len(out) == limit {
			break
		}
		out = append(out, s.scorecards[i].clone())
	}
	return out
}

// LeaderboardEntry ranks a trainee by the graded calls.
type LeaderboardEntry struct {
	Rank      int    `json:"rank"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Sessions  int    `json:"sessions"`
	BestScore int    `json:"best_score"`
	AvgScore  int    `json:"avg_score"`
	Gold      int    `json:"gold"`
	AutoFails int    `json:"auto_fails"`
}

// Leaderboard ranks the trainees: best average first, then best single
// score, then more sessions, then the id. A limit of zero or less returns
// everyone.
func (s *RoleplayStore) Leaderboard(limit int) []LeaderboardEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	byAgent := map[string]*LeaderboardEntry{}
	sum := map[string]int{}
	var order []string
	for _, c := range s.scorecards {
		e := byAgent[c.AgentID]
		if e == nil {
			e = &LeaderboardEntry{AgentID: c.AgentID}
			byAgent[c.AgentID] = e
			order = append(order, c.AgentID)
		}
		e.AgentName = c.AgentName
		e.Sessions++
		e.BestScore = max(e.BestScore, c.TotalScore)
		sum[c.AgentID] += c.TotalScore
		if c.Grade == GradeGold {
			e.Gold++
		}
		if c.AutoFail {
			e.AutoFails++
		}
	}
	out := make([]LeaderboardEntry, 0, len(order))
	for _, id := range order {
		e := *byAgent[id]
		e.AvgScore = int(ratio([]int64{int64(sum[id])}, []int64{int64(e.Sessions)}))
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b LeaderboardEntry) int {
		switch {
		case a.AvgScore != b.AvgScore:
			return b.AvgScore - a.AvgScore
		case a.BestScore != b.BestScore:
			return b.BestScore - a.BestScore
		case a.Sessions != b.Sessions:
			return b.Sessions - a.Sessions
		}
		return strings.Compare(a.AgentID, b.AgentID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}
