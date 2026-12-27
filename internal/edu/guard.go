package edu

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

const (
	// quizLockTTL ends the lock of a tab that never said goodbye.
	quizLockTTL     = 15 * time.Minute
	maxGuards       = 5000
	maxGuardTabs    = 20
	maxGuardStreams = 200
)

// QuizLock is a quiz that is running in one tab.
type QuizLock struct {
	Tab       string    `json:"tab"`
	WBTID     string    `json:"wbt_id,omitempty"`
	Since     time.Time `json:"since"`
	ExpiresAt time.Time `json:"expires_at"`
}

// GuardStatus says whether learning material must stay closed. The tabs
// with a quiz are listed, so that a tab knows whether the quiz is its own.
type GuardStatus struct {
	Session string     `json:"session"`
	Locked  bool       `json:"locked"`
	Quizzes []QuizLock `json:"quizzes"`
}

// Guard keeps the running quizzes by session and tells every open page of
// the session at once. A session here is the pseudonym of a browser, so
// all of its tabs and windows belong together.
//
// It keeps honest people honest: whoever wants to cheat still has a second
// device. Nothing about a quiz is stored after it has ended.
type Guard struct {
	clock Clock

	mu      sync.Mutex
	locks   map[string][]QuizLock
	streams map[string]map[chan struct{}]bool
	open    int
}

// NewGuard returns a guard without a running quiz. A nil clock is the wall
// clock.
func NewGuard(clock Clock) *Guard {
	if clock == nil {
		clock = systemClock{}
	}
	return &Guard{clock: clock, locks: map[string][]QuizLock{}, streams: map[string]map[chan struct{}]bool{}}
}

func checkGuard(session, tab string) error {
	if !learnerIDRE.MatchString(session) {
		return fmt.Errorf("%w: session must be a pseudonym of 1 to 64 letters, digits, - or _", ErrInvalid)
	}
	if tab != "" && !learnerIDRE.MatchString(tab) {
		return fmt.Errorf("%w: tab must be 1 to 64 letters, digits, - or _", ErrInvalid)
	}
	return nil
}

// prune forgets the expired locks of a session.
func (g *Guard) prune(session string, now time.Time) {
	left := slices.DeleteFunc(g.locks[session], func(l QuizLock) bool { return !now.Before(l.ExpiresAt) })
	if len(left) == 0 {
		delete(g.locks, session)
		return
	}
	g.locks[session] = left
}

func (g *Guard) status(session string) GuardStatus {
	g.prune(session, g.clock.Now())
	quizzes := append([]QuizLock{}, g.locks[session]...)
	return GuardStatus{Session: session, Locked: len(quizzes) > 0, Quizzes: quizzes}
}

// notify wakes the streams of a session. A stream that has not read the
// last call yet will see the newest state anyway.
func (g *Guard) notify(session string) {
	for ch := range g.streams[session] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Status returns the running quizzes of a session.
func (g *Guard) Status(session string) (GuardStatus, error) {
	if err := checkGuard(session, ""); err != nil {
		return GuardStatus{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status(session), nil
}

// StartQuiz closes the learning material of a session. Starting again in
// the same tab replaces its lock.
func (g *Guard) StartQuiz(session, tab, wbtID string) (GuardStatus, error) {
	if err := checkGuard(session, tab); err != nil {
		return GuardStatus{}, err
	}
	if wbtID != "" && !patterns["id"].MatchString(wbtID) {
		return GuardStatus{}, fmt.Errorf("%w: wbt_id %q", ErrInvalid, wbtID)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock.Now()
	g.prune(session, now)
	locks := slices.DeleteFunc(g.locks[session], func(l QuizLock) bool { return l.Tab == tab })
	if len(locks) == 0 && len(g.locks) >= maxGuards {
		for id := range g.locks {
			g.prune(id, now)
		}
		if len(g.locks) >= maxGuards {
			return GuardStatus{}, fmt.Errorf("%w: too many quizzes are running", ErrConflict)
		}
	}
	if len(locks) >= maxGuardTabs {
		locks = locks[1:]
	}
	g.locks[session] = append(locks, QuizLock{Tab: tab, WBTID: wbtID, Since: now, ExpiresAt: now.Add(quizLockTTL)})
	g.notify(session)
	return g.status(session), nil
}

// EndQuiz opens the material again once no other tab has a quiz. Ending a
// quiz that is not running is no error.
func (g *Guard) EndQuiz(session, tab string) (GuardStatus, error) {
	if err := checkGuard(session, tab); err != nil {
		return GuardStatus{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.locks[session] = slices.DeleteFunc(g.locks[session], func(l QuizLock) bool { return l.Tab == tab })
	st := g.status(session)
	g.notify(session)
	return st, nil
}

// Watch returns a channel that gets a value after every change of a
// session, and a function that ends the subscription.
func (g *Guard) Watch(session string) (changed <-chan struct{}, stop func(), err error) {
	if err := checkGuard(session, ""); err != nil {
		return nil, nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open >= maxGuardStreams {
		return nil, nil, fmt.Errorf("%w: too many open streams", ErrConflict)
	}
	ch := make(chan struct{}, 1)
	if g.streams[session] == nil {
		g.streams[session] = map[chan struct{}]bool{}
	}
	g.streams[session][ch] = true
	g.open++
	return ch, sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.streams[session], ch)
		if len(g.streams[session]) == 0 {
			delete(g.streams, session)
		}
		g.open--
	}), nil
}

// Reset ends every quiz and tells the open streams.
func (g *Guard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.locks)
	for session := range g.streams {
		g.notify(session)
	}
}
