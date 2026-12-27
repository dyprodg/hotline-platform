// Package edu is the learning suite of the contact centre: training packs in
// the edu-pack.v1 format, a store to author them and an engine that plays
// practice calls against a scripted caller.
//
// A pack holds everything that is specific to one client (products, rules,
// callers, calls, learning modules, quests), so the same engine trains the
// staff of a telco, a bank or an insurer. docs/edu-pack-spec.md is the
// reference of the format.
//
// Everything here is synthetic and deterministic: no model is called, no
// real customer appears, and learners are known by a pseudonym only.
package edu

import (
	"errors"
	"slices"
	"time"
)

// SchemaVersion is the pack format this package reads and writes.
const SchemaVersion = "edu-pack.v1"

// Sentinel errors. Test with errors.Is.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")
	ErrLocked   = errors.New("locked")
)

// Language is a language of learner copy and caller lines.
type Language string

// Languages of a pack.
const (
	LangDE Language = "de"
	LangFR Language = "fr"
	LangIT Language = "it"
	LangEN Language = "en"
)

func (Language) values() []string { return []string{"de", "fr", "it", "en"} }

// Temper is how a caller behaves.
type Temper string

// Tempers.
const (
	TemperCalm         Temper = "calm"
	TemperImpatient    Temper = "impatient"
	TemperAngry        Temper = "angry"
	TemperStressed     Temper = "stressed"
	TemperVIPDemanding Temper = "vip_demanding"
)

func (Temper) values() []string {
	return []string{"calm", "impatient", "angry", "stressed", "vip_demanding"}
}

// Difficulty rates a scenario.
type Difficulty string

// Difficulties. A boss call stays locked until a quest unlocks it.
const (
	DifficultyBeginner     Difficulty = "beginner"
	DifficultyIntermediate Difficulty = "intermediate"
	DifficultyAdvanced     Difficulty = "advanced"
	DifficultyBoss         Difficulty = "boss"
)

func (Difficulty) values() []string {
	return []string{"beginner", "intermediate", "advanced", "boss"}
}

// Severity says how binding a policy is.
type Severity string

// Severities.
const (
	SeverityInfo      Severity = "info"
	SeverityMandatory Severity = "mandatory"
	SeverityCritical  Severity = "critical"
)

func (Severity) values() []string { return []string{"info", "mandatory", "critical"} }

// StepKind is the kind of a quest step.
type StepKind string

// Step kinds.
const (
	StepWBT      StepKind = "wbt"
	StepScenario StepKind = "scenario"
	StepBossCall StepKind = "boss_call"
)

func (StepKind) values() []string { return []string{"wbt", "scenario", "boss_call"} }

// RubricLevel is the qualification level a rubric grades.
type RubricLevel string

// Rubric levels.
const (
	RubricL1           RubricLevel = "l1"
	RubricL2Compliance RubricLevel = "l2_compliance"
)

func (RubricLevel) values() []string { return []string{"l1", "l2_compliance"} }

// Metric is a figure the engine can measure on a finished call.
type Metric string

// Metrics, each 0 to 100. See Engine.FinishSession for the formulas.
const (
	MetricResolution    Metric = "resolution"
	MetricProcess       Metric = "process"
	MetricCommunication Metric = "communication"
	MetricCompliance    Metric = "compliance"
	MetricEfficiency    Metric = "efficiency"
)

func (Metric) values() []string {
	return []string{"resolution", "process", "communication", "compliance", "efficiency"}
}

// enum is a string type with a fixed set of values.
type enum interface{ values() []string }

func validEnum[T interface {
	~string
	enum
}](v T) bool {
	return slices.Contains(v.values(), string(v))
}

// Text is copy in up to four languages. A pack must fill every language it
// lists in Pack.Languages.
type Text struct {
	DE string `json:"de,omitempty"`
	FR string `json:"fr,omitempty"`
	IT string `json:"it,omitempty"`
	EN string `json:"en,omitempty"`
}

// In returns the text in a language, empty when it is missing.
func (t Text) In(l Language) string {
	switch l {
	case LangDE:
		return t.DE
	case LangFR:
		return t.FR
	case LangIT:
		return t.IT
	case LangEN:
		return t.EN
	}
	return ""
}

