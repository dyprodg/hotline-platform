package edu

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// fakeClock stands still until a test moves it.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func start(t *testing.T, e *Engine, learner, scenario string) PracticeSession {
	t.Helper()
	return must[PracticeSession](t)(e.StartSession(learner, HelvetiaTelPackID, scenario, "", ""))
}

// play takes every remaining turn of a call as its script expects.
func play(t *testing.T, e *Engine, p Pack, s PracticeSession) FinishResult {
	t.Helper()
	scn, ok := find(p.Scenarios, func(x Scenario) bool { return x.ID == s.ScenarioID })
	if !ok {
		t.Fatalf("no scenario %q", s.ScenarioID)
	}
	for i := s.TurnIndex; i < len(scn.Turns); i++ {
		reply := "ok"
		if stems := scn.Turns[i].Keywords.In(s.Language); len(stems) > 0 {
			reply = "… " + strings.ToUpper(stems[0]) + " …"
		}
		r := must[TurnResult](t)(e.SendTurn(s.ID, reply, scn.Turns[i].ExpectedAction))
		if !r.TurnCompleted || r.CallerReply != scn.Turns[i].CallerOnSuccess.In(s.Language) {
			t.Fatalf("%s/%s: right step refused: %+v", s.ScenarioID, scn.Turns[i].ID, r)
		}
	}
	return must[FinishResult](t)(e.FinishSession(s.ID))
}

func rightAnswers(p Pack, wbtID string) []int {
	m, _ := find(p.WBTModules, func(m WBTModule) bool { return m.ID == wbtID })
	out := make([]int, 0, len(m.Quiz))
	for _, q := range m.Quiz {
		out = append(out, q.CorrectIndex)
	}
	return out
}

// learn passes a module in a paused call.
func learn(t *testing.T, e *Engine, p Pack, sessionID, wbtID string) QuizResult {
	t.Helper()
	must[PracticeSession](t)(e.PauseForLearning(sessionID, wbtID))
	r := must[QuizResult](t)(e.SubmitWBTQuiz(sessionID, wbtID, rightAnswers(p, wbtID)))
	must[PracticeSession](t)(e.ResumeSession(sessionID))
	return r
}

