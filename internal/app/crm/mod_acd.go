package crm

// /v1/acd/*: the live ACD. A deterministic engine (internal/acd) with the
// G0 realism switched on, fed by Poisson arrivals per queue and by the
// published routing configuration. Supervisors steer it with commands; a
// dry run previews the Erlang-C service-level impact without changing
// anything.

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/acd"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
	"github.com/dyprodg/hotline-platform/internal/routingcfg"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// offeredPerHour is the baseline demand per queue (contacts per hour).
var offeredPerHour = map[string]float64{
	"VQ_FIBER_TECH_DE":  34,
	"VQ_MOBILE_BILL_DE": 30,
	"VQ_WRITTEN_DE":     18,
	"VQ_FIBER_TECH_FR":  16,
	"VQ_MOBILE_TECH_IT": 8,
	"VQ_BUSINESS_VIP":   10,
	"VQ_RETENTION_DE":   10,
	"VQ_CHAT_GENERAL":   40,
}

// callerLanguages is the language mix of callers per queue (weights).
var callerLanguages = map[string][]weighted{
	"VQ_FIBER_TECH_DE":  {{"de", 90}, {"rm", 5}, {"en", 5}},
	"VQ_MOBILE_BILL_DE": {{"de", 92}, {"rm", 4}, {"en", 4}},
	"VQ_WRITTEN_DE":     {{"de", 100}},
	"VQ_FIBER_TECH_FR":  {{"fr", 100}},
	"VQ_MOBILE_TECH_IT": {{"it", 100}},
	"VQ_BUSINESS_VIP":   {{"de", 60}, {"fr", 25}, {"it", 5}, {"en", 10}},
	"VQ_RETENTION_DE":   {{"de", 100}},
	"VQ_CHAT_GENERAL":   {{"de", 60}, {"fr", 25}, {"it", 8}, {"en", 7}},
}

type weighted struct {
	key string
	w   float64
}

func pick(r *rand.Rand, opts []weighted) string {
	total := 0.0
	for _, o := range opts {
		total += o.w
	}
	p := r.Float64() * total
	for _, o := range opts {
		if p < o.w {
			return o.key
		}
		p -= o.w
	}
	return opts[len(opts)-1].key
}

// seedAgent is one person (or AI agent) of the fictional HelvetiaTel
// contact center. Names are invented.
type seedAgent struct {
	id, name, team, site, pg string
	ai                       bool
	skills                   map[string]int
}