// Keywords are word stems per language. A reply that contains any stem of
// the call's language counts as well worded.
type Keywords struct {
	DE []string `json:"de,omitempty"`
	FR []string `json:"fr,omitempty"`
	IT []string `json:"it,omitempty"`
	EN []string `json:"en,omitempty"`
}

// In returns the stems of a language.
func (k Keywords) In(l Language) []string {
	switch l {
	case LangDE:
		return k.DE
	case LangFR:
		return k.FR
	case LangIT:
		return k.IT
	case LangEN:
		return k.EN
	}
	return nil
}

// IsZero reports whether no stem is set; encoding/json uses it for omitzero.
func (k Keywords) IsZero() bool {
	return k.DE == nil && k.FR == nil && k.IT == nil && k.EN == nil
}

// The pack types below carry two extra struct tags. "desc" is the field's
// description in the JSON Schema. "edu" holds its constraints, which both
// the schema and the validator read, so the two cannot drift apart:
//
//	pattern=NAME  a string pattern from the patterns table
//	min=N, max=N  bounds of a number, or of the length of a list or string
//	const=V       the only allowed value
//
// A field with omitempty or omitzero is optional, any other is required.

// Pack is one complete training package for one client.
type Pack struct {
	SchemaVersion   string          `json:"schema_version" edu:"const=edu-pack.v1" desc:"Format version, always edu-pack.v1."`
	ID              string          `json:"id" edu:"pattern=id" desc:"Unique id of the pack, e.g. pack_acmebank_v1."`
	Version         string          `json:"version" edu:"pattern=version" desc:"Version of the content, MAJOR.MINOR.PATCH."`
	Client          string          `json:"client" desc:"Display name of the client or fictional brand."`
	Industry        string          `json:"industry" desc:"Industry in one word, e.g. telco, banking, insurance, energy."`
	Currency        string          `json:"currency" edu:"pattern=currency" desc:"ISO 4217 code of every price in the pack."`
	Synthetic       bool            `json:"synthetic" edu:"const=true" desc:"Confirms that the pack contains no data of real people."`
	Languages       []Language      `json:"languages" edu:"min=1,max=4" desc:"Languages of the pack. Every text must be filled in each of them."`
	DefaultLanguage Language        `json:"default_language" desc:"Language shown first; one of languages."`
	Title           Text            `json:"title" desc:"Title of the pack."`
	Description     Text            `json:"description" desc:"What the pack teaches and to whom."`
	Products        []Product       `json:"products" edu:"min=1,max=200" desc:"What the client sells."`
	Policies        []Policy        `json:"policies" edu:"min=1,max=200" desc:"Rules an agent must follow."`
	Actions         []CRMAction     `json:"actions" edu:"min=1,max=200" desc:"Actions an agent can take in the simulated CRM."`
	TemperProfiles  []TemperProfile `json:"temper_profiles" edu:"min=1,max=5" desc:"How each temper behaves; one per temper in use."`
	Personas        []Persona       `json:"personas" edu:"min=1,max=200" desc:"Synthetic callers."`
	QARubrics       []QARubric      `json:"qa_rubrics" edu:"min=1,max=20" desc:"How calls are graded."`
	WBTModules      []WBTModule     `json:"wbt_modules" edu:"min=1,max=200" desc:"Micro learning modules (web-based training)."`
	Scenarios       []Scenario      `json:"scenarios" edu:"min=1,max=200" desc:"Practice calls."`
	Quests          []Quest         `json:"quests" edu:"min=1,max=100" desc:"Learning paths that end in a boss call."`
}

