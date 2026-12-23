package acd

// Wave G0 "friction": caller patience and abandonment, repeat callers,
// wrap-up codes with ACW duration, synthetic SIP/Q.850 signalling and
// multi-site language spillover.
//
// Everything here is opt-in through Options.Realism. Realism draws from its
// own PCG stream, so an engine without it produces exactly the event stream
// it produced before, and an engine with it stays deterministic per seed.
//
// Signalling is All-IP: Switzerland switched ISDN and analogue telephony
// off, so every voice leg is a SIP dialog over a TLS trunk with SRTP media,
// and release causes travel as Q.850 values in the SIP Reason header
// (RFC 3326). Nothing here touches a real network.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// SIP final responses and Q.850 causes used by the synthetic signalling.
const (
	sipOK                 = 200
	sipTemporarilyUnavail = 480
	sipBusyHere           = 486
	sipRequestTerminated  = 487
	sipServiceUnavailable = 503

	q850Normal            = 16
	q850UserBusy          = 17
	q850NoUserResponding  = 18
	q850NoAnswer          = 19
	q850NoCircuit         = 34
	q850NetworkOutOfOrder = 38
	q850TemporaryFailure  = 41
)

// q850Text are the ITU-T Q.850 cause names shown in traces.
var q850Text = map[int]string{
	q850Normal:            "Normal call clearing",
	q850UserBusy:          "User busy",
	q850NoUserResponding:  "No user responding",
	q850NoAnswer:          "No answer from user",
	q850NoCircuit:         "No circuit/channel available",
	q850NetworkOutOfOrder: "Network out of order",
	q850TemporaryFailure:  "Temporary failure",
}

// sipCauses lists the Q.850 causes consistent with each SIP final response.
var sipCauses = map[int][]int{
	sipOK:                 {q850Normal},
	sipRequestTerminated:  {q850Normal},
	sipBusyHere:           {q850UserBusy},
	sipTemporarilyUnavail: {q850NoUserResponding, q850NoAnswer},
	sipServiceUnavailable: {q850NoCircuit, q850NetworkOutOfOrder, q850TemporaryFailure},
}

// ConsistentSIPCause reports whether a SIP final response and a Q.850 cause
// belong together.
func ConsistentSIPCause(sip, cause int) bool {
	for _, c := range sipCauses[sip] {
		if c == cause {
			return true
		}
	}
	return false
}

// Site is a physical contact-center location.
type Site struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Canton    string   `json:"canton"`
	Languages []string `json:"languages"`
	Trunk     string   `json:"trunk"`
	AreaCode  string   `json:"area_code"`
	Up        bool     `json:"up"`
}

// SpillStep is one stage of a language policy.
type SpillStep struct {
	Site  string `json:"site"`
	Label string `json:"label"`
}

// LanguagePolicy says where a caller language is served, best site first.
type LanguagePolicy struct {
	// RoutedAs is the language the queue routes on (rm is served in de).
	RoutedAs string      `json:"routed_as"`
	Path     []SpillStep `json:"path"`
}

// PatienceModel draws how long a caller waits before hanging up.
type PatienceModel struct {
	// MedianSec per "segment/channel", e.g. "consumer/voice".
	MedianSec map[string]float64
	// Sigma is the lognormal shape.
	Sigma float64
}

// Draw returns a patience for a segment and channel; zero means the
// contact never abandons (mail, portal).
func (m PatienceModel) Draw(r *rand.Rand, segment string, ch api.Channel) time.Duration {
	median, ok := m.MedianSec[segment+"/"+string(ch)]
	if !ok {
		median, ok = m.MedianSec["consumer/"+string(ch)]
	}
	if !ok || median <= 0 {
		return 0
	}
	sigma := m.Sigma
	if sigma <= 0 {
		sigma = 0.6
	}
	sec := median * math.Exp(sigma*r.NormFloat64())
	sec = math.Max(4, math.Min(sec, median*6))
	return time.Duration(sec * float64(time.Second))
}

