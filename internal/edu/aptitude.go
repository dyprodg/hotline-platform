package edu

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Mandate is a field of work an agent can take on besides the first line.
type Mandate string

// Mandates of the question bank.
const (
	MandateRetention      Mandate = "retention"
	MandateSecondLevel    Mandate = "second_level"
	MandateTechEscalation Mandate = "tech_escalation"
	MandateB2B            Mandate = "b2b"
)

func (Mandate) values() []string {
	return []string{"retention", "second_level", "tech_escalation", "b2b"}
}

// Mandates lists every mandate in display order.
var Mandates = []Mandate{MandateRetention, MandateSecondLevel, MandateTechEscalation, MandateB2B}

// bankQuestion is a question of the built-in bank with its answer.
type bankQuestion struct {
	id          string
	mandate     Mandate
	question    Text
	options     []Text
	correct     int
	explanation Text
}

// AptitudeQuestion is a question as the learner gets it, in one language
// and without the answer.
type AptitudeQuestion struct {
	ID       string   `json:"id"`
	Mandate  Mandate  `json:"mandate"`
	Language Language `json:"language"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// AptitudeResult is the feedback on one answer. It carries no score of a
// call on purpose: aptitude questions never touch one.
type AptitudeResult struct {
	QuestionID   string  `json:"question_id"`
	Mandate      Mandate `json:"mandate"`
	Correct      bool    `json:"correct"`
	CorrectIndex int     `json:"correct_index"`
	Explanation  string  `json:"explanation"`
}

// aptitudeAnswer is the latest answer to a question.
type aptitudeAnswer struct {
	correct bool
	at      time.Time
}

func aptitudeLang(l Language) (Language, error) {
	if l == "" {
		return LangDE, nil
	}
	if !validEnum(l) {
		return "", fmt.Errorf("%w: language %q", ErrInvalid, l)
	}
	return l, nil
}

// NextAptitude draws a random question. Questions the learner has not
// answered come first, after that the one answered longest ago. An empty
// mandate draws from all of them.
func (e *Engine) NextAptitude(learnerID string, mandate Mandate, lang Language) (AptitudeQuestion, error) {
	if err := checkLearner(learnerID); err != nil {
		return AptitudeQuestion{}, err
	}
	lang, err := aptitudeLang(lang)
	if err != nil {
		return AptitudeQuestion{}, err
	}
	if mandate != "" && !validEnum(mandate) {
		return AptitudeQuestion{}, fmt.Errorf("%w: mandate %q", ErrInvalid, mandate)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	answers := e.aptitude[learnerID]
	var fresh, old []bankQuestion
	for _, q := range aptitudeBank {
		if mandate != "" && q.mandate != mandate {
			continue
		}
		if _, ok := answers[q.id]; ok {
			old = append(old, q)
		} else {
			fresh = append(fresh, q)
		}
	}
	var q bankQuestion
	if len(fresh) > 0 {
		q = fresh[rand.IntN(len(fresh))]
	} else {
		q = slices.MinFunc(old, func(a, b bankQuestion) int { return answers[a.id].at.Compare(answers[b.id].at) })
	}
	out := AptitudeQuestion{ID: q.id, Mandate: q.mandate, Language: lang, Question: q.question.In(lang)}
	for _, o := range q.options {
		out.Options = append(out.Options, o.In(lang))
	}
	return out, nil
}

// AnswerAptitude records an answer. The latest answer to a question counts,
// so a learner can grow. Practice calls, their score and XP stay untouched.
func (e *Engine) AnswerAptitude(learnerID, questionID string, answer int, lang Language) (AptitudeResult, error) {
	if err := checkLearner(learnerID); err != nil {
		return AptitudeResult{}, err
	}
	lang, err := aptitudeLang(lang)
	if err != nil {
		return AptitudeResult{}, err
	}
	q, ok := find(aptitudeBank, func(q bankQuestion) bool { return q.id == questionID })
	if !ok {
		return AptitudeResult{}, fmt.Errorf("%w: question %q", ErrNotFound, questionID)
	}
	if answer < 0 || answer >= len(q.options) {
		return AptitudeResult{}, fmt.Errorf("%w: answer %d is not an option", ErrInvalid, answer)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.aptitude[learnerID] == nil {
		e.aptitude[learnerID] = map[string]aptitudeAnswer{}
	}
	correct := answer == q.correct
	e.aptitude[learnerID][q.id] = aptitudeAnswer{correct: correct, at: e.clock.Now()}
	return AptitudeResult{QuestionID: q.id, Mandate: q.mandate, Correct: correct, CorrectIndex: q.correct, Explanation: q.explanation.In(lang)}, nil
}

// Badge sums up a readiness.
type Badge string

// Badges. Recommended means: a good candidate to be trained for the
// mandate next; developing is everything below, also without any data.
const (
	BadgeReady       Badge = "ready"
	BadgeRecommended Badge = "recommended"
	BadgeDeveloping  Badge = "developing"

	readyFrom       = 80
	recommendedFrom = 50
)

func badgeFor(score int) Badge {
	switch {
	case score >= readyFrom:
		return BadgeReady
	case score >= recommendedFrom:
		return BadgeRecommended
	}
	return BadgeDeveloping
}

// Readiness is how far a learner is for one mandate.
type Readiness struct {
	Mandate Mandate `json:"mandate"`
	Score   int     `json:"score"` // 0 to 100
	Badge   Badge   `json:"badge"`
	// Evidence is false when nothing was answered or practised yet: the 0
	// then says nothing about the person.
	Evidence bool `json:"evidence"`
}

// BoardRow is one learner on the suitability board. The alias is made for
// the board and leads neither to the pseudonym nor to a person.
type BoardRow struct {
	Alias         string      `json:"alias"`
	Mandates      []Readiness `json:"mandates"`
	OpenMissions  int         `json:"open_missions"`
	Recordings    int         `json:"recordings"`
	WBTCompliance int         `json:"wbt_compliance"` // percent of the mandatory modules
}

// MandateSummary is a mandate across the team.
type MandateSummary struct {
	Mandate     Mandate `json:"mandate"`
	Average     int     `json:"average"` // of the learners with evidence
	Learners    int     `json:"learners"`
	Ready       int     `json:"ready"`
	Recommended int     `json:"recommended"`
	Developing  int     `json:"developing"`
}

// Board is the suitability board of a pack. Rows are sorted by alias, not
// by score: it is not a ranking.
type Board struct {
	PackID        string           `json:"pack_id"`
	GeneratedAt   time.Time        `json:"generated_at"`
	Team          []MandateSummary `json:"team"`
	WBTCompliance int              `json:"wbt_compliance"`
	Learners      []BoardRow       `json:"learners"`
}

// trains reports whether a practice call prepares for a mandate. It reads
// the pack only, so it works for every client.
func trains(pack *Pack, s Scenario, m Mandate) bool {
	switch m {
	case MandateRetention:
		return s.Category == "retention"
	case MandateTechEscalation:
		return s.Category == "technical"
	case MandateSecondLevel:
		r, _ := find(pack.QARubrics, func(r QARubric) bool { return r.ID == s.RubricID })
		return r.Level == RubricL2Compliance
	case MandateB2B:
		p, _ := find(pack.Personas, func(p Persona) bool { return p.ID == s.PersonaID })
		return p.Segment == "business"
	}
	return false
}

// readiness is half the share of right answers in the question bank and
// half the mean best score of the calls that train the mandate. What was
// not tried counts as 0. A pack without such calls leaves the questions.
func (e *Engine) readiness(learnerID string, pack *Pack, m Mandate) Readiness {
	questions, right, answered := 0, 0, 0
	for _, q := range aptitudeBank {
		if q.mandate != m {
			continue
		}
		questions++
		if a, ok := e.aptitude[learnerID][q.id]; ok {
			answered++
			if a.correct {
				right++
			}
		}
	}
	calls, sum, played := 0, 0, 0
	best := e.learner(learnerID, pack.ID).best
	for _, s := range pack.Scenarios {
		if !trains(pack, s, m) {
			continue
		}
		calls++
		if score, ok := best[s.ID]; ok {
			played++
			sum += score
		}
	}
	score := 100 * right / questions
	if calls > 0 {
		score = (score + sum/calls) / 2
	}
	return Readiness{Mandate: m, Score: score, Badge: badgeFor(score), Evidence: answered+played > 0}
}

func (e *Engine) alias(learnerID string) string {
	mac := hmac.New(sha256.New, e.aliasKey)
	mac.Write([]byte(learnerID))
	return fmt.Sprintf("Agent %X", mac.Sum(nil)[:4])
}

func (e *Engine) boardRow(learnerID string, pack *Pack) BoardRow {
	row := BoardRow{Alias: e.alias(learnerID), WBTCompliance: 100}
	for _, m := range Mandates {
		row.Mandates = append(row.Mandates, e.readiness(learnerID, pack, m))
	}
	for _, m := range e.missions {
		if m.of(learnerKey{learnerID, pack.ID}) && m.Status == MissionOpen {
			row.OpenMissions++
		}
	}
	for _, r := range e.recordings {
		if r.learnerID == learnerID && r.PackID == pack.ID {
			row.Recordings++
		}
	}
	if must := e.mandatory(pack); len(must) > 0 {
		done, passed := 0, e.learner(learnerID, pack.ID).wbts
		for _, c := range must {
			if passed[c.WBTID] {
				done++
			}
		}
		row.WBTCompliance = 100 * done / len(must)
	}
	return row
}

// Board returns the suitability of everyone who has trained with a pack.
func (e *Engine) Board(packID string) (Board, error) {
	return e.board(packID, func() []string {
		seen := map[string]bool{}
		for k := range e.progress {
			seen[k.learnerID] = seen[k.learnerID] || k.packID == packID
		}
		for k := range e.desks {
			seen[k.learnerID] = seen[k.learnerID] || k.packID == packID
		}
		for id := range e.aptitude {
			seen[id] = true
		}
		var ids []string
		for id, here := range seen {
			if here {
				ids = append(ids, id)
			}
		}
		return ids
	})
}

// OwnBoard returns the board with the row of one learner only: exactly what
// a team leader sees of them.
func (e *Engine) OwnBoard(learnerID, packID string) (Board, error) {
	if err := checkLearner(learnerID); err != nil {
		return Board{}, err
	}
	return e.board(packID, func() []string { return []string{learnerID} })
}

func (e *Engine) board(packID string, learners func() []string) (Board, error) {
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return Board{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	b := Board{PackID: packID, GeneratedAt: e.clock.Now(), Learners: []BoardRow{}, WBTCompliance: 100}
	for _, id := range learners() {
		b.Learners = append(b.Learners, e.boardRow(id, pack))
	}
	slices.SortFunc(b.Learners, func(a, b BoardRow) int { return strings.Compare(a.Alias, b.Alias) })
	for i, m := range Mandates {
		sum := MandateSummary{Mandate: m}
		for _, row := range b.Learners {
			r := row.Mandates[i]
			if !r.Evidence {
				continue
			}
			sum.Learners++
			sum.Average += r.Score
			switch r.Badge {
			case BadgeReady:
				sum.Ready++
			case BadgeRecommended:
				sum.Recommended++
			case BadgeDeveloping:
				sum.Developing++
			}
		}
		if sum.Learners > 0 {
			sum.Average /= sum.Learners
		}
		b.Team = append(b.Team, sum)
	}
	if n := len(b.Learners); n > 0 {
		total := 0
		for _, row := range b.Learners {
			total += row.WBTCompliance
		}
		b.WBTCompliance = total / n
	}
	return b, nil
}