// Product is something the client sells. Amounts are in minor units
// (Rappen, cents) of Pack.Currency.
type Product struct {
	ID                   string   `json:"id" edu:"pattern=id" desc:"Unique id, e.g. prod_fiber_10g."`
	Name                 string   `json:"name" desc:"Product name, the same in every language."`
	Category             string   `json:"category" desc:"Group in the catalog, e.g. mobile, account, policy."`
	Description          Text     `json:"description" desc:"One or two sentences for the agent."`
	MonthlyPriceMinor    int      `json:"monthly_price_minor,omitempty" edu:"min=0,max=100000000" desc:"Monthly price in minor units; leave out if there is none."`
	OneOffPriceMinor     int      `json:"one_off_price_minor,omitempty" edu:"min=0,max=100000000" desc:"One-off price in minor units; leave out if there is none."`
	MonthlyDiscountMinor int      `json:"monthly_discount_minor,omitempty" edu:"min=0,max=100000000" desc:"Monthly discount a bundle grants, in minor units."`
	KeyFacts             []Text   `json:"key_facts" edu:"min=1,max=8" desc:"Facts an agent must know by heart."`
	PolicyIDs            []string `json:"policy_ids,omitempty" edu:"pattern=id,max=20" desc:"Policies that apply to the product."`
}

// Policy is a rule an agent must follow.
type Policy struct {
	ID       string   `json:"id" edu:"pattern=id" desc:"Unique id, e.g. pol_four_eyes."`
	Title    Text     `json:"title" desc:"Short name of the rule."`
	Rule     Text     `json:"rule" desc:"The rule in plain words, with its limits."`
	Severity Severity `json:"severity" desc:"info: good to know. mandatory: always follow. critical: a breach fails the call."`
}

// CRMAction is an action in the simulated CRM.
type CRMAction struct {
	Code            string   `json:"code" edu:"pattern=id" desc:"Unique code, e.g. verify_identity."`
	Label           Text     `json:"label" desc:"Text of the button."`
	RequiresActions []string `json:"requires_actions,omitempty" edu:"pattern=id,max=10" desc:"Actions that must be done earlier in the call."`
}

// TemperProfile turns a temper into numbers and phrases.
type TemperProfile struct {
	Temper           Temper `json:"temper" desc:"The temper described."`
	Label            Text   `json:"label" desc:"Display name."`
	OpeningLine      Text   `json:"opening_line" desc:"Sentence the caller says before the opening of the scenario."`
	IrritationLine   Text   `json:"irritation_line" desc:"Sentence the caller says before the answer to a wrong step."`
	StartPatience    int    `json:"start_patience" edu:"min=1,max=100" desc:"Patience at the start of the call."`
	PatienceLoss     int    `json:"patience_loss" edu:"min=1,max=100" desc:"Patience lost per wrong step. At 0 the caller hangs up."`
	PatienceRecovery int    `json:"patience_recovery" edu:"min=0,max=100" desc:"Patience regained per right step."`
}

// Persona is a synthetic caller.
type Persona struct {
	ID         string   `json:"id" edu:"pattern=id" desc:"Unique id, e.g. per_nina_frei."`
	Name       string   `json:"name" desc:"Invented name. Never a real customer or employee."`
	Language   Language `json:"language" desc:"Mother tongue; one of the pack languages."`
	Temper     Temper   `json:"temper" desc:"Usual temper; needs a temper profile."`
	Segment    string   `json:"segment" desc:"Customer segment, e.g. residential, business, unknown."`
	AccountRef string   `json:"account_ref" desc:"Invented account number, e.g. EDU-1001."`
	Background Text     `json:"background" desc:"Who the caller is, in one or two sentences."`
	Goal       Text     `json:"goal" desc:"What the caller wants."`
}

// QARubric says how a finished call is graded.
type QARubric struct {
	ID        string            `json:"id" edu:"pattern=id" desc:"Unique id, e.g. rub_l1_standard."`
	Title     Text              `json:"title" desc:"Display name."`
	Level     RubricLevel       `json:"level" desc:"Qualification level."`
	PassScore int               `json:"pass_score" edu:"min=1,max=100" desc:"Lowest score that passes."`
	Criteria  []RubricCriterion `json:"criteria" edu:"min=1,max=5" desc:"Weighted criteria; the weights add up to 100."`
}

// RubricCriterion weighs one metric.
type RubricCriterion struct {
	ID     string `json:"id" edu:"pattern=id" desc:"Id, unique in the rubric."`
	Label  Text   `json:"label" desc:"Display name."`
	Metric Metric `json:"metric" desc:"What the engine measures; each metric at most once per rubric."`
	Weight int    `json:"weight" edu:"min=1,max=100" desc:"Share of the score in percent."`
}