var seedAgents = []seedAgent{
	{id: "a-zh-01", name: "Lena Meier", team: "team_zh_fiber", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"fiber": 5, "de": 5, "en": 3}},
	{id: "a-zh-02", name: "Luca Brunner", team: "team_zh_fiber", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"fiber": 4, "de": 5, "retention": 2}},
	{id: "a-zh-03", name: "Sara Keller", team: "team_zh_fiber", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"fiber": 3, "de": 5, "it": 2}},
	{id: "a-zh-04", name: "Jonas Huber", team: "team_zh_billing", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"billing": 5, "de": 5, "retention": 3}},
	{id: "a-zh-05", name: "Mia Schmid", team: "team_zh_billing", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"billing": 4, "de": 5, "en": 4}},
	{id: "a-zh-06", name: "Noah Gerber", team: "team_zh_billing", site: "site_zh", pg: "pg_voice_de", skills: map[string]int{"billing": 3, "retention": 5, "de": 5}},
	{id: "a-zh-07", name: "Nora Steiner", team: "team_zh_written", site: "site_zh", pg: "pg_written", skills: map[string]int{"written": 5, "de": 5, "billing": 2}},
	{id: "a-zh-08", name: "David Frei", team: "team_zh_business", site: "site_zh", pg: "pg_business", skills: map[string]int{"business": 5, "de": 5, "en": 5, "fiber": 3}},
	{id: "a-be-01", name: "Anna Zbinden", team: "team_be_mixed", site: "site_be", pg: "pg_voice_de", skills: map[string]int{"fiber": 4, "de": 5, "fr": 3}},
	{id: "a-be-02", name: "Elias Wyss", team: "team_be_mixed", site: "site_be", pg: "pg_voice_de", skills: map[string]int{"billing": 4, "de": 5, "fr": 2}},
	{id: "a-be-03", name: "Lea Kunz", team: "team_be_mixed", site: "site_be", pg: "pg_voice_fr", skills: map[string]int{"fiber": 3, "fr": 4, "de": 4}},
	{id: "a-be-04", name: "Matteo Roth", team: "team_be_mixed", site: "site_be", pg: "pg_business", skills: map[string]int{"business": 4, "de": 4, "fr": 4}},
	{id: "a-ge-01", name: "Chloé Favre", team: "team_ge_fr", site: "site_ge", pg: "pg_voice_fr", skills: map[string]int{"fiber": 5, "fr": 5, "en": 3}},
	{id: "a-ge-02", name: "Hugo Rochat", team: "team_ge_fr", site: "site_ge", pg: "pg_voice_fr", skills: map[string]int{"fiber": 4, "fr": 5}},
	{id: "a-ge-03", name: "Camille Dubois", team: "team_ge_fr", site: "site_ge", pg: "pg_voice_fr", skills: map[string]int{"fiber": 2, "fr": 5, "business": 3}},
	{id: "a-ti-01", name: "Giulia Bernasconi", team: "team_ti_it", site: "site_ti", pg: "pg_voice_it", skills: map[string]int{"mobile": 5, "roaming": 4, "it": 5, "de": 3}},
	{id: "a-ti-02", name: "Marco Pedrazzini", team: "team_ti_it", site: "site_ti", pg: "pg_voice_it", skills: map[string]int{"mobile": 4, "roaming": 5, "it": 5}},
	{id: "a-ti-03", name: "Elena Rossi", team: "team_ti_it", site: "site_ti", pg: "pg_voice_it", skills: map[string]int{"mobile": 3, "roaming": 3, "it": 5, "de": 4, "billing": 3}},
	{id: "ai-nina", name: "Nina (AI)", team: "team_ai", site: "site_zh", pg: "pg_ai", ai: true, skills: map[string]int{"onboarding": 4, "written": 3, "de": 5, "fr": 4, "it": 4, "en": 5}},
	{id: "ai-alexander", name: "Alexander (AI)", team: "team_ai", site: "site_ge", pg: "pg_ai", ai: true, skills: map[string]int{"onboarding": 3, "written": 4, "de": 4, "fr": 5, "it": 3, "en": 5}},
}

// membership lists the queues an agent qualifies for: every required skill
// of the queue at level 1 or more.
func membership(cfg routingcfg.Config, skills map[string]int) []string {
	var out []string
	for _, q := range cfg.Queues {
		ok := len(q.RequiredSkills) > 0
		for _, sk := range q.RequiredSkills {
			if skills[sk] < 1 {
				ok = false
			}
		}
		if ok {
			out = append(out, q.ID)
		}
	}
	sort.Strings(out)
	return out
}

type acdModule struct {
	eng      *acd.Engine
	routing  *routingModule
	mu       sync.Mutex
	rng      *rand.Rand
	lastTick time.Time
	surge    map[string]float64 // queue -> demand multiplier
}

