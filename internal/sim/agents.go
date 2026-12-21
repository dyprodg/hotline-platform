package sim

import (
	"cmp"
	"slices"
	"sort"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/scenario"
)

type agentState int

const (
	agentOffline agentState = iota
	agentIdle
	agentBusy
	agentOnBreak
)

type breakPlan struct {
	presence string
	length   time.Duration
}

type agent struct {
	id    string
	name  string
	team  string
	site  string
	shift int

	skills          map[string]int
	senior          bool
	ahtFactor       float64
	acwFactor       float64
	resolutionBonus float64

	state         agentState
	idleSince     time.Time
	current       *contact
	pendingBreak  *breakPlan
	logoutPending bool
	queueIDs      []string
}

// Agent describes one simulated agent for dimension tables and dashboards.
type Agent struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Team   string         `json:"team"`
	Site   string         `json:"site"`
	Senior bool           `json:"senior"`
	Skills map[string]int `json:"skills"`
	Queues []string       `json:"queues"`
}

// Roster returns the agents of the scenario in a stable order.
func (s *Simulator) Roster() []Agent {
	out := make([]Agent, 0, len(s.agents))
	for _, a := range s.agents {
		out = append(out, Agent{ID: a.id, Name: a.name, Team: a.team, Site: a.site, Senior: a.senior, Skills: a.skills, Queues: a.queueIDs})
	}
	return out
}

var (
	firstNames = []string{"Anna", "Luca", "Mia", "Noah", "Lea", "Elias", "Sara", "Jonas", "Lina", "Nico", "Laura", "David", "Nina", "Simon", "Elena", "Marco", "Julia", "Fabian", "Chiara", "Reto", "Sandra", "Pascal", "Andrea", "Lukas", "Selina", "Tim", "Jana", "Remo", "Alessia", "Dario"}
	lastNames  = []string{"Meier", "Keller", "Brunner", "Huber", "Frei", "Baumann", "Gerber", "Widmer", "Zimmermann", "Moser", "Graf", "Wyss", "Roth", "Steiner", "Fischer", "Bachmann", "Kunz", "Marti", "Suter", "Schmid"}
)

func (s *Simulator) buildRoster() {
	teams := slices.Clone(s.sc.Teams)
	absent := absences(teams, s.sc.AbsentAgents)
	for ti, t := range teams {
		size := t.Size - absent[ti]
		seniors := int(float64(t.Size)*t.SeniorShare + 0.5)
		shiftOf := make([]int, 0, size)
		for si, n := range t.ShiftSizes(size) {
			for j := 0; j < n; j++ {
				shiftOf = append(shiftOf, si)
			}
		}
		for i := 0; i < size; i++ {
			a := &agent{
				id:        s.rnd.UUID(),
				name:      firstNames[s.rnd.IntN(len(firstNames))] + " " + lastNames[s.rnd.IntN(len(lastNames))],
				team:      t.ID,
				site:      t.Site,
				shift:     shiftOf[i],
				skills:    t.Skills,
				senior:    (i*7)%t.Size < seniors, // spread seniors over shifts
				ahtFactor: 1.0,
				acwFactor: 1.0,
			}
			if a.senior {
				a.ahtFactor, a.resolutionBonus = 0.85, 0.06
			} else {
				a.ahtFactor, a.resolutionBonus = 1.12, -0.04
			}
			// Individual variation around the team's level.
			a.ahtFactor *= 1 + s.rnd.Normal(0, 0.06)
			a.acwFactor *= 1 + s.rnd.Normal(0, 0.08)
			if i >= t.Size-t.SlowACWAgents && t.SlowACWFactor > 0 {
				a.acwFactor *= t.SlowACWFactor
			}
			for _, q := range s.sc.Queues {
				if t.Skills[q.Skill] > 0 {
					a.queueIDs = append(a.queueIDs, q.ID)
				}
			}
			s.agents = append(s.agents, a)
		}
	}
}