// WBTModule is a micro learning module of a few minutes.
type WBTModule struct {
	ID               string         `json:"id" edu:"pattern=id" desc:"Unique id, e.g. wbt_billing."`
	Title            Text           `json:"title" desc:"Title."`
	Summary          Text           `json:"summary" desc:"What the learner can do afterwards."`
	EstimatedMinutes int            `json:"estimated_minutes" edu:"min=1,max=15" desc:"Time to read the cards and answer the quiz."`
	XPReward         int            `json:"xp_reward" edu:"min=0,max=1000" desc:"XP for the first pass."`
	PassPercent      int            `json:"pass_percent" edu:"min=1,max=100" desc:"Share of right answers that passes the quiz."`
	ProductIDs       []string       `json:"product_ids,omitempty" edu:"pattern=id,max=50" desc:"Products the module covers."`
	PolicyIDs        []string       `json:"policy_ids,omitempty" edu:"pattern=id,max=20" desc:"Policies the module covers."`
	HintCard         Text           `json:"hint_card" desc:"Cheat sheet shown in the call after the quiz is passed."`
	Cards            []WBTCard      `json:"cards" edu:"min=2,max=5" desc:"Learning cards; 2 or 3 are ideal."`
	Quiz             []QuizQuestion `json:"quiz" edu:"min=2,max=5" desc:"Quiz; 2 or 3 questions are ideal."`
}

// WBTCard is one screen of a module.
type WBTCard struct {
	ID    string `json:"id" edu:"pattern=id" desc:"Id, unique in the module."`
	Title Text   `json:"title" desc:"Headline."`
	Body  Text   `json:"body" desc:"Two or three short sentences."`
}

// QuizQuestion is a single-choice question.
type QuizQuestion struct {
	ID           string `json:"id" edu:"pattern=id" desc:"Id, unique in the module."`
	Question     Text   `json:"question" desc:"The question."`
	Options      []Text `json:"options" edu:"min=2,max=5" desc:"Answers to choose from."`
	CorrectIndex int    `json:"correct_index" edu:"min=0,max=4" desc:"Zero-based index of the right answer in options."`
	Explanation  Text   `json:"explanation" desc:"Why the answer is right; shown after grading."`
}

// Scenario is a practice call.
type Scenario struct {
	ID               string         `json:"id" edu:"pattern=id" desc:"Unique id, e.g. scn_billing_dispute."`
	Title            Text           `json:"title" desc:"Title."`
	Briefing         Text           `json:"briefing" desc:"What the learner knows before answering the call."`
	Category         string         `json:"category" desc:"Topic, e.g. billing, technical, security."`
	Difficulty       Difficulty     `json:"difficulty" desc:"boss marks the locked final of a quest."`
	PersonaID        string         `json:"persona_id" edu:"pattern=id" desc:"Who calls."`
	ProductIDs       []string       `json:"product_ids" edu:"pattern=id,min=1,max=50" desc:"Products the call is about."`
	PolicyIDs        []string       `json:"policy_ids,omitempty" edu:"pattern=id,max=20" desc:"Policies the call tests."`
	WBTIDs           []string       `json:"wbt_ids" edu:"pattern=id,min=1,max=20" desc:"Modules that help with the call."`
	RubricID         string         `json:"rubric_id" edu:"pattern=id" desc:"Rubric that grades the call."`
	TargetSeconds    int            `json:"target_seconds" edu:"min=30,max=3600" desc:"Active call time that earns full efficiency."`
	XPReward         int            `json:"xp_reward" edu:"min=0,max=5000" desc:"XP for the first pass."`
	Opening          Text           `json:"opening" desc:"First words of the caller; keep the tone neutral, the temper adds its own line."`
	Turns            []ScenarioTurn `json:"turns" edu:"min=1,max=20" desc:"Steps of the call in order."`
	ForbiddenActions []string       `json:"forbidden_actions,omitempty" edu:"pattern=id,max=20" desc:"Actions that fail the call."`
	ViolationReply   Text           `json:"violation_reply,omitzero" desc:"What the caller says after a forbidden action; required with forbidden_actions."`
}

