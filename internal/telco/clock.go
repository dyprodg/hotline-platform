package telco

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	// The distroless runtime image has no zoneinfo; embed it.
	_ "time/tzdata"
)

// Zurich is the time zone of every timestamp the CRM writes.
var Zurich = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return loc
}()

// SeedTime is "now" of the seed data: the demo morning the synthetic
// invoices, cases and telemetry were written for.
var SeedTime = time.Date(2026, 12, 21, 10, 0, 0, 0, Zurich)

// Clock tells the time. Tests and Call Lab inject a deterministic one.
type Clock interface{ Now() time.Time }

// SystemClock is the wall clock.
type SystemClock struct{}

// Now returns the current time in Zurich.
func (SystemClock) Now() time.Time { return time.Now().In(Zurich) }

// StepClock starts at a fixed time and moves on by a fixed step on every
// call, so a sequence of operations always gets the same timestamps.
type StepClock struct {
	mu   sync.Mutex
	t    time.Time
	step time.Duration
}

// NewStepClock returns a clock whose first reading is start.
func NewStepClock(start time.Time, step time.Duration) *StepClock {
	return &StepClock{t: start, step: step}
}

// Now returns the current reading and advances the clock.
func (c *StepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.t
	c.t = c.t.Add(c.step)
	return t
}

// Tokens makes unguessable references such as verification ids. They are
// short-lived capabilities, not display numbers.
type Tokens interface{ New(prefix string) string }

// RandomTokens draws from crypto/rand.
type RandomTokens struct{}

// New returns prefix-<24 hex characters>.
func (RandomTokens) New(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err)) // never fails on supported platforms
	}
	return prefix + "-" + hex.EncodeToString(b)
}

// SequentialTokens counts. Deterministic, for tests and Call Lab, which runs
// on a throwaway fork and never protects real state with them.
type SequentialTokens struct {
	mu    sync.Mutex
	label string
	n     int
}

// NewSequentialTokens returns tokens like VER-LAB-0001.
func NewSequentialTokens(label string) *SequentialTokens { return &SequentialTokens{label: label} }

// New returns the next token.
func (t *SequentialTokens) New(prefix string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n++
	return fmt.Sprintf("%s-%s-%04d", prefix, t.label, t.n)
}

// ts formats a time as the contract does (RFC 3339 in Zurich time).
func ts(t time.Time) string { return t.In(Zurich).Format(time.RFC3339) }

// parseTS reads a timestamp written by ts; the zero time when invalid.
func parseTS(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// CHF formats Rappen as "CHF 120.00".
func CHF(rappen int64) string {
	sign := ""
	if rappen < 0 {
		sign, rappen = "-", -rappen
	}
	return fmt.Sprintf("%sCHF %d.%02d", sign, rappen/100, rappen%100)
}