func newACDModule(bus *opsbus.Bus, start time.Time, routing *routingModule) *acdModule {
	realism := acd.DefaultRealism()
	eng := acd.New(acd.Options{
		Seed: opsSeed, StartTime: start, Bus: bus,
		AlertDelay: 3 * time.Second, DefaultACWSec: 30, DefaultAHTSec: 270,
		Realism: &realism,
	})
	m := &acdModule{
		eng: eng, routing: routing, lastTick: start,
		rng:   rand.New(rand.NewPCG(opsSeed, 0xa11)),
		surge: map[string]float64{},
	}
	cfg := routing.store.Active().Config
	m.applyConfig(cfg)
	for i, a := range seedAgents {
		kind := opsapi.AgentKindHuman
		if a.ai {
			kind = opsapi.AgentKindAI
		}
		eng.RegisterAgent(opsapi.Agent{
			ID: a.id, Name: a.name, TeamID: a.team, Kind: kind,
			Presence: opsapi.PresenceOffline, Skills: a.skills, Queues: membership(cfg, a.skills),
			LastACDEnd: start.Add(-time.Duration(30+i*17) * time.Second),
		})
		eng.SetAgentSite(a.id, a.site)
		eng.SetAgentMetrics(a.id, acd.AgentMetrics{
			FCR: 0.62 + float64(i%5)*0.06, AHTNorm: 0.3 + float64(i%4)*0.12, CSAT: 0.7 + float64(i%3)*0.08,
		})
	}
	routing.mu.Lock()
	routing.onPublish = append(routing.onPublish, func(rec routingcfg.VersionRecord) { m.applyConfig(rec.Config) })
	routing.mu.Unlock()
	return m
}

// applyConfig loads the published queues into the engine and mirrors the
// emergency groups onto the queues.
func (m *acdModule) applyConfig(cfg routingcfg.Config) {
	for _, spec := range queueSpecs(cfg) {
		m.eng.RegisterQueue(spec)
	}
	want := emergencyQueues(cfg)
	for _, q := range cfg.Queues {
		if m.eng.QueueEmergency(q.ID) != want[q.ID] {
			m.eng.Apply(opsapi.Command{Type: opsapi.CmdQueueSetEmergency, Args: map[string]any{"vq_id": q.ID, "active": want[q.ID]},
				Reason: "routing configuration published"})
		}
	}
}

// tick admits the arrivals since the last tick and fires every timer up to
// now. The engine clock never runs backwards.
func (m *acdModule) tick(now time.Time) {
	m.mu.Lock()
	from := m.lastTick
	if !now.After(from) {
		m.mu.Unlock()
		return
	}
	if now.Sub(from) > time.Minute { // after a stall, do not replay a flood
		from = now.Add(-time.Minute)
	}
	m.lastTick = now
	var arrivals []acd.TimedRequest
	ids := make([]string, 0, len(offeredPerHour))
	for id := range offeredPerHour {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, vq := range ids {
		rate := offeredPerHour[vq] * m.surgeFactor(vq)
		for _, at := range acd.PoissonTimes(m.rng, rate, from, now) {
			arrivals = append(arrivals, acd.TimedRequest{At: at, Req: m.request(vq)})
		}
	}
	m.mu.Unlock()
	m.eng.Admit(now, arrivals)
}

func (m *acdModule) surgeFactor(vq string) float64 {
	if f, ok := m.surge[vq]; ok {
		return f
	}
	return 1
}

// request builds a synthetic contact for a queue. Caller m.mu held.
func (m *acdModule) request(vq string) acd.EnqueueRequest {
	ch := opsapi.ChannelVoice
	switch vq {
	case "VQ_WRITTEN_DE":
		ch = opsapi.ChannelMail
	case "VQ_CHAT_GENERAL":
		ch = opsapi.ChannelChat
	}
	segment, prio := "consumer", 0
	if vq == "VQ_BUSINESS_VIP" {
		segment, prio = "business", 5
	}
	return acd.EnqueueRequest{
		Channel: ch, VQID: vq, BasePriority: prio,
		CustomerID: fmt.Sprintf("C-%04d", 1+m.rng.IntN(2400)),
		Language:   pick(m.rng, callerLanguages[vq]),
		Attributes: map[string]string{"segment": segment},
		Mood:       float64(m.rng.IntN(120)-60) / 100,
		FlowID:     "flow_inbound_main",
	}
}

func (s *Service) routesACD(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/acd/snapshot", s.acdSnapshot)
	mux.HandleFunc("POST /v1/acd/commands", s.acdCommand)
	mux.HandleFunc("GET /v1/acd/interactions/{id}/trace", s.acdTrace)
	mux.HandleFunc("POST /v1/acd/chaos", s.acdChaos)
}

func (s *Service) acdSnapshot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.snapshot())
}

