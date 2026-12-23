package acd

// Time travel for the contact-center twin: a deterministic checkpoint, a
// fork into two futures and a side-by-side comparison with B2B SLA credits
// in CHF.
//
// The engine is deterministic for a seed and its inputs, so a checkpoint
// is event-sourced: a Scenario (seed, staff, queues, the full arrival
// script and scripted changes) plus a moment. Restoring replays the script
// up to that moment and proves the restore with a fingerprint of the
// resulting state. A fork is two engines restored from the same checkpoint;
// one gets a what-if strategy, both then see exactly the same arrivals.
// Nothing here touches the live engine or its bus.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// ScenarioAgent is one staffed agent of a scenario and the site they sit at.
type ScenarioAgent struct {
	Agent api.Agent
	Site  string
}

// TimedChange is a scripted change of the world (an outage, a command).
type TimedChange struct {
	At time.Time
	// SiteDown / SiteUp take a site out of service or bring it back.
	SiteDown string
	SiteUp   string
	// Command is applied as a supervisor would.
	Command *api.Command
}

// Scenario is everything a replay needs; it is never mutated by a run.
type Scenario struct {
	Seed          uint64
	Start         time.Time
	AlertDelay    time.Duration
	DefaultACWSec int
	DefaultAHTSec int
	Realism       RealismConfig
	Queues        []QueueSpec
	Agents        []ScenarioAgent
	Arrivals      []TimedRequest
	Changes       []TimedChange
}

// Checkpoint is a restorable moment of a scenario.
type Checkpoint struct {
	At          time.Time `json:"at"`
	Fingerprint string    `json:"fingerprint"`
	Seq         uint64    `json:"seq"`
	scenario    *Scenario
}

// Strategy names a what-if.
type Strategy string

// The what-if strategies of the twin.
const (
	StrategyBaseline   Strategy = "baseline"
	StrategyRingExpand Strategy = "ring_expand"
	StrategyAddAgents  Strategy = "add_agents"
	StrategyOverflow   Strategy = "overflow"
)

// WhatIf is the decision taken at the fork.
type WhatIf struct {
	Strategy Strategy `json:"strategy"`
	// VQID is the queue the decision helps.
	VQID string `json:"vq"`
	// Agents is how many agents add_agents brings (1..20).
	Agents int `json:"agents,omitempty"`
	// Site is where added agents sit.
	Site string `json:"site,omitempty"`
	// DonorVQ lends its agents for overflow.
	DonorVQ string `json:"donor_vq,omitempty"`
}

// Valid reports whether the strategy is known.
func (s Strategy) Valid() bool {
	switch s {
	case StrategyBaseline, StrategyRingExpand, StrategyAddAgents, StrategyOverflow:
		return true
	}
	return false
}

// player replays a scenario into one engine; ai and ci are the cursors
// into the sorted arrivals and changes.
type player struct {
	s        *Scenario
	e        *Engine
	arrivals []TimedRequest
	changes  []TimedChange
	ai, ci   int
}

func newPlayer(s *Scenario) *player {
	e := New(Options{
		Seed: s.Seed, StartTime: s.Start, AlertDelay: s.AlertDelay,
		DefaultACWSec: s.DefaultACWSec, DefaultAHTSec: s.DefaultAHTSec,
		Realism: &s.Realism,
	})
	for _, q := range s.Queues {
		e.RegisterQueue(q)
	}
	for _, a := range s.Agents {
		e.RegisterAgent(a.Agent)
		if a.Site != "" {
			e.SetAgentSite(a.Agent.ID, a.Site)
		}
	}
	p := &player{s: s, e: e,
		arrivals: append([]TimedRequest(nil), s.Arrivals...),
		changes:  append([]TimedChange(nil), s.Changes...),
	}
	sort.SliceStable(p.arrivals, func(i, j int) bool { return p.arrivals[i].At.Before(p.arrivals[j].At) })
	sort.SliceStable(p.changes, func(i, j int) bool { return p.changes[i].At.Before(p.changes[j].At) })
	return p
}

// admitUntil enqueues every arrival at or before t, firing timers on the way.
func (p *player) admitUntil(t time.Time) {
	from := p.ai
	for p.ai < len(p.arrivals) && !p.arrivals[p.ai].At.After(t) {
		p.ai++
	}
	p.e.Admit(t, p.arrivals[from:p.ai])
}

