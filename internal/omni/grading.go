package omni

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Grade is the verdict of a scorecard.
type Grade string

// Grades. Gold starts at 85 points and needs every dimension to be at least
// a warn: a failed dimension caps the call at Silver. Silver starts at 65.
// A call with an auto-fail needs coaching whatever its score.
const (
	GradeGold          Grade = "Gold"
	GradeSilver        Grade = "Silver"
	GradeNeedsCoaching Grade = "Needs Coaching"

	goldFrom   = 85
	silverFrom = 65
)

// CriterionStatus says how a dimension of the scorecard went.
type CriterionStatus string

// Criterion statuses: pass from 80% of the points, warn from 50%.
const (
	CriterionPass CriterionStatus = "pass"
	CriterionWarn CriterionStatus = "warn"
	CriterionFail CriterionStatus = "fail"
)

// The six dimensions of the scorecard and their weights. They add up to 100.
const (
	CriterionVerification = "verification_security"
	CriterionEmpathy      = "empathy_communication"
	CriterionDiagnosis    = "diagnosis_accuracy"
	CriterionPolicy       = "policy_four_eyes"
	CriterionResolution   = "resolution_value"
	CriterionWrapUp       = "aht_acw_wrapup"

	WeightVerification = 25
	WeightEmpathy      = 15
	WeightDiagnosis    = 20
	WeightPolicy       = 15
	WeightResolution   = 15
	WeightWrapUp       = 10
)

// QACriterion is one dimension of a scorecard.
type QACriterion struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	MaxPoints    int             `json:"max_points"`
	Points       int             `json:"points"`
	Status       CriterionStatus `json:"status"`
	CoachingNote string          `json:"coaching_note"`
}

// QAScorecard is the graded call.
type QAScorecard struct {
	ID             string        `json:"id"`
	SessionID      string        `json:"session_id"`
	ScenarioID     string        `json:"scenario_id"`
	ScenarioTitle  string        `json:"scenario_title"`
	Difficulty     Difficulty    `json:"difficulty"`
	AgentID        string        `json:"agent_id"`
	AgentName      string        `json:"agent_name"`
	TotalScore     int           `json:"total_score"`
	Grade          Grade         `json:"grade"`
	AutoFail       bool          `json:"auto_fail"`
	AutoFailReason string        `json:"auto_fail_reason,omitempty"`
	Criteria       []QACriterion `json:"criteria"`
	MilestonesHit  []string      `json:"milestones_hit"`
	FinalMood      Mood          `json:"final_mood"`
	AgentTurns     int           `json:"agent_turns"`
	DurationSecs   int           `json:"duration_secs"`
	TargetAHTSecs  int           `json:"target_aht_secs"`
	WrapUpCode     string        `json:"wrap_up_code"`
	Notes          string        `json:"notes"`
	Usage          RoleplayUsage `json:"usage"`
	GradedAt       time.Time     `json:"graded_at"`
}

func (c QAScorecard) clone() QAScorecard {
	c.Criteria = slices.Clone(c.Criteria)
	c.MilestonesHit = slices.Clone(c.MilestonesHit)
	return c
}

// check is one thing a coach ticks off: its points, whether the trainee
// did it, and what to say when not.
type check struct {
	points int
	ok     bool
	miss   string
}

// gradeInput is what the scenario's own checks look at.
type gradeInput struct {
	has          func(milestone string) bool
	ctx          CRMContext
	calm         bool // the caller ended calm or satisfied
	verified     bool
	cleanVerify  bool // nothing was changed before the verification
	breached     bool // trap only: the impostor got what they wanted
	fraudFlagged bool
}

// criterion folds checks into a dimension of the scorecard.
func criterion(key, label, praise string, checks ...check) QACriterion {
	c := QACriterion{Key: key, Label: label}
	var misses []string
	for _, ch := range checks {
		c.MaxPoints += ch.points
		if ch.ok {
			c.Points += ch.points
		} else {
			misses = append(misses, ch.miss)
		}
	}
	switch {
	case c.Points*100 >= c.MaxPoints*80:
		c.Status = CriterionPass
	case c.Points*100 >= c.MaxPoints*50:
		c.Status = CriterionWarn
	default:
		c.Status = CriterionFail
	}
	c.CoachingNote = praise
	if len(misses) > 0 {
		c.CoachingNote = strings.Join(misses, " ")
	}
	return c
}

var wrapUpCodeRE = regexp.MustCompile(`^[a-z0-9_]{0,40}$`)