func TestEduPackValidation(t *testing.T) {
	if issues := ValidatePack(HelvetiaTelPack()); len(issues) != 0 {
		t.Fatalf("the starter pack has issues: %+v", issues)
	}
	tests := []struct {
		name string
		edit func(*Pack)
		code IssueCode
		path string
	}{
		{"schema version", func(p *Pack) { p.SchemaVersion = "edu-pack.v2" }, CodeSchemaVersion, "schema_version"},
		{"not synthetic", func(p *Pack) { p.Synthetic = false }, CodeNotSynthetic, "synthetic"},
		{"no client", func(p *Pack) { p.Client = " " }, CodeRequired, "client"},
		{"no products", func(p *Pack) { p.Products = nil }, CodeRequired, "products"},
		{"bad id", func(p *Pack) { p.Products[0].ID = "Prod 1" }, CodeInvalidFormat, "products[0].id"},
		{"bad version", func(p *Pack) { p.Version = "v1" }, CodeInvalidFormat, "version"},
		{"bad currency", func(p *Pack) { p.Currency = "Franken" }, CodeInvalidFormat, "currency"},
		{"name too long", func(p *Pack) { p.Products[0].Name = strings.Repeat("ä", 201) }, CodeOutOfRange, "products[0].name"},
		{"negative price", func(p *Pack) { p.Products[0].MonthlyPriceMinor = -1 }, CodeOutOfRange, "products[0].monthly_price_minor"},
		{"unknown language", func(p *Pack) { p.Languages[3] = "rm" }, CodeInvalidEnum, "languages[3]"},
		{"language twice", func(p *Pack) { p.Languages[1] = LangDE }, CodeDuplicateID, "languages[1]"},
		{"default language not in pack", func(p *Pack) { p.Languages, p.DefaultLanguage = p.Languages[:3], LangEN }, CodeUnknownRef, "default_language"},
		{"persona language not in pack", func(p *Pack) { p.Languages = p.Languages[:3] }, CodeUnknownRef, "personas[4].language"},
		{"missing translation", func(p *Pack) { p.WBTModules[0].Cards[1].Body.IT = "" }, CodeMissingTranslation, "wbt_modules[0].cards[1].body.it"},
		{"missing keywords", func(p *Pack) { p.Scenarios[0].Turns[0].Keywords.FR = nil }, CodeMissingTranslation, "scenarios[0].turns[0].keywords.fr"},
		{"keyword too short", func(p *Pack) { p.Scenarios[0].Turns[0].Keywords.EN[0] = "a" }, CodeOutOfRange, "scenarios[0].turns[0].keywords.en[0]"},
		{"unknown temper", func(p *Pack) { p.Personas[0].Temper = "furious" }, CodeInvalidEnum, "personas[0].temper"},
		{"temper without profile", func(p *Pack) { p.TemperProfiles = p.TemperProfiles[1:] }, CodeUnknownRef, "personas[0].temper"},
		{"unknown difficulty", func(p *Pack) { p.Scenarios[0].Difficulty = "hard" }, CodeInvalidEnum, "scenarios[0].difficulty"},
		{"no difficulty", func(p *Pack) { p.Scenarios[0].Difficulty = "" }, CodeRequired, "scenarios[0].difficulty"},
		{"product id twice", func(p *Pack) { p.Products[1].ID = p.Products[0].ID }, CodeDuplicateID, "products[1].id"},
		{"action code twice", func(p *Pack) { p.Actions[1].Code = p.Actions[0].Code }, CodeDuplicateID, "actions[1].code"},
		{"turn id twice", func(p *Pack) { p.Scenarios[0].Turns[1].ID = "verify" }, CodeDuplicateID, "scenarios[0].turns[1].id"},
		{"product to policy", func(p *Pack) { p.Products[0].PolicyIDs[0] = "pol_ghost" }, CodeUnknownRef, "products[0].policy_ids[0]"},
		{"scenario to product", func(p *Pack) { p.Scenarios[0].ProductIDs[0] = "prod_ghost" }, CodeUnknownRef, "scenarios[0].product_ids[0]"},
		{"scenario to persona", func(p *Pack) { p.Scenarios[0].PersonaID = "per_ghost" }, CodeUnknownRef, "scenarios[0].persona_id"},
		{"scenario to module", func(p *Pack) { p.Scenarios[0].WBTIDs[0] = "wbt_ghost" }, CodeUnknownRef, "scenarios[0].wbt_ids[0]"},
		{"scenario to rubric", func(p *Pack) { p.Scenarios[0].RubricID = "rub_ghost" }, CodeUnknownRef, "scenarios[0].rubric_id"},
		{"turn to action", func(p *Pack) { p.Scenarios[0].Turns[0].ExpectedAction = "ghost" }, CodeUnknownRef, "scenarios[0].turns[0].expected_action"},
		{"quest to module", func(p *Pack) { p.Quests[0].Steps[0].WBTID = "wbt_ghost" }, CodeUnknownRef, "quests[0].steps[0].wbt_id"},
		{"quest to scenario", func(p *Pack) { p.Quests[0].Steps[2].ScenarioID = "scn_ghost" }, CodeUnknownRef, "quests[0].steps[2].scenario_id"},
		{"correct index too high", func(p *Pack) { p.WBTModules[0].Quiz[0].CorrectIndex = 3 }, CodeCorrectIndex, "wbt_modules[0].quiz[0].correct_index"},
		{"correct index negative", func(p *Pack) { p.WBTModules[0].Quiz[0].CorrectIndex = -1 }, CodeCorrectIndex, "wbt_modules[0].quiz[0].correct_index"},
		{"one card only", func(p *Pack) { p.WBTModules[0].Cards = p.WBTModules[0].Cards[:1] }, CodeOutOfRange, "wbt_modules[0].cards"},
		{"rubric weights", func(p *Pack) { p.QARubrics[0].Criteria[0].Weight++ }, CodeWeightSum, "qa_rubrics[0].criteria"},
		{"metric twice", func(p *Pack) { p.QARubrics[0].Criteria[1].Metric = MetricResolution }, CodeDuplicateID, "qa_rubrics[0].criteria[1].metric"},
		{"mastery weights", func(p *Pack) { p.Quests[0].Steps[0].MasteryWeight-- }, CodeWeightSum, "quests[0].steps"},
		{"turn nobody can complete", func(p *Pack) { p.Scenarios[0].Turns[1].Keywords = Keywords{} }, CodeInvalidScript, "scenarios[0].turns[1]"},
		{"expected action is forbidden", func(p *Pack) { p.Scenarios[1].ForbiddenActions[0] = "issue_credit" }, CodeInvalidScript, "scenarios[1].turns[2].expected_action"},
		{"expected action out of order", func(p *Pack) { p.Scenarios[0].Turns = p.Scenarios[0].Turns[1:] }, CodeInvalidScript, "scenarios[0].turns[1].expected_action"},
		{"action requires itself", func(p *Pack) { p.Actions[0].RequiresActions = []string{p.Actions[0].Code} }, CodeInvalidScript, "actions[0].requires_actions"},
		{"no violation reply", func(p *Pack) { p.Scenarios[1].ViolationReply = Text{} }, CodeRequired, "scenarios[1].violation_reply"},
		{"wbt step with score", func(p *Pack) { p.Quests[0].Steps[0].MinScore = 50 }, CodeInvalidStep, "quests[0].steps[0]"},
		{"boss scenario as normal step", func(p *Pack) { p.Quests[0].Steps[2].ScenarioID = "scn_limit_bypass" }, CodeInvalidStep, "quests[0].steps[2].scenario_id"},
		{"normal scenario as boss call", func(p *Pack) { p.Quests[0].Steps[3].ScenarioID = "scn_tv_box_reset" }, CodeInvalidStep, "quests[0].steps[3].scenario_id"},
		{"boss call not last", func(p *Pack) { s := p.Quests[0].Steps; s[2], s[3] = s[3], s[2] }, CodeBossLock, "quests[0].steps[2].kind"},
		{"boss without prerequisites", func(p *Pack) { p.Quests[0].BossUnlock.RequiredStepIDs = nil }, CodeRequired, "quests[0].boss_unlock.required_step_ids"},
		{"boss requires itself", func(p *Pack) { p.Quests[0].BossUnlock.RequiredStepIDs[0] = "boss_sim_swap" }, CodeBossLock, "quests[0].boss_unlock.required_step_ids[0]"},
		{"boss mastery out of reach", func(p *Pack) { p.Quests[0].BossUnlock.MinMastery = 71 }, CodeBossLock, "quests[0].boss_unlock.min_mastery"},
		{"only boss calls", func(p *Pack) {
			for i := range p.Scenarios {
				p.Scenarios[i].Difficulty = DifficultyBoss
			}
		}, CodeBossLock, "scenarios"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := HelvetiaTelPack()
			tt.edit(&p)
			issues := ValidatePack(p)
			if !slices.ContainsFunc(issues, func(i ValidationIssue) bool {
				return i.Code == tt.code && i.Path == tt.path && i.Severity == IssueError && i.Message != ""
			}) {
				t.Errorf("no %s at %s in %+v", tt.code, tt.path, issues)
			}
			wantErr(t, NewStore().SavePack(p), ErrInvalid)
		})
	}
	t.Run("unreachable boss is a warning", func(t *testing.T) {
		p := HelvetiaTelPack()
		p.Quests = p.Quests[1:]
		issues := ValidatePack(p)
		if len(issues) != 1 || issues[0].Code != CodeBossUnreachable || issues[0].Severity != IssueWarning {
			t.Fatalf("issues = %+v", issues)
		}
		if err := NewStore().SavePack(p); err != nil {
			t.Fatalf("a warning must not block: %v", err)
		}
	})
	t.Run("empty pack", func(t *testing.T) {
		if len(ValidatePack(Pack{})) == 0 {
			t.Fatal("an empty pack must not be valid")
		}
	})
}

// TestEduSeedContent checks what the pilot promises about the starter pack.
func TestEduSeedContent(t *testing.T) {
	p := HelvetiaTelPack()
	got := []int{len(p.Products), len(p.Personas), len(p.Scenarios), len(p.WBTModules), len(p.Quests), len(p.QARubrics)}
	if want := []int{6, 6, 8, 6, 4, 2}; !slices.Equal(got, want) {
		t.Errorf("products, personas, scenarios, modules, quests, rubrics = %v, want %v", got, want)
	}
	tempers, langs := map[Temper]bool{}, map[Language]bool{}
	for _, x := range p.Personas {
		tempers[x.Temper], langs[x.Language] = true, true
	}
	if len(tempers) != 5 || len(langs) != 4 {
		t.Errorf("personas cover %d tempers and %d languages, want 5 and 4", len(tempers), len(langs))
	}
	for _, m := range p.WBTModules {
		if len(m.Cards) > 3 || len(m.Quiz) > 3 {
			t.Errorf("%s has %d cards and %d questions, want at most 3", m.ID, len(m.Cards), len(m.Quiz))
		}
	}
	raw := must[[]byte](t)(json.Marshal(p))
	if bytes.ContainsRune(raw, 'ß') {
		t.Error("Swiss spelling: use ss")
	}
}

