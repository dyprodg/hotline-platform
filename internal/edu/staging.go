package edu

import (
	"crypto/rand"
	"fmt"
	"slices"
	"time"
)

const (
	// Every sandbox holds a full copy of its pack, so there are few of them:
	// the oldest one makes room for a new one. Running calls keep theirs.
	maxSandboxes           = 100
	maxSandboxesPerLearner = 3
	maxSandboxEvents       = 200
)

// SandboxEvent is one action the simulated CRM of a sandbox has accepted.
type SandboxEvent struct {
	SessionID  string    `json:"session_id"`
	ActionCode string    `json:"action_code"`
	At         time.Time `json:"at"`
}

// SandboxState is what practice has changed in a sandbox.
type SandboxState struct {
	Calls int `json:"calls"`
	// Accounts holds the accepted actions by the account of the caller.
	Accounts map[string][]SandboxEvent `json:"accounts"`
}

// Sandbox is a private copy of a pack to practise in. Whatever happens in
// it, the stored pack (the template) and every other sandbox stay as they
// are.
type Sandbox struct {
	ID              string       `json:"id"`
	LearnerID       string       `json:"learner_id"`
	PackID          string       `json:"pack_id"`
	TemplateVersion string       `json:"template_version"`
	CreatedAt       time.Time    `json:"created_at"`
	ResetCount      int          `json:"reset_count"`
	State           SandboxState `json:"state"`
}

type sandbox struct {
	Sandbox
	template *Pack // the stored pack at the time of creation, never changed
	pack     *Pack // the deep copy calls are played on
}

func (b *sandbox) view() Sandbox {
	v := b.Sandbox
	v.State.Accounts = make(map[string][]SandboxEvent, len(b.State.Accounts))
	for ref, events := range b.State.Accounts {
		v.State.Accounts[ref] = slices.Clone(events)
	}
	return v
}

// record notes an accepted action. A call that began before a reset no
// longer writes to the sandbox.
func (b *sandbox) record(s *session, code string, now time.Time) {
	if s.sandboxGen != b.ResetCount {
		return
	}
	persona, _ := find(s.pack.Personas, func(p Persona) bool { return p.ID == s.scenario.PersonaID })
	if events := b.State.Accounts[persona.AccountRef]; len(events) < maxSandboxEvents {
		b.State.Accounts[persona.AccountRef] = append(events, SandboxEvent{SessionID: s.ID, ActionCode: code, At: now})
	}
}

// CreateSandbox makes a private copy of a pack for a learner.
func (e *Engine) CreateSandbox(learnerID, packID string) (Sandbox, error) {
	if err := checkLearner(learnerID); err != nil {
		return Sandbox{}, err
	}
	template, err := e.store.snapshot(packID)
	if err != nil {
		return Sandbox{}, err
	}
	pack, err := clonePack(*template)
	if err != nil {
		return Sandbox{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	own := func(id string) bool { return e.sandboxes[id].LearnerID == learnerID }
	count := 0
	for _, b := range e.sandboxes {
		if b.LearnerID == learnerID {
			count++
		}
	}
	switch {
	case count >= maxSandboxesPerLearner:
		e.dropSandbox(slices.IndexFunc(e.sandboxOrder, own))
	case len(e.sandboxes) >= maxSandboxes:
		e.dropSandbox(0)
	}
	b := &sandbox{template: template, pack: pack, Sandbox: Sandbox{ID: "sbx_" + rand.Text(), LearnerID: learnerID, PackID: packID,
		TemplateVersion: template.Version, CreatedAt: e.clock.Now(), State: SandboxState{Accounts: map[string][]SandboxEvent{}}}}
	e.sandboxes[b.ID] = b
	e.sandboxOrder = append(e.sandboxOrder, b.ID)
	return b.view(), nil
}

func (e *Engine) dropSandbox(i int) {
	delete(e.sandboxes, e.sandboxOrder[i])
	e.sandboxOrder = slices.Delete(e.sandboxOrder, i, i+1)
}

func (e *Engine) sandbox(id string) (*sandbox, error) {
	b, ok := e.sandboxes[id]
	if !ok {
		return nil, fmt.Errorf("%w: sandbox %q", ErrNotFound, id)
	}
	return b, nil
}

// GetSandbox returns a sandbox. Its id is random and works as the key.
func (e *Engine) GetSandbox(id string) (Sandbox, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, err := e.sandbox(id)
	if err != nil {
		return Sandbox{}, err
	}
	return b.view(), nil
}

// ResetSandbox brings a sandbox back to the pack version it was made from.
// A call that is still running finishes on the old copy.
func (e *Engine) ResetSandbox(id string) (Sandbox, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, err := e.sandbox(id)
	if err != nil {
		return Sandbox{}, err
	}
	pack, err := clonePack(*b.template)
	if err != nil {
		return Sandbox{}, err
	}
	b.pack = pack
	b.ResetCount++
	b.State.Calls = 0
	clear(b.State.Accounts)
	return b.view(), nil
}

// sandboxFor checks that a sandbox belongs to a learner and a pack.
func (e *Engine) sandboxFor(id, learnerID, packID string) (*sandbox, error) {
	b, err := e.sandbox(id)
	if err != nil {
		return nil, err
	}
	if b.LearnerID != learnerID || b.PackID != packID {
		return nil, fmt.Errorf("%w: sandbox %q", ErrNotFound, id)
	}
	return b, nil
}