// ScenarioTurn is one step the learner has to master. With an expected
// action the action completes the turn; without one the wording does.
type ScenarioTurn struct {
	ID              string   `json:"id" edu:"pattern=id" desc:"Id, unique in the scenario."`
	ExpectedAction  string   `json:"expected_action,omitempty" edu:"pattern=id" desc:"CRM action that completes the turn."`
	Keywords        Keywords `json:"keywords,omitzero" desc:"Word stems of a good answer per language. They complete a turn without expected_action and count for communication in every turn."`
	CallerOnSuccess Text     `json:"caller_on_success" desc:"What the caller says when the turn is completed; leads to the next turn."`
	CallerOnMiss    Text     `json:"caller_on_miss" desc:"What the caller says after a wrong step; the turn repeats."`
	Hint            Text     `json:"hint" desc:"Help for the learner after a wrong step."`
}

// Quest is a learning path that ends in a boss call.
type Quest struct {
	ID          string      `json:"id" edu:"pattern=id" desc:"Unique id, e.g. quest_mobile."`
	Title       Text        `json:"title" desc:"Title."`
	Description Text        `json:"description" desc:"What the learner masters."`
	ProductIDs  []string    `json:"product_ids" edu:"pattern=id,min=1,max=50" desc:"Products of the quest."`
	XPReward    int         `json:"xp_reward" edu:"min=0,max=10000" desc:"XP for completing every step."`
	Steps       []QuestStep `json:"steps" edu:"min=2,max=20" desc:"Steps; the last one, and only the last, is the boss call."`
	BossUnlock  BossUnlock  `json:"boss_unlock" desc:"What unlocks the boss call."`
}

// QuestStep is one step of a quest.
type QuestStep struct {
	ID            string   `json:"id" edu:"pattern=id" desc:"Id, unique in the quest."`
	Kind          StepKind `json:"kind" desc:"wbt, scenario or boss_call."`
	WBTID         string   `json:"wbt_id,omitempty" edu:"pattern=id" desc:"Module to pass; only for kind wbt."`
	ScenarioID    string   `json:"scenario_id,omitempty" edu:"pattern=id" desc:"Call to pass; only for kinds scenario and boss_call."`
	MinScore      int      `json:"min_score,omitempty" edu:"min=0,max=100" desc:"Score the call needs for this step, on top of passing its rubric."`
	MasteryWeight int      `json:"mastery_weight" edu:"min=1,max=100" desc:"Mastery the step adds in percent; the steps of a quest add up to 100."`
}

// BossUnlock says when the boss call of a quest opens. Both conditions must
// hold.
type BossUnlock struct {
	RequiredStepIDs []string `json:"required_step_ids" edu:"pattern=id,min=1,max=19" desc:"Steps that must be completed."`
	MinMastery      int      `json:"min_mastery" edu:"min=1,max=99" desc:"Mastery of the quest that must be reached."`
}

// SessionState is the state of a practice call.
type SessionState string

// Session states.
const (
	StateActive         SessionState = "active"
	StatePausedLearning SessionState = "paused_learning"
	StateFinished       SessionState = "finished"
)

// EndReason says how the call itself ended.
type EndReason string

// End reasons. An empty reason in a finished session means the learner ended
// the call early.
const (
	EndResolved     EndReason = "resolved"
	EndCallerHungUp EndReason = "caller_hung_up"
	EndSilence      EndReason = "silence" // hung up because the agent said nothing
)

// Speaker is who said a line.
type Speaker string

// Speakers.
const (
	SpeakerCaller Speaker = "caller"
	SpeakerAgent  Speaker = "agent"
)

// ActionResult is what the simulated CRM did with an action.
type ActionResult string

// Action results.
const (
	ActionAccepted   ActionResult = "accepted"
	ActionOutOfOrder ActionResult = "out_of_order"
	ActionForbidden  ActionResult = "forbidden"
)

// TranscriptEntry is one line of the call.
type TranscriptEntry struct {
	Speaker    Speaker `json:"speaker"`
	Text       string  `json:"text"`
	ActionCode string  `json:"action_code,omitempty"`
	AtSecond   int     `json:"at_second"` // active call time
}