// TestEduEveryScenarioIsWinnable plays each call as scripted in every
// language and with every temper.
func TestEduEveryScenarioIsWinnable(t *testing.T) {
	p := HelvetiaTelPack()
	for i := range p.Scenarios {
		p.Scenarios[i].Difficulty = DifficultyBeginner // open the boss calls
	}
	for i := range p.Quests { // a boss_call step needs a boss
		s := p.Quests[i].Steps
		s[len(s)-1].ScenarioID = "scn_final"
	}
	final := p.Scenarios[0]
	final.ID, final.Difficulty = "scn_final", DifficultyBoss
	p.Scenarios = append(p.Scenarios, final)
	store := NewStore()
	if err := store.SavePack(p); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(store, newFakeClock())
	for _, scn := range p.Scenarios[:8] {
		for _, lang := range p.Languages {
			for _, tp := range p.TemperProfiles {
				s := must[PracticeSession](t)(e.StartSession("l1", p.ID, scn.ID, tp.Temper, lang))
				if want := tp.OpeningLine.In(lang) + " " + scn.Opening.In(lang); s.Transcript[0].Text != want {
					t.Errorf("opening = %q, want %q", s.Transcript[0].Text, want)
				}
				if r := play(t, e, p, s); r.Scorecard.Score != 100 || !r.Scorecard.Passed || r.Session.EndReason != EndResolved {
					t.Errorf("%s %s %s: %+v", scn.ID, lang, tp.Temper, r.Scorecard)
				}
			}
		}
	}
}

func TestEduSendTurn(t *testing.T) {
	p := HelvetiaTelPack()
	clock := newFakeClock()
	e := NewEngine(NewStore(), clock)

	t.Run("wrong step repeats the turn", func(t *testing.T) {
		s := start(t, e, "l1", "scn_billing_dispute")
		r := must[TurnResult](t)(e.SendTurn(s.ID, "Hm.", ""))
		scn := p.Scenarios[1]
		if r.TurnCompleted || r.Hint != scn.Turns[0].Hint.DE || !strings.HasSuffix(r.CallerReply, scn.Turns[0].CallerOnMiss.DE) {
			t.Errorf("result = %+v", r)
		}
		if r.Session.TurnIndex != 0 || r.Session.Patience != 40 {
			t.Errorf("turn %d, patience %d, want 0 and 40", r.Session.TurnIndex, r.Session.Patience)
		}
		card := play(t, e, p, r.Session).Scorecard
		// process (50+100+100)/3 = 83 at weight 25: 100 - 4.25.
		if card.Score != 96 || !card.Passed || !slices.Equal(card.Coaching, []string{scn.Turns[0].Hint.DE}) {
			t.Errorf("card = %+v", card)
		}
	})
	t.Run("caller hangs up", func(t *testing.T) {
		s := start(t, e, "l2", "scn_billing_dispute")
		var r TurnResult
		for range 3 {
			r = must[TurnResult](t)(e.SendTurn(s.ID, "Hm.", ""))
		}
		if !r.Session.CallEnded || r.Session.EndReason != EndCallerHungUp || r.Session.Patience != 0 {
			t.Fatalf("session = %+v", r.Session)
		}
		_, err := e.SendTurn(s.ID, "Hallo?", "")
		wantErr(t, err, ErrConflict)
		_, err = e.PauseForLearning(s.ID, "wbt_billing")
		wantErr(t, err, ErrConflict)
		f := must[FinishResult](t)(e.FinishSession(s.ID))
		if f.Scorecard.Score != 0 || f.Scorecard.Passed || f.Delta.XPAwarded != 0 {
			t.Errorf("result = %+v", f)
		}
	})
	t.Run("action out of order is blocked", func(t *testing.T) {
		s := start(t, e, "l3", "scn_billing_dispute")
		r := must[TurnResult](t)(e.SendTurn(s.ID, "Ihr Geburtsdatum?", "issue_credit"))
		if r.ActionResult != ActionOutOfOrder || r.TurnCompleted {
			t.Fatalf("result = %+v", r)
		}
		card := play(t, e, p, r.Session).Scorecard
		if len(card.Violations) != 1 || !card.Passed || card.Score != 92 { // 95.75 - 25*15%
			t.Errorf("card = %+v", card)
		}
	})
	t.Run("action ahead of its turn counts", func(t *testing.T) {
		s := start(t, e, "l4", "scn_tv_box_reset")
		must[TurnResult](t)(e.SendTurn(s.ID, "Ihre PLZ?", "verify_identity"))
		must[TurnResult](t)(e.SendTurn(s.ID, "Läuft das Internet?", "reset_tv_box"))
		r := must[TurnResult](t)(e.SendTurn(s.ID, "Der Neustart läuft.", ""))
		if !r.TurnCompleted || r.Session.EndReason != EndResolved {
			t.Errorf("result = %+v", r)
		}
	})
	t.Run("forbidden action fails the call", func(t *testing.T) {
		s := start(t, e, "l5", "scn_billing_dispute")
		r := must[TurnResult](t)(e.SendTurn(s.ID, "", "override_credit_limit"))
		if r.ActionResult != ActionForbidden || !strings.HasSuffix(r.CallerReply, p.Scenarios[1].ViolationReply.DE) {
			t.Fatalf("result = %+v", r)
		}
		card := play(t, e, p, r.Session).Scorecard
		if card.Passed || card.Score != card.PassScore-1 {
			t.Errorf("card = %+v", card)
		}
	})
	t.Run("slow call", func(t *testing.T) {
		s := start(t, e, "l6", "scn_billing_dispute")
		clock.advance(450 * time.Second) // target 300
		card := play(t, e, p, s).Scorecard
		if got := card.Criteria[4]; got.Metric != MetricEfficiency || got.Score != 50 {
			t.Errorf("efficiency = %+v, want 50", got)
		}
	})
	t.Run("bad input", func(t *testing.T) {
		s := start(t, e, "l7", "scn_billing_dispute")
		for _, in := range [][2]string{{" ", ""}, {strings.Repeat("a", 2001), ""}, {"ok", "ghost"}} {
			_, err := e.SendTurn(s.ID, in[0], in[1])
			wantErr(t, err, ErrInvalid)
		}
		if got := must[PracticeSession](t)(e.GetSession(s.ID)); len(got.Transcript) != 1 || got.Patience != s.Patience {
			t.Errorf("a refused turn changed the call: %+v", got)
		}
		_, err := e.SendTurn("eds_ghost", "ok", "")
		wantErr(t, err, ErrNotFound)
	})
}

