// Package sim runs a discrete-event simulation of a contact center described
// by a scenario. It emits domain events in simulated time order; it knows
// nothing about Genesys, AWS or the transport that carries the events.
package sim

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/scenario"
)

// drainTime lets contacts that are still open at the end of the scenario
// finish, so every conversation that starts also ends.
const drainTime = 4 * time.Hour

// Simulator runs one scenario. It is not safe for concurrent use.
type Simulator struct {
	sc   *scenario.Scenario
	eng  *Engine
	rnd  *Random
	sink domain.Sink
	err  error

	intents     map[string]*scenario.Intent
	intentPick  Weighted
	channelPick Weighted
	langPick    Weighted
	queues      map[string]*queueState
	agents      []*agent
	customers   map[int]*customer
	dnis        string

	stats Summary
}

// Summary counts what happened during a run.
type Summary struct {
	Events        int
	Contacts      int
	RepeatContact int
	SelfService   int
	Answered      int
	Abandoned     int
	Transfers     int
	Overflows     int
	Agents        int
}

type contactState int

const (
	stateIVR contactState = iota
	stateWaiting
	stateWithAgent
	stateDone
)

type contact struct {
	convID      string
	customerPID string
	sessionID   string
	channel     domain.Channel
	intent      *scenario.Intent
	customer    *customer
	repeatOf    string
	arrived     time.Time
	state       contactState
	queue       *queueState
	enqueued    time.Time
	epoch       int
	waitTotal   time.Duration
	misrouted   bool
	transferred bool
	priority    int
}

type customer struct {
	id       string
	segment  string
	language string
	ani      string
}

type queueState struct {
	cfg     scenario.Queue
	waiting []*contact
}

// New prepares a simulation. Events go to sink.
func New(sc *scenario.Scenario, sink domain.Sink) *Simulator {
	s := &Simulator{
		sc:        sc,
		eng:       NewEngine(sc.StartTime()),
		rnd:       NewRandom(sc.Seed),
		sink:      sink,
		intents:   map[string]*scenario.Intent{},
		queues:    map[string]*queueState{},
		customers: map[int]*customer{},
		dnis:      "tel:+41585550100",
	}
	shares := map[string]float64{}
	for i := range sc.Intents {
		in := &sc.Intents[i]
		s.intents[in.ID] = in
		shares[in.ID] = in.Share
	}
	s.intentPick = NewWeighted(shares)
	s.channelPick = NewWeighted(sc.Demand.ChannelMix)
	s.langPick = NewWeighted(sc.Customers.Languages)
	for _, q := range sc.Queues {
		s.queues[q.ID] = &queueState{cfg: q}
	}
	s.buildRoster()
	return s
}

// Engine exposes the scheduler, e.g. to attach a real-time pacer.
func (s *Simulator) Engine() *Engine { return s.eng }

// Run simulates the whole scenario and returns a summary. It stops at the
// first error returned by the sink.
func (s *Simulator) Run() (Summary, error) {
	s.scheduleDays()
	end := s.sc.EndTime().Add(drainTime)
	s.eng.At(end, s.closeOpen)
	s.eng.Run(end)
	s.stats.Agents = len(s.agents)
	return s.stats, s.err
}

// closeOpen ends contacts that are still queued when the run is over, for
// example e-mails that arrived on Saturday for a team that only works on
// weekdays. Without this, those conversations would never end.
func (s *Simulator) closeOpen() {
	ids := make([]string, 0, len(s.queues))
	for id := range s.queues {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		for _, c := range slices.Clone(s.queues[id].waiting) {
			s.leaveQueue(c, domain.OutcomeDisconnect)
			s.finish(c, domain.DisconnectSystem, map[string]string{"resolved": "false", "carriedOver": "true"})
		}
	}
}

func (s *Simulator) emit(e domain.Event) {
	if s.err != nil {
		return
	}
	e.Time = s.eng.Now()
	if err := s.sink.Emit(e); err != nil {
		s.err = fmt.Errorf("emit %s: %w", e.Kind, err)
		s.eng.Stop()
		return
	}
	s.stats.Events++
}