// WeightedCode is one wrap-up code with its pick weight.
type WeightedCode struct {
	Code   string
	Weight float64
}

// RealismConfig switches on the G0 friction.
type RealismConfig struct {
	Patience PatienceModel
	// RepeatProb is the chance that an abandoned or dropped caller calls
	// back; RepeatMin/MaxDelay bound when.
	RepeatProb     float64
	RepeatMinDelay time.Duration
	RepeatMaxDelay time.Duration
	// WrapUps per queue ID; the key "" is the default table.
	WrapUps map[string][]WeightedCode
	// IncidentCode gains weight on queues in emergency mode.
	IncidentCode string
	Sites        []Site
	Languages    map[string]LanguagePolicy
	// MaxTerminal bounds how many ended or abandoned interactions the
	// engine keeps; the oldest go first. Zero keeps all.
	MaxTerminal int
}

// DefaultRealism is the Swiss multi-site setup: Zürich, Bern/Biel-Bienne,
// Geneva and Lugano, Romansh served in German, French spilling from Geneva
// to the bilingual pool in Biel/Bienne.
func DefaultRealism() RealismConfig {
	return RealismConfig{
		Patience: PatienceModel{
			MedianSec: map[string]float64{
				"consumer/voice": 90, "business/voice": 150,
				"consumer/chat": 360, "business/chat": 480,
			},
			Sigma: 0.6,
		},
		RepeatProb:     0.35,
		RepeatMinDelay: 2 * time.Minute,
		RepeatMaxDelay: 20 * time.Minute,
		WrapUps: map[string][]WeightedCode{
			"": {{"WU_RESOLVED", 60}, {"WU_TICKET_CREATED", 18}, {"WU_CALLBACK_REQ", 12}, {"WU_DROPPED", 4}, {"WU_OUTAGE_LINKED", 6}},
			"VQ_FIBER_TECH_DE": {{"WU_RESOLVED", 45}, {"WU_TICKET_CREATED", 30}, {"WU_OUTAGE_LINKED", 10},
				{"WU_CALLBACK_REQ", 10}, {"WU_DROPPED", 5}},
			"VQ_FIBER_TECH_FR": {{"WU_RESOLVED", 45}, {"WU_TICKET_CREATED", 30}, {"WU_OUTAGE_LINKED", 10},
				{"WU_CALLBACK_REQ", 10}, {"WU_DROPPED", 5}},
			"VQ_MOBILE_BILL_DE": {{"WU_RESOLVED", 50}, {"WU_BILLING_CREDIT", 30}, {"WU_CALLBACK_REQ", 15}, {"WU_DROPPED", 5}},
		},
		IncidentCode: "WU_OUTAGE_LINKED",
		Sites: []Site{
			{ID: "site_zh", Name: "Zürich-Oerlikon", Canton: "ZH", Languages: []string{"de", "en"}, Trunk: "sbc-zh-01", AreaCode: "44", Up: true},
			{ID: "site_be", Name: "Bern / Biel-Bienne", Canton: "BE", Languages: []string{"de", "fr"}, Trunk: "sbc-be-01", AreaCode: "31", Up: true},
			{ID: "site_ge", Name: "Genève", Canton: "GE", Languages: []string{"fr", "en"}, Trunk: "sbc-ge-01", AreaCode: "22", Up: true},
			{ID: "site_ti", Name: "Lugano", Canton: "TI", Languages: []string{"it", "de"}, Trunk: "sbc-ti-01", AreaCode: "91", Up: true},
		},
		Languages: map[string]LanguagePolicy{
			"de": {RoutedAs: "de", Path: []SpillStep{{"site_zh", "DE primary: Zürich"}, {"site_be", "DE overflow: Bern"}, {"site_ti", "DE overflow: Lugano (bilingual)"}}},
			"fr": {RoutedAs: "fr", Path: []SpillStep{{"site_ge", "FR primary: Genève"}, {"site_be", "FR spillover: Biel/Bienne bilingual pool"}}},
			"it": {RoutedAs: "it", Path: []SpillStep{{"site_ti", "IT primary: Lugano"}, {"site_zh", "IT spillover: Zürich agents with it>=2"}}},
			"rm": {RoutedAs: "de", Path: []SpillStep{{"site_zh", "RM: no Romansh-speaking agent on shift, spillover DE"}, {"site_be", "RM: spillover DE Bern"}}},
			"en": {RoutedAs: "en", Path: []SpillStep{{"site_zh", "EN: Zürich"}, {"site_ge", "EN: Genève"}}},
		},
		MaxTerminal: 400,
	}
}

