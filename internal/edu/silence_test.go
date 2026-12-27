package edu

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// wait lets the agent say nothing until the caller speaks up again.
func wait(t *testing.T, e *Engine, c *fakeClock, s PracticeSession) SilenceResult {
	t.Helper()
	every := silenceFor(s.Temper, s.Difficulty).every
	c.advance(time.Duration(every) * time.Second)
	return must[SilenceResult](t)(e.SilenceNudge(s.ID, s.NextSilenceAt))
}

func TestEduSilenceThresholds(t *testing.T) {
	for temper, want := range map[Temper]struct{ every, hangUp int }{
		TemperCalm: {25, 150}, TemperStressed: {22, 110}, TemperImpatient: {12, 48}, TemperAngry: {10, 30}, TemperVIPDemanding: {10, 30},
	} {
		t.Run(string(temper), func(t *testing.T) {
			e, c := newTestEngine()
			s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", temper, LangDE))
			if s.NextSilenceAt != want.every {
				t.Fatalf("first line at %d s, want %d", s.NextSilenceAt, want.every)
			}
			c.advance(time.Duration(want.every-1) * time.Second)
			if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, want.every-1)); r.Stage != "" || r.Session.Patience != s.Patience {
				t.Fatalf("too early: %+v", r)
			}
			c.advance(time.Second)
			stages := []SilenceStage{}
			for silent := want.every; ; silent += want.every {
				r := must[SilenceResult](t)(e.SilenceNudge(s.ID, silent))
				stages = append(stages, r.Stage)
				if r.Session.Patience >= s.Patience {
					t.Fatalf("patience %d after %d", r.Session.Patience, s.Patience)
				}
				s = r.Session
				if s.CallEnded {
					if silent != want.hangUp {
						t.Errorf("hung up after %d s, want %d", silent, want.hangUp)
					}
					break
				}
				c.advance(time.Duration(want.every) * time.Second)
			}
			if stages[0] != SilenceCheckIn || stages[1] != SilenceImpatient || stages[len(stages)-1] != SilenceHungUp {
				t.Errorf("stages = %v", stages)
			}
		})
	}
	for d, want := range map[Difficulty]int{DifficultyBeginner: 27, DifficultyIntermediate: 25, DifficultyAdvanced: 22, DifficultyBoss: 21} {
		if got := silenceFor(TemperCalm, d).every; got != want {
			t.Errorf("%s: every %d s, want %d", d, got, want)
		}
	}
	for _, v := range Temper("").values() {
		if p := silenceProfiles[Temper(v)]; p.every == 0 || p.drop == 0 {
			t.Errorf("temper %q has no silence profile", v)
		}
	}
	for _, v := range Difficulty("").values() {
		if silenceEveryPercent[Difficulty(v)] == 0 {
			t.Errorf("difficulty %q has no silence share", v)
		}
	}
}

func TestEduSilenceSpeaksTheLanguageOfTheCall(t *testing.T) {
	for lang, want := range map[Language][3]string{
		LangDE: {"Sind Sie noch da?", "Ich warte jetzt schon", "Ich lege auf"},
		LangFR: {"Vous êtes toujours là?", "J'attends", "Je raccroche"},
		LangIT: {"È ancora in linea?", "aspetto", "Riattacco"},
		LangEN: {"Are you still there?", "I have been waiting", "I am hanging up"},
	} {
		e, c := newTestEngine()
		s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", TemperAngry, lang))
		for i, line := range want {
			r := wait(t, e, c, s)
			s = r.Session
			last := s.Transcript[len(s.Transcript)-1]
			if !strings.Contains(r.CallerReply, line) || last.Text != r.CallerReply || last.Speaker != SpeakerCaller || last.AtSecond != 10*(i+1) {
				t.Errorf("%s, line %d: %+v, transcript %+v", lang, i, r, last)
			}
		}
	}
}

func TestEduSilenceNeverDrainsTwice(t *testing.T) {
	e, c := newTestEngine()
	s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", TemperImpatient, ""))

	// The browser cannot claim more silence than there was.
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 9999)); r.Stage != "" {
		t.Fatalf("nudge at once: %+v", r)
	}
	c.advance(12 * time.Second)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _, _ = e.SilenceNudge(s.ID, 12) })
	}
	wg.Wait()
	for _, silent := range []int{12, 11, 12, 24, 9999} { // late, doubled, too much
		if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, silent)); r.Stage != "" {
			t.Errorf("%d s: %+v", silent, r)
		}
	}
	if s = must[PracticeSession](t)(e.GetSession(s.ID)); s.Patience != 60 || len(s.Transcript) != 2 {
		t.Fatalf("patience %d, %d lines", s.Patience, len(s.Transcript))
	}
	_, err := e.SilenceNudge(s.ID, -1)
	wantErr(t, err, ErrInvalid)
	_, err = e.SilenceNudge("eds_gone", 1)
	wantErr(t, err, ErrNotFound)
}