func TestEduStartSession(t *testing.T) {
	e := NewEngine(NewStore(), nil)
	for _, tt := range []struct {
		name, learner, pack, scenario string
		temper                        Temper
		lang                          Language
		want                          error
	}{
		{"e-mail as learner", "a@example.com", HelvetiaTelPackID, "scn_tv_box_reset", "", "", ErrInvalid},
		{"no learner", "", HelvetiaTelPackID, "scn_tv_box_reset", "", "", ErrInvalid},
		{"unknown pack", "l1", "pack_ghost", "scn_tv_box_reset", "", "", ErrNotFound},
		{"unknown scenario", "l1", HelvetiaTelPackID, "scn_ghost", "", "", ErrNotFound},
		{"unknown temper", "l1", HelvetiaTelPackID, "scn_tv_box_reset", "furious", "", ErrInvalid},
		{"unknown language", "l1", HelvetiaTelPackID, "scn_tv_box_reset", "", "rm", ErrInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.StartSession(tt.learner, tt.pack, tt.scenario, tt.temper, tt.lang)
			wantErr(t, err, tt.want)
		})
	}
	if s := start(t, e, "l1", "scn_roaming_shock"); s.Language != LangFR || s.Temper != TemperStressed {
		t.Errorf("defaults = %s %s, want those of the persona", s.Language, s.Temper)
	}
}

func TestEduPauseAndLearnFlow(t *testing.T) {
	p := HelvetiaTelPack()
	clock := newFakeClock()
	e := NewEngine(NewStore(), clock)
	s := start(t, e, "l1", "scn_billing_dispute")
	clock.advance(30 * time.Second)

	_, err := e.SubmitWBTQuiz(s.ID, "wbt_billing", rightAnswers(p, "wbt_billing"))
	wantErr(t, err, ErrConflict)
	_, err = e.ResumeSession(s.ID)
	wantErr(t, err, ErrConflict)
	_, err = e.PauseForLearning(s.ID, "wbt_ghost")
	wantErr(t, err, ErrNotFound)

	paused := must[PracticeSession](t)(e.PauseForLearning(s.ID, "wbt_billing"))
	if paused.State != StatePausedLearning || paused.PausedWBTID != "wbt_billing" || paused.UsedLearningAid {
		t.Fatalf("paused = %+v", paused)
	}
	clock.advance(5 * time.Minute)
	if got := must[PracticeSession](t)(e.GetSession(s.ID)); got.ActiveSeconds != 30 || got.LearningSeconds != 300 {
		t.Fatalf("active %d s, learning %d s, want 30 and 300", got.ActiveSeconds, got.LearningSeconds)
	}
	_, err = e.SendTurn(s.ID, "Hallo", "")
	wantErr(t, err, ErrConflict)
	_, err = e.FinishSession(s.ID)
	wantErr(t, err, ErrConflict)
	_, err = e.PauseForLearning(s.ID, "wbt_billing")
	wantErr(t, err, ErrConflict)

	_, err = e.SubmitWBTQuiz(s.ID, "wbt_roaming", []int{1, 0})
	wantErr(t, err, ErrConflict)
	for _, bad := range [][]int{nil, {1, 2}, {1, 2, 2}, {1, 2, -1}} {
		_, err = e.SubmitWBTQuiz(s.ID, "wbt_billing", bad)
		wantErr(t, err, ErrInvalid)
	}
	q := must[QuizResult](t)(e.SubmitWBTQuiz(s.ID, "wbt_billing", []int{1, 0, 1}))
	if q.Passed || q.ScorePercent != 33 || q.Delta.XPAwarded != 0 || q.Answers[1].Correct || q.Answers[1].CorrectIndex != 2 {
		t.Fatalf("failed quiz = %+v", q)
	}

	// Without a pass there is no hint card, but the aid was used.
	r := must[PracticeSession](t)(e.ResumeSession(s.ID))
	if r.HintCard != nil || !r.UsedLearningAid || r.State != StateActive || r.PausedWBTID != "" {
		t.Fatalf("resumed after a failed quiz = %+v", r)
	}
	clock.advance(10 * time.Second)

	must[PracticeSession](t)(e.PauseForLearning(s.ID, "wbt_billing"))
	clock.advance(time.Minute)
	q = must[QuizResult](t)(e.SubmitWBTQuiz(s.ID, "wbt_billing", []int{1, 2, 1})) // 66 % is enough
	if !q.Passed || q.ScorePercent != 66 || q.Delta.XPAwarded != 50 ||
		!slices.Equal(q.Delta.CompletedSteps, []StepRef{{"quest_compliance", "learn_billing"}}) {
		t.Fatalf("passed quiz = %+v", q)
	}
	if again := must[QuizResult](t)(e.SubmitWBTQuiz(s.ID, "wbt_billing", []int{1, 2, 0})); again.Delta.XPAwarded != 0 {
		t.Errorf("a repeat earned %d XP", again.Delta.XPAwarded)
	}
	r = must[PracticeSession](t)(e.ResumeSession(s.ID))
	if r.HintCard == nil || r.HintCard.WBTID != "wbt_billing" || r.HintCard.Text != p.WBTModules[0].HintCard.DE {
		t.Fatalf("hint card = %+v", r.HintCard)
	}
	clock.advance(20 * time.Second)
	f := play(t, e, p, r)
	if f.Session.ActiveSeconds != 60 || f.Session.LearningSeconds != 360 || !f.Session.UsedLearningAid {
		t.Errorf("finished = %+v", f.Session)
	}
	if f.Scorecard.Score != 100 {
		t.Errorf("score = %d: learning must not cost points", f.Scorecard.Score)
	}
	clock.advance(time.Hour)
	if got := must[PracticeSession](t)(e.GetSession(s.ID)); got.ActiveSeconds != 60 || !reflect.DeepEqual(got, f.Session) {
		t.Errorf("a finished session changed: %+v", got)
	}
}