type queueCounters struct {
	Offered      int `json:"offered"`
	Answered     int `json:"answered"`
	AnsweredInSL int `json:"answered_in_sl"`
	Abandoned    int `json:"abandoned"`
	WrapUps      int `json:"wrapups"`
	TalkSec      int `json:"talk_sec"`
}

// QueueKPI is the realism view of a queue since the engine started.
type QueueKPI struct {
	VQID           string         `json:"vq"`
	Offered        int            `json:"offered"`
	Answered       int            `json:"answered"`
	Abandoned      int            `json:"abandoned"`
	AbandonRatePct float64        `json:"abandon_rate_pct"`
	SLPct          float64        `json:"sl_pct"`
	AvgTalkSec     float64        `json:"avg_talk_sec"`
	WrapUpCounts   map[string]int `json:"wrapup_counts,omitempty"`
}

type acwEntry struct {
	ixID  string
	start time.Time
}

type realism struct {
	cfg       RealismConfig
	rng       *rand.Rand
	sites     map[string]*Site
	agentSite map[string]string
	// sitePrev remembers the presence of agents a site outage logged off.
	sitePrev map[string]api.Presence
	counters map[string]*queueCounters
	wrapups  map[string]map[string]int
	// acwIx is the interaction an agent wraps up and when talk ended.
	acwIx map[string]acwEntry
	// repeats are the requests of waiting callers who may call again;
	// repeatDue are the ones who decided to.
	repeats   map[string]EnqueueRequest
	repeatDue map[string]EnqueueRequest
	answered  map[string]time.Time
	terminal  []string
	callSeq   uint64
	sitesSeen []string
}

func newRealism(cfg RealismConfig, seed uint64) *realism {
	r := &realism{
		cfg:       cfg,
		rng:       rand.New(rand.NewPCG(seed^0x5ca1ab1e, seed^0xc0ffee5eed)),
		sites:     map[string]*Site{},
		agentSite: map[string]string{},
		sitePrev:  map[string]api.Presence{},
		counters:  map[string]*queueCounters{},
		wrapups:   map[string]map[string]int{},
		acwIx:     map[string]acwEntry{},
		repeats:   map[string]EnqueueRequest{},
		repeatDue: map[string]EnqueueRequest{},
		answered:  map[string]time.Time{},
	}
	for _, s := range cfg.Sites {
		cp := s
		cp.Languages = append([]string(nil), s.Languages...)
		r.sites[s.ID] = &cp
		r.sitesSeen = append(r.sitesSeen, s.ID)
	}
	return r
}

func (r *realism) counter(vq string) *queueCounters {
	c, ok := r.counters[vq]
	if !ok {
		c = &queueCounters{}
		r.counters[vq] = c
	}
	return c
}

// serviceLevel is the share of contacts answered inside the target among
// those answered or abandoned. Without traffic the target holds.
func (r *realism) serviceLevel(vq string) float64 {
	c := r.counters[vq]
	if c == nil || c.Answered+c.Abandoned == 0 {
		return 100
	}
	return round2(100 * float64(c.AnsweredInSL) / float64(c.Answered+c.Abandoned))
}

