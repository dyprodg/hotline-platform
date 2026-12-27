package edu

import (
	"fmt"
	"time"
)

// Dead air: a caller who hears nothing asks whether anybody is still there,
// then complains, and hangs up when the patience is used up. The browser
// measures the silence, because only it knows who is speaking; the engine
// decides what the silence does and never believes more of it than its own
// clock allows.

// silenceSlack is how far the clock of the browser may be ahead.
const silenceSlack = 2 * time.Second

// silenceProfile is how a temper bears silence.
type silenceProfile struct {
	every int // seconds of silence between two lines of the caller
	drop  int // patience the first line costs; the n-th costs n times that
}

// With the patience of the starter pack a calm caller hangs up after about
// two and a half minutes of silence, an angry one after half a minute.
var silenceProfiles = map[Temper]silenceProfile{
	TemperCalm:         {every: 25, drop: 5},
	TemperStressed:     {every: 22, drop: 7},
	TemperImpatient:    {every: 12, drop: 10},
	TemperAngry:        {every: 10, drop: 15},
	TemperVIPDemanding: {every: 10, drop: 15},
}

// silenceEveryPercent stretches or shortens the wait by difficulty.
var silenceEveryPercent = map[Difficulty]int{
	DifficultyBeginner:     110,
	DifficultyIntermediate: 100,
	DifficultyAdvanced:     90,
	DifficultyBoss:         85,
}

func silenceFor(t Temper, d Difficulty) silenceProfile {
	p := silenceProfiles[t]
	p.every = p.every * silenceEveryPercent[d] / 100
	return p
}

// Lines of the caller. They belong to no scenario, so they are not part of
// a pack.
var (
	silenceCheckIn = tx("Hallo? Sind Sie noch da?", "Allô? Vous êtes toujours là?",
		"Pronto? È ancora in linea?", "Hello? Are you still there?")
	silenceComplaints = []Text{
		tx("Hallo?! Passiert da noch etwas? Ich warte jetzt schon eine Weile.", "Allô?! Il se passe quelque chose? J'attends depuis un moment déjà.",
			"Pronto?! Sta succedendo qualcosa? È già un po' che aspetto.", "Hello?! Is anything happening? I have been waiting for a while now."),
		tx("Jetzt sagen Sie doch endlich etwas! So geht das nicht.", "Mais dites enfin quelque chose! Ça ne va pas du tout.",
			"Ma dica qualcosa, insomma! Così non va.", "Will you please say something! This is not on."),
	}
	silenceGoodbye = tx("Wissen Sie was, das ist mir zu blöd. Ich lege auf und probiere es später nochmal!",
		"Vous savez quoi, ça suffit. Je raccroche et je réessaierai plus tard!",
		"Sa cosa le dico? Adesso basta. Riattacco e riprovo più tardi!",
		"You know what, I have had enough. I am hanging up and will try again later!")
	silenceCoaching = tx("Der Kunde hat wegen Funkstille aufgelegt. Sagen Sie, was Sie gerade tun, und melden Sie sich spätestens alle paar Sekunden; für längeres Nachschlagen gibt es Pause & Learn.",
		"Le client a raccroché à cause du silence. Dites ce que vous faites et reprenez la parole régulièrement; pour une recherche plus longue, utilisez Pause & Learn.",
		"Il cliente ha riattaccato per il silenzio. Dica che cosa sta facendo e si faccia sentire regolarmente; per ricerche più lunghe c'è Pause & Learn.",
		"The caller hung up because of dead air. Say what you are doing and speak up regularly; use Pause & Learn when you need to look something up for longer.")
)

// SilenceStage is how far a silence has got.
type SilenceStage string

// Silence stages.
const (
	SilenceCheckIn   SilenceStage = "check_in"
	SilenceImpatient SilenceStage = "impatient"
	SilenceHungUp    SilenceStage = "hung_up"
)

// SilenceResult is what a silence led to. Stage and CallerReply are empty
// when the caller keeps waiting.
type SilenceResult struct {
	Session     PracticeSession `json:"session"`
	Stage       SilenceStage    `json:"stage,omitempty"`
	CallerReply string          `json:"caller_reply,omitempty"`
}

// silence is the state of the current silence of a call. Times are active
// call time, so a lesson or a break never counts.
type silence struct {
	nudges  int           // lines the caller has said into this silence
	heardAt time.Duration // when the agent was last heard
	nudgeAt time.Duration // when the caller last spoke up; zero before that
}

// heard ends a silence.
func (s *session) heard(now time.Time) {
	s.silence.nudges, s.silence.heardAt = 0, s.activeTime(now)
}

// nextSilenceAt is the second of silence at which the caller speaks up next,
// 0 while nobody waits for the agent.
func (s *session) nextSilenceAt() int {
	if s.State != StateActive || s.CallEnded || s.OnBreak {
		return 0
	}
	return silenceFor(s.Temper, s.Difficulty).every * (s.silence.nudges + 1)
}

// SilenceNudge tells the engine that the agent has been silent for so many
// seconds. The caller speaks up at every multiple of the interval of the
// temper: first to ask, then to complain, each time at a higher price in
// patience, and hangs up at patience 0. The first question never ends a
// call. Repeated or early reports change nothing. A report below the last
// line of the caller means that the agent was heard in between; 0 says so
// at once.
func (e *Engine) SilenceNudge(sessionID string, silentSeconds int) (SilenceResult, error) {
	if silentSeconds < 0 {
		return SilenceResult{}, fmt.Errorf("%w: silent_seconds must not be negative", ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.session(sessionID, StateActive)
	if err != nil {
		return SilenceResult{}, err
	}
	if s.CallEnded {
		return SilenceResult{}, fmt.Errorf("%w: the call has ended, finish the session", ErrConflict)
	}
	now := e.clock.Now()
	active, profile := s.activeTime(now), silenceFor(s.Temper, s.Difficulty)
	if silentSeconds < profile.every*s.silence.nudges {
		s.silence.nudges = 0
	}
	if silentSeconds == 0 {
		s.heard(now)
	}
	every := time.Duration(profile.every) * time.Second
	possible := int((active - s.silence.heardAt + silenceSlack) / time.Second)
	early := s.silence.nudgeAt > 0 && active-s.silence.nudgeAt < every-silenceSlack
	if s.OnBreak || early || min(silentSeconds, possible) < s.nextSilenceAt() {
		return SilenceResult{Session: s.view(now)}, nil
	}

	s.silence.nudges++
	s.silence.nudgeAt = active
	n := s.silence.nudges
	s.Patience = max(0, s.Patience-n*profile.drop)
	out := SilenceResult{Stage: SilenceImpatient}
	switch {
	case n == 1:
		s.Patience = max(1, s.Patience)
		out.Stage, out.CallerReply = SilenceCheckIn, silenceCheckIn.In(s.Language)
	case s.Patience == 0:
		out.Stage, out.CallerReply = SilenceHungUp, silenceGoodbye.In(s.Language)
	default:
		out.CallerReply = silenceComplaints[n%len(silenceComplaints)].In(s.Language)
	}
	s.say(SpeakerCaller, out.CallerReply, "", now)
	if out.Stage == SilenceHungUp {
		s.endCall(EndSilence, now)
	}
	out.Session = s.view(now)
	return out, nil
}