func TestEduSilenceStartsAgainWhenTheAgentIsHeard(t *testing.T) {
	e, c := newTestEngine()
	s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", TemperCalm, ""))
	if s = wait(t, e, c, s).Session; s.NextSilenceAt != 50 {
		t.Fatalf("next at %d", s.NextSilenceAt)
	}
	// A step in the call.
	c.advance(20 * time.Second)
	if s = must[TurnResult](t)(e.SendTurn(s.ID, "", "verify_identity")).Session; s.NextSilenceAt != 25 {
		t.Fatalf("next at %d after a step", s.NextSilenceAt)
	}
	c.advance(10 * time.Second)
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 50)); r.Stage != "" {
		t.Errorf("silence from before the step counts: %+v", r)
	}
	c.advance(15 * time.Second)
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 25)); r.Stage != SilenceCheckIn {
		t.Errorf("stage = %q", r.Stage)
	}
	// Speech that is not graded yet: the browser reports 0.
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 0)); r.Stage != "" || r.Session.NextSilenceAt != 25 {
		t.Errorf("after speech: %+v", r)
	}
	c.advance(25 * time.Second)
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 25)); r.Stage != SilenceCheckIn {
		t.Errorf("stage = %q", r.Stage)
	}
}

func TestEduSilenceWaitsForLessonsAndBreaks(t *testing.T) {
	e, c := newTestEngine()
	s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_tv_box_reset", TemperAngry, ""))
	c.advance(5 * time.Second)
	if p := must[PracticeSession](t)(e.PauseForLearning(s.ID, "wbt_diagnostics")); p.NextSilenceAt != 0 {
		t.Errorf("next at %d while paused", p.NextSilenceAt)
	}
	c.advance(time.Hour)
	_, err := e.SilenceNudge(s.ID, 3600)
	wantErr(t, err, ErrConflict)
	if r := must[PracticeSession](t)(e.ResumeSession(s.ID)); r.Patience != s.Patience || len(r.Transcript) != 1 {
		t.Errorf("after the lesson: %+v", r)
	}
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 3600)); r.Stage != "" {
		t.Errorf("the lesson counts as silence: %+v", r)
	}

	must[PracticeSession](t)(e.TakeBreak(s.ID, true))
	c.advance(time.Hour)
	if r := must[SilenceResult](t)(e.SilenceNudge(s.ID, 3600)); r.Stage != "" || r.Session.Patience != s.Patience {
		t.Errorf("the break counts as silence: %+v", r)
	}
}

func TestEduSilenceHangUp(t *testing.T) {
	e, c := newTestEngine()
	s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", TemperAngry, LangEN))
	// Patience is almost gone, but the caller still asks first.
	must[TurnResult](t)(e.SendTurn(s.ID, "?", ""))
	s = must[TurnResult](t)(e.SendTurn(s.ID, "?", "")).Session
	e.sessions[s.ID].Patience = 5
	if s = wait(t, e, c, s).Session; s.CallEnded || s.Patience != 1 {
		t.Fatalf("after the first question: %+v", s)
	}
	r := wait(t, e, c, s)
	if r.Stage != SilenceHungUp || !r.Session.CallEnded || r.Session.EndReason != EndSilence || r.Session.Patience != 0 || r.Session.NextSilenceAt != 0 {
		t.Fatalf("hang-up = %+v", r)
	}
	_, err := e.SilenceNudge(s.ID, 100)
	wantErr(t, err, ErrConflict)

	fin := must[FinishResult](t)(e.FinishSession(s.ID))
	note := silenceCoaching.In(LangEN)
	if fin.Scorecard.Passed || fin.Scorecard.Coaching[0] != note {
		t.Errorf("scorecard = %+v", fin.Scorecard)
	}
	i := slices.IndexFunc(fin.Missions, func(m AssignedMission) bool { return m.Reason == ReasonDeadAir })
	if i < 0 || fin.Missions[i].Priority != PriorityHigh || fin.Missions[i].ScenarioID != s.ScenarioID || !slices.Equal(fin.Missions[i].Details, []string{note}) {
		t.Fatalf("missions = %+v", fin.Missions)
	}
	if slices.Contains(reasons(fin.Missions), ReasonLowPatience) {
		t.Error("the same exercise is assigned twice")
	}
	rec := must[Recording](t)(e.GetRecording(fin.Session.RecordingID))
	if rec.EndReason != EndSilence || rec.Turns[len(rec.Turns)-1].Text != r.CallerReply || rec.Coaching[0] != note {
		t.Errorf("recording = %+v", rec)
	}
	_, err = e.SilenceNudge(s.ID, 100)
	wantErr(t, err, ErrConflict)

	play(t, e, HelvetiaTelPack(), must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_move_plz_check", TemperCalm, LangEN)))
	if open := reasons(must[[]AssignedMission](t)(e.Missions("lrn_a", ""))); slices.Contains(open, ReasonDeadAir) {
		t.Errorf("open after a clean call = %v", open)
	}
}