// scheduleDays plans arrivals and shifts day by day, so the scheduler only
// holds one day of arrivals at a time.
func (s *Simulator) scheduleDays() {
	loc := s.sc.Location()
	start := s.sc.StartTime()
	y, m, d := start.Date()
	for day := time.Date(y, m, d, 0, 0, 0, 0, loc); day.Before(s.sc.EndTime()); day = day.AddDate(0, 0, 1) {
		day := day
		s.eng.At(day, func() {
			s.planShifts(day)
			s.planArrivals(day)
		})
	}
}

// planArrivals draws the day's new contacts as a non-homogeneous Poisson
// process: a fixed rate per opening hour, shaped by the hourly profile.
func (s *Simulator) planArrivals(day time.Time) {
	win, open := s.sc.Hours[scenario.DayKey(day.Weekday())]
	if !open {
		return
	}
	factor := 1.0
	if f, ok := s.sc.Demand.WeekdayFactor[scenario.DayKey(day.Weekday())]; ok {
		factor = f
	}
	if s.sc.Demand.DailyNoise > 0 {
		factor *= float64(s.rnd.LogNormal(time.Second, s.sc.Demand.DailyNoise)) / float64(time.Second)
	}
	openAt, closeAt := win.Open.On(day), win.Close.On(day)

	type slot struct {
		from, to time.Time
		weight   float64
	}
	var slots []slot
	var total float64
	for h := openAt.Truncate(time.Hour); h.Before(closeAt); h = h.Add(time.Hour) {
		from, to := maxTime(h, openAt), minTime(h.Add(time.Hour), closeAt)
		w := s.sc.Demand.HourlyProfile[h.Hour()] * to.Sub(from).Hours()
		slots = append(slots, slot{from, to, w})
		total += w
	}
	if total == 0 {
		return
	}
	daily := s.sc.Demand.DailyVolume * factor
	for _, sl := range slots {
		rate := daily * sl.weight / total / sl.to.Sub(sl.from).Seconds() // contacts per second
		s.poisson(sl.from, sl.to, rate, "")
		for i, inc := range s.sc.Incidents {
			from := maxTime(sl.from, s.sc.IncidentStart(i))
			to := minTime(sl.to, s.sc.IncidentStart(i).Add(inc.Duration.D()))
			if !from.Before(to) || inc.Multiplier <= 1 {
				continue
			}
			extra := rate * s.intents[inc.Intent].Share * (inc.Multiplier - 1)
			s.poisson(from, to, extra, inc.Intent)
		}
	}
}

// poisson schedules arrivals with exponential gaps. An empty intent means
// "draw from the intent mix".
func (s *Simulator) poisson(from, to time.Time, perSecond float64, intent string) {
	if perSecond <= 0 {
		return
	}
	mean := time.Duration(float64(time.Second) / perSecond)
	for t := from.Add(s.rnd.Exp(mean)); t.Before(to) && t.Before(s.sc.EndTime()); t = t.Add(s.rnd.Exp(mean)) {
		id := intent
		if id == "" {
			id = s.intentPick.Pick(s.rnd)
		}
		in := s.intents[id]
		s.eng.At(t, func() { s.arrive(in, s.randomCustomer(), "") })
	}
}

func (s *Simulator) randomCustomer() *customer {
	n := s.rnd.IntN(s.sc.Customers.Population)
	if c, ok := s.customers[n]; ok {
		return c
	}
	c := &customer{
		id:       "C" + strconv.Itoa(1000000+n),
		segment:  "private",
		language: s.langPick.Pick(s.rnd),
		ani:      fmt.Sprintf("tel:+417%d%07d", 5+s.rnd.IntN(5), s.rnd.IntN(10000000)),
	}
	if s.rnd.Chance(s.sc.Customers.BusinessRate) {
		c.segment = "business"
	}
	s.customers[n] = c
	return c
}

