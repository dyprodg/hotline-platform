package sim

import (
	"context"
	"time"
)

// Pace slows the engine down so that simulated time follows the wall
// clock: simulated time t is due at wallAnchor + (t - simAnchor) / speed.
// Events that are already due run at once, so with simAnchor and wallAnchor
// both set to now, a scenario that started in the past catches up first and
// then runs in step with the clock. A speed of zero or less disables pacing.
func Pace(ctx context.Context, e *Engine, simAnchor, wallAnchor time.Time, speed float64) {
	if speed <= 0 {
		e.BeforeStep = nil
		return
	}
	e.BeforeStep = func(next time.Time) {
		due := wallAnchor.Add(time.Duration(float64(next.Sub(simAnchor)) / speed))
		d := time.Until(due)
		if d <= 0 {
			return
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
		}
	}
}
