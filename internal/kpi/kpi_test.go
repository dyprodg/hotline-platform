package kpi

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

func TestErlangCKnownValue(t *testing.T) {
	// A = 2 erlangs on 3 agents: P(wait) = 4/9.
	if got := ErlangC(2, 3); math.Abs(got-4.0/9) > 1e-12 {
		t.Fatalf("ErlangC(2,3) = %v, want 4/9", got)
	}
	if ErlangC(5, 5) != 1 || ErlangC(6, 5) != 1 {
		t.Fatal("overloaded systems always wait")
	}
}

func TestRequiredAgentsIsMinimal(t *testing.T) {
	aht, th := 300*time.Second, 20*time.Second
	n := RequiredAgents(240, aht, 0.8, th) // 20 erlangs
	if ErlangServiceLevel(20, n, aht, th) < 0.8 {
		t.Fatalf("%d agents do not reach the target", n)
	}
	if ErlangServiceLevel(20, n-1, aht, th) >= 0.8 {
		t.Fatalf("%d agents is not the minimum", n)
	}
}

// simulate runs a scenario end to end the way a consumer sees it: domain
// event, Genesys envelope, JSON on the wire, decoded again.
func simulate(t *testing.T, name string) (*Aggregator, *scenario.Scenario) {
	t.Helper()
	sc, err := scenario.Load(filepath.Join("..", "..", "scenarios", name))
	if err != nil {
		t.Fatal(err)
	}
	th := Thresholds{}
	for _, q := range sc.Queues {
		th[q.ID] = q.ServiceLevel.Threshold.D()
	}
	agg := NewAggregator(sc.Location(), th)
	r := sim.NewRandom(1)
	m := genesys.Mapper{OrgID: sc.OrgID, Integration: "test", Account: "000000000000", Region: "eu-central-2",
		DivisionID: "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20", NewID: r.UUID}
	_, err = sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		var back genesys.Envelope
		if err := json.Unmarshal(raw, &back); err != nil {
			return err
		}
		agg.Add(back)
		return nil
	})).Run()
	if err != nil {
		t.Fatal(err)
	}
	agg.Close()
	return agg, sc
}

func between(t *testing.T, name string, got, lo, hi float64) {
	t.Helper()
	if got < lo || got > hi {
		t.Errorf("%s = %.3f, want between %.2f and %.2f", name, got, lo, hi)
	} else {
		t.Logf("%s = %.3f", name, got)
	}
}

// TestNormalWeekIsPlausible keeps the simulator honest: if a change makes
// the numbers drift out of what a real hotline would show, this fails.
func TestNormalWeekIsPlausible(t *testing.T) {
	agg, _ := simulate(t, "normal-week.yaml")
	tot := agg.Totals(nil)
	between(t, "service level", tot.ServiceLevel(), 0.65, 0.92)
	between(t, "abandon rate", tot.AbandonRate(), 0.02, 0.10)
	between(t, "ASA seconds", tot.ASA().Seconds(), 5, 60)
	between(t, "AHT seconds", tot.AHT().Seconds(), 240, 480)
	between(t, "occupancy", agg.AgentTotals(nil).Occupancy(), 0.55, 0.92)

	var resolved, handled, repeats, all int
	for _, o := range agg.Outcomes {
		all++
		if o.Repeat {
			repeats++
		}
		if !o.Abandoned && !o.SelfService {
			handled++
			if o.Resolved {
				resolved++
			}
		}
	}
	between(t, "first contact resolution", float64(resolved)/float64(handled), 0.65, 0.88)
	between(t, "repeat share", float64(repeats)/float64(all), 0.05, 0.25)
}

// TestPlantedPatternsAreVisible checks that the stories the dashboards are
// meant to tell actually show up in the data.
func TestPlantedPatternsAreVisible(t *testing.T) {
	agg, _ := simulate(t, "normal-week.yaml")
	early := func(day time.Weekday) func(Key) bool {
		return func(k Key) bool { return k.Start.Weekday() == day && k.Start.Hour() == 7 }
	}
	mon, tue := agg.Totals(early(time.Monday)).ServiceLevel(), agg.Totals(early(time.Tuesday)).ServiceLevel()
	if mon > tue-0.08 {
		t.Errorf("Monday 07:00-08:00 service level %.2f should be clearly below Tuesday %.2f (late shift start)", mon, tue)
	}

	fcr := map[string][2]int{}
	for _, o := range agg.Outcomes {
		if o.Abandoned || o.SelfService {
			continue
		}
		v := fcr[o.Intent]
		v[1]++
		if o.Resolved {
			v[0]++
		}
		fcr[o.Intent] = v
	}
	rate := func(k string) float64 { return float64(fcr[k][0]) / float64(fcr[k][1]) }
	if rate("billing") > rate("moving")-0.1 {
		t.Errorf("billing resolution %.2f should be clearly below moving %.2f", rate("billing"), rate("moving"))
	}
	if tr := agg.Totals(func(k Key) bool { return k.Queue == "q-billing" }).Transfers; tr < 20 {
		t.Errorf("only %d transfers out of billing; the IVR misroute pattern is too weak", tr)
	}
}

// TestOutageDrainsTheWholeHotline: outage calls have priority, so during
// the incident the other queues suffer, compared with an ordinary Monday.
func TestOutageDrainsTheWholeHotline(t *testing.T) {
	outage, sc := simulate(t, "outage.yaml")
	normal, _ := simulate(t, "normal-week.yaml")
	from := sc.IncidentStart(0)
	to := from.Add(sc.Incidents[0].Duration.D())
	window := func(k Key) bool { return !k.Start.Before(from) && k.Start.Before(to) }
	during, usual := outage.Totals(window).ServiceLevel(), normal.Totals(window).ServiceLevel()
	if during > usual-0.1 {
		t.Errorf("service level during the outage %.2f should be well below an ordinary Monday %.2f", during, usual)
	}
	offered, base := outage.Totals(window).Offered, normal.Totals(window).Offered
	if float64(offered) < 1.4*float64(base) {
		t.Errorf("offered %d during the outage vs %d normally; want a clear spike", offered, base)
	}
}
