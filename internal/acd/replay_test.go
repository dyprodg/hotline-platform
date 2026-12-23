package acd

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

var twinStart = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// fiberCutScenario: a Zürich morning, the fiber queue triples at 09:42.
func fiberCutScenario(seed uint64) *Scenario {
	s := &Scenario{
		Seed: seed, Start: twinStart, AlertDelay: 3 * time.Second, DefaultACWSec: 30, DefaultAHTSec: 270,
		Realism: DefaultRealism(),
		Queues: []QueueSpec{
			{QueueConfig: api.QueueConfig{ID: "VQ_FIBER_TECH_DE", Name: "Fiber DE", Method: api.MethodRingRouting, SLTargetPct: 80, SLTargetSec: 20, ACWSec: 30},
				RequiredSkills: []string{"fiber", "de"}, RingRules: DefaultRingRules(), AHTSec: 300},
			{QueueConfig: api.QueueConfig{ID: "VQ_MOBILE_BILL_DE", Name: "Billing DE", Method: api.MethodRingRouting, SLTargetPct: 80, SLTargetSec: 20, ACWSec: 30},
				RequiredSkills: []string{"billing", "de"}, RingRules: DefaultRingRules(), AHTSec: 240},
		},
	}
	for i := 1; i <= 4; i++ {
		s.Agents = append(s.Agents, ScenarioAgent{Site: "site_zh", Agent: api.Agent{ID: fmt.Sprintf("a-f%02d", i), Name: fmt.Sprintf("Fiber %d", i),
			Kind: api.AgentKindHuman, Presence: api.PresenceOnQueue, Skills: map[string]int{"fiber": 2 + i%3, "de": 5}, Queues: []string{"VQ_FIBER_TECH_DE"}}})
		s.Agents = append(s.Agents, ScenarioAgent{Site: "site_be", Agent: api.Agent{ID: fmt.Sprintf("a-b%02d", i), Name: fmt.Sprintf("Billing %d", i),
			Kind: api.AgentKindHuman, Presence: api.PresenceOnQueue, Skills: map[string]int{"billing": 4, "de": 5}, Queues: []string{"VQ_MOBILE_BILL_DE"}}})
	}
	r := rand.New(rand.NewPCG(seed, 7))
	cut := twinStart.Add(42 * time.Minute)
	end := twinStart.Add(2 * time.Hour)
	add := func(vq string, perHour float64, from, to time.Time) {
		for _, at := range PoissonTimes(r, perHour, from, to) {
			seg := "consumer"
			if r.IntN(5) == 0 {
				seg = "business"
			}
			s.Arrivals = append(s.Arrivals, TimedRequest{At: at, Req: EnqueueRequest{VQID: vq, Channel: api.ChannelVoice, Language: "de",
				CustomerID: fmt.Sprintf("C-%04d", r.IntN(9999)), Attributes: map[string]string{"segment": seg}}})
		}
	}
	add("VQ_FIBER_TECH_DE", 30, twinStart, cut)
	add("VQ_FIBER_TECH_DE", 90, cut, end)
	add("VQ_MOBILE_BILL_DE", 25, twinStart, end)
	return s
}

var fiberContracts = []SLAContract{{
	ID: "SLA-T1", Customer: "Synthetic Logistics AG", Tier: "Enterprise 24x7", VQID: "VQ_FIBER_TECH_DE", MRCRappen: 1_500_000,
	Ladder: []CreditStep{{Metric: "sl", Breach: 80, CreditPct: 5}, {Metric: "sl", Breach: 60, CreditPct: 10}, {Metric: "abandon", Breach: 8, CreditPct: 5}},
	CapPct: 25,
}}

