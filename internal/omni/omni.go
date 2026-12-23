// Package omni holds three contact-centre engines that sit next to the voice
// hotline of the fictional HelvetiaTel AG:
//
//   - the omnichannel written inbox with a deterministic triage (inbox.go,
//     triage.go),
//   - the reverse roleplay arena, in which a scripted customer calls a human
//     agent and a scorecard grades the call (roleplay.go, grading.go),
//   - the AI FinOps cost engine with the ElevenLabs post-call webhook and a
//     hard budget circuit breaker (finops.go, webhook.go).
//
// The package is self-contained: it uses the standard library only, keeps its
// state in memory behind mutexes and never talks to the network. Every store
// takes a Clock, so a fixed clock makes each of them fully deterministic.
// All data is synthetic; customer ids match the seed of internal/telco.
//
// Money is int64: Rappen for amounts a customer sees, micro-CHF (one
// millionth of a franc) and micro-USD where a single LLM turn costs less
// than a Rappen.
package omni

import (
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	// The distroless runtime image has no zoneinfo; embed it.
	_ "time/tzdata"
)

// Errors of the package. Every error a store returns wraps one of them, so
// a caller maps them to a status code with errors.Is. Messages are fixed
// text and never echo input.
var (
	// ErrNotFound reports an unknown ticket, session, scenario or call.
	ErrNotFound = errors.New("omni: not found")
	// ErrInvalid reports a request that fails validation.
	ErrInvalid = errors.New("omni: invalid request")
	// ErrConflict reports a request the current state does not allow.
	ErrConflict = errors.New("omni: conflict")
	// ErrSignature reports a webhook whose signature must not be trusted.
	ErrSignature = errors.New("omni: webhook signature rejected")
)

// Zurich is the time zone of every timestamp and of the budget day.
var Zurich = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return loc
}()

// SeedTime is "now" of the demo data, the same morning internal/telco uses.
var SeedTime = time.Date(2026, 12, 21, 10, 0, 0, 0, Zurich)

// Clock tells the time. Tests inject a deterministic one.
type Clock interface{ Now() time.Time }

// SystemClock is the wall clock.
type SystemClock struct{}

// Now returns the current time in Zurich.
func (SystemClock) Now() time.Time { return time.Now().In(Zurich) }

// ManualClock stands still until it is told to move. It is safe for
// concurrent use.
type ManualClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewManualClock returns a clock that reads start.
func NewManualClock(start time.Time) *ManualClock { return &ManualClock{t: start} }