// ActionRecord is one action the learner took.
type ActionRecord struct {
	Code   string       `json:"code"`
	TurnID string       `json:"turn_id"`
	Result ActionResult `json:"result"`
}

// HintCard is the cheat sheet a passed module puts on the call screen.
type HintCard struct {
	WBTID string `json:"wbt_id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// CallMode is how the learner talks to the caller.
type CallMode string

// Call modes.
const (
	ModeText CallMode = "text"
	ModeLive CallMode = "live"
)

func (CallMode) values() []string { return []string{"text", "live"} }

// PracticeSession is a practice call as the learner sees it.
type PracticeSession struct {
	ID              string            `json:"id"`
	LearnerID       string            `json:"learner_id"`
	PackID          string            `json:"pack_id"`
	PackVersion     string            `json:"pack_version"`
	ScenarioID      string            `json:"scenario_id"`
	SandboxID       string            `json:"sandbox_id,omitempty"`
	Mode            CallMode          `json:"mode"`
	State           SessionState      `json:"state"`
	Language        Language          `json:"language"`
	Temper          Temper            `json:"temper"`
	Difficulty      Difficulty        `json:"difficulty"`
	TargetSeconds   int               `json:"target_seconds"`
	Patience        int               `json:"patience"`
	TurnIndex       int               `json:"turn_index"` // completed turns
	TurnsTotal      int               `json:"turns_total"`
	Transcript      []TranscriptEntry `json:"transcript"`
	Actions         []ActionRecord    `json:"actions"`
	CallEnded       bool              `json:"call_ended"`
	EndReason       EndReason         `json:"end_reason,omitempty"`
	ActiveSeconds   int               `json:"active_seconds"`
	LearningSeconds int               `json:"learning_seconds"`
	PausedWBTID     string            `json:"paused_wbt_id,omitempty"`
	HintCard        *HintCard         `json:"hint_card,omitempty"`
	UsedLearningAid bool              `json:"used_learning_aid"`
	OnBreak         bool              `json:"on_break,omitempty"`        // timer stopped, see Engine.TakeBreak
	NextSilenceAt   int               `json:"next_silence_at,omitempty"` // seconds of silence until the caller speaks up, see Engine.SilenceNudge
	RecordingID     string            `json:"recording_id,omitempty"`
	Scorecard       *Scorecard        `json:"scorecard,omitempty"`
	StartedAt       time.Time         `json:"started_at"`
	FinishedAt      *time.Time        `json:"finished_at,omitempty"`
}

// Scorecard is the grade of a finished call.
type Scorecard struct {
	RubricID   string           `json:"rubric_id"`
	Score      int              `json:"score"`
	PassScore  int              `json:"pass_score"`
	Passed     bool             `json:"passed"`
	Criteria   []CriterionScore `json:"criteria"`
	Violations []ActionRecord   `json:"violations"`
	// Coaching holds the hints of the turns that were missed or not reached,
	// after a note when the caller hung up because of silence.
	Coaching []string `json:"coaching"`
}

// CriterionScore is the result of one criterion, 0 to 100 before weighting.
type CriterionScore struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Metric Metric `json:"metric"`
	Weight int    `json:"weight"`
	Score  int    `json:"score"`
}

// LearnerProgress is what a learner has reached in a pack. It is meant for
// the learner; there is deliberately no ranking across learners.
type LearnerProgress struct {
	LearnerID  string `json:"learner_id"`
	PackID     string `json:"pack_id"`
	XP         int    `json:"xp"`
	Streak     int    `json:"streak"` // passed calls in a row, not days
	BestStreak int    `json:"best_streak"`

	SessionsFinished int `json:"sessions_finished"`
	SessionsPassed   int `json:"sessions_passed"`

	PassedWBTs            []string            `json:"passed_wbts"`
	PassedScenarios       []string            `json:"passed_scenarios"`
	BestScores            map[string]int      `json:"best_scores"`     // by scenario
	CompletedSteps        map[string][]string `json:"completed_steps"` // by quest
	CompletedQuests       []string            `json:"completed_quests"`
	Mastery               map[string]int      `json:"mastery"` // percent by quest
	UnlockedBossScenarios []string            `json:"unlocked_boss_scenarios"`
}
