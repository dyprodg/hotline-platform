package kpi

import (
	"slices"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/genesys"
)

// Live keeps the figures a wallboard needs: who is waiting right now, what
// every agent is doing, and the running totals for today and the current
// interval. It is safe for concurrent use.
type Live struct {
	mu       sync.Mutex
	agg      *Aggregator
	loc      *time.Location
	events   int64
	asOf     time.Time
	version  uint64
	waiting  map[string]map[string]time.Time // queue -> conversation -> since
	routing  map[string]string               // agent -> routing status
	presence map[string]string               // agent -> system presence
}

// NewLive returns an empty tracker.
func NewLive(loc *time.Location, th Thresholds) *Live {
	return &Live{
		agg:      NewAggregator(loc, th),
		loc:      loc,
		waiting:  map[string]map[string]time.Time{},
		routing:  map[string]string{},
		presence: map[string]string{},
	}
}

// Add consumes one envelope.
func (l *Live) Add(env genesys.Envelope) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.agg.Add(env)
	l.events++
	l.version++
	t, err := time.Parse(time.RFC3339Nano, env.Detail.Timestamp)
	if err != nil {
		return
	}
	if t.After(l.asOf) {
		l.asOf = t
	}
	pattern, _ := genesys.PatternOf(env.DetailType)
	b := env.Detail.EventBody
	str := func(k string) string { s, _ := b[k].(string); return s }
	switch pattern {
	case genesys.TopicACDStart:
		q := l.waiting[str("queueId")]
		if q == nil {
			q = map[string]time.Time{}
			l.waiting[str("queueId")] = q
		}
		q[str("conversationId")] = t
	case genesys.TopicACDEnd:
		delete(l.waiting[str("queueId")], str("conversationId"))
	case genesys.TopicRoutingStatus:
		rs, _ := b["routingStatus"].(map[string]any)
		status, _ := rs["status"].(string)
		l.routing[str("id")] = status
	case genesys.TopicActivity:
		p, _ := b["presence"].(map[string]any)
		def, _ := p["presenceDefinition"].(map[string]any)
		sys, _ := def["systemPresence"].(string)
		l.presence[str("id")] = sys
	}
}

// Version changes whenever an event is added.
func (l *Live) Version() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version
}

// LiveQueue is one queue in a snapshot.
type LiveQueue struct {
	ID          string
	Waiting     int
	LongestWait time.Duration
	Today       QueueStats
	Interval    QueueStats
}

// LiveAgents counts agents by state.
type LiveAgents struct {
	LoggedIn, Idle, Interacting, OffQueue, Break, Meal int
	OccupancyToday                                     float64
}

// LiveSnapshot is a consistent copy of the figures at one moment.
type LiveSnapshot struct {
	AsOf     time.Time
	Events   int64
	Queues   []LiveQueue
	Agents   LiveAgents
	Today    QueueStats
	Outcomes OutcomeSummary
}

// Snapshot returns the current figures.
func (l *Live) Snapshot() LiveSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := LiveSnapshot{AsOf: l.asOf, Events: l.events}
	if l.asOf.IsZero() {
		return out
	}
	local := l.asOf.In(l.loc)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, l.loc)
	interval := l.agg.bucket(l.asOf)
	today := func(k Key) bool { return !k.Start.Before(dayStart) }

	ids := l.agg.QueueIDs()
	for q := range l.waiting {
		if !slices.Contains(ids, q) {
			ids = append(ids, q)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		lq := LiveQueue{
			ID:       id,
			Today:    l.agg.Totals(func(k Key) bool { return k.Queue == id && today(k) }),
			Interval: l.agg.Totals(func(k Key) bool { return k.Queue == id && k.Start.Equal(interval) }),
		}
		for _, since := range l.waiting[id] {
			lq.Waiting++
			lq.LongestWait = max(lq.LongestWait, l.asOf.Sub(since))
		}
		out.Queues = append(out.Queues, lq)
	}
	out.Today = l.agg.Totals(today)
	out.Outcomes = Summarize(l.agg.Outcomes, func(o Outcome) bool { return !o.At.Before(dayStart) })

	for id, p := range l.presence {
		switch p {
		case "OFFLINE", "":
			continue
		case "BREAK":
			out.Agents.Break++
		case "MEAL":
			out.Agents.Meal++
		}
		out.Agents.LoggedIn++
		if p != "ON_QUEUE" {
			continue
		}
		switch l.routing[id] {
		case "IDLE":
			out.Agents.Idle++
		case "INTERACTING":
			out.Agents.Interacting++
		default:
			out.Agents.OffQueue++
		}
	}

	// Agent time is booked on each transition; add the spans still open.
	agents := l.agg.AgentTotals(func(t time.Time) bool { return !t.Before(dayStart) })
	for _, m := range l.agg.agentState {
		d := l.asOf.Sub(maxTime(m.since, dayStart))
		if d <= 0 {
			continue
		}
		switch m.state {
		case "IDLE":
			agents.Idle += d
		case "INTERACTING":
			agents.Interacting += d
		}
	}
	out.Agents.OccupancyToday = agents.Occupancy()
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