func (s *Simulator) arrive(in *scenario.Intent, cu *customer, repeatOf string) {
	c := &contact{
		convID:      s.rnd.UUID(),
		customerPID: s.rnd.UUID(),
		sessionID:   s.rnd.UUID(),
		channel:     domain.Channel(s.channelPick.Pick(s.rnd)),
		intent:      in,
		customer:    cu,
		repeatOf:    repeatOf,
		arrived:     s.eng.Now(),
		priority:    in.Priority,
	}
	if cu.segment == "business" {
		c.priority++
	}
	s.stats.Contacts++
	if repeatOf != "" {
		s.stats.RepeatContact++
	}
	s.emit(s.conv(c, domain.CustomerStart))

	if c.channel != domain.Voice {
		s.enqueue(c, s.queues[in.Queue], true)
		return
	}
	c.state = stateIVR
	ivr := s.conv(c, domain.FlowStart)
	ivr.FlowID, ivr.FlowName = s.sc.IVR.FlowID, s.sc.IVR.FlowName
	s.emit(ivr)
	s.eng.After(s.rnd.LogNormal(s.sc.IVR.Duration.D(), 0.4), func() { s.leaveIVR(c) })
}

func (s *Simulator) leaveIVR(c *contact) {
	outcome := s.conv(c, domain.FlowOutcome)
	outcome.FlowID, outcome.FlowName = s.sc.IVR.FlowID, s.sc.IVR.FlowName
	end := s.conv(c, domain.FlowEnd)
	end.FlowID, end.FlowName = s.sc.IVR.FlowID, s.sc.IVR.FlowName

	if s.rnd.Chance(c.intent.SelfServiceRate) {
		outcome.FlowOutcome, end.FlowExit = "SUCCESS", "DISCONNECT"
		s.emit(outcome)
		s.emit(end)
		s.stats.SelfService++
		s.finish(c, domain.DisconnectEndpoint, map[string]string{"resolved": "true", "selfService": "true"})
		return
	}
	outcome.FlowOutcome, end.FlowExit = "FAILURE", "TRANSFER"
	s.emit(outcome)
	s.emit(end)
	target := c.intent.Queue
	if c.intent.MisrouteRate > 0 && s.rnd.Chance(c.intent.MisrouteRate) {
		target, c.misrouted = c.intent.MisrouteTo, true
	}
	s.enqueue(c, s.queues[target], true)
}

// enqueue puts a contact into a queue. fresh starts a new patience timer:
// a caller is patient once per queue visit that they did not cause.
func (s *Simulator) enqueue(c *contact, q *queueState, fresh bool) {
	c.state = stateWaiting
	c.queue = q
	c.enqueued = s.eng.Now()
	c.epoch++
	ev := s.conv(c, domain.ACDStart)
	ev.QueueID, ev.Priority = q.cfg.ID, c.priority
	s.emit(ev)

	if a := s.idleAgentFor(q); a != nil {
		s.connect(c, a)
		return
	}
	q.waiting = append(q.waiting, c)

	epoch := c.epoch
	if fresh {
		if mean, ok := s.sc.Customers.Patience[string(c.channel)]; ok && mean.D() > 0 {
			s.eng.After(s.rnd.LogNormal(mean.D(), 0.8), func() {
				if c.state == stateWaiting {
					s.abandon(c)
				}
			})
		}
	}
	if of := q.cfg.Overflow; of != nil {
		s.eng.After(of.After.D(), func() {
			if c.state == stateWaiting && c.epoch == epoch {
				s.overflow(c, s.queues[of.To])
			}
		})
	}
}

func (s *Simulator) leaveQueue(c *contact, outcome string) {
	q := c.queue
	q.waiting = slices.DeleteFunc(q.waiting, func(x *contact) bool { return x == c })
	waited := s.eng.Now().Sub(c.enqueued)
	c.waitTotal += waited
	ev := s.conv(c, domain.ACDEnd)
	ev.QueueID, ev.ACDOutcome, ev.ConnectedDuration = q.cfg.ID, outcome, waited
	s.emit(ev)
}

func (s *Simulator) overflow(c *contact, to *queueState) {
	s.leaveQueue(c, domain.OutcomeFlowOut)
	s.stats.Overflows++
	s.enqueue(c, to, false)
}