// absences removes agents from the largest teams first.
func absences(teams []scenario.Team, n int) []int {
	out := make([]int, len(teams))
	for ; n > 0; n-- {
		best := -1
		for i, t := range teams {
			if t.Size-out[i] > 1 && (best < 0 || t.Size-out[i] > teams[best].Size-out[best]) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		out[best]++
	}
	return out
}

func (a *agent) busyWith(c *contact) {
	a.state, a.current = agentBusy, c
}

// participant returns a fresh participant id for the agent's leg.
func (a *agent) participant(r *Random) string { return r.UUID() }

// planShifts schedules logins, breaks and logouts for one day.
func (s *Simulator) planShifts(day time.Time) {
	key := scenario.DayKey(day.Weekday())
	teamByID := map[string]scenario.Team{}
	for _, t := range s.sc.Teams {
		teamByID[t.ID] = t
	}
	for _, a := range s.agents {
		sh := teamByID[a.team].Shifts[a.shift]
		if !worksOn(sh, key) {
			continue
		}
		startClock, endClock := sh.Times(key)
		login := startClock.On(day).Add(s.rnd.Uniform(-2*time.Minute, 3*time.Minute))
		if s.rnd.Chance(0.03) {
			login = login.Add(s.rnd.Uniform(5*time.Minute, 15*time.Minute))
		}
		logout := endClock.On(day).Add(s.rnd.Uniform(-1*time.Minute, 2*time.Minute))
		if !login.Before(s.sc.EndTime()) {
			continue
		}
		a := a
		s.eng.At(login, func() { s.login(a) })
		s.eng.At(logout, func() { s.logout(a) })

		length := endClock.On(day).Sub(startClock.On(day))
		// Planners stagger breaks so the whole team is not away at once.
		jitter := func() time.Duration { return s.rnd.Uniform(-40*time.Minute, 40*time.Minute) }
		for _, p := range breaksFor(length) {
			b := p.plan
			s.eng.At(login.Add(p.after+jitter()), func() { s.startBreak(a, &b) })
		}
	}
}

type plannedBreak struct {
	after time.Duration
	plan  breakPlan
}

// breaksFor follows a common Swiss rule of thumb: a short break in the
// morning part of a shift, a meal break for shifts of six hours or more,
// and a second short break for full days.
func breaksFor(length time.Duration) []plannedBreak {
	short := breakPlan{domain.PresenceBreak, 15 * time.Minute}
	if length < 6*time.Hour {
		return []plannedBreak{{length / 2, short}}
	}
	out := []plannedBreak{
		{length / 4, short},
		{length/2 - 15*time.Minute, breakPlan{domain.PresenceMeal, 30 * time.Minute}},
	}
	if length >= 8*time.Hour {
		out = append(out, plannedBreak{length * 3 / 4, short})
	}
	return out
}

func worksOn(sh scenario.Shift, day string) bool {
	if len(sh.Days) == 0 {
		return day != "saturday" && day != "sunday"
	}
	return slices.Contains(sh.Days, day)
}

func (s *Simulator) login(a *agent) {
	if a.state != agentOffline {
		return
	}
	a.logoutPending = false
	s.agentPresence(a, domain.PresenceOnQueue)
	s.becomeIdle(a)
}

func (s *Simulator) logout(a *agent) {
	switch a.state {
	case agentIdle:
		a.state = agentOffline
		s.agentRouting(a, domain.RoutingOffQueue)
		s.agentPresence(a, domain.PresenceOffline)
	case agentBusy, agentOnBreak:
		a.logoutPending = true
	}
}

func (s *Simulator) startBreak(a *agent, b *breakPlan) {
	switch a.state {
	case agentIdle:
		a.state = agentOnBreak
		s.agentRouting(a, domain.RoutingOffQueue)
		s.agentPresence(a, b.presence)
		s.eng.After(b.length, func() { s.endBreak(a) })
	case agentBusy:
		a.pendingBreak = b
	}
}

func (s *Simulator) endBreak(a *agent) {
	if a.state != agentOnBreak {
		return
	}
	if a.logoutPending {
		a.state = agentOffline
		s.agentPresence(a, domain.PresenceOffline)
		return
	}
	s.agentPresence(a, domain.PresenceOnQueue)
	s.becomeIdle(a)
}

// agentFree runs when an agent finishes after-call work.
func (s *Simulator) agentFree(a *agent) {
	a.current = nil
	switch {
	case a.logoutPending:
		a.state = agentOffline
		s.agentRouting(a, domain.RoutingOffQueue)
		s.agentPresence(a, domain.PresenceOffline)
	case a.pendingBreak != nil:
		b := a.pendingBreak
		a.pendingBreak = nil
		a.state = agentIdle
		s.startBreak(a, b)
	default:
		s.becomeIdle(a)
	}
}

func (s *Simulator) becomeIdle(a *agent) {
	a.state, a.idleSince = agentIdle, s.eng.Now()
	s.agentRouting(a, domain.RoutingIdle)
	if c := s.nextContactFor(a); c != nil {
		s.connect(c, a)
	}
}

// idleAgentFor picks the agent who has been idle longest among those with
// the queue's skill; ties go to the higher skill level.
func (s *Simulator) idleAgentFor(q *queueState) *agent {
	var best *agent
	for _, a := range s.agents {
		if a.state != agentIdle || a.skills[q.cfg.Skill] == 0 {
			continue
		}
		if best == nil || a.idleSince.Before(best.idleSince) ||
			(a.idleSince.Equal(best.idleSince) && a.skills[q.cfg.Skill] > best.skills[q.cfg.Skill]) {
			best = a
		}
	}
	return best
}

// nextContactFor picks the waiting contact an idle agent takes next:
// highest priority first, then the agent's strongest skill, then the
// longest wait in the current queue. Specialists therefore serve their own
// queue before helping out elsewhere.
func (s *Simulator) nextContactFor(a *agent) *contact {
	ids := make([]string, 0, len(s.queues))
	for id := range s.queues {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var best *contact
	bestSkill := 0
	for _, id := range ids {
		q := s.queues[id]
		skill := a.skills[q.cfg.Skill]
		if skill == 0 {
			continue
		}
		for _, c := range q.waiting {
			if best == nil || cmp.Or(
				cmp.Compare(c.priority, best.priority),
				cmp.Compare(skill, bestSkill),
				best.enqueued.Compare(c.enqueued),
			) > 0 {
				best, bestSkill = c, skill
			}
		}
	}
	return best
}

func (s *Simulator) agentRouting(a *agent, state string) {
	s.emit(domain.Event{Kind: domain.AgentRoutingStatus, UserID: a.id, RoutingState: state})
}

func (s *Simulator) agentPresence(a *agent, presence string) {
	ev := domain.Event{Kind: domain.AgentPresence, UserID: a.id, Presence: presence}
	if presence == domain.PresenceOnQueue {
		ev.QueueIDs = a.queueIDs
	}
	s.emit(ev)
}