// advanceTo plays arrivals and scripted changes up to t.
func (p *player) advanceTo(t time.Time) {
	for p.ci < len(p.changes) && !p.changes[p.ci].At.After(t) {
		c := p.changes[p.ci]
		p.ci++
		p.admitUntil(c.At)
		switch {
		case c.SiteDown != "":
			_ = p.e.SetSiteUp(c.SiteDown, false)
		case c.SiteUp != "":
			_ = p.e.SetSiteUp(c.SiteUp, true)
		case c.Command != nil:
			p.e.Apply(*c.Command)
		}
	}
	p.admitUntil(t)
}

// Fingerprint is a hash of the observable engine state: agents,
// interactions, queues and the realism counters.
func (e *Engine) Fingerprint() string {
	snap := e.Snapshot()
	kpis := e.QueueKPIs()
	b, _ := json.Marshal(struct {
		S api.Snapshot
		K []QueueKPI
	}{snap, kpis})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// Checkpoint replays the scenario to at and records the state there.
func (s *Scenario) Checkpoint(at time.Time) (*Checkpoint, error) {
	if at.Before(s.Start) {
		return nil, fmt.Errorf("acd: checkpoint %s before scenario start %s", at.Format(time.RFC3339), s.Start.Format(time.RFC3339))
	}
	p := newPlayer(s)
	p.advanceTo(at)
	return &Checkpoint{At: at, Fingerprint: p.e.Fingerprint(), Seq: p.e.Bus().Seq(), scenario: s}, nil
}

// restore rebuilds the engine of a checkpoint and verifies it.
func (cp *Checkpoint) restore() (*player, error) {
	p := newPlayer(cp.scenario)
	p.advanceTo(cp.At)
	if fp := p.e.Fingerprint(); fp != cp.Fingerprint {
		return nil, fmt.Errorf("acd: restore diverged: %s != %s", fp, cp.Fingerprint)
	}
	return p, nil
}

// Fork restores the checkpoint into a fresh engine with its own bus and
// applies the what-if. The returned engine is independent of every other.
func Fork(cp *Checkpoint, w WhatIf) (*Engine, error) {
	p, err := cp.restore()
	if err != nil {
		return nil, err
	}
	if err := applyWhatIf(p.e, w); err != nil {
		return nil, err
	}
	return p.e, nil
}

// applyWhatIf takes the decision on a restored engine.
func applyWhatIf(e *Engine, w WhatIf) error {
	if !w.Strategy.Valid() {
		return fmt.Errorf("acd: unknown strategy %q", w.Strategy)
	}
	if w.Strategy == StrategyBaseline {
		return nil
	}
	e.mu.Lock()
	spec, ok := e.queues[w.VQID]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("acd: unknown queue %q", w.VQID)
	}
	reason := "twin what-if " + string(w.Strategy)
	switch w.Strategy {
	case StrategyRingExpand:
		// Ring-Routing tweak: widen the rings earlier.
		spec.Method = api.MethodRingRouting
		spec.RingRules = []RingRule{{Ring: 1, AfterWaitSec: 0, MinSkill: 3}, {Ring: 2, AfterWaitSec: 8, MinSkill: 1}, {Ring: 3, AfterWaitSec: 20, MinSkill: 0}}
		e.RegisterQueue(spec)
		// Ring 3 reaches the language pool of the neighbouring queues.
		var donors []string
		for _, a := range e.Agents() {
			if a.Kind == api.AgentKindHuman && !containsString(a.Queues, w.VQID) && sharesQueueLanguage(a, spec) {
				donors = append(donors, a.ID)
			}
		}
		if len(donors) > 3 {
			donors = donors[:3]
		}
		if len(donors) > 0 {
			e.Apply(api.Command{Type: api.CmdAgentQueueAssign, AgentIDs: donors, Args: map[string]any{"vq_id": w.VQID}, Reason: reason})
		}
	case StrategyAddAgents:
		n := w.Agents
		if n < 1 || n > 20 {
			return fmt.Errorf("acd: add_agents needs 1..20 agents")
		}
		skills := map[string]int{}
		for _, sk := range spec.RequiredSkills {
			skills[sk] = 4
		}
		for _, l := range []string{"de", "fr", "it", "en"} {
			skills[l] = 3
		}
		site := w.Site
		if site == "" {
			site = "site_zh"
		}
		for i := 1; i <= n; i++ {
			id := fmt.Sprintf("twin-extra-%02d", i)
			e.RegisterAgent(api.Agent{ID: id, Name: fmt.Sprintf("Backfill %02d", i), TeamID: "team_twin_backfill",
				Kind: api.AgentKindHuman, Presence: api.PresenceOnQueue, Skills: skills, Queues: []string{w.VQID}})
			e.SetAgentSite(id, site)
		}
	case StrategyOverflow:
		if w.DonorVQ == "" || w.DonorVQ == w.VQID {
			return fmt.Errorf("acd: overflow needs a donor queue")
		}
		var donors []string
		for _, a := range e.Agents() {
			if a.Kind == api.AgentKindHuman && containsString(a.Queues, w.DonorVQ) && !containsString(a.Queues, w.VQID) {
				donors = append(donors, a.ID)
			}
		}
		if len(donors) > 0 {
			e.Apply(api.Command{Type: api.CmdAgentQueueAssign, AgentIDs: donors, Args: map[string]any{"vq_id": w.VQID}, Reason: reason})
		}
		// The donors lack the queue's skills: an emergency ring admits
		// every member after 30 s.
		rules := append([]RingRule(nil), spec.RingRules...)
		if len(rules) == 0 {
			rules = DefaultRingRules()
		}
		if last := rules[len(rules)-1]; last.MinSkill > 0 {
			rules = append(rules, RingRule{Ring: last.Ring + 1, AfterWaitSec: max(30, last.AfterWaitSec+10), MinSkill: 0})
		}
		spec.RingRules = rules
		e.RegisterQueue(spec)
		e.Apply(api.Command{Type: api.CmdQueueSetEmergency, Args: map[string]any{"vq_id": w.VQID, "active": true}, Reason: reason})
	}
	e.mu.Lock()
	events := e.routeAllLocked(e.nowLocked())
	e.mu.Unlock()
	e.bus.Publish(events...)
	return nil
}