func setAttr(ix *api.Interaction, k, v string) {
	if ix.Attributes == nil {
		ix.Attributes = map[string]string{}
	}
	ix.Attributes[k] = v
}

// appendDedupedDecisions skips a rejection that repeats the last one, so a
// waiting contact re-evaluated on every tick keeps a readable trace.
func appendDedupedDecisions(trace, add []api.Decision) []api.Decision {
	for _, d := range add {
		if n := len(trace); n > 0 && !d.Accepted && !trace[n-1].Accepted &&
			trace[n-1].Reason == d.Reason && trace[n-1].Ring == d.Ring {
			continue
		}
		trace = append(trace, d)
	}
	return trace
}

// --- engine API --------------------------------------------------------

// SetAgentSite places an agent at a site (realism only).
func (e *Engine) SetAgentSite(agentID, siteID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real != nil {
		e.real.agentSite[agentID] = siteID
	}
}

// AgentSite returns the site of an agent.
func (e *Engine) AgentSite(agentID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real == nil {
		return ""
	}
	return e.real.agentSite[agentID]
}

// AgentSites maps every placed agent to its site.
func (e *Engine) AgentSites() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real == nil {
		return nil
	}
	out := make(map[string]string, len(e.real.agentSite))
	for k, v := range e.real.agentSite {
		out[k] = v
	}
	return out
}

// Sites lists the sites with their current state.
func (e *Engine) Sites() []Site {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real == nil {
		return nil
	}
	out := make([]Site, 0, len(e.real.sitesSeen))
	for _, id := range e.real.sitesSeen {
		s := *e.real.sites[id]
		s.Languages = append([]string(nil), s.Languages...)
		out = append(out, s)
	}
	return out
}

// QueueKPIs returns offered, answered and abandoned counts, abandonment
// rate, service level and wrap-up distribution per queue.
func (e *Engine) QueueKPIs() []QueueKPI {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real == nil {
		return nil
	}
	ids := make([]string, 0, len(e.real.counters))
	for id := range e.real.counters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]QueueKPI, 0, len(ids))
	for _, id := range ids {
		c := e.real.counters[id]
		k := QueueKPI{VQID: id, Offered: c.Offered, Answered: c.Answered, Abandoned: c.Abandoned, SLPct: e.real.serviceLevel(id)}
		if c.Answered+c.Abandoned > 0 {
			k.AbandonRatePct = round2(100 * float64(c.Abandoned) / float64(c.Answered+c.Abandoned))
		}
		if c.WrapUps > 0 {
			k.AvgTalkSec = round2(float64(c.TalkSec) / float64(c.WrapUps))
		}
		if w := e.real.wrapups[id]; len(w) > 0 {
			k.WrapUpCounts = make(map[string]int, len(w))
			for code, n := range w {
				k.WrapUpCounts[code] = n
			}
		}
		out = append(out, k)
	}
	return out
}

