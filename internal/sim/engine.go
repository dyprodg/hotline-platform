package sim

import (
	"container/heap"
	"sync/atomic"
	"time"
)

// Engine is a discrete-event scheduler. Callbacks run in time order; ties
// run in the order they were scheduled, which keeps runs deterministic.
type Engine struct {
	now   time.Time
	seq   uint64
	queue eventQueue
	halt  atomic.Bool // set from another goroutine on shutdown
	// BeforeStep, if set, is called with the time of the next callback
	// before the clock advances. The real-time pacer uses it to sleep.
	BeforeStep func(next time.Time)
}

// NewEngine returns an engine whose clock starts at start.
func NewEngine(start time.Time) *Engine { return &Engine{now: start} }

// Now returns the current simulated time.
func (e *Engine) Now() time.Time { return e.now }

// At schedules fn at t. A time in the past runs at the current time.
func (e *Engine) At(t time.Time, fn func()) {
	if t.Before(e.now) {
		t = e.now
	}
	e.seq++
	heap.Push(&e.queue, &item{at: t, seq: e.seq, fn: fn})
}

// After schedules fn after d.
func (e *Engine) After(d time.Duration, fn func()) { e.At(e.now.Add(d), fn) }

// Stop makes Run return before the next callback. Safe to call from any
// goroutine.
func (e *Engine) Stop() { e.halt.Store(true) }

// Pending returns the number of scheduled callbacks.
func (e *Engine) Pending() int { return e.queue.Len() }

// Run executes callbacks until the queue is empty or the next callback is
// after until. It returns the number of callbacks executed.
func (e *Engine) Run(until time.Time) int {
	n := 0
	for e.queue.Len() > 0 && !e.halt.Load() {
		next := e.queue[0]
		if next.at.After(until) {
			break
		}
		if e.BeforeStep != nil {
			e.BeforeStep(next.at)
		}
		heap.Pop(&e.queue)
		e.now = next.at
		next.fn()
		n++
	}
	if e.now.Before(until) && e.queue.Len() == 0 {
		e.now = until
	}
	return n
}

type item struct {
	at  time.Time
	seq uint64
	fn  func()
}

type eventQueue []*item

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].at.Equal(q[j].at) {
		return q[i].seq < q[j].seq
	}
	return q[i].at.Before(q[j].at)
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(x any)   { *q = append(*q, x.(*item)) }
func (q *eventQueue) Pop() any {
	old := *q
	n := len(old)
	it := old[n-1]
	old[n-1] = nil
	*q = old[:n-1]
	return it
}