// sharesQueueLanguage: the agent speaks a required language skill of the
// queue at 3 or better (de, fr, it, en are language skills).
func sharesQueueLanguage(a api.Agent, spec QueueSpec) bool {
	for _, sk := range spec.RequiredSkills {
		switch sk {
		case "de", "fr", "it", "en":
			if a.Skills[sk] >= 3 {
				return true
			}
		}
	}
	return false
}

// --- B2B SLA contracts -----------------------------------------------------

// CreditStep is one rung of a contract's credit ladder.
type CreditStep struct {
	// Metric is "sl" (breached below the threshold, in %) or "abandon"
	// (breached above the threshold, in %).
	Metric    string  `json:"metric"`
	Breach    float64 `json:"breach"`
	CreditPct float64 `json:"credit_pct"`
}

// SLAContract is a synthetic B2B hotline SLA.
type SLAContract struct {
	ID        string       `json:"id"`
	Customer  string       `json:"customer"`
	Tier      string       `json:"tier"`
	VQID      string       `json:"vq"`
	MRCRappen int64        `json:"mrc_rappen"`
	Ladder    []CreditStep `json:"credit_ladder"`
	CapPct    float64      `json:"cap_pct_of_mrc"`
}

// Measurement is what a contract is judged on.
type Measurement struct {
	SLPct      float64 `json:"sl_pct"`
	AbandonPct float64 `json:"abandon_pct"`
	Contacts   int     `json:"contacts"`
}

// Accrual is the credit a contract owes for a measurement.
type Accrual struct {
	ContractID   string      `json:"contract_id"`
	Customer     string      `json:"customer"`
	Tier         string      `json:"tier"`
	VQID         string      `json:"vq"`
	Measured     Measurement `json:"measured"`
	Breaches     []string    `json:"breaches"`
	CreditPct    float64     `json:"credit_pct"`
	CreditRappen int64       `json:"credit_rappen"`
	CreditCHF    float64     `json:"credit_chf"`
	Capped       bool        `json:"capped"`
}

// Accrue is pure: the credit of the ladder rungs a measurement breaches,
// capped at CapPct of the monthly charge. Without contacts nothing is owed.
func Accrue(c SLAContract, m Measurement) Accrual {
	out := Accrual{ContractID: c.ID, Customer: c.Customer, Tier: c.Tier, VQID: c.VQID, Measured: m, Breaches: []string{}}
	if m.Contacts > 0 {
		for _, st := range c.Ladder {
			switch {
			case st.Metric == "sl" && m.SLPct < st.Breach:
				out.Breaches = append(out.Breaches, fmt.Sprintf("SL %.1f %% < %.0f %%", m.SLPct, st.Breach))
				out.CreditPct += st.CreditPct
			case st.Metric == "abandon" && m.AbandonPct > st.Breach:
				out.Breaches = append(out.Breaches, fmt.Sprintf("abandon %.1f %% > %.0f %%", m.AbandonPct, st.Breach))
				out.CreditPct += st.CreditPct
			}
		}
	}
	if c.CapPct > 0 && out.CreditPct > c.CapPct {
		out.CreditPct, out.Capped = c.CapPct, true
	}
	out.CreditRappen = int64(math.Round(float64(c.MRCRappen) * out.CreditPct / 100))
	out.CreditCHF = float64(out.CreditRappen) / 100
	return out
}

