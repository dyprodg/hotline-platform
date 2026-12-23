package acd

import (
	"math"
	"math/rand/v2"
	"sort"
	"time"
)

// TimedRequest is a contact that arrives at a given moment.
type TimedRequest struct {
	At  time.Time
	Req EnqueueRequest
}

// Admit plays arrivals in time order: the clock advances to each arrival
// (firing every timer due before it), the contact is enqueued, and finally
// the clock advances to `to`. Arrivals after `to` are ignored.
func (e *Engine) Admit(to time.Time, arrivals []TimedRequest) {
	sorted := append([]TimedRequest(nil), arrivals...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range sorted {
		if a.At.After(to) {
			break
		}
		if a.At.After(e.nowLocked()) {
			e.advanceToLocked(a.At)
		}
		_, events := e.enqueueLocked(a.Req)
		e.bus.Publish(events...)
	}
	e.advanceToLocked(to)
}

// PoissonTimes draws the arrival moments of a Poisson process with rate
// perHour in (from, to].
func PoissonTimes(r *rand.Rand, perHour float64, from, to time.Time) []time.Time {
	if perHour <= 0 || !to.After(from) {
		return nil
	}
	ratePerSec := perHour / 3600
	var out []time.Time
	t := from
	for {
		gap := -math.Log(1-r.Float64()) / ratePerSec
		t = t.Add(time.Duration(gap * float64(time.Second)))
		if t.After(to) {
			return out
		}
		out = append(out, t)
	}
}