func (s *Simulator) abandon(c *contact) {
	s.leaveQueue(c, domain.OutcomeAbandon)
	s.stats.Abandoned++
	s.finish(c, domain.DisconnectClient, map[string]string{"resolved": "false", "abandoned": "true"})
	// Many callers who give up try again later the same day.
	if s.rnd.Chance(0.5) {
		s.scheduleRepeat(c, s.rnd.Uniform(5*time.Minute, 2*time.Hour))
	}
}

// connect hands a contact to an agent: the agent is alerted, then talks.
func (s *Simulator) connect(c *contact, a *agent) {
	s.leaveQueue(c, domain.OutcomeAnswered)
	s.stats.Answered++
	c.state = stateWithAgent
	a.busyWith(c)
	s.agentRouting(a, domain.RoutingInteracting)

	start := s.conv(c, domain.UserStart)
	start.UserID, start.QueueID = a.id, c.queue.cfg.ID
	start.ParticipantID = a.participant(s.rnd)
	s.emit(start)

	alert := s.rnd.Uniform(2*time.Second, 7*time.Second)
	if c.channel == domain.Email {
		alert = s.rnd.Uniform(5*time.Second, 30*time.Second)
	}
	s.eng.After(alert, func() { s.talk(c, a, start.ParticipantID, alert) })
}

func (s *Simulator) talk(c *contact, a *agent, agentPID string, alert time.Duration) {
	in := c.intent
	if c.misrouted && !c.transferred {
		// The agent notices the wrong topic and transfers the caller.
		talk := s.rnd.LogNormal(70*time.Second, 0.4)
		s.eng.After(talk, func() {
			s.userEnd(c, a, agentPID, domain.DisconnectTransfer, alert, talk, 0)
			from := c.queue.cfg.ID
			c.transferred = true
			s.stats.Transfers++
			s.afterCallWork(c, a, agentPID, from, s.rnd.Uniform(5*time.Second, 20*time.Second), "TRANSFERRED")
			s.enqueue(c, s.queues[in.Queue], false)
		})
		return
	}
	talk := s.rnd.LogNormal(time.Duration(float64(in.TalkTime.D())*a.ahtFactor), 0.6)
	var hold time.Duration
	if s.rnd.Chance(in.HoldRate) {
		hold = s.rnd.LogNormal(in.HoldTime.D(), 0.5)
	}
	s.eng.After(talk+hold, func() {
		disconnect := domain.DisconnectPeer
		if s.rnd.Chance(0.6) {
			disconnect = domain.DisconnectClient
		}
		s.userEnd(c, a, agentPID, disconnect, alert, talk+hold, hold)

		p := in.Resolution + a.resolutionBonus
		if c.transferred {
			p -= 0.1
		}
		if c.repeatOf != "" {
			p -= 0.05
		}
		resolved := s.rnd.Chance(p)
		code := s.wrapUp(in, resolved)
		attrs := map[string]string{"resolved": strconv.FormatBool(resolved)}
		if c.transferred {
			attrs["transferred"] = "true"
		}
		if score, ok := s.survey(c, resolved); ok {
			attrs["csat"] = strconv.Itoa(score)
		}
		s.finish(c, disconnect, attrs)
		if !resolved && s.rnd.Chance(s.sc.Customers.RepeatProbability) {
			s.scheduleRepeat(c, s.rnd.Uniform(s.sc.Customers.RepeatDelayMin.D(), s.sc.Customers.RepeatDelayMax.D()))
		}
		acw := s.rnd.LogNormal(time.Duration(float64(in.ACWTime.D())*a.acwFactor), 0.5)
		s.afterCallWork(c, a, agentPID, c.queue.cfg.ID, acw, code)
	})
}

func (s *Simulator) userEnd(c *contact, a *agent, agentPID, disconnect string, alert, interacting, hold time.Duration) {
	ev := s.conv(c, domain.UserEnd)
	ev.ParticipantID = agentPID
	ev.UserID, ev.QueueID, ev.Disconnect = a.id, c.queue.cfg.ID, disconnect
	ev.AlertingDuration, ev.InteractingDuration, ev.HeldDuration = alert, interacting, hold
	ev.ConnectedDuration = alert + interacting
	s.emit(ev)
}