func TestReplayForkDeterministic(t *testing.T) {
	s := fiberCutScenario(42)
	at := twinStart.Add(45 * time.Minute)
	cp1, err := s.Checkpoint(at)
	if err != nil {
		t.Fatal(err)
	}
	cp2, _ := s.Checkpoint(at)
	if cp1.Fingerprint != cp2.Fingerprint || cp1.Seq != cp2.Seq || cp1.Seq == 0 {
		t.Fatalf("checkpoints differ: %+v vs %+v", cp1, cp2)
	}

	// Two forks without a decision run bit-identically, also concurrently.
	var wg sync.WaitGroup
	fps := make([]string, 4)
	for i := range fps {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e, err := Fork(cp1, WhatIf{Strategy: StrategyBaseline})
			if err != nil {
				t.Error(err)
				return
			}
			e.AdvanceTo(at.Add(10 * time.Minute))
			fps[i] = e.Fingerprint()
		}(i)
	}
	wg.Wait()
	for _, fp := range fps[1:] {
		if fp != fps[0] {
			t.Fatalf("baseline forks diverged: %v", fps)
		}
	}

	// A decision makes the fork diverge; the checkpoint itself is unchanged.
	e, err := Fork(cp1, WhatIf{Strategy: StrategyAddAgents, VQID: "VQ_FIBER_TECH_DE", Agents: 5})
	if err != nil {
		t.Fatal(err)
	}
	e.AdvanceTo(at.Add(10 * time.Minute))
	if e.Fingerprint() == fps[0] {
		t.Fatal("what-if fork did not diverge")
	}
	if cp3, _ := s.Checkpoint(at); cp3.Fingerprint != cp1.Fingerprint {
		t.Fatal("forking changed the scenario")
	}

	// The full comparison is deterministic for the seed.
	req := TwinRequest{ForkAt: at, Horizon: 30 * time.Minute, WhatIf: WhatIf{Strategy: StrategyRingExpand, VQID: "VQ_FIBER_TECH_DE"}, Contracts: fiberContracts}
	r1, err := s.RunTwin(req)
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := fiberCutScenario(42).RunTwin(req)
	if !reflect.DeepEqual(r1.Baseline, r2.Baseline) || !reflect.DeepEqual(r1.WhatIf, r2.WhatIf) || r1.Delta != r2.Delta {
		t.Fatal("twin run is not deterministic")
	}
	if len(r1.Baseline.Curve) != 30 || r1.Baseline.Curve[29].Min != 30 {
		t.Fatalf("curve has %d points", len(r1.Baseline.Curve))
	}
	// Same arrivals in both futures.
	if r1.Baseline.KPI.Arrivals == 0 || r1.Baseline.KPI.Arrivals != r1.WhatIf.KPI.Arrivals {
		t.Fatalf("arrivals differ: %d vs %d", r1.Baseline.KPI.Arrivals, r1.WhatIf.KPI.Arrivals)
	}
	if _, err := s.Checkpoint(twinStart.Add(-time.Minute)); err == nil {
		t.Fatal("checkpoint before start accepted")
	}
	if _, err := Fork(cp1, WhatIf{Strategy: "teleport"}); err == nil {
		t.Fatal("unknown strategy accepted")
	}
}

func TestTwinComparisonComputesCHFSaved(t *testing.T) {
	s := fiberCutScenario(7)
	res, err := s.RunTwin(TwinRequest{
		ForkAt: twinStart.Add(42 * time.Minute), Horizon: 45 * time.Minute,
		VQs:       []string{"VQ_FIBER_TECH_DE"},
		WhatIf:    WhatIf{Strategy: StrategyAddAgents, VQID: "VQ_FIBER_TECH_DE", Agents: 5},
		Contracts: fiberContracts,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, w := res.Baseline.KPI, res.WhatIf.KPI
	if b.Arrivals == 0 || b.Arrivals != w.Arrivals {
		t.Fatalf("arrivals %d vs %d", b.Arrivals, w.Arrivals)
	}
	if b.SLPct >= 80 {
		t.Fatalf("baseline not in breach: SL %.1f", b.SLPct)
	}
	if res.Delta.SLPp <= 0 || res.Delta.AbandonedCalls >= 0 {
		t.Fatalf("five agents did not help: %+v", res.Delta)
	}
	if b.PenaltyCHF <= 0 || res.Delta.PenaltySavedCHF <= 0 {
		t.Fatalf("no CHF saved: baseline %.2f what-if %.2f", b.PenaltyCHF, w.PenaltyCHF)
	}
	// The saving is exactly the accrual difference of the contract ladder.
	want := Accrue(fiberContracts[0], b.Accruals[0].Measured).CreditCHF - Accrue(fiberContracts[0], w.Accruals[0].Measured).CreditCHF
	if diff := res.Delta.PenaltySavedCHF - want; diff > 0.001 || diff < -0.001 {
		t.Fatalf("saved %.2f, ladder says %.2f", res.Delta.PenaltySavedCHF, want)
	}

	// Overflow from billing also helps, the ring tweak at least does no harm to the arrivals.
	ov, err := s.RunTwin(TwinRequest{ForkAt: twinStart.Add(42 * time.Minute), Horizon: 45 * time.Minute, VQs: []string{"VQ_FIBER_TECH_DE"},
		WhatIf: WhatIf{Strategy: StrategyOverflow, VQID: "VQ_FIBER_TECH_DE", DonorVQ: "VQ_MOBILE_BILL_DE"}, Contracts: fiberContracts})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Delta.SLPp <= 0 {
		t.Fatalf("overflow did not help: %+v", ov.Delta)
	}
}

func TestAccrueLadderAndCap(t *testing.T) {
	c := fiberContracts[0]
	a := Accrue(c, Measurement{SLPct: 55, AbandonPct: 12, Contacts: 10})
	// 5 + 10 + 5 = 20 % of CHF 15'000.
	if a.CreditPct != 20 || a.CreditRappen != 300_000 || a.CreditCHF != 3000 || len(a.Breaches) != 3 || a.Capped {
		t.Fatalf("accrual %+v", a)
	}
	c.CapPct = 12
	if a := Accrue(c, Measurement{SLPct: 55, AbandonPct: 12, Contacts: 10}); !a.Capped || a.CreditRappen != 180_000 {
		t.Fatalf("cap not applied: %+v", a)
	}
	if a := Accrue(c, Measurement{SLPct: 0, Contacts: 0}); a.CreditRappen != 0 {
		t.Fatalf("credit without contacts: %+v", a)
	}
}