// --- twin comparison -------------------------------------------------------

// TwinRequest asks for a fork at ForkAt run for Horizon.
type TwinRequest struct {
	ForkAt  time.Time
	Horizon time.Duration
	// Step is the sampling interval of the curves (default 1 min).
	Step time.Duration
	// VQs are the queues measured (default: every queue of the scenario).
	VQs       []string
	WhatIf    WhatIf
	Contracts []SLAContract
}

// TwinPoint is one sample of a curve; rates are cumulative since the fork.
type TwinPoint struct {
	T          time.Time `json:"t"`
	Min        int       `json:"min"`
	SLPct      float64   `json:"sl_pct"`
	AbandonPct float64   `json:"abandon_pct"`
	Waiting    int       `json:"waiting"`
}

// TwinKPI is the outcome of one future over the horizon.
type TwinKPI struct {
	// Arrivals are the scripted contacts of the horizon, the same in both
	// futures; Offered adds the callers who abandoned and dialled again.
	Arrivals   int       `json:"arrivals"`
	Offered    int       `json:"offered"`
	Answered   int       `json:"answered"`
	Abandoned  int       `json:"abandoned"`
	SLPct      float64   `json:"sl_pct"`
	AbandonPct float64   `json:"abandon_pct"`
	AHTSec     float64   `json:"aht_sec"`
	PenaltyCHF float64   `json:"penalty_chf"`
	Accruals   []Accrual `json:"accruals"`
}

// TwinSide is one future.
type TwinSide struct {
	Label  string      `json:"label"`
	WhatIf WhatIf      `json:"what_if"`
	Curve  []TwinPoint `json:"curve"`
	KPI    TwinKPI     `json:"kpi"`
}

// TwinDelta is what-if minus baseline (penalty: baseline minus what-if).
type TwinDelta struct {
	SLPp            float64 `json:"sl_pp"`
	AbandonPp       float64 `json:"abandon_pp"`
	AHTSec          float64 `json:"aht_sec"`
	AbandonedCalls  int     `json:"abandoned_calls"`
	PenaltySavedCHF float64 `json:"penalty_saved_chf"`
}

// TwinResult is the side-by-side comparison.
type TwinResult struct {
	Seed       uint64      `json:"seed"`
	Checkpoint *Checkpoint `json:"checkpoint"`
	HorizonMin int         `json:"horizon_min"`
	Baseline   TwinSide    `json:"baseline"`
	WhatIf     TwinSide    `json:"what_if"`
	Delta      TwinDelta   `json:"delta"`
}

// countersFor sums the realism counters of the given queues.
func (e *Engine) countersFor(vqs []string) queueCounters {
	e.mu.Lock()
	defer e.mu.Unlock()
	var sum queueCounters
	if e.real == nil {
		return sum
	}
	for _, vq := range vqs {
		if c := e.real.counters[vq]; c != nil {
			sum.Offered += c.Offered
			sum.Answered += c.Answered
			sum.AnsweredInSL += c.AnsweredInSL
			sum.Abandoned += c.Abandoned
			sum.WrapUps += c.WrapUps
			sum.TalkSec += c.TalkSec
		}
	}
	return sum
}

func (e *Engine) waitingIn(vqs []string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ix := range e.interactions {
		if ix.State == api.StateQueued && containsString(vqs, ix.VQID) {
			n++
		}
	}
	return n
}

func diffCounters(a, b queueCounters) queueCounters {
	return queueCounters{Offered: a.Offered - b.Offered, Answered: a.Answered - b.Answered,
		AnsweredInSL: a.AnsweredInSL - b.AnsweredInSL, Abandoned: a.Abandoned - b.Abandoned,
		WrapUps: a.WrapUps - b.WrapUps, TalkSec: a.TalkSec - b.TalkSec}
}