// supervisorCommands are the command types a supervisor may send; the
// emergency switch needs an administrator.
var supervisorCommands = map[opsapi.CommandType]bool{
	opsapi.CmdAgentSetPresence: true, opsapi.CmdAgentForceLogoff: true, opsapi.CmdAgentQueueAssign: true,
	opsapi.CmdAgentQueueRemove: true, opsapi.CmdAgentSetProficiency: true, opsapi.CmdInteractionTransfer: true,
	opsapi.CmdInteractionSetPrio: true, opsapi.CmdInteractionEnd: true, opsapi.CmdSupervisionStart: true,
	opsapi.CmdSupervisionStop: true,
}

// acdCommand applies a supervisor command. ?dry_run=1 (or "dry_run": true)
// validates the targets and returns the Erlang-C impact preview without
// changing the live state.
func (s *Service) acdCommand(w http.ResponseWriter, r *http.Request) {
	var cmd opsapi.Command
	if !decode(w, r, &cmd) {
		return
	}
	if v := r.URL.Query().Get("dry_run"); v == "1" || v == "true" {
		cmd.DryRun = true
	}
	switch {
	case cmd.Type == opsapi.CmdQueueSetEmergency:
		if !allow(w, r, []api.PlatformRole{api.PlatformRoleAdmin}) {
			return
		}
	case supervisorCommands[cmd.Type]:
		if !allow(w, r, rolesSupervision) {
			return
		}
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown command type")
		return
	}
	if len(cmd.AgentIDs) > 50 || len(cmd.Reason) > 200 || len(cmd.IdempotencyKey) > 80 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "command too large")
		return
	}
	if cmd.Reason == "" {
		cmd.Reason = "supervisor " + actorName(r)
	}
	writeJSON(w, http.StatusOK, s.v4.acd.eng.Apply(cmd))
}

func (s *Service) acdTrace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ix, ok := s.v4.acd.eng.Interaction(id)
	if !ok {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such interaction")
		return
	}
	out := map[string]any{"interaction": ix, "trace": ix.Trace}
	if sup, ok := s.v4.acd.eng.Supervision(id); ok {
		out["supervision"] = sup
	}
	writeJSON(w, http.StatusOK, out)
}

// acdChaos is the chaos quick-trigger: take a site down or up, or let the
// demand of a queue surge (an outage wave).
func (s *Service) acdChaos(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Action string  `json:"action"` // site_down | site_up | surge | calm
		Site   string  `json:"site,omitempty"`
		VQ     string  `json:"vq,omitempty"`
		Factor float64 `json:"factor,omitempty"`
		Burst  int     `json:"burst,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	m := s.v4.acd
	switch body.Action {
	case "site_down", "site_up":
		if err := m.eng.SetSiteUp(body.Site, body.Action == "site_up"); err != nil {
			writeError(w, http.StatusNotFound, api.ErrNotFound, "no such site")
			return
		}
	case "surge":
		if _, ok := offeredPerHour[body.VQ]; !ok {
			writeError(w, http.StatusNotFound, api.ErrNotFound, "no such queue")
			return
		}
		if body.Factor < 1 || body.Factor > 8 || body.Burst < 0 || body.Burst > 40 {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "factor must be 1..8 and burst 0..40")
			return
		}
		m.mu.Lock()
		m.surge[body.VQ] = body.Factor
		reqs := make([]acd.EnqueueRequest, body.Burst)
		for i := range reqs {
			reqs[i] = m.request(body.VQ)
		}
		m.mu.Unlock()
		for _, req := range reqs {
			m.eng.Enqueue(req)
		}
	case "calm":
		m.mu.Lock()
		m.surge = map[string]float64{}
		m.mu.Unlock()
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "action must be site_down, site_up, surge or calm")
		return
	}
	m.mu.Lock()
	surge := make(map[string]string, len(m.surge))
	for k, v := range m.surge {
		surge[k] = strconv.FormatFloat(v, 'f', 1, 64)
	}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"sites": m.eng.Sites(), "surge": surge})
}