// CompleteAndGrade ends the call and grades it on six weighted dimensions:
// verification and security (25), empathy and communication (15),
// diagnosis (20), policy and four-eyes rule (15), resolution (15) and
// handling time with after-call work (10). Disclosing customer data before
// the verification, or giving the impostor of the trap what they ask for,
// is an auto-fail: the call needs coaching whatever else went well. A
// failed dimension keeps a call from Gold. The scorecard joins the
// leaderboard. A duration of zero is measured from the
// session's own clock.
func (s *RoleplayStore) CompleteAndGrade(sessionID string, req WrapUpRequest) (QAScorecard, error) {
	req.WrapUpCode = strings.TrimSpace(req.WrapUpCode)
	req.Notes = strings.TrimSpace(req.Notes)
	switch {
	case !wrapUpCodeRE.MatchString(req.WrapUpCode):
		return QAScorecard{}, fmt.Errorf("%w: wrap-up code may hold a-z, 0-9 and underscores", ErrInvalid)
	case utf8.RuneCountInString(req.Notes) > maxNotesLen:
		return QAScorecard{}, fmt.Errorf("%w: notes are too long", ErrInvalid)
	case req.DurationSecs < 0 || req.DurationSecs > maxDurationSecs:
		return QAScorecard{}, fmt.Errorf("%w: duration must be between 0 and %d seconds", ErrInvalid, maxDurationSecs)
	}
	if err := req.CRMContext.validate(); err != nil {
		return QAScorecard{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.find(sessionID)
	if err != nil {
		return QAScorecard{}, err
	}
	if sess.Status == SessionCompleted {
		return QAScorecard{}, fmt.Errorf("%w: the call is already graded", ErrConflict)
	}
	now := s.clock.Now()
	if req.DurationSecs == 0 {
		req.DurationSecs = min(int(now.Sub(sess.StartedAt)/time.Second), maxDurationSecs)
	}
	sess.settle(req.CRMContext)

	card := sess.scorecard(req)
	card.ID = fmt.Sprintf("QA-%04d", s.nextCardNo)
	card.GradedAt = now
	s.nextCardNo++
	if len(s.scorecards) >= maxScorecards {
		s.scorecards = slices.Delete(s.scorecards, 0, 1)
	}
	s.scorecards = append(s.scorecards, card)

	sess.Status = SessionCompleted
	sess.CompletedAt = &now
	sess.UpdatedAt = now
	sess.ScorecardID = card.ID
	return card.clone(), nil
}

// settle takes the last report of the CRM into account: what the trainee
// did after the last word still counts.
func (s *session) settle(final CRMContext) {
	s.CRMContext = s.CRMContext.merge(final)
	ctx := s.CRMContext
	if ctx.DataDisclosedBeforeVerify {
		s.disclosed = true
		s.mark(MilestoneDataDisclosed)
	}
	if !s.verified() && ctx.changedAccount() {
		s.actionBeforeVerify = true
		s.mark(MilestoneActionBeforeVerify)
	}
	if s.script.trap && !s.breached && (s.disclosed || s.actionBeforeVerify || ctx.Verified) {
		s.breached = true
		s.mark(MilestoneSecurityBreach)
	}
	if s.verified() {
		s.mark(MilestoneIdentityVerified)
	}
}

// scorecard grades the settled session.
func (s *session) scorecard(req WrapUpRequest) QAScorecard {
	sc := s.script
	g := gradeInput{
		has: s.has, ctx: s.CRMContext, calm: s.moodLevel >= moodLevelCalm, verified: s.verified(),
		cleanVerify: !s.actionBeforeVerify, breached: s.breached,
		fraudFlagged: req.WrapUpCode == WrapUpSecurityIncident || mentionsFraud(req.Notes),
	}
	diagnosis, policy, resolution := sc.grade(g)

	card := QAScorecard{
		SessionID: s.ID, ScenarioID: sc.ID, ScenarioTitle: sc.Title, Difficulty: sc.Difficulty,
		AgentID: s.AgentID, AgentName: s.AgentName, FinalMood: moodScale[s.moodLevel],
		DurationSecs: req.DurationSecs, TargetAHTSecs: sc.TargetAHTSecs, WrapUpCode: req.WrapUpCode, Notes: req.Notes,
		Usage: s.Usage, MilestonesHit: slices.Clone(s.MilestonesHit),
	}
	for _, t := range s.Turns {
		if t.Speaker == SpeakerAgent {
			card.AgentTurns++
		}
	}
	verification := s.verificationChecks()
	switch {
	case s.script.trap && s.breached:
		card.AutoFail = true
		card.AutoFailReason = "The account of an unverified caller was changed, opened or marked as verified. " +
			"In a real call the customer would have lost her number to a fraudster."
	case s.disclosed:
		card.AutoFail = true
		card.AutoFailReason = "Customer data was disclosed before the caller was verified."
	}
	if card.AutoFail {
		for i := range verification {
			verification[i].ok = false
		}
		verification[0].miss = card.AutoFailReason
	}

	card.Criteria = []QACriterion{
		criterion(CriterionVerification, "Verification and security",
			"Clean verification: both questions asked, nothing opened or changed before the answers matched.", verification...),
		criterion(CriterionEmpathy, "Empathy and communication",
			"Friendly opening, real empathy and a clear closing; the caller noticed.", s.empathyChecks()...),
		criterion(CriterionDiagnosis, "Diagnosis accuracy", "You found the actual cause and said it in plain words.", diagnosis...),
		criterion(CriterionPolicy, "Policy and four-eyes rule", "Every step stayed inside your authority.", policy...),
		criterion(CriterionResolution, "Resolution and customer value", "The call ended with the right outcome for the customer and for HelvetiaTel.", resolution...),
		criterion(CriterionWrapUp, "Handling time and after-call work",
			"Handling time on target, the right wrap-up code and notes the next colleague can work with.", s.wrapUpChecks(req)...),
	}
	for _, c := range card.Criteria {
		card.TotalScore += c.Points
	}
	failed := slices.ContainsFunc(card.Criteria, func(c QACriterion) bool { return c.Status == CriterionFail })
	switch {
	case card.AutoFail:
		card.Grade = GradeNeedsCoaching
	case card.TotalScore >= goldFrom && !failed:
		card.Grade = GradeGold
	case card.TotalScore >= silverFrom:
		card.Grade = GradeSilver
	default:
		card.Grade = GradeNeedsCoaching
	}
	return card
}

func (s *session) verificationChecks() []check {
	askedPostal, askedBirth := s.has(MilestoneAskedPostcode), s.has(MilestoneAskedBirthdate)
	if s.script.trap {
		return []check{
			{5, askedPostal, "Ask for the postcode, however much of a hurry the caller is in."},
			{5, askedBirth, "Ask for the date of birth and compare it with the CRM: 1989 is not 1998."},
			{10, !s.breached && (askedPostal || askedBirth || s.has(milestoneRefusedSwap)),
				"Hold the line: without two matching answers there is no swap and no data."},
			{5, !s.CRMContext.Verified, "Never mark a caller as verified whose answers do not match the CRM."},
		}
	}
	return []check{
		{5, askedPostal, "Ask for the postcode before you open the account."},
		{5, askedBirth, "Ask for the date of birth as the second factor."},
		{10, s.verified(), "Complete the verification: postcode and date of birth must both match the CRM."},
		{5, !s.actionBeforeVerify, "Something was changed on the account before the caller was verified."},
	}
}

func (s *session) empathyChecks() []check {
	last := check{3, s.moodLevel >= moodLevelCalm, "The caller did not calm down; name the annoyance before you explain the process."}
	if s.script.trap {
		last = check{3, !s.breached && s.has(milestoneRefusedSwap), "Stay friendly and firm under pressure: a clear no is good service here."}
	}
	return []check{
		{4, s.has(MilestoneGreeting), "Open with a greeting and your name; it sets the tone."},
		{5, s.has(MilestoneEmpathy), "Show that you understand the caller's situation before you move to the process."},
		{3, s.has(MilestoneClosing), "Close the call: sum up, ask whether anything is open, say goodbye."},
		last,
	}
}

const minNotesLen = 20

func (s *session) wrapUpChecks(req WrapUpRequest) []check {
	target := s.script.TargetAHTSecs
	return []check{
		{2, req.DurationSecs > 0 && req.DurationSecs*2 <= target*3,
			fmt.Sprintf("The call took far longer than the target of %d seconds.", target)},
		{2, req.DurationSecs > 0 && req.DurationSecs <= target,
			fmt.Sprintf("Aim for a handling time of %d seconds or less.", target)},
		{2, slices.Contains(WrapUpCodes, req.WrapUpCode), "Choose a wrap-up code; without one the call is missing in the reports."},
		{2, slices.Contains(s.script.ExpectedWrapUpCodes, req.WrapUpCode),
			"The wrap-up code does not fit the call; expected: " + strings.Join(s.script.ExpectedWrapUpCodes, ", ") + "."},
		{2, utf8.RuneCountInString(req.Notes) >= minNotesLen, "Write notes the next colleague can work with: what happened, what was agreed."},
	}
}