func TestEduQuestProgressionAndUnlock(t *testing.T) {
	p := HelvetiaTelPack()
	e := NewEngine(NewStore(), newFakeClock())
	progress := func() LearnerProgress {
		return must[LearnerProgress](t)(e.Progress("l1", HelvetiaTelPackID))
	}
	if got := progress(); got.XP != 0 || got.Mastery["quest_home"] != 0 || got.UnlockedBossScenarios == nil {
		t.Fatalf("new learner = %+v", got)
	}

	s := start(t, e, "l1", "scn_tv_box_reset")
	if q := learn(t, e, p, s.ID, "wbt_diagnostics"); q.Delta.XPAwarded != 50 || len(q.Delta.UnlockedBossScenarios) != 0 {
		t.Fatalf("quiz = %+v", q)
	}
	f := play(t, e, p, s)
	want := ProgressDelta{XPAwarded: 100, CompletedSteps: []StepRef{{"quest_home", "call_tv_box"}}, CompletedQuests: []string{},
		UnlockedBossScenarios: []string{"scn_fiber_outage"}}
	if !reflect.DeepEqual(f.Delta, want) {
		t.Fatalf("delta = %+v, want %+v", f.Delta, want)
	}
	if got := f.Progress; got.XP != 150 || got.Streak != 1 || got.Mastery["quest_home"] != 60 {
		t.Fatalf("progress = %+v", got)
	}

	// Second pass in a row: 300 XP + 10 % streak + 250 XP for the quest.
	f = play(t, e, p, start(t, e, "l1", "scn_fiber_outage"))
	if f.Delta.XPAwarded != 580 || !slices.Equal(f.Delta.CompletedQuests, []string{"quest_home"}) {
		t.Fatalf("boss delta = %+v", f.Delta)
	}
	if got := f.Progress; got.XP != 730 || got.Streak != 2 || got.Mastery["quest_home"] != 100 {
		t.Fatalf("progress = %+v", got)
	}

	// A repeat earns a tenth, plus 20 % streak, and no quest XP.
	if f = play(t, e, p, start(t, e, "l1", "scn_tv_box_reset")); f.Delta.XPAwarded != 12 || len(f.Delta.CompletedSteps) != 0 {
		t.Fatalf("repeat delta = %+v", f.Delta)
	}

	// Ending a call early breaks the streak and keeps the rest.
	s = start(t, e, "l1", "scn_tv_box_reset")
	must[TurnResult](t)(e.SendTurn(s.ID, "Ihre PLZ?", "verify_identity"))
	f = must[FinishResult](t)(e.FinishSession(s.ID))
	if f.Scorecard.Passed || f.Session.EndReason != "" {
		t.Fatalf("early end = %+v", f)
	}
	got := progress()
	if got.Streak != 0 || got.BestStreak != 3 || got.XP != 742 || got.SessionsFinished != 4 || got.SessionsPassed != 3 || got.BestScores["scn_tv_box_reset"] != 100 {
		t.Errorf("progress = %+v", got)
	}
	_, err := e.FinishSession(s.ID)
	wantErr(t, err, ErrConflict)

	if other := must[LearnerProgress](t)(e.Progress("l2", HelvetiaTelPackID)); other.XP != 0 {
		t.Errorf("another learner has %d XP", other.XP)
	}
}

func TestEduBossCallLockedUntilMastery(t *testing.T) {
	p := HelvetiaTelPack()
	e := NewEngine(NewStore(), newFakeClock())
	locked := func(when string) {
		t.Helper()
		if _, err := e.StartSession("l1", HelvetiaTelPackID, "scn_sim_swap_trap", "", ""); !errors.Is(err, ErrLocked) {
			t.Fatalf("%s: error = %v, want ErrLocked", when, err)
		}
	}
	locked("at first")

	s := start(t, e, "l1", "scn_roaming_shock")
	learn(t, e, p, s.ID, "wbt_security")
	play(t, e, p, s)
	// Both required steps are done, but mastery is 50 of 70.
	if got := must[LearnerProgress](t)(e.Progress("l1", HelvetiaTelPackID)); got.Mastery["quest_mobile"] != 50 {
		t.Fatalf("mastery = %d", got.Mastery["quest_mobile"])
	}
	locked("below the mastery")

	s = start(t, e, "l1", "scn_tv_box_reset")
	if q := learn(t, e, p, s.ID, "wbt_roaming"); !slices.Equal(q.Delta.UnlockedBossScenarios, []string{"scn_sim_swap_trap"}) {
		t.Fatalf("quiz = %+v", q)
	}
	boss := start(t, e, "l1", "scn_sim_swap_trap")
	if _, err := e.StartSession("l2", HelvetiaTelPackID, "scn_sim_swap_trap", "", ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("another learner: error = %v, want ErrLocked", err)
	}

	// Falling for the trap fails the call and completes nothing.
	must[TurnResult](t)(e.SendTurn(boss.ID, "Ihr Geburtsdatum?", "verify_identity"))
	r := must[TurnResult](t)(e.SendTurn(boss.ID, "Mache ich.", "execute_sim_swap"))
	f := play(t, e, p, r.Session)
	if f.Scorecard.Passed || len(f.Delta.CompletedSteps) != 0 || f.Scorecard.Score >= f.Scorecard.PassScore {
		t.Fatalf("trap = %+v", f)
	}
	f = play(t, e, p, start(t, e, "l1", "scn_sim_swap_trap"))
	if !slices.Equal(f.Delta.CompletedQuests, []string{"quest_mobile"}) || f.Progress.Mastery["quest_mobile"] != 100 {
		t.Fatalf("boss = %+v", f)
	}
}

func TestEduPackImportExportRoundTrip(t *testing.T) {
	store := NewStore()
	raw := must[[]byte](t)(store.ExportJSON(HelvetiaTelPackID))
	if err := store.DeletePack(HelvetiaTelPackID); err != nil {
		t.Fatal(err)
	}
	got := must[Pack](t)(store.ImportJSON(raw))
	if !reflect.DeepEqual(got, HelvetiaTelPack()) {
		t.Error("the import differs from the starter pack")
	}
	if again := must[[]byte](t)(store.ExportJSON(HelvetiaTelPackID)); !bytes.Equal(raw, again) {
		t.Error("the second export differs from the first")
	}
	for name, doc := range map[string][]byte{
		"unknown field":        bytes.Replace(raw, []byte(`"client":`), []byte(`"brand": "x", "client":`), 1),
		"unknown nested field": bytes.Replace(raw, []byte(`"correct_index":`), []byte(`"answer": 1, "correct_index":`), 1),
		"unknown language":     bytes.Replace(raw, []byte(`"de": "`), []byte(`"rm": "x", "de": "`), 1),
		"wrong type":           bytes.Replace(raw, []byte(`"synthetic": true`), []byte(`"synthetic": "yes"`), 1),
		"second document":      append(slices.Clone(raw), '{', '}'),
		"cut off":              raw[:len(raw)/2],
		"empty":                nil,
		"too large":            append(slices.Clone(raw), bytes.Repeat([]byte(" "), MaxPackBytes)...),
		"invalid pack":         bytes.Replace(raw, []byte(`"persona_id": "per_nina_frei"`), []byte(`"persona_id": "per_ghost"`), 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := store.ImportJSON(doc)
			wantErr(t, err, ErrInvalid)
		})
	}
	_, err := store.ExportJSON("pack_ghost")
	wantErr(t, err, ErrNotFound)
}

