package crm

// Wave H flex showpieces on top of the live ACD:
//
//	GET  /v1/warroom/snapshot  executive war room: B2B SLA penalty risk in
//	                           CHF per synthetic contract (a ticker that
//	                           only rises during the day), a rule-based
//	                           briefing, multi-site status and spillover
//	POST /v1/twin/run          deterministic time travel: fork a scripted
//	                           morning into baseline and what-if, compare
//	POST /v1/chaos/scenario    the guided 7-step "Glasfaserschnitt
//	                           Zürich-Altstetten" scenario on the live world
//	POST /v1/copilot/suggest   see mod_copilot.go
//
// Every contract and customer is synthetic and labelled so. Nothing here
// leaves the process; the ticketing fault goes to the in-process mock.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/acd"
	"github.com/dyprodg/hotline-platform/internal/integrations"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/routingcfg"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// slTargetPct is the overall service-level target of the war room.
const slTargetPct = 80.0

// b2bContracts are synthetic B2B hotline SLAs (customers are invented).
var b2bContracts = []acd.SLAContract{
	{ID: "SLA-ENT-001", Customer: "Alpenbank Synthetic AG", Tier: "Enterprise 24x7", VQID: "VQ_BUSINESS_VIP", MRCRappen: 2_400_000,
		Ladder: []acd.CreditStep{{Metric: "sl", Breach: 90, CreditPct: 5}, {Metric: "sl", Breach: 75, CreditPct: 10}, {Metric: "abandon", Breach: 3, CreditPct: 5}}, CapPct: 25},
	{ID: "SLA-BUS-014", Customer: "Limmat Logistik Synthetic AG", Tier: "Business Pro", VQID: "VQ_FIBER_TECH_DE", MRCRappen: 1_250_000,
		Ladder: []acd.CreditStep{{Metric: "sl", Breach: 80, CreditPct: 5}, {Metric: "sl", Breach: 60, CreditPct: 10}, {Metric: "abandon", Breach: 8, CreditPct: 5}}, CapPct: 20},
	{ID: "SLA-BUS-027", Customer: "Léman Santé Synthétique SA", Tier: "Business Pro", VQID: "VQ_FIBER_TECH_FR", MRCRappen: 980_000,
		Ladder: []acd.CreditStep{{Metric: "sl", Breach: 80, CreditPct: 5}, {Metric: "abandon", Breach: 8, CreditPct: 5}}, CapPct: 15},
	{ID: "SLA-BUS-033", Customer: "Ceresio Retail Sintetico SA", Tier: "Business", VQID: "VQ_MOBILE_TECH_IT", MRCRappen: 640_000,
		Ladder: []acd.CreditStep{{Metric: "sl", Breach: 75, CreditPct: 5}, {Metric: "abandon", Breach: 10, CreditPct: 5}}, CapPct: 10},
}

// ticketingMock is the in-process ITSM mock the chaos scenario breaks.
const ticketingMock = "/api/now/table/incident"

// chaosStep is one beat of a guided scenario.
type chaosStep struct {
	Title   string `json:"title"`
	Narrate string `json:"narrate"`
	Focus   string `json:"focus"`
	Action  string `json:"action"`
}

// fiberCutSteps is the scenario "Glasfaserschnitt Zürich-Altstetten".
var fiberCutSteps = []chaosStep{
	{Title: "Fiber cut in Zürich-Altstetten", Action: "incident.start", Focus: "/warroom#map",
		Narrate: "Construction work severs a fiber bundle in Zürich-Altstetten (8048). Demand on Fiber DE triples."},
	{Title: "Call wave on Fiber DE", Action: "arrivals.burst", Focus: "/monitor",
		Narrate: "18 calls arrive almost at once and business customers call twice as often. Waits and abandons climb."},
	{Title: "Outage announcement with ETA", Action: "flow.emergency", Focus: "/flows",
		Narrate: "Flow Studio plays the outage announcement with an ETA. Informed callers hang up and the wave flattens."},
	{Title: "Ticketing answers 503", Action: "integration.fault", Focus: "/integrations",
		Narrate: "The ticketing mock answers HTTP 503, the circuit breaker opens and agents fall back to manual tickets."},
	{Title: "Zürich site loses its uplink", Action: "site.down", Focus: "/warroom#map",
		Narrate: "The cut also takes the Zürich-Oerlikon uplink: live calls end with SIP 503 / Q.850 38 and fail over to Bern."},
	{Title: "B2B credits accrue", Action: "narrate", Focus: "/warroom#ticker",
		Narrate: "Enterprise and business contracts miss their SLA targets. The penalty ticker in the war room climbs."},
	{Title: "Rewind and decide differently", Action: "twin.fork", Focus: "/twin",
		Narrate: "The time machine rewinds to the start of the outage and compares the baseline with another decision."},
}