func rates(c queueCounters) (sl, abandon float64) {
	n := c.Answered + c.Abandoned
	if n == 0 {
		return 100, 0
	}
	return round2(100 * float64(c.AnsweredInSL) / float64(n)), round2(100 * float64(c.Abandoned) / float64(n))
}

// RunTwin forks the scenario at req.ForkAt into a baseline and the
// what-if, advances both through the same arrivals and compares them.
func (s *Scenario) RunTwin(req TwinRequest) (TwinResult, error) {
	if req.Horizon <= 0 || req.Horizon > 4*time.Hour {
		return TwinResult{}, fmt.Errorf("acd: horizon must be in (0, 4h]")
	}
	step := req.Step
	if step <= 0 {
		step = time.Minute
	}
	vqs := req.VQs
	if len(vqs) == 0 {
		for _, q := range s.Queues {
			vqs = append(vqs, q.ID)
		}
	}
	cp, err := s.Checkpoint(req.ForkAt)
	if err != nil {
		return TwinResult{}, err
	}
	res := TwinResult{Seed: s.Seed, Checkpoint: cp, HorizonMin: int(req.Horizon.Minutes())}
	base := WhatIf{Strategy: StrategyBaseline, VQID: req.WhatIf.VQID}
	var sides [2]TwinSide
	for i, w := range []WhatIf{base, req.WhatIf} {
		side, err := s.runSide(cp, w, req, vqs, step)
		if err != nil {
			return TwinResult{}, err
		}
		sides[i] = side
	}
	res.Baseline, res.WhatIf = sides[0], sides[1]
	res.Baseline.Label, res.WhatIf.Label = "Baseline", "What-if: "+string(req.WhatIf.Strategy)
	b, w := res.Baseline.KPI, res.WhatIf.KPI
	res.Delta = TwinDelta{
		SLPp: round2(w.SLPct - b.SLPct), AbandonPp: round2(w.AbandonPct - b.AbandonPct),
		AHTSec: round2(w.AHTSec - b.AHTSec), AbandonedCalls: w.Abandoned - b.Abandoned,
		PenaltySavedCHF: round2(b.PenaltyCHF - w.PenaltyCHF),
	}
	return res, nil
}

func (s *Scenario) runSide(cp *Checkpoint, w WhatIf, req TwinRequest, vqs []string, step time.Duration) (TwinSide, error) {
	p, err := cp.restore()
	if err != nil {
		return TwinSide{}, err
	}
	if err := applyWhatIf(p.e, w); err != nil {
		return TwinSide{}, err
	}
	start := p.e.countersFor(vqs)
	ai0 := p.ai
	perVQStart := map[string]queueCounters{}
	for _, ct := range req.Contracts {
		perVQStart[ct.VQID] = p.e.countersFor([]string{ct.VQID})
	}
	side := TwinSide{WhatIf: w}
	end := cp.At.Add(req.Horizon)
	for t := cp.At.Add(step); !t.After(end); t = t.Add(step) {
		p.advanceTo(t)
		c := diffCounters(p.e.countersFor(vqs), start)
		sl, ab := rates(c)
		side.Curve = append(side.Curve, TwinPoint{T: t, Min: int(t.Sub(cp.At).Minutes()), SLPct: sl, AbandonPct: ab, Waiting: p.e.waitingIn(vqs)})
	}
	p.advanceTo(end)
	c := diffCounters(p.e.countersFor(vqs), start)
	sl, ab := rates(c)
	arrivals := 0
	for _, a := range p.arrivals[ai0:p.ai] {
		if containsString(vqs, a.Req.VQID) {
			arrivals++
		}
	}
	k := TwinKPI{Arrivals: arrivals, Offered: c.Offered, Answered: c.Answered, Abandoned: c.Abandoned, SLPct: sl, AbandonPct: ab, Accruals: []Accrual{}}
	if c.WrapUps > 0 {
		k.AHTSec = round2(float64(c.TalkSec) / float64(c.WrapUps))
	}
	var rappen int64
	for _, ct := range req.Contracts {
		qc := diffCounters(p.e.countersFor([]string{ct.VQID}), perVQStart[ct.VQID])
		qsl, qab := rates(qc)
		a := Accrue(ct, Measurement{SLPct: qsl, AbandonPct: qab, Contacts: qc.Answered + qc.Abandoned})
		rappen += a.CreditRappen
		k.Accruals = append(k.Accruals, a)
	}
	k.PenaltyCHF = float64(rappen) / 100
	side.KPI = k
	return side, nil
}
