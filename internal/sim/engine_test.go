package sim

import (
	"testing"
	"time"
)

func TestEngineRunsInTimeOrderAndTiesInScheduleOrder(t *testing.T) {
	start := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	e := NewEngine(start)
	var got []string
	e.At(start.Add(2*time.Second), func() { got = append(got, "c") })
	e.At(start.Add(time.Second), func() { got = append(got, "a") })
	e.At(start.Add(time.Second), func() {
		got = append(got, "b")
		e.After(500*time.Millisecond, func() { got = append(got, "b2") })
	})
	n := e.Run(start.Add(time.Hour))
	want := []string{"a", "b", "b2", "c"}
	if n != len(want) {
		t.Fatalf("ran %d callbacks, want %d", n, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
	if !e.Now().Equal(start.Add(time.Hour)) {
		t.Fatalf("clock = %v, want end of run", e.Now())
	}
}

func TestEngineStopsAtUntil(t *testing.T) {
	start := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	e := NewEngine(start)
	ran := false
	e.At(start.Add(2*time.Hour), func() { ran = true })
	e.Run(start.Add(time.Hour))
	if ran || e.Pending() != 1 {
		t.Fatalf("callback after until must stay pending")
	}
}

func TestEnginePastTimesRunNow(t *testing.T) {
	start := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	e := NewEngine(start)
	var at time.Time
	e.At(start.Add(-time.Hour), func() { at = e.Now() })
	e.Run(start.Add(time.Minute))
	if !at.Equal(start) {
		t.Fatalf("past callback ran at %v, want %v", at, start)
	}
}