// warroomModule holds the state of the flex showpieces.
type warroomModule struct {
	mu sync.Mutex
	// chaos
	chaosStep    int
	chaosStarted time.Time
	// ticker: the highest accrual seen per contract today
	tickerDay string
	peak      map[string]int64
	ticks     []tickerTick
	// twin
	scenarioDay string
	scenario    *acd.Scenario
	lastTwin    map[acd.Strategy]acd.TwinDelta
}

type tickerTick struct {
	At         time.Time `json:"at"`
	ContractID string    `json:"contract_id"`
	Customer   string    `json:"customer"`
	DeltaCHF   float64   `json:"delta_chf"`
	TotalCHF   float64   `json:"total_chf"`
}

func newWarroomModule() *warroomModule {
	return &warroomModule{peak: map[string]int64{}, lastTwin: map[acd.Strategy]acd.TwinDelta{}}
}

func (s *Service) routesWarRoom(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/warroom/snapshot", s.warroomSnapshot)
	mux.HandleFunc("POST /v1/twin/run", s.twinRun)
	mux.HandleFunc("POST /v1/chaos/scenario", s.chaosScenario)
	mux.HandleFunc("POST /v1/copilot/suggest", s.copilotSuggest)
}

// --- war room ----------------------------------------------------------------

type siteStatus struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Canton      string   `json:"canton"`
	Languages   []string `json:"languages"`
	Up          bool     `json:"up"`
	Agents      int      `json:"agents"`
	OnQueue     int      `json:"on_queue"`
	Active      int      `json:"active"`
	Waiting     int      `json:"waiting"`
	SpillIn     int      `json:"spill_in"`
	SpillOut    int      `json:"spill_out"`
	Status      string   `json:"status"` // ok | strained | down
	StatusLabel string   `json:"status_label"`
}

// spillFlow is a group of contacts served away from their preferred site
// or in another language than asked for.
type spillFlow struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Lang   string `json:"lang"`
	Kind   string `json:"kind"` // language | site | failover
	Label  string `json:"label"`
	Count  int    `json:"count"`
	Active int    `json:"active"`
}

type briefing struct {
	Sentences      []string       `json:"sentences"`
	RootCause      string         `json:"root_cause"`
	Recommendation recommendation `json:"recommendation"`
}

type recommendation struct {
	Strategy acd.Strategy   `json:"strategy"`
	VQID     string         `json:"vq"`
	Text     string         `json:"text"`
	Twin     *acd.TwinDelta `json:"twin,omitempty"`
}

type warroomSnapshot struct {
	At          time.Time     `json:"at"`
	Synthetic   bool          `json:"synthetic"`
	SLPct       float64       `json:"sl_pct"`
	SLTargetPct float64       `json:"sl_target_pct"`
	AbandonPct  float64       `json:"abandon_pct"`
	Waiting     int           `json:"waiting"`
	Mood        float64       `json:"mood"`
	PenaltyCHF  float64       `json:"penalty_risk_chf"`
	PenaltyText string        `json:"penalty_risk_text"`
	Contracts   []acd.Accrual `json:"contracts"`
	Ticks       []tickerTick  `json:"ticks"`
	Briefing    briefing      `json:"briefing"`
	Sites       []siteStatus  `json:"sites"`
	Spill       []spillFlow   `json:"spillover"`
	Chaos       chaosState    `json:"chaos"`
}

// chfText formats Swiss style: CHF 4'380.
func chfText(v float64) string {
	n := int64(math.Round(v))
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('\'')
		}
		b.WriteRune(d)
	}
	if neg {
		return "CHF -" + b.String()
	}
	return "CHF " + b.String()
}

var siteShort = map[string]string{"site_zh": "ZH", "site_be": "BE", "site_ge": "GE", "site_ti": "TI"}

func (s *Service) warroomSnapshot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.buildWarRoom(s.now()))
}