// SetSiteUp takes a site down or brings it back. Down: its agents go
// OFFLINE and their live calls drop with SIP 503 / Q.850 38 (network out of
// order); some callers dial again and spill to the remaining sites. Up: the
// agents return to the presence they had.
func (e *Engine) SetSiteUp(siteID string, up bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.real == nil {
		return fmt.Errorf("acd: realism is off")
	}
	site, ok := e.real.sites[siteID]
	if !ok {
		return fmt.Errorf("acd: unknown site %q", siteID)
	}
	if site.Up == up {
		return nil
	}
	site.Up = up
	now := e.nowLocked()
	ids := make([]string, 0)
	for id, s := range e.real.agentSite {
		if s == siteID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	var events []api.OpsEvent
	kind := api.EventAlertFired
	if up {
		kind = api.EventAlertResolved
	}
	events = append(events, api.OpsEvent{
		Kind: kind, ID: "site_outage_" + siteID,
		Why:  fmt.Sprintf("site %s (%s) %s", site.Name, site.Canton, map[bool]string{true: "back in service", false: "out of service"}[up]),
		Data: map[string]any{"alert": "site_outage", "site": siteID, "up": up},
	})
	for _, id := range ids {
		a, ok := e.agents[id]
		if !ok {
			continue
		}
		if !up {
			e.real.sitePrev[id] = a.Presence
			for _, ixID := range append([]string(nil), a.Interactions...) {
				ix, ok := e.interactions[ixID]
				if !ok || ix.State == api.StateEnded || ix.State == api.StateAbandoned {
					continue
				}
				ix.State = api.StateEnded
				e.real.release(ix, sipServiceUnavailable, q850NetworkOutOfOrder, "system")
				ix.Trace = append(ix.Trace, api.Decision{Timestamp: now, Ring: ix.Ring, AgentID: a.ID,
					Reason: fmt.Sprintf("dropped: site %s out of service (SIP 503, Q.850 38)", siteID)})
				events = append(events, api.OpsEvent{Kind: api.EventInteractionEnded, ID: ix.ID, VQID: ix.VQID,
					AgentID: a.ID, Why: "site_outage", Data: e.real.sipData(ix)})
				e.real.markTerminal(ix.ID)
				e.real.maybeRepeat(e, ix, now)
				delete(e.supervisions, ix.ID)
			}
			a.Interactions = []string{}
			delete(e.acwUntil, a.ID)
			delete(e.real.acwIx, a.ID)
			a.Presence = api.PresenceOffline
		} else {
			prev, had := e.real.sitePrev[id]
			if !had || prev == api.PresenceOffline {
				prev = api.PresenceOnQueue
			}
			delete(e.real.sitePrev, id)
			a.Presence = prev
		}
		a.Since = now
		e.refreshAgentRoutingLocked(a)
		events = append(events, api.OpsEvent{Kind: api.EventAgentStateChanged, ID: a.ID, Presence: a.Presence,
			Routing: a.Routing, Since: now.UTC().Format(timeRFC3339), Why: "site_outage"})
	}
	events = append(events, e.routeAllLocked(now)...)
	e.pruneTerminalLocked()
	e.bus.Publish(events...)
	return nil
}

// --- hooks called from the engine ----------------------------------------

func (e *Engine) realOnEnqueueLocked(ix *api.Interaction, req EnqueueRequest, now time.Time) {
	r := e.real
	r.counter(ix.VQID).Offered++
	segment := "consumer"
	if s := req.Attributes["segment"]; s != "" {
		segment = s
	}
	setAttr(ix, "segment", segment)

	lang := ix.Language
	if pol, ok := r.cfg.Languages[lang]; ok {
		setAttr(ix, "lang.requested", lang)
		setAttr(ix, "lang.routed", pol.RoutedAs)
		path := make([]string, 0, len(pol.Path))
		for _, st := range pol.Path {
			path = append(path, st.Site)
		}
		setAttr(ix, "spill.path", strings.Join(path, ">"))
		if len(pol.Path) > 0 {
			setAttr(ix, "site.preferred", pol.Path[0].Site)
			if pol.RoutedAs != lang {
				ix.Trace = append(ix.Trace, api.Decision{Timestamp: now, Ring: ix.Ring, Reason: "language: " + pol.Path[0].Label})
			}
		}
	}

	if ix.Channel == api.ChannelVoice {
		r.callSeq++
		site := r.sites[ix.Attributes["site.preferred"]]
		area := "44"
		trunk := "sbc-zh-01"
		if site != nil {
			area, trunk = site.AreaCode, site.Trunk
		}
		if r.rng.Float64() < 0.55 {
			area = []string{"79", "78", "76", "77", "75"}[r.rng.IntN(5)]
		}
		codec := "PCMA"
		switch p := r.rng.Float64(); {
		case p < 0.30:
			codec = "G722"
		case p < 0.40:
			codec = "AMR-WB"
		case p < 0.45:
			codec = "EVS"
		}
		setAttr(ix, "sip.call_id", fmt.Sprintf("%08x-%04x@%s.sbc.hotline.internal", r.rng.Uint32(), r.callSeq&0xffff, trunk))
		setAttr(ix, "sip.ani", fmt.Sprintf("+41 %s *** ** %02d", area, r.rng.IntN(100)))
		setAttr(ix, "sip.dnis", "0800 *** 800")
		setAttr(ix, "sip.trunk", trunk)
		setAttr(ix, "sip.transport", "TLS")
		setAttr(ix, "sip.media", "SRTP")
		setAttr(ix, "sip.codec", codec)
	}

	if patience := r.cfg.Patience.Draw(r.rng, segment, ix.Channel); patience > 0 {
		setAttr(ix, "patience_sec", strconv.Itoa(int(patience.Seconds())))
		e.pushEventLocked(now.Add(patience), evAbandon, ix.ID, "", 0)
		r.repeats[ix.ID] = cloneRequest(req)
	}
}

func cloneRequest(req EnqueueRequest) EnqueueRequest {
	cp := req
	cp.ID = ""
	cp.RequiredSkills = append([]string(nil), req.RequiredSkills...)
	cp.Attributes = map[string]string{}
	for k, v := range req.Attributes {
		cp.Attributes[k] = v
	}
	return cp
}

func (e *Engine) realOnAssignLocked(ix *api.Interaction, a *api.Agent, now time.Time, waitedMs int64) {
	r := e.real
	if ix.Attributes["answered_at"] != "" {
		// Requeued after a forced logoff: counted when first answered.
		r.answered[ix.ID] = now
		return
	}
	setAttr(ix, "answered_at", now.UTC().Format(time.RFC3339))
	c := r.counter(ix.VQID)
	c.Answered++
	spec := e.queueSpec(ix.VQID)
	target := spec.SLTargetSec
	if target <= 0 {
		target = 20
	}
	if waitedMs <= int64(target)*1000 {
		c.AnsweredInSL++
	}
	r.answered[ix.ID] = now
	setAttr(ix, "wait_sec", strconv.FormatInt(waitedMs/1000, 10))
	if site := r.agentSite[a.ID]; site != "" {
		setAttr(ix, "site", site)
		if pref := ix.Attributes["site.preferred"]; pref != "" && pref != site {
			setAttr(ix, "spill.applied", "true")
			label := "served at " + site
			if pol, ok := r.cfg.Languages[ix.Attributes["lang.requested"]]; ok {
				for _, st := range pol.Path {
					if st.Site == site {
						label = st.Label
					}
				}
			}
			ix.Trace = append(ix.Trace, api.Decision{Timestamp: now, Ring: ix.Ring, AgentID: a.ID, Accepted: true,
				Reason: fmt.Sprintf("spillover %s -> %s: %s", pref, site, label)})
		}
	}
}

func (e *Engine) realOnCompleteLocked(ix *api.Interaction, a *api.Agent, at time.Time, acwScheduled bool) []api.OpsEvent {
	r := e.real
	delete(r.repeats, ix.ID)
	releasedBy := "caller"
	if r.rng.Float64() < 0.4 {
		releasedBy = "agent"
	}
	r.release(ix, sipOK, q850Normal, releasedBy)
	if start, ok := r.answered[ix.ID]; ok {
		setAttr(ix, "talk_sec", strconv.Itoa(int(at.Sub(start).Seconds())))
		delete(r.answered, ix.ID)
	}
	code := r.pickWrapUp(ix.VQID, e.emergency[ix.VQID])
	setAttr(ix, "wrapup.code", code)
	setAttr(ix, "wrapup.source", "agent")
	r.markTerminal(ix.ID)
	if acwScheduled {
		r.acwIx[a.ID] = acwEntry{ixID: ix.ID, start: at}
		return nil
	}
	return []api.OpsEvent{r.wrapupEvent(ix, a.ID, 0)}
}

func (e *Engine) realOnACWEndLocked(a *api.Agent, at time.Time) []api.OpsEvent {
	r := e.real
	entry, ok := r.acwIx[a.ID]
	if !ok {
		return nil
	}
	delete(r.acwIx, a.ID)
	ix, ok := e.interactions[entry.ixID]
	if !ok {
		return nil
	}
	ev := r.wrapupEvent(ix, a.ID, int(at.Sub(entry.start).Seconds()))
	e.pruneTerminalLocked()
	return []api.OpsEvent{ev}
}

func (r *realism) wrapupEvent(ix *api.Interaction, agentID string, acwSec int) api.OpsEvent {
	setAttr(ix, "wrapup.acw_sec", strconv.Itoa(acwSec))
	c := r.counter(ix.VQID)
	c.WrapUps++
	talk, _ := strconv.Atoi(ix.Attributes["talk_sec"])
	c.TalkSec += talk
	code := ix.Attributes["wrapup.code"]
	if r.wrapups[ix.VQID] == nil {
		r.wrapups[ix.VQID] = map[string]int{}
	}
	r.wrapups[ix.VQID][code]++
	return api.OpsEvent{
		Kind: api.EventCallWrapup, ID: ix.ID, VQID: ix.VQID, AgentID: agentID, Why: code,
		Data: map[string]any{"code": code, "acw_sec": acwSec, "talk_sec": talk, "source": "agent"},
	}
}

func (r *realism) pickWrapUp(vq string, incident bool) string {
	table, ok := r.cfg.WrapUps[vq]
	if !ok {
		table = r.cfg.WrapUps[""]
	}
	if len(table) == 0 {
		return "WU_RESOLVED"
	}
	total := 0.0
	weights := make([]float64, len(table))
	for i, wc := range table {
		w := wc.Weight
		if incident && wc.Code == r.cfg.IncidentCode {
			w *= 4
		}
		weights[i] = w
		total += w
	}
	p := r.rng.Float64() * total
	for i, w := range weights {
		if p < w {
			return table[i].Code
		}
		p -= w
	}
	return table[len(table)-1].Code
}

// release writes the final SIP response and Q.850 cause of a voice leg.
func (r *realism) release(ix *api.Interaction, sip, cause int, by string) {
	if ix.Channel != api.ChannelVoice {
		setAttr(ix, "released_by", by)
		return
	}
	setAttr(ix, "sip.final", strconv.Itoa(sip))
	setAttr(ix, "sip.q850", strconv.Itoa(cause))
	setAttr(ix, "sip.reason", fmt.Sprintf("Q.850;cause=%d;text=\"%s\"", cause, q850Text[cause]))
	setAttr(ix, "sip.released_by", by)
	if sip == sipOK {
		mos := 4.1 + r.rng.Float64()*0.3
		switch ix.Attributes["sip.codec"] {
		case "PCMA":
			mos = 3.9 + r.rng.Float64()*0.3
		case "AMR-WB":
			mos = 3.8 + r.rng.Float64()*0.4
		}
		setAttr(ix, "sip.mos", strconv.FormatFloat(round2(mos), 'f', 2, 64))
	}
}

func (r *realism) sipData(ix *api.Interaction) map[string]any {
	d := map[string]any{}
	for _, k := range []string{"sip.final", "sip.q850", "sip.released_by"} {
		if v, ok := ix.Attributes[k]; ok {
			d[k] = v
		}
	}
	return d
}

func (r *realism) markTerminal(id string) {
	r.terminal = append(r.terminal, id)
	delete(r.answered, id)
}

// maybeRepeat schedules a repeat call for a caller who hung up or was cut.
func (r *realism) maybeRepeat(e *Engine, ix *api.Interaction, now time.Time) {
	req, ok := r.repeats[ix.ID]
	if !ok {
		return
	}
	delete(r.repeats, ix.ID)
	if r.rng.Float64() >= r.cfg.RepeatProb {
		return
	}
	span := r.cfg.RepeatMaxDelay - r.cfg.RepeatMinDelay
	delay := r.cfg.RepeatMinDelay
	if span > 0 {
		delay += time.Duration(r.rng.Int64N(int64(span)))
	}
	req.Attributes["repeat_of"] = ix.ID
	r.repeatDue[ix.ID] = req
	e.pushEventLocked(now.Add(delay), evRepeatCall, ix.ID, "", 0)
}

func (e *Engine) realHandleEventLocked(ev scheduledEvent) []api.OpsEvent {
	r := e.real
	if r == nil {
		return nil
	}
	switch ev.kind {
	case evAbandon:
		ix, ok := e.interactions[ev.interactionID]
		if !ok || ix.State != api.StateQueued {
			// Answered (or dropped) first: the patience timer is moot.
			return nil
		}
		ix.State = api.StateAbandoned
		waited := ev.at.Sub(ix.EnqueuedAt)
		r.counter(ix.VQID).Abandoned++
		r.release(ix, sipRequestTerminated, q850Normal, "caller")
		setAttr(ix, "wait_sec", strconv.Itoa(int(waited.Seconds())))
		ix.Trace = append(ix.Trace, api.Decision{Timestamp: ev.at, Ring: ix.Ring,
			Reason: fmt.Sprintf("abandoned: caller hung up after %ds in queue (SIP 487, Q.850 16)", int(waited.Seconds()))})
		r.markTerminal(ix.ID)
		r.maybeRepeat(e, ix, ev.at)
		data := r.sipData(ix)
		data["patience_sec"] = ix.Attributes["patience_sec"]
		out := []api.OpsEvent{{Kind: api.EventInteractionAbandoned, ID: ix.ID, VQID: ix.VQID, Channel: ix.Channel,
			CustomerID: ix.CustomerID, Language: ix.Language, WaitedMs: waited.Milliseconds(), Ring: ix.Ring, Data: data}}
		e.pruneTerminalLocked()
		return out

	case evRepeatCall:
		req, ok := r.repeatDue[ev.interactionID]
		if !ok {
			return nil
		}
		delete(r.repeatDue, ev.interactionID)
		ix, events := e.enqueueLocked(req)
		ix.Trace = append([]api.Decision{{Timestamp: ev.at, Reason: "repeat caller: earlier contact " + ev.interactionID + " was not served"}}, ix.Trace...)
		return events
	}
	return nil
}

// pruneTerminalLocked forgets the oldest ended or abandoned interactions
// beyond MaxTerminal, so a long-running engine keeps a bounded state.
func (e *Engine) pruneTerminalLocked() {
	r := e.real
	if r == nil || r.cfg.MaxTerminal <= 0 || len(r.terminal) <= r.cfg.MaxTerminal {
		return
	}
	drop := len(r.terminal) - r.cfg.MaxTerminal
	var kept []string
	for _, id := range r.terminal[:drop] {
		if ix, ok := e.interactions[id]; ok {
			if w, wrapping := r.acwIx[ix.AgentID]; wrapping && w.ixID == id {
				kept = append(kept, id) // still in wrap-up
				continue
			}
			delete(e.interactions, id)
			delete(e.ixRequiredSkills, id)
			delete(e.supervisions, id)
		}
	}
	r.terminal = append(kept, r.terminal[drop:]...)
}

// realOnSupervisorEndLocked records a contact a supervisor ended.
func (e *Engine) realOnSupervisorEndLocked(ix *api.Interaction) {
	e.real.release(ix, sipOK, q850Normal, "system")
	delete(e.real.repeats, ix.ID)
	e.real.markTerminal(ix.ID)
}