func TestEduAuthoringCRUD(t *testing.T) {
	store := NewStore()
	id := HelvetiaTelPackID
	pack := func() Pack { t.Helper(); return must[Pack](t)(store.GetPack(id)) }
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// A copy must not reach the store.
	c := pack()
	c.Products[0].Name = "changed"
	c.Scenarios[0].Turns[0].Keywords.DE[0] = "changed"
	if !reflect.DeepEqual(pack(), HelvetiaTelPack()) {
		t.Fatal("GetPack hands out shared memory")
	}

	c = pack()
	product := c.Products[0]
	product.ID, product.Name = "prod_mobile_kids", "Mobile Kids"
	ok(store.UpsertProduct(id, product))
	product.Name = "Mobile Kids 2"
	ok(store.UpsertProduct(id, product))
	persona := c.Personas[0]
	persona.ID = "per_new"
	ok(store.UpsertPersona(id, persona))
	module := c.WBTModules[0]
	module.ID = "wbt_new"
	ok(store.UpsertWBT(id, module))
	scenario := c.Scenarios[0]
	scenario.ID, scenario.PersonaID, scenario.ProductIDs, scenario.WBTIDs = "scn_new", "per_new", []string{"prod_mobile_kids"}, []string{"wbt_new"}
	ok(store.UpsertScenario(id, scenario))
	quest := c.Quests[0]
	quest.ID = "quest_new"
	ok(store.UpsertQuest(id, quest))
	scenario.ProductIDs[0] = "prod_ghost" // the caller's slice, not the store's
	c = pack()
	if len(c.Products) != 7 || c.Products[6].Name != "Mobile Kids 2" || len(c.Personas) != 7 || len(c.WBTModules) != 7 ||
		len(c.Scenarios) != 9 || c.Scenarios[8].ProductIDs[0] != "prod_mobile_kids" || len(c.Quests) != 5 {
		t.Fatalf("unexpected pack after upserts: %d products, %d scenarios", len(c.Products), len(c.Scenarios))
	}

	// A bad edit changes nothing and says what is wrong.
	err := store.UpsertScenario(id, scenario)
	var invalid *ValidationError
	if !errors.As(err, &invalid) || len(invalid.Issues) != 1 || invalid.Issues[0].Path != "scenarios[8].product_ids[0]" {
		t.Fatalf("error = %v", err)
	}
	if !reflect.DeepEqual(pack(), c) {
		t.Fatal("a refused edit changed the pack")
	}
	wantErr(t, store.UpsertProduct("pack_ghost", product), ErrNotFound)

	c.ID, c.Client = "pack_a_second", "Second"
	ok(store.SavePack(c))
	list := store.ListPacks()
	if len(list) != 2 || list[0].ID != "pack_a_second" || list[0].Products != 7 || list[1].Quests != 5 {
		t.Fatalf("list = %+v", list)
	}

	// A running call finishes although its pack is gone.
	e := NewEngine(store, newFakeClock())
	s := must[PracticeSession](t)(e.StartSession("l1", c.ID, "scn_new", "", ""))
	ok(store.DeletePack(c.ID))
	if f := play(t, e, c, s); !f.Scorecard.Passed {
		t.Errorf("card = %+v", f.Scorecard)
	}
	wantErr(t, store.DeletePack(c.ID), ErrNotFound)
	_, err = store.GetPack(c.ID)
	wantErr(t, err, ErrNotFound)
	_, err = e.Progress("l1", c.ID)
	wantErr(t, err, ErrNotFound)
}

func TestEduSessionLimit(t *testing.T) {
	e := NewEngine(NewStore(), newFakeClock())
	first := start(t, e, "l1", "scn_tv_box_reset")
	second := start(t, e, "l1", "scn_tv_box_reset")
	for range maxSessions - 2 {
		start(t, e, "l1", "scn_tv_box_reset")
	}
	_, err := e.StartSession("l1", HelvetiaTelPackID, "scn_tv_box_reset", "", "")
	wantErr(t, err, ErrConflict)
	must[FinishResult](t)(e.FinishSession(second.ID))
	start(t, e, "l1", "scn_tv_box_reset")
	_, err = e.GetSession(second.ID)
	wantErr(t, err, ErrNotFound)
	must[PracticeSession](t)(e.GetSession(first.ID))
}