// Now returns the current reading.
func (c *ManualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Advance moves the clock forward by d.
func (c *ManualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// Set moves the clock to t.
func (c *ManualClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func clockOrSystem(c Clock) Clock {
	if c == nil {
		return SystemClock{}
	}
	return c
}

// Money units.
const (
	// MicroPerCHF is the number of micro-CHF in one franc.
	MicroPerCHF int64 = 1_000_000
	// MicroPerRappen is the number of micro-CHF in one Rappen.
	MicroPerRappen int64 = 10_000
)

// MicroCHFToRappen rounds micro-CHF to whole Rappen, half away from zero.
func MicroCHFToRappen(micro int64) int64 { return ratio([]int64{micro}, []int64{MicroPerRappen}) }

// ratio returns the product of num divided by the product of den, rounded
// half away from zero. It works in arbitrary precision, so a chain of rate,
// seconds, multiplier and exchange rate rounds once and cannot overflow.
// A zero denominator yields 0.
func ratio(num, den []int64) int64 {
	n, d := big.NewInt(1), big.NewInt(1)
	for _, v := range num {
		n.Mul(n, big.NewInt(v))
	}
	for _, v := range den {
		d.Mul(d, big.NewInt(v))
	}
	if d.Sign() == 0 {
		return 0
	}
	if d.Sign() < 0 {
		n.Neg(n)
		d.Neg(d)
	}
	neg := n.Sign() < 0
	n.Abs(n)
	// round half up on the magnitude: (2n + d) / 2d
	n.Mul(n, big.NewInt(2)).Add(n, d)
	n.Quo(n, d.Mul(d, big.NewInt(2)))
	if !n.IsInt64() {
		if neg {
			return -1 << 63
		}
		return 1<<63 - 1
	}
	if neg {
		return -n.Int64()
	}
	return n.Int64()
}

// CHF formats Rappen as "CHF 120.00".
func CHF(rappen int64) string {
	sign := ""
	if rappen < 0 {
		sign, rappen = "-", -rappen
	}
	return fmt.Sprintf("%sCHF %d.%02d", sign, rappen/100, rappen%100)
}

// CustomerRef is what the engines know about a customer of the seed without
// asking the CRM: enough to label a ticket or a screen pop.
type CustomerRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Segment    string `json:"segment"` // private | business
	Language   string `json:"language"`
	City       string `json:"city"`
	PostalCode string `json:"postal_code"`
}

// Customer segments.
const (
	SegmentPrivate  = "private"
	SegmentBusiness = "business"
	// SegmentVIP names the VIP tier of the L1 auto-resolve policy. The CRM
	// and the inbox know private and business only; an enterprise account
	// of the VIP roster gets the VIP tier (see TierFor).
	SegmentVIP = "vip"
)

// knownCustomers mirrors the 20 synthetic customers of internal/telco.
var knownCustomers = []CustomerRef{
	{"C-1001", "Anna Muster", SegmentPrivate, "de", "Bern", "3011"},
	{"C-1002", "Jonas Keller", SegmentPrivate, "de", "Zürich", "8004"},
	{"C-1003", "Sophie Favre", SegmentPrivate, "fr", "Genève", "1205"},
	{"C-1004", "Lukas Meier", SegmentPrivate, "de", "Basel", "4051"},
	{"C-1005", "Mia Schneider", SegmentPrivate, "de", "Zürich", "8037"},
	{"C-1006", "Huber Treuhand AG", SegmentBusiness, "de", "Zug", "6300"},
	{"C-1007", "Luca Beispiel", SegmentPrivate, "it", "Lugano", "6900"},
	{"C-1008", "Nora Steiner", SegmentPrivate, "de", "Luzern", "6003"},
	{"C-1009", "David Weber", SegmentPrivate, "de", "Winterthur", "8400"},
	{"C-1010", "Laura Brunner", SegmentPrivate, "de", "Bern", "3007"},
	{"C-1011", "Thomas Frei", SegmentPrivate, "de", "Basel", "4055"},
	{"C-1012", "Muster Schreinerei GmbH", SegmentBusiness, "fr", "Fribourg", "1700"},
	{"C-1013", "Céline Baumann", SegmentPrivate, "de", "Zug", "6302"},
	{"C-1014", "Simon Gerber", SegmentPrivate, "en", "Zürich", "8005"},
	{"C-1015", "Amélie Dubois", SegmentPrivate, "fr", "Genève", "1203"},
	{"C-1016", "Reto Zimmermann", SegmentPrivate, "de", "Bern", "3013"},
	{"C-1017", "Sara Wyss", SegmentPrivate, "de", "Luzern", "6005"},
	{"C-1018", "Bäckerei Moser AG", SegmentBusiness, "de", "Zürich", "8048"},
	{"C-1019", "Fabian Kunz", SegmentPrivate, "de", "Basel", "4057"},
	{"C-1020", "Lea Fischer", SegmentPrivate, "de", "Luzern", "6004"},
}

// LookupCustomer returns the seed customer with the given id.
func LookupCustomer(id string) (CustomerRef, bool) {
	for _, c := range knownCustomers {
		if c.ID == id {
			return c, true
		}
	}
	return CustomerRef{}, false
}

// validLanguage reports whether lang is one of the four the engines speak.
func validLanguage(lang string) bool {
	switch lang {
	case "de", "fr", "it", "en":
		return true
	}
	return false
}
