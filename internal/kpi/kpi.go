// Package kpi computes contact-center key figures from Genesys-format
// events. It only reads what a downstream consumer would see on
// EventBridge, so it doubles as a reference implementation for the
// analytics platform and as a plausibility check for the simulator.
package kpi

import (
	"slices"
	"strconv"
	"time"

	"github.com/dyprodg/hotline-platform/internal/genesys"
)

// Interval is the reporting granularity used throughout the platform.
const Interval = 15 * time.Minute

// Thresholds per queue for the service level, e.g. 20s.
type Thresholds map[string]time.Duration

// Key identifies one queue in one interval.
type Key struct {
	Queue string
	Start time.Time
}

// QueueStats are additive counters; ratios are derived on read.
type QueueStats struct {
	Offered        int
	Answered       int
	AnsweredInSL   int
	Abandoned      int
	ShortAbandoned int // abandoned within 5 seconds, excluded from SL
	FlowOut        int
	Transfers      int
	AnswerWait     time.Duration
	AbandonWait    time.Duration
	Handled        int
	Talk           time.Duration
	Hold           time.Duration
	ACW            time.Duration
}

// Add merges another set of counters into s.
func (s *QueueStats) Add(o QueueStats) {
	s.Offered += o.Offered
	s.Answered += o.Answered
	s.AnsweredInSL += o.AnsweredInSL
	s.Abandoned += o.Abandoned
	s.ShortAbandoned += o.ShortAbandoned
	s.FlowOut += o.FlowOut
	s.Transfers += o.Transfers
	s.AnswerWait += o.AnswerWait
	s.AbandonWait += o.AbandonWait
	s.Handled += o.Handled
	s.Talk += o.Talk
	s.Hold += o.Hold
	s.ACW += o.ACW
}

// ServiceLevel is the share answered within the threshold, of all
// contacts answered or abandoned after more than five seconds.
func (s QueueStats) ServiceLevel() float64 {
	return ratio(float64(s.AnsweredInSL), float64(s.Answered+s.Abandoned-s.ShortAbandoned))
}

// AbandonRate is abandoned contacts over answered plus abandoned.
func (s QueueStats) AbandonRate() float64 {
	return ratio(float64(s.Abandoned), float64(s.Answered+s.Abandoned))
}

// ASA is the average speed of answer.
func (s QueueStats) ASA() time.Duration {
	if s.Answered == 0 {
		return 0
	}
	return s.AnswerWait / time.Duration(s.Answered)
}

// AHT is the average handle time: talk, hold and after-call work.
func (s QueueStats) AHT() time.Duration {
	if s.Handled == 0 {
		return 0
	}
	return (s.Talk + s.ACW) / time.Duration(s.Handled)
}

// AgentStats sums agent time per interval.
type AgentStats struct {
	Idle        time.Duration
	Interacting time.Duration
	OffQueue    time.Duration // logged in but on break or meal
}

// Occupancy is the share of on-queue time spent working on contacts.
func (a AgentStats) Occupancy() float64 {
	return ratio(a.Interacting.Seconds(), (a.Idle + a.Interacting).Seconds())
}

// Outcome describes how one contact ended, from its attributes.
type Outcome struct {
	At          time.Time
	Intent      string
	Resolved    bool
	SelfService bool
	Abandoned   bool
	Repeat      bool
	Transferred bool
	CSAT        int
}

// Aggregator consumes events and keeps running totals.
type Aggregator struct {
	loc        *time.Location
	thresholds Thresholds

	Queues   map[Key]*QueueStats
	Agents   map[time.Time]*AgentStats
	Outcomes []Outcome

	agentState map[string]agentMark
	end        time.Time
}

type agentMark struct {
	state string
	since time.Time
}

// NewAggregator returns an aggregator that buckets by local time in loc.
func NewAggregator(loc *time.Location, th Thresholds) *Aggregator {
	return &Aggregator{
		loc:        loc,
		thresholds: th,
		Queues:     map[Key]*QueueStats{},
		Agents:     map[time.Time]*AgentStats{},
		agentState: map[string]agentMark{},
	}
}

func (a *Aggregator) bucket(t time.Time) time.Time {
	return t.In(a.loc).Truncate(Interval)
}

func (a *Aggregator) queue(id string, t time.Time) *QueueStats {
	k := Key{Queue: id, Start: a.bucket(t)}
	s, ok := a.Queues[k]
	if !ok {
		s = &QueueStats{}
		a.Queues[k] = s
	}
	return s
}