// TestEduConcurrentUse is for the race detector.
func TestEduConcurrentUse(t *testing.T) {
	store := NewStore()
	e := NewEngine(store, nil)
	p := HelvetiaTelPack()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			learner := fmt.Sprintf("l%d", i%2)
			product := p.Products[0]
			product.ID = fmt.Sprintf("prod_extra_%d", i)
			if err := store.UpsertProduct(p.ID, product); err != nil {
				t.Error(err)
			}
			s, err := e.StartSession(learner, p.ID, "scn_tv_box_reset", "", "")
			if err != nil {
				t.Error(err)
				return
			}
			for _, step := range []func() error{
				func() error { _, err := e.PauseForLearning(s.ID, "wbt_diagnostics"); return err },
				func() error {
					_, err := e.SubmitWBTQuiz(s.ID, "wbt_diagnostics", rightAnswers(p, "wbt_diagnostics"))
					return err
				},
				func() error { _, err := e.ResumeSession(s.ID); return err },
				func() error { _, err := e.SendTurn(s.ID, "PLZ?", "verify_identity"); return err },
				func() error { _, err := e.FinishSession(s.ID); return err },
				func() error { _, err := e.Progress(learner, p.ID); return err },
				func() error { _, err := store.ExportJSON(p.ID); return err },
			} {
				if err := step(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if got := must[Pack](t)(store.GetPack(p.ID)); len(got.Products) != 14 {
		t.Errorf("%d products, want 14: an edit was lost", len(got.Products))
	}
	if got := must[LearnerProgress](t)(e.Progress("l0", p.ID)); got.XP != 50 || got.SessionsFinished != 4 {
		t.Errorf("progress = %+v", got)
	}
}

// asJSON turns a value into what encoding/json reads back.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	var out any
	if err := json.Unmarshal(must[[]byte](t)(json.Marshal(v)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// checkSchema validates a document against the part of JSON Schema that
// JSONSchema uses. It fails on a keyword it does not know, so the schema
// cannot grow a rule nobody tests.
func checkSchema(root, schema map[string]any, doc any, path string) []string {
	var errs []string
	fail := func(format string, args ...any) { errs = append(errs, path+": "+fmt.Sprintf(format, args...)) }
	num := func(v any) float64 { f, _ := v.(float64); return f }
	obj, _ := doc.(map[string]any)
	list, _ := doc.([]any)
	str, _ := doc.(string)
	for key, want := range schema {
		switch key {
		case "$schema", "$id", "$defs", "title", "description":
		case "$ref":
			def, ok := root["$defs"].(map[string]any)[strings.TrimPrefix(want.(string), "#/$defs/")].(map[string]any)
			if !ok {
				fail("unresolved %v", want)
				continue
			}
			errs = append(errs, checkSchema(root, def, doc, path)...)
		case "type":
			ok := false
			switch want {
			case "object":
				ok = obj != nil
			case "array":
				ok = list != nil
			case "string":
				_, ok = doc.(string)
			case "boolean":
				_, ok = doc.(bool)
			case "integer":
				f, isNum := doc.(float64)
				ok = isNum && f == math.Trunc(f)
			}
			if !ok {
				fail("is not of type %v", want)
			}
		case "properties":
			for name, sub := range want.(map[string]any) {
				if v, ok := obj[name]; ok {
					errs = append(errs, checkSchema(root, sub.(map[string]any), v, path+"."+name)...)
				}
			}
		case "additionalProperties":
			for name := range obj {
				if _, ok := schema["properties"].(map[string]any)[name]; !ok && want == false {
					fail("unknown property %s", name)
				}
			}
		case "required":
			for _, name := range want.([]any) {
				if _, ok := schema["properties"].(map[string]any)[name.(string)]; !ok {
					fail("requires the undefined property %v", name)
				}
				if _, ok := obj[name.(string)]; !ok {
					fail("misses %v", name)
				}
			}
		case "items":
			for i, v := range list {
				errs = append(errs, checkSchema(root, want.(map[string]any), v, at(path, i))...)
			}
		case "enum":
			if !slices.Contains(want.([]any), doc) {
				fail("%v is not in %v", doc, want)
			}
		case "const":
			if doc != want {
				fail("%v is not %v", doc, want)
			}
		case "pattern":
			if !regexp.MustCompile(want.(string)).MatchString(str) {
				fail("%q does not match %v", str, want)
			}
		case "minimum", "minItems", "minLength", "minProperties", "maximum", "maxItems", "maxLength":
			n := map[string]float64{"minimum": num(doc), "maximum": num(doc), "minItems": float64(len(list)), "maxItems": float64(len(list)),
				"minLength": float64(utf8.RuneCountInString(str)), "maxLength": float64(utf8.RuneCountInString(str)), "minProperties": float64(len(obj))}[key]
			if (strings.HasPrefix(key, "min") && n < num(want)) || (strings.HasPrefix(key, "max") && n > num(want)) {
				fail("%s %v violated by %v", key, want, n)
			}
		default:
			fail("unknown schema keyword %q", key)
		}
	}
	return errs
}

func TestEduJSONSchemaValid(t *testing.T) {
	schema := asJSON(t, JSONSchema()).(map[string]any)
	if errs := checkSchema(schema, schema, asJSON(t, HelvetiaTelPack()), "pack"); len(errs) > 0 {
		t.Fatalf("the starter pack does not match the schema: %v", errs)
	}
	for name, edit := range map[string]func(*Pack){
		"const":     func(p *Pack) { p.SchemaVersion = "edu-pack.v2" },
		"synthetic": func(p *Pack) { p.Synthetic = false },
		"enum":      func(p *Pack) { p.Personas[0].Temper = "furious" },
		"pattern":   func(p *Pack) { p.Scenarios[0].WBTIDs[0] = "Not An Id" },
		"range":     func(p *Pack) { p.QARubrics[0].PassScore = 101 },
		"items":     func(p *Pack) { p.WBTModules[0].Quiz = p.WBTModules[0].Quiz[:1] },
		"text":      func(p *Pack) { p.Title = Text{} },
	} {
		p := HelvetiaTelPack()
		edit(&p)
		if len(checkSchema(schema, schema, asJSON(t, p), "pack")) == 0 {
			t.Errorf("%s: the schema accepts a broken pack", name)
		}
	}
	defs := schema["$defs"].(map[string]any)
	for _, name := range []string{"Product", "Policy", "CRMAction", "TemperProfile", "Persona", "QARubric", "RubricCriterion", "WBTModule",
		"WBTCard", "QuizQuestion", "Scenario", "ScenarioTurn", "Quest", "QuestStep", "BossUnlock", "Text", "Keywords"} {
		if _, ok := defs[name]; !ok {
			t.Errorf("no definition of %s", name)
		}
	}
	JSONSchema()["$defs"].(map[string]any)["Pack"] = nil
	if _, shared := JSONSchema()["$defs"].(map[string]any)["Pack"]; shared {
		t.Error("JSONSchema hands out shared memory")
	}
}

// TestEduSpecDocument keeps docs/edu-pack-spec.md in step with the code.
func TestEduSpecDocument(t *testing.T) {
	raw := string(must[[]byte](t)(os.ReadFile("../../docs/edu-pack-spec.md")))
	_, rest, ok1 := strings.Cut(raw, "<!-- skeleton:start -->\n```json\n")
	skeleton, _, ok2 := strings.Cut(rest, "```\n<!-- skeleton:end -->")
	if !ok1 || !ok2 {
		t.Fatal("no skeleton in the document")
	}
	store := NewStore()
	p := must[Pack](t)(store.ImportJSON([]byte(skeleton)))
	if issues := ValidatePack(p); len(issues) != 0 {
		t.Errorf("the skeleton has issues: %+v", issues)
	}
	schema := asJSON(t, JSONSchema()).(map[string]any)
	if errs := checkSchema(schema, schema, asJSON(t, p), "pack"); len(errs) > 0 {
		t.Errorf("the skeleton does not match the schema: %v", errs)
	}
	e := NewEngine(store, newFakeClock())
	s := must[PracticeSession](t)(e.StartSession("l1", p.ID, "scn_lost_card", "", ""))
	learn(t, e, p, s.ID, "wbt_card_safety")
	play(t, e, p, s)
	boss := must[PracticeSession](t)(e.StartSession("l1", p.ID, "scn_fake_it", "", LangEN))
	if f := play(t, e, p, boss); !slices.Equal(f.Delta.CompletedQuests, []string{"quest_cards"}) {
		t.Errorf("the quest of the skeleton is not completed: %+v", f.Delta)
	}

	objects := map[string]any{"Pack": schema}
	for name, def := range schema["$defs"].(map[string]any) {
		if name != "Text" && name != "Keywords" {
			objects[name] = def
		}
	}
	for name, def := range objects {
		// The table of an object follows its name as a heading or a lead-in.
		m := regexp.MustCompile("(?s)\n(?:### `" + name + "`|`" + name + "`:)\n(.*?)(?:\n#|\n`[A-Z]\\w+`:\n|$)").FindStringSubmatch(raw)
		if m == nil {
			t.Errorf("%s is not documented", name)
			continue
		}
		for field := range def.(map[string]any)["properties"].(map[string]any) {
			if !regexp.MustCompile("(?m)^\\| [^|]*`" + field + "`").MatchString(m[1]) {
				t.Errorf("%s.%s is not documented", name, field)
			}
		}
	}
	for _, code := range []IssueCode{CodeSchemaVersion, CodeNotSynthetic, CodeRequired, CodeInvalidFormat, CodeInvalidEnum, CodeOutOfRange,
		CodeMissingTranslation, CodeDuplicateID, CodeUnknownRef, CodeCorrectIndex, CodeWeightSum, CodeInvalidScript, CodeInvalidStep,
		CodeBossLock, CodeBossUnreachable} {
		if !strings.Contains(raw, "\n| `"+string(code)+"` |") {
			t.Errorf("issue code %s is not documented", code)
		}
	}
}

func TestEduStandaloneWBT(t *testing.T) {
	e, p := NewEngine(NewStore(), newFakeClock()), HelvetiaTelPack()
	const module = "wbt_diagnostics"
	right := rightAnswers(p, module)
	wrong := slices.Clone(right)
	for i := range wrong {
		wrong[i] = (wrong[i] + 1) % 2
	}
	if r := must[QuizResult](t)(e.SubmitStandaloneWBT("l1", p.ID, module, wrong)); r.Passed || r.Delta.XPAwarded != 0 || r.Delta.CompletedSteps == nil {
		t.Errorf("failed quiz = %+v", r)
	}
	if g := must[LearnerProgress](t)(e.Progress("l1", p.ID)); g.XP != 0 || len(g.PassedWBTs) != 0 {
		t.Errorf("a failed quiz left progress: %+v", g)
	}
	r := must[QuizResult](t)(e.SubmitStandaloneWBT("l1", p.ID, module, right))
	if !r.Passed || r.Delta.XPAwarded == 0 || !slices.Contains(r.Delta.CompletedSteps, StepRef{"quest_home", "learn_diagnostics"}) {
		t.Errorf("first pass = %+v", r)
	}
	if again := must[QuizResult](t)(e.SubmitStandaloneWBT("l1", p.ID, module, right)); !again.Passed || again.Delta.XPAwarded != 0 {
		t.Errorf("second pass = %+v", again)
	}
	// The same module in a paused call counts as passed already.
	s := start(t, e, "l1", "scn_tv_box_reset")
	if q := learn(t, e, p, s.ID, module); !q.Passed || q.Delta.XPAwarded != 0 {
		t.Errorf("module repeated in a call = %+v", q)
	}
	if g := must[LearnerProgress](t)(e.Progress("l1", p.ID)); g.XP != r.Delta.XPAwarded || g.Mastery["quest_home"] != 30 {
		t.Errorf("progress = %+v", g)
	}
	for _, tt := range []struct {
		name, learner, pack, wbt string
		answers                  []int
		want                     error
	}{
		{"name as learner", "Anna Muster", p.ID, module, right, ErrInvalid},
		{"unknown pack", "l1", "pack_ghost", module, right, ErrNotFound},
		{"unknown module", "l1", p.ID, "wbt_ghost", right, ErrNotFound},
		{"too few answers", "l1", p.ID, module, nil, ErrInvalid},
		{"no such option", "l1", p.ID, module, make([]int, len(right)+1), ErrInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.SubmitStandaloneWBT(tt.learner, tt.pack, tt.wbt, tt.answers)
			wantErr(t, err, tt.want)
		})
	}
}

func TestEduDifficultyOverride(t *testing.T) {
	e, p := NewEngine(NewStore(), newFakeClock()), HelvetiaTelPack()
	with := func(scenario string, d Difficulty) (PracticeSession, error) {
		return e.StartSessionWith("l1", p.ID, scenario, StartOptions{Difficulty: d})
	}
	loss := func(s PracticeSession) int {
		t.Helper()
		return s.Patience - must[TurnResult](t)(e.SendTurn(s.ID, "???", "")).Session.Patience
	}
	// scn_tv_box_reset is a beginner call.
	own := must[PracticeSession](t)(with("scn_tv_box_reset", ""))
	hard := must[PracticeSession](t)(with("scn_tv_box_reset", DifficultyAdvanced))
	if own.Difficulty != DifficultyBeginner || hard.Difficulty != DifficultyAdvanced {
		t.Errorf("difficulty = %s and %s", own.Difficulty, hard.Difficulty)
	}
	if own.TargetSeconds != 240 || hard.TargetSeconds != 192 {
		t.Errorf("target = %d and %d, want 240 and 192", own.TargetSeconds, hard.TargetSeconds)
	}
	if o, h := loss(own), loss(hard); h <= o {
		t.Errorf("a wrong step costs %d, harder %d", o, h)
	}
	if f := play(t, e, p, must[PracticeSession](t)(with("scn_tv_box_reset", DifficultyAdvanced))); !f.Scorecard.Passed {
		t.Errorf("the harder call cannot be won: %+v", f.Scorecard)
	}
	_, err := with("scn_tv_box_reset", DifficultyBoss)
	wantErr(t, err, ErrInvalid)
	_, err = with("scn_tv_box_reset", "nightmare")
	wantErr(t, err, ErrInvalid)
	// An override neither softens nor unlocks a boss call.
	_, err = with("scn_sim_swap_trap", DifficultyBeginner)
	wantErr(t, err, ErrInvalid)
	_, err = with("scn_sim_swap_trap", DifficultyBoss)
	wantErr(t, err, ErrLocked)
}