// buildWarRoom aggregates the live engine into the war room view.
func (s *Service) buildWarRoom(now time.Time) warroomSnapshot {
	eng := s.v4.acd.eng
	snap := eng.Snapshot()
	kpis := eng.QueueKPIs()
	sites := eng.Sites()
	agentSites := eng.AgentSites()
	m := s.warroom

	out := warroomSnapshot{At: now.UTC(), Synthetic: true, SLTargetPct: slTargetPct, Contracts: []acd.Accrual{}}

	// Service level and abandon rate over every queue.
	byVQ := map[string]acd.QueueKPI{}
	var inSL, handled, abandoned float64
	for _, k := range kpis {
		byVQ[k.VQID] = k
		n := float64(k.Answered + k.Abandoned)
		inSL += k.SLPct * n / 100
		handled += n
		abandoned += float64(k.Abandoned)
	}
	out.SLPct, out.AbandonPct = 100, 0
	if handled > 0 {
		out.SLPct = round1(100 * inSL / handled)
		out.AbandonPct = round1(100 * abandoned / handled)
	}
	var moodSum float64
	var moodN int
	for _, ix := range snap.Interactions {
		if ix.State == opsapi.StateQueued {
			out.Waiting++
		}
		if ix.State == opsapi.StateQueued || ix.State == opsapi.StateConnected || ix.State == opsapi.StateAlerting {
			moodSum += ix.Mood
			moodN++
		}
	}
	if moodN > 0 {
		out.Mood = round1(moodSum / float64(moodN))
	}

	// Contracts and the ticker.
	accruals := make([]acd.Accrual, 0, len(b2bContracts))
	for _, c := range b2bContracts {
		k := byVQ[c.VQID]
		accruals = append(accruals, acd.Accrue(c, acd.Measurement{SLPct: k.SLPct, AbandonPct: k.AbandonRatePct, Contacts: k.Answered + k.Abandoned}))
	}
	out.Contracts, out.PenaltyCHF, out.Ticks = m.tick(now, accruals)
	out.PenaltyText = chfText(out.PenaltyCHF)

	// Sites and spillover.
	siteUp := map[string]bool{}
	status := map[string]*siteStatus{}
	for _, st := range sites {
		siteUp[st.ID] = st.Up
		status[st.ID] = &siteStatus{ID: st.ID, Name: st.Name, Canton: st.Canton, Languages: st.Languages, Up: st.Up}
	}
	for _, a := range snap.Agents {
		if st := status[agentSites[a.ID]]; st != nil {
			st.Agents++
			if a.Presence == opsapi.PresenceOnQueue {
				st.OnQueue++
			}
		}
	}
	flows := map[string]*spillFlow{}
	for _, ix := range snap.Interactions {
		pref := ix.Attributes["site.preferred"]
		live := ix.State == opsapi.StateQueued || ix.State == opsapi.StateAlerting || ix.State == opsapi.StateConnected
		if ix.State == opsapi.StateQueued {
			if st := status[pref]; st != nil {
				st.Waiting++
			}
			continue
		}
		served := agentSites[ix.AgentID]
		if ix.AgentID == "" || served == "" {
			continue
		}
		if st := status[served]; st != nil && live {
			st.Active++
		}
		lang, routed := ix.Attributes["lang.requested"], ix.Attributes["lang.routed"]
		var f spillFlow
		switch {
		case lang != "" && routed != "" && lang != routed:
			f = spillFlow{From: strings.ToUpper(lang), To: siteShort[served], Lang: lang, Kind: "language",
				Label: strings.ToUpper(lang) + "→" + strings.ToUpper(routed)}
		case pref != "" && served != pref:
			kind := "site"
			if !siteUp[pref] {
				kind = "failover"
			}
			f = spillFlow{From: siteShort[pref], To: siteShort[served], Lang: lang, Kind: kind,
				Label: strings.ToUpper(lang) + " " + siteShort[pref] + "→" + siteShort[served]}
			if st := status[pref]; st != nil {
				st.SpillOut++
			}
			if st := status[served]; st != nil {
				st.SpillIn++
			}
		default:
			continue
		}
		key := f.Kind + "|" + f.From + "|" + f.To + "|" + f.Lang
		if cur, ok := flows[key]; ok {
			f = *cur
		}
		f.Count++
		if live {
			f.Active++
		}
		flows[key] = &f
	}
	for _, st := range sites {
		ss := status[st.ID]
		switch {
		case !ss.Up:
			ss.Status, ss.StatusLabel = "down", "out of service"
		case ss.Waiting > 3*max(1, ss.OnQueue) || (ss.OnQueue > 0 && ss.Waiting >= 4):
			ss.Status, ss.StatusLabel = "strained", "strained"
		default:
			ss.Status, ss.StatusLabel = "ok", "in service"
		}
		out.Sites = append(out.Sites, *ss)
	}
	out.Spill = make([]spillFlow, 0, len(flows))
	for _, f := range flows {
		out.Spill = append(out.Spill, *f)
	}
	sort.Slice(out.Spill, func(i, j int) bool {
		if out.Spill[i].Count != out.Spill[j].Count {
			return out.Spill[i].Count > out.Spill[j].Count
		}
		return out.Spill[i].Label < out.Spill[j].Label
	})

	out.Chaos = m.chaosState()
	out.Briefing = m.brief(out, kpis)
	return out
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// tick folds the current accruals into the daily ticker: per contract the
// highest credit seen today; a new high is a tick. The ticker never falls
// within a day.
func (m *warroomModule) tick(now time.Time, acc []acd.Accrual) ([]acd.Accrual, float64, []tickerTick) {
	m.mu.Lock()
	defer m.mu.Unlock()
	day := now.In(telco.Zurich).Format("2006-01-02")
	if m.tickerDay != day {
		m.tickerDay, m.peak, m.ticks = day, map[string]int64{}, nil
	}
	var total int64
	for _, p := range m.peak {
		total += p
	}
	out := make([]acd.Accrual, len(acc))
	for i, a := range acc {
		if a.CreditRappen > m.peak[a.ContractID] {
			delta := a.CreditRappen - m.peak[a.ContractID]
			m.peak[a.ContractID] = a.CreditRappen
			total += delta
			m.ticks = append(m.ticks, tickerTick{At: now.UTC(), ContractID: a.ContractID, Customer: a.Customer,
				DeltaCHF: float64(delta) / 100, TotalCHF: float64(total) / 100})
			if len(m.ticks) > 20 {
				m.ticks = m.ticks[len(m.ticks)-20:]
			}
		}
		// Report the day's high, with the live breaches.
		a.CreditRappen = m.peak[a.ContractID]
		a.CreditCHF = float64(a.CreditRappen) / 100
		out[i] = a
	}
	ticks := append([]tickerTick{}, m.ticks...)
	return out, float64(total) / 100, ticks
}

// brief writes the three-sentence executive briefing from the numbers.
// It is a rule template, not generated text.
func (m *warroomModule) brief(w warroomSnapshot, kpis []acd.QueueKPI) briefing {
	b := briefing{}
	// Worst queue by abandon rate among those with traffic.
	worst := acd.QueueKPI{}
	for _, k := range kpis {
		if k.Answered+k.Abandoned >= 3 && (worst.VQID == "" || k.SLPct < worst.SLPct) {
			worst = k
		}
	}
	var downSite *siteStatus
	for i := range w.Sites {
		if !w.Sites[i].Up {
			downSite = &w.Sites[i]
			break
		}
	}
	verdict := "on target"
	if w.SLPct < w.SLTargetPct {
		verdict = "below target"
	}
	var cause string
	switch {
	case w.Chaos.Active:
		b.RootCause = "fiber_cut_zh"
		cause = fmt.Sprintf("main cause: fiber cut Zürich-Altstetten since %s (step %d/7)",
			w.Chaos.StartedAt.In(telco.Zurich).Format("15:04"), w.Chaos.Step)
	case downSite != nil:
		b.RootCause = "site_down"
		cause = fmt.Sprintf("main cause: site %s out of service", downSite.Name)
	case worst.VQID != "" && worst.SLPct < w.SLTargetPct:
		b.RootCause = "queue_" + worst.VQID
		cause = fmt.Sprintf("weakest queue %s at %.0f %% SL, %.0f %% abandoned", worst.VQID, worst.SLPct, worst.AbandonRatePct)
	default:
		b.RootCause = "none"
		cause = "no dominant cause"
	}
	b.Sentences = append(b.Sentences, fmt.Sprintf("SL %.0f %% against target %.0f %% (%s), abandon rate %.1f %%; %s.",
		w.SLPct, w.SLTargetPct, verdict, w.AbandonPct, cause))

	var breaching []acd.Accrual
	for _, a := range w.Contracts {
		if len(a.Breaches) > 0 {
			breaching = append(breaching, a)
		}
	}
	if len(breaching) == 0 {
		b.Sentences = append(b.Sentences, fmt.Sprintf("No B2B contract in breach right now; penalty risk today %s.", chfText(w.PenaltyCHF)))
	} else {
		sort.Slice(breaching, func(i, j int) bool { return breaching[i].CreditRappen > breaching[j].CreditRappen })
		top := breaching[0]
		b.Sentences = append(b.Sentences, fmt.Sprintf("%d B2B contract(s) breaching (%s %s: %s); penalty risk today %s.",
			len(breaching), top.Tier, top.Customer, strings.Join(top.Breaches, ", "), chfText(w.PenaltyCHF)))
	}

	rec := recommendation{Strategy: acd.StrategyRingExpand, VQID: "VQ_FIBER_TECH_DE"}
	if worst.VQID != "" {
		rec.VQID = worst.VQID
	}
	switch {
	case downSite != nil || w.Chaos.Step >= 5:
		rec.Strategy = acd.StrategyOverflow
		rec.Text = "activate the emergency overflow from Billing DE into " + rec.VQID
	case worst.AbandonRatePct > 10 || w.Chaos.Active:
		rec.Strategy = acd.StrategyAddAgents
		rec.Text = "move +5 agents onto " + rec.VQID
	default:
		rec.Text = "widen Ring-Routing on " + rec.VQID + " (R2 after 8 s, R3 after 20 s)"
	}
	m.mu.Lock()
	if d, ok := m.lastTwin[rec.Strategy]; ok {
		dd := d
		rec.Twin = &dd
	}
	m.mu.Unlock()
	if rec.Twin != nil {
		b.Sentences = append(b.Sentences, fmt.Sprintf("Recommendation: %s; effect %+.1f pp SL and %s penalty avoided according to the twin fork.",
			rec.Text, rec.Twin.SLPp, chfText(rec.Twin.PenaltySavedCHF)))
	} else {
		b.Sentences = append(b.Sentences, fmt.Sprintf("Recommendation: %s; run the twin fork to quantify the effect.", rec.Text))
	}
	b.Recommendation = rec
	return b
}

// --- chaos director ------------------------------------------------------------

type chaosStepView struct {
	N int `json:"n"`
	chaosStep
	Done bool `json:"done"`
}

type chaosState struct {
	ScenarioID string          `json:"scenario_id"`
	Title      string          `json:"title"`
	Step       int             `json:"step"`
	Total      int             `json:"total"`
	Active     bool            `json:"active"`
	StartedAt  time.Time       `json:"started_at"`
	Steps      []chaosStepView `json:"steps"`
	TwinLink   string          `json:"twin_link,omitempty"`
}

func (m *warroomModule) chaosState() chaosState {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := chaosState{ScenarioID: "fiber_cut_zh", Title: "Glasfaserschnitt Zürich-Altstetten", Step: m.chaosStep,
		Total: len(fiberCutSteps), Active: m.chaosStep > 0, StartedAt: m.chaosStarted}
	for i, s := range fiberCutSteps {
		st.Steps = append(st.Steps, chaosStepView{N: i + 1, chaosStep: s, Done: i < m.chaosStep})
	}
	if m.chaosStep >= len(fiberCutSteps) {
		st.TwinLink = "/twin?rewind=42&strategy=add_agents"
	}
	return st
}

func (s *Service) chaosScenario(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Action   string `json:"action"` // trigger | step | reset
		Scenario string `json:"scenario,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Scenario != "" && body.Scenario != "fiber_cut_zh" {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such scenario")
		return
	}
	now := s.now()
	switch body.Action {
	case "trigger":
		s.chaosReset()
		s.chaosAdvance(now)
	case "step":
		s.warroom.mu.Lock()
		done := s.warroom.chaosStep >= len(fiberCutSteps)
		s.warroom.mu.Unlock()
		if done {
			writeError(w, http.StatusConflict, api.ErrConflict, "scenario finished; reset or trigger again")
			return
		}
		s.chaosAdvance(now)
	case "reset":
		s.chaosReset()
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "action must be trigger, step or reset")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chaos": s.warroom.chaosState(), "sites": s.v4.acd.eng.Sites()})
}

// chaosAdvance applies the next step to the live world.
func (s *Service) chaosAdvance(now time.Time) {
	m := s.warroom
	m.mu.Lock()
	if m.chaosStep >= len(fiberCutSteps) {
		m.mu.Unlock()
		return
	}
	if m.chaosStep == 0 {
		m.chaosStarted = now.UTC()
	}
	step := fiberCutSteps[m.chaosStep]
	m.chaosStep++
	m.mu.Unlock()

	a := s.v4.acd
	switch step.Action {
	case "incident.start":
		a.mu.Lock()
		a.surge["VQ_FIBER_TECH_DE"] = 3
		a.mu.Unlock()
	case "arrivals.burst":
		a.mu.Lock()
		a.surge["VQ_BUSINESS_VIP"] = 2
		reqs := make([]acd.EnqueueRequest, 18)
		for i := range reqs {
			reqs[i] = a.request("VQ_FIBER_TECH_DE")
		}
		a.mu.Unlock()
		for _, req := range reqs {
			a.eng.Enqueue(req)
		}
	case "flow.emergency":
		a.mu.Lock()
		a.surge["VQ_FIBER_TECH_DE"] = 2
		a.mu.Unlock()
		a.eng.Apply(opsapi.Command{Type: opsapi.CmdQueueSetEmergency, Args: map[string]any{"vq_id": "VQ_FIBER_TECH_DE", "active": true},
			Reason: "chaos fiber_cut_zh: outage announcement with ETA"})
	case "integration.fault":
		s.v4.integ.mock.SetFault(ticketingMock, integrations.FaultConfig{Status: http.StatusServiceUnavailable})
	case "site.down":
		_ = a.eng.SetSiteUp("site_zh", false)
	}
}

// chaosReset undoes every step: site back, demand calm, emergency as the
// published configuration says, ticketing healthy.
func (s *Service) chaosReset() {
	m := s.warroom
	m.mu.Lock()
	m.chaosStep, m.chaosStarted = 0, time.Time{}
	m.mu.Unlock()
	a := s.v4.acd
	_ = a.eng.SetSiteUp("site_zh", true)
	a.mu.Lock()
	a.surge = map[string]float64{}
	a.mu.Unlock()
	want := emergencyQueues(s.v4.routing.store.Active().Config)
	if a.eng.QueueEmergency("VQ_FIBER_TECH_DE") != want["VQ_FIBER_TECH_DE"] {
		a.eng.Apply(opsapi.Command{Type: opsapi.CmdQueueSetEmergency, Args: map[string]any{"vq_id": "VQ_FIBER_TECH_DE", "active": want["VQ_FIBER_TECH_DE"]},
			Reason: "chaos fiber_cut_zh reset"})
	}
	s.v4.integ.mock.ClearFault(ticketingMock)
}

// --- twin --------------------------------------------------------------------

// twinScenario is a scripted morning (09:00-11:00 Zürich) of the seed
// contact center: the published queues, the human staff on queue and
// Poisson arrivals; at 09:42 the fiber cut triples Fiber DE.
func twinScenario(day time.Time, cfg routingcfg.Config) *acd.Scenario {
	start := time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, telco.Zurich).UTC()
	sc := &acd.Scenario{Seed: opsSeed, Start: start, AlertDelay: 3 * time.Second, DefaultACWSec: 30, DefaultAHTSec: 270,
		Realism: acd.DefaultRealism()}
	voice := map[string]bool{}
	for _, q := range cfg.Queues {
		if q.Channel == opsapi.ChannelVoice {
			voice[q.ID] = true
		}
	}
	for _, spec := range queueSpecs(cfg) {
		if voice[spec.ID] {
			sc.Queues = append(sc.Queues, spec)
		}
	}
	for _, a := range seedAgents {
		if a.ai {
			continue
		}
		var qs []string
		for _, q := range membership(cfg, a.skills) {
			if voice[q] {
				qs = append(qs, q)
			}
		}
		sc.Agents = append(sc.Agents, acd.ScenarioAgent{Site: a.site, Agent: opsapi.Agent{ID: a.id, Name: a.name, TeamID: a.team,
			Kind: opsapi.AgentKindHuman, Presence: opsapi.PresenceOnQueue, Skills: a.skills, Queues: qs}})
	}
	r := rand.New(rand.NewPCG(opsSeed, 0x7a1))
	cut := start.Add(42 * time.Minute)
	end := start.Add(2 * time.Hour)
	ids := make([]string, 0, len(voice))
	for id := range voice {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, vq := range ids {
		rate := offeredPerHour[vq]
		if rate == 0 {
			rate = 8
		}
		surge := 1.0
		switch vq {
		case "VQ_FIBER_TECH_DE":
			surge = 3
		case "VQ_BUSINESS_VIP":
			surge = 2
		}
		for _, span := range []struct {
			from, to time.Time
			f        float64
		}{{start, cut, 1}, {cut, end, surge}} {
			for _, at := range acd.PoissonTimes(r, rate*span.f, span.from, span.to) {
				segment, prio := "consumer", 0
				if vq == "VQ_BUSINESS_VIP" {
					segment, prio = "business", 5
				}
				langs := callerLanguages[vq]
				lang := "de"
				if len(langs) > 0 {
					lang = pick(r, langs)
				}
				sc.Arrivals = append(sc.Arrivals, acd.TimedRequest{At: at, Req: acd.EnqueueRequest{
					Channel: opsapi.ChannelVoice, VQID: vq, BasePriority: prio, Language: lang,
					CustomerID: fmt.Sprintf("C-%04d", 1+r.IntN(2400)), Attributes: map[string]string{"segment": segment},
					Mood: float64(r.IntN(120)-60) / 100, FlowID: "flow_inbound_main",
				}})
			}
		}
	}
	return sc
}

func (m *warroomModule) scenarioFor(now time.Time, cfg routingcfg.Config) *acd.Scenario {
	m.mu.Lock()
	defer m.mu.Unlock()
	day := now.In(telco.Zurich).Format("2006-01-02")
	if m.scenario == nil || m.scenarioDay != day {
		m.scenario, m.scenarioDay = twinScenario(now.In(telco.Zurich), cfg), day
	}
	return m.scenario
}

// rolesTwin may run the twin: it changes nothing live.
var rolesTwin = []api.PlatformRole{api.PlatformRoleSupervisor, api.PlatformRoleAdmin, api.PlatformRoleWFMPlanner, api.PlatformRoleProductManager}

func (s *Service) twinRun(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesTwin) {
		return
	}
	var body struct {
		Strategy   acd.Strategy `json:"strategy"`
		RewindMin  *int         `json:"rewind_min,omitempty"`
		HorizonMin int          `json:"horizon_min,omitempty"`
		Agents     int          `json:"agents,omitempty"`
		VQ         string       `json:"vq,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	rewind := 42
	if body.RewindMin != nil {
		rewind = *body.RewindMin
	}
	if body.HorizonMin == 0 {
		body.HorizonMin = 45
	}
	if body.Agents == 0 {
		body.Agents = 5
	}
	if body.VQ == "" {
		body.VQ = "VQ_FIBER_TECH_DE"
	}
	if !body.Strategy.Valid() || body.Strategy == acd.StrategyBaseline {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "strategy must be ring_expand, add_agents or overflow")
		return
	}
	if rewind < 0 || rewind > 90 || body.HorizonMin < 10 || body.HorizonMin > 60 || rewind+body.HorizonMin > 120 || body.Agents < 1 || body.Agents > 10 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "rewind_min 0..90, horizon_min 10..60 (together at most 120), agents 1..10")
		return
	}
	sc := s.warroom.scenarioFor(s.now(), s.v4.routing.store.Active().Config)
	known := false
	var vqs []string
	for _, q := range sc.Queues {
		vqs = append(vqs, q.ID)
		known = known || q.ID == body.VQ
	}
	if !known {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such voice queue")
		return
	}
	wi := acd.WhatIf{Strategy: body.Strategy, VQID: body.VQ, Agents: body.Agents, Site: "site_be", DonorVQ: "VQ_MOBILE_BILL_DE"}
	if body.VQ == "VQ_MOBILE_BILL_DE" {
		wi.DonorVQ = "VQ_RETENTION_DE"
	}
	res, err := sc.RunTwin(acd.TwinRequest{
		ForkAt: sc.Start.Add(time.Duration(rewind) * time.Minute), Horizon: time.Duration(body.HorizonMin) * time.Minute,
		VQs: vqs, WhatIf: wi, Contracts: b2bContracts,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
		return
	}
	s.warroom.mu.Lock()
	s.warroom.lastTwin[body.Strategy] = res.Delta
	s.warroom.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"scenario":     "fiber_cut_zh",
		"start":        sc.Start,
		"incident_min": 42,
		"rewind_min":   rewind,
		"synthetic":    true,
		"result":       res,
	})
}
