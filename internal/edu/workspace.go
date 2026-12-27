package edu

import (
	"crypto/rand"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	maxCampaigns     = 200
	maxCampaignTitle = 120
	maxCallOffers    = 5

	// offerTimeout is how long a pushed lesson waits for an answer.
	offerTimeout = 30 * time.Second
	// idleWindow is how long a snoozed lesson stays away while the agent
	// remains idle. Going idle anew starts the next window at once.
	idleWindow = 2 * time.Minute
)

// Campaign makes a module mandatory for everyone who trains with a pack.
type Campaign struct {
	ID        string     `json:"id"`
	PackID    string     `json:"pack_id"`
	WBTID     string     `json:"wbt_id"`
	Title     string     `json:"title"`
	DueAt     *time.Time `json:"due_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// CampaignView is a campaign as one learner sees it.
type CampaignView struct {
	Campaign
	Done bool `json:"done"` // passed by the learner that asks
}

// seedCampaigns makes the security lesson of the starter pack mandatory, so
// the idle-time push has something to push from the start.
func (e *Engine) seedCampaigns() {
	if p, err := e.store.snapshot(HelvetiaTelPackID); err == nil {
		if m, err := p.module("wbt_security"); err == nil {
			e.campaigns = append(e.campaigns, Campaign{ID: "cmp_starter_security", PackID: p.ID, WBTID: m.ID,
				Title: "Security basics", CreatedAt: e.clock.Now()})
		}
	}
}

// CreateCampaign makes a module of a pack mandatory. A module has at most
// one campaign.
func (e *Engine) CreateCampaign(packID, wbtID, title string, dueAt *time.Time) (Campaign, error) {
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return Campaign{}, err
	}
	m, err := pack.module(wbtID)
	if err != nil {
		return Campaign{}, err
	}
	if title == "" {
		title = m.Title.In(pack.DefaultLanguage)
	}
	if utf8.RuneCountInString(title) > maxCampaignTitle {
		return Campaign{}, fmt.Errorf("%w: title is longer than %d characters", ErrInvalid, maxCampaignTitle)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if dueAt != nil && !dueAt.After(now) {
		return Campaign{}, fmt.Errorf("%w: due_at must be in the future", ErrInvalid)
	}
	if slices.ContainsFunc(e.campaigns, func(c Campaign) bool { return c.PackID == packID && c.WBTID == wbtID }) {
		return Campaign{}, fmt.Errorf("%w: module %q is mandatory already", ErrConflict, wbtID)
	}
	if len(e.campaigns) >= maxCampaigns {
		return Campaign{}, fmt.Errorf("%w: there are %d campaigns, the maximum", ErrConflict, maxCampaigns)
	}
	c := Campaign{ID: "cmp_" + rand.Text(), PackID: packID, WBTID: wbtID, Title: title, DueAt: dueAt, CreatedAt: now}
	e.campaigns = append(e.campaigns, c)
	return c, nil
}

// Campaigns lists the campaigns of a pack (of every pack when packID is
// empty). With a learner it also says which of them are done.
func (e *Engine) Campaigns(learnerID, packID string) ([]CampaignView, error) {
	if learnerID != "" {
		if err := checkLearner(learnerID); err != nil {
			return nil, err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []CampaignView{}
	for _, c := range e.campaigns {
		if packID == "" || c.PackID == packID {
			out = append(out, CampaignView{Campaign: c, Done: e.learner(learnerID, c.PackID).wbts[c.WBTID]})
		}
	}
	return out, nil
}

// mandatory returns the mandatory modules a pack still has.
func (e *Engine) mandatory(pack *Pack) []Campaign {
	var out []Campaign
	for _, c := range e.campaigns {
		if _, err := pack.module(c.WBTID); c.PackID == pack.ID && err == nil {
			out = append(out, c)
		}
	}
	return out
}

// Presence is the state of an agent in the edu workspace.
type Presence string

// Presence states. The agent picks the first three; a practice call and an
// accepted lesson set the other two.
const (
	PresenceOffline     Presence = "offline"
	PresenceReady       Presence = "ready"
	PresenceSimIdle     Presence = "sim_idle"
	PresenceInCall      Presence = "in_call"
	PresenceTrainingWBT Presence = "training_wbt"
)

// PushSource says why a lesson is pushed.
type PushSource string

// Push sources.
const (
	PushCampaign PushSource = "campaign"
	PushMission  PushSource = "mission"
)

// PushItem is a lesson that waits for an idle moment.
type PushItem struct {
	WBTID   string     `json:"wbt_id"`
	Title   Text       `json:"title"`
	Minutes int        `json:"minutes"`
	Source  PushSource `json:"source"`
	RefID   string     `json:"ref_id"` // campaign or mission
	Snoozed int        `json:"snoozed"`
}

// PushOffer is the lesson on the screen right now.
type PushOffer struct {
	PushItem
	ID        string `json:"id"`
	ExpiresIn int    `json:"expires_in"` // seconds left to answer
}

// CallOffer is a simulated call that waits for a ready agent.
type CallOffer struct {
	ScenarioID string        `json:"scenario_id"`
	Title      Text          `json:"title"`
	Difficulty Difficulty    `json:"difficulty"`
	MissionID  string        `json:"mission_id,omitempty"`
	Reason     MissionReason `json:"reason,omitempty"`
}

// Workspace is the desk of an agent: the presence, the lessons in the push
// queue and the simulated calls.
type Workspace struct {
	PackID        string      `json:"pack_id"`
	Presence      Presence    `json:"presence"`
	Since         time.Time   `json:"since"`
	Offer         *PushOffer  `json:"offer,omitempty"` // only in sim_idle
	Queue         []PushItem  `json:"queue"`
	Calls         []CallOffer `json:"calls"` // only in ready
	TrainingWBTID string      `json:"training_wbt_id,omitempty"`
}

// desk is what is stored of a workspace. The queue itself is derived, so a
// lesson that was passed elsewhere leaves it at once.
type desk struct {
	presence Presence
	back     Presence // where a call or a lesson returns to
	since    time.Time
	training string

	offerID, offerWBT string
	offerEnds         time.Time
	snoozed           map[string]int       // by module
	snoozedUntil      map[string]time.Time // by module, in this idle period
}

func (d *desk) set(p Presence, now time.Time) {
	d.presence, d.since, d.training, d.offerID = p, now, "", ""
	if p == PresenceSimIdle {
		clear(d.snoozedUntil)
	}
}

func (d *desk) snooze(wbtID string, now time.Time) {
	d.snoozed[wbtID]++
	d.snoozedUntil[wbtID] = now.Add(idleWindow)
	d.offerID = ""
}

// queue lists the open lessons of a learner: mandatory ones, then those of
// missions by priority; lessons that were snoozed more often come later.
func (e *Engine) queue(key learnerKey, pack *Pack, d *desk) []PushItem {
	out := []PushItem{}
	add := func(wbtID string, source PushSource, ref string) {
		m, err := pack.module(wbtID)
		if err != nil || slices.ContainsFunc(out, func(i PushItem) bool { return i.WBTID == wbtID }) {
			return
		}
		out = append(out, PushItem{WBTID: wbtID, Title: m.Title, Minutes: m.EstimatedMinutes, Source: source, RefID: ref, Snoozed: d.snoozed[wbtID]})
	}
	passed := e.learner(key.learnerID, key.packID).wbts
	for _, c := range e.mandatory(pack) {
		if !passed[c.WBTID] {
			add(c.WBTID, PushCampaign, c.ID)
		}
	}
	for _, m := range e.missionsOf(key.learnerID, key.packID) {
		if m.Status == MissionOpen && m.WBTID != "" {
			add(m.WBTID, PushMission, m.ID)
		}
	}
	slices.SortStableFunc(out, func(a, b PushItem) int { return a.Snoozed - b.Snoozed })
	return out
}

// calls lists simulated calls for a ready agent: missions first, then what
// was not passed yet, then everything else that is open.
func (e *Engine) calls(key learnerKey, pack *Pack) []CallOffer {
	p := e.learner(key.learnerID, key.packID)
	bosses := p.openBosses(pack)
	out := []CallOffer{}
	add := func(id, mission string, reason MissionReason) {
		s, ok := find(pack.Scenarios, func(s Scenario) bool { return s.ID == id })
		if !ok || len(out) == maxCallOffers || slices.ContainsFunc(out, func(c CallOffer) bool { return c.ScenarioID == id }) ||
			(s.Difficulty == DifficultyBoss && !slices.Contains(bosses, id)) {
			return
		}
		out = append(out, CallOffer{ScenarioID: id, Title: s.Title, Difficulty: s.Difficulty, MissionID: mission, Reason: reason})
	}
	for _, m := range e.missionsOf(key.learnerID, key.packID) {
		if m.Status == MissionOpen {
			add(m.ScenarioID, m.ID, m.Reason)
		}
	}
	for _, again := range []bool{false, true} {
		for _, s := range pack.Scenarios {
			if p.scenarios[s.ID] == again {
				add(s.ID, "", "")
			}
		}
	}
	return out
}

// tick moves a workspace to now: an offer without an answer counts as
// snoozed, and an idle agent gets the next lesson that is due.
func (e *Engine) tick(key learnerKey, pack *Pack, d *desk, now time.Time) Workspace {
	queue := e.queue(key, pack, d)
	waits := func(id string) bool {
		return slices.ContainsFunc(queue, func(i PushItem) bool { return i.WBTID == id })
	}
	if d.offerID != "" && !waits(d.offerWBT) {
		d.offerID = "" // passed in another tab
	}
	if d.offerID != "" && !now.Before(d.offerEnds) {
		d.snooze(d.offerWBT, now)
		queue = e.queue(key, pack, d)
	}
	if d.presence == PresenceSimIdle && d.offerID == "" {
		if next, ok := find(queue, func(i PushItem) bool { return !now.Before(d.snoozedUntil[i.WBTID]) }); ok {
			d.offerID, d.offerWBT, d.offerEnds = "psh_"+rand.Text(), next.WBTID, now.Add(offerTimeout)
		}
	}
	w := Workspace{PackID: pack.ID, Presence: d.presence, Since: d.since, Queue: queue, Calls: []CallOffer{}, TrainingWBTID: d.training}
	if d.offerID != "" {
		item, _ := find(queue, func(i PushItem) bool { return i.WBTID == d.offerWBT })
		left := d.offerEnds.Sub(now)
		w.Offer = &PushOffer{PushItem: item, ID: d.offerID, ExpiresIn: int((left + time.Second - 1) / time.Second)}
	}
	if d.presence == PresenceReady {
		w.Calls = e.calls(key, pack)
	}
	return w
}

// workspace runs f on the desk of a learner and returns its state. Only a
// write stores a desk that did not exist.
func (e *Engine) workspace(learnerID, packID string, write bool, f func(d *desk, now time.Time) error) (Workspace, error) {
	if err := checkLearner(learnerID); err != nil {
		return Workspace{}, err
	}
	pack, err := e.store.snapshot(packID)
	if err != nil {
		return Workspace{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	key, now := learnerKey{learnerID, packID}, e.clock.Now()
	d, ok := e.desks[key]
	if !ok {
		d = &desk{presence: PresenceOffline, back: PresenceReady, since: now, snoozed: map[string]int{}, snoozedUntil: map[string]time.Time{}}
	}
	e.tick(key, pack, d, now) // an offer may have run out since the last visit
	if f != nil {
		if err := f(d, now); err != nil {
			return Workspace{}, err
		}
	}
	if write {
		e.desks[key] = d
	}
	return e.tick(key, pack, d, now), nil
}

// Workspace returns the desk of an agent. In sim_idle it also pushes the
// next lesson, so the page asks every few seconds.
func (e *Engine) Workspace(learnerID, packID string) (Workspace, error) {
	return e.workspace(learnerID, packID, false, nil)
}

// SetPresence changes the state the agent has picked.
func (e *Engine) SetPresence(learnerID, packID string, p Presence) (Workspace, error) {
	if p != PresenceOffline && p != PresenceReady && p != PresenceSimIdle {
		return Workspace{}, fmt.Errorf("%w: presence must be offline, ready or sim_idle, not %q", ErrInvalid, p)
	}
	return e.workspace(learnerID, packID, true, func(d *desk, now time.Time) error {
		if d.presence != p {
			d.set(p, now)
		}
		return nil
	})
}

// AnswerOffer takes a pushed lesson or puts it back into the queue. Taking
// it moves the agent out of the queue into training_wbt.
func (e *Engine) AnswerOffer(learnerID, packID, offerID string, accept bool) (Workspace, error) {
	return e.workspace(learnerID, packID, true, func(d *desk, now time.Time) error {
		if offerID == "" || d.offerID != offerID {
			return fmt.Errorf("%w: this offer has run out; it comes back in the next idle window", ErrConflict)
		}
		if !accept {
			d.snooze(d.offerWBT, now)
			return nil
		}
		wbtID := d.offerWBT
		d.back = d.presence
		d.set(PresenceTrainingWBT, now)
		d.training = wbtID
		delete(d.snoozed, wbtID)
		return nil
	})
}

// trained returns an agent from the lesson that was just passed.
func (e *Engine) trained(key learnerKey, wbtID string, now time.Time) {
	if d, ok := e.desks[key]; ok && d.presence == PresenceTrainingWBT && d.training == wbtID {
		d.set(d.back, now)
	}
}

// deskCall moves an agent into a practice call and back. An agent without
// a workspace, or one that is offline there, stays as it is.
func (e *Engine) deskCall(s *session, begins bool) {
	d, ok := e.desks[learnerKey{s.LearnerID, s.PackID}]
	now := e.clock.Now()
	switch {
	case !ok:
	case begins && (d.presence == PresenceReady || d.presence == PresenceSimIdle):
		d.back = d.presence
		d.set(PresenceInCall, now)
	case !begins && d.presence == PresenceInCall:
		d.set(d.back, now)
	}
}