// Add consumes one envelope.
func (a *Aggregator) Add(env genesys.Envelope) {
	pattern, ok := genesys.PatternOf(env.DetailType)
	if !ok {
		return
	}
	b := env.Detail.EventBody
	t, err := time.Parse(time.RFC3339Nano, env.Detail.Timestamp)
	if err != nil {
		return
	}
	if t.After(a.end) {
		a.end = t
	}
	queueID, _ := b["queueId"].(string)
	switch pattern {
	case genesys.TopicACDStart:
		a.queue(queueID, t).Offered++
	case genesys.TopicACDEnd:
		s := a.queue(queueID, t)
		wait := durationMs(b["connectedDurationMs"])
		switch b["acdOutcome"] {
		case "ANSWERED":
			s.Answered++
			s.AnswerWait += wait
			if wait <= a.thresholds[queueID] {
				s.AnsweredInSL++
			}
		case "ABANDON":
			s.Abandoned++
			s.AbandonWait += wait
			if wait < 5*time.Second {
				s.ShortAbandoned++
			}
		case "FLOWOUT":
			s.FlowOut++
		}
	case genesys.TopicUserEnd:
		s := a.queue(queueID, t)
		if b["disconnectType"] == "transfer" {
			s.Transfers++
			return
		}
		s.Handled++
		s.Talk += durationMs(b["interactingDurationMs"])
		s.Hold += durationMs(b["heldDurationMs"])
	case genesys.TopicACW:
		if b["wrapupCode"] != "TRANSFERRED" {
			a.queue(queueID, t).ACW += durationMs(b["afterCallWorkDurationMs"])
		}
	case genesys.TopicAttributes:
		get := attributeGetter(b["attributes"])
		csat, _ := strconv.Atoi(get("csat"))
		a.Outcomes = append(a.Outcomes, Outcome{
			At:          t,
			Intent:      get("intent"),
			Resolved:    get("resolved") == "true",
			SelfService: get("selfService") == "true",
			Abandoned:   get("abandoned") == "true",
			Repeat:      get("repeatOf") != "",
			Transferred: get("transferred") == "true",
			CSAT:        csat,
		})
	case genesys.TopicRoutingStatus:
		rs, _ := b["routingStatus"].(map[string]any)
		status, _ := rs["status"].(string)
		id, _ := b["id"].(string)
		a.agentTransition(id, status, t)
	}
}

// Close accounts agent time up to the last event seen.
func (a *Aggregator) Close() {
	for id := range a.agentState {
		a.agentTransition(id, "", a.end)
	}
}

func (a *Aggregator) agentTransition(id, status string, t time.Time) {
	if prev, ok := a.agentState[id]; ok {
		a.spread(prev.state, prev.since, t)
	}
	if status == "" {
		delete(a.agentState, id)
		return
	}
	a.agentState[id] = agentMark{state: status, since: t}
}

// spread splits a time span over the intervals it touches.
func (a *Aggregator) spread(state string, from, to time.Time) {
	for from.Before(to) {
		start := a.bucket(from)
		next := start.Add(Interval)
		if next.After(to) {
			next = to
		}
		s, ok := a.Agents[start]
		if !ok {
			s = &AgentStats{}
			a.Agents[start] = s
		}
		d := next.Sub(from)
		switch state {
		case "IDLE":
			s.Idle += d
		case "INTERACTING":
			s.Interacting += d
		}
		from = next
	}
}

// Totals sums queue counters, optionally filtered.
func (a *Aggregator) Totals(keep func(Key) bool) QueueStats {
	var out QueueStats
	for k, s := range a.Queues {
		if keep == nil || keep(k) {
			out.Add(*s)
		}
	}
	return out
}

// AgentTotals sums agent time, optionally filtered by interval start.
func (a *Aggregator) AgentTotals(keep func(time.Time) bool) AgentStats {
	var out AgentStats
	for t, s := range a.Agents {
		if keep == nil || keep(t) {
			out.Idle += s.Idle
			out.Interacting += s.Interacting
		}
	}
	return out
}

// QueueIDs lists the queues seen, sorted.
func (a *Aggregator) QueueIDs() []string {
	seen := map[string]bool{}
	for k := range a.Queues {
		seen[k.Queue] = true
	}
	out := make([]string, 0, len(seen))
	for q := range seen {
		out = append(out, q)
	}
	slices.Sort(out)
	return out
}

// attributeGetter reads string attributes whether the body came straight
// from the mapper (map[string]string) or was decoded from JSON.
func attributeGetter(v any) func(string) string {
	switch m := v.(type) {
	case map[string]string:
		return func(k string) string { return m[k] }
	case map[string]any:
		return func(k string) string { s, _ := m[k].(string); return s }
	}
	return func(string) string { return "" }
}

func durationMs(v any) time.Duration {
	switch n := v.(type) {
	case float64:
		return time.Duration(n) * time.Millisecond
	case int64:
		return time.Duration(n) * time.Millisecond
	case int:
		return time.Duration(n) * time.Millisecond
	}
	return 0
}

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// OutcomeSummary condenses contact outcomes.
type OutcomeSummary struct {
	Contacts    int
	FCR         float64 // resolved share of contacts handled by an agent
	RepeatShare float64
	CSAT        float64 // average score of answered surveys
	Surveys     int
}

// Summarize condenses outcomes, optionally filtered.
func Summarize(outcomes []Outcome, keep func(Outcome) bool) OutcomeSummary {
	var out OutcomeSummary
	var handled, resolved, repeats, csat int
	for _, o := range outcomes {
		if keep != nil && !keep(o) {
			continue
		}
		out.Contacts++
		if o.Repeat {
			repeats++
		}
		if o.CSAT > 0 {
			out.Surveys++
			csat += o.CSAT
		}
		if !o.Abandoned && !o.SelfService {
			handled++
			if o.Resolved {
				resolved++
			}
		}
	}
	out.FCR = ratio(float64(resolved), float64(handled))
	out.RepeatShare = ratio(float64(repeats), float64(out.Contacts))
	out.CSAT = ratio(float64(csat), float64(out.Surveys))
	return out
}