func (s *Simulator) afterCallWork(c *contact, a *agent, agentPID, queueID string, d time.Duration, code string) {
	s.eng.After(d, func() {
		ev := s.conv(c, domain.AfterCallWork)
		ev.ParticipantID = agentPID
		ev.UserID, ev.QueueID, ev.WrapUpCode, ev.WrapUpDuration = a.id, queueID, code, d
		s.emit(ev)
		s.agentFree(a)
	})
}

// finish ends the customer side of a contact and publishes its attributes.
func (s *Simulator) finish(c *contact, disconnect string, attrs map[string]string) {
	c.state = stateDone
	ev := s.conv(c, domain.CustomerEnd)
	ev.Disconnect, ev.ConnectedDuration = disconnect, s.eng.Now().Sub(c.arrived)
	s.emit(ev)

	all := map[string]string{
		"intent":     c.intent.ID,
		"segment":    c.customer.segment,
		"language":   c.customer.language,
		"customerId": c.customer.id,
	}
	if c.repeatOf != "" {
		all["repeatOf"] = c.repeatOf
	}
	if c.misrouted {
		all["misrouted"] = "true"
	}
	for k, v := range attrs {
		all[k] = v
	}
	at := s.conv(c, domain.Attributes)
	at.Attributes = all
	s.emit(at)
}

func (s *Simulator) scheduleRepeat(c *contact, after time.Duration) {
	t := s.nextOpen(s.eng.Now().Add(after))
	if t.IsZero() || !t.Before(s.sc.EndTime()) {
		return
	}
	in, cu, prev := c.intent, c.customer, c.convID
	s.eng.At(t, func() { s.arrive(in, cu, prev) })
}

// nextOpen returns t if the hotline is open then, otherwise a random time
// in the first three hours of the next opening window (within 7 days).
func (s *Simulator) nextOpen(t time.Time) time.Time {
	t = t.In(s.sc.Location())
	for i := 0; i < 8; i++ {
		day := t.AddDate(0, 0, i)
		win, ok := s.sc.Hours[scenario.DayKey(day.Weekday())]
		if !ok {
			continue
		}
		open, closeAt := win.Open.On(day), win.Close.On(day)
		if i == 0 && !t.Before(open) && t.Before(closeAt) {
			return t
		}
		if t.Before(open) {
			span := minTime(open.Add(3*time.Hour), closeAt).Sub(open)
			return open.Add(s.rnd.Uniform(0, span))
		}
	}
	return time.Time{}
}

func (s *Simulator) wrapUp(in *scenario.Intent, resolved bool) string {
	var codes []string
	for _, w := range in.WrapUps {
		if w.Resolved == resolved {
			codes = append(codes, w.Code)
		}
	}
	if len(codes) == 0 {
		return in.WrapUps[0].Code
	}
	return codes[s.rnd.IntN(len(codes))]
}

// survey returns a satisfaction score from 1 to 5 for the share of
// customers who answer. Long waits, transfers and unresolved issues lower
// the score.
func (s *Simulator) survey(c *contact, resolved bool) (int, bool) {
	if !s.rnd.Chance(s.sc.Customers.SurveyRate) {
		return 0, false
	}
	score := 4.4
	switch {
	case c.waitTotal > 2*time.Minute:
		score -= 0.9
	case c.waitTotal > 45*time.Second:
		score -= 0.4
	}
	if !resolved {
		score -= 1.4
	}
	if c.transferred {
		score -= 0.5
	}
	score = math.Round(s.rnd.Normal(score, 0.6))
	return int(math.Max(1, math.Min(5, score))), true
}

// conv builds a conversation event with the fields every such event carries.
func (s *Simulator) conv(c *contact, k domain.Kind) domain.Event {
	return domain.Event{
		Kind:           k,
		ConversationID: c.convID,
		ParticipantID:  c.customerPID,
		SessionID:      c.sessionID,
		Channel:        c.channel,
		ANI:            c.customer.ani,
		DNIS:           s.dnis,
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
