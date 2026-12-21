package sim

import (
	"context"
	"testing"
	"time"
)

func TestPaceCatchesUpThenFollowsTheClock(t *testing.T) {
	now := time.Now()
	e := NewEngine(now.Add(-time.Hour))
	var ran []time.Duration
	record := func() { ran = append(ran, time.Since(now)) }
	e.At(now.Add(-30*time.Minute), record) // in the past: due at once
	e.At(now.Add(200*time.Millisecond), record)
	Pace(context.Background(), e, now, now, 1)
	e.Run(now.Add(time.Second))
	if len(ran) != 2 {
		t.Fatalf("ran %d callbacks, want 2", len(ran))
	}
	if ran[0] > 100*time.Millisecond {
		t.Errorf("past event waited %v", ran[0])
	}
	if ran[1] < 190*time.Millisecond {
		t.Errorf("future event ran early after %v", ran[1])
	}
}

func TestPaceStopsWaitingWhenCancelled(t *testing.T) {
	now := time.Now()
	e := NewEngine(now)
	e.At(now.Add(time.Hour), func() {})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	Pace(ctx, e, now, now, 1)
	start := time.Now()
	e.Run(now.Add(2 * time.Hour))
	if time.Since(start) > time.Second {
		t.Fatal("pacer ignored cancellation")
	}
}
