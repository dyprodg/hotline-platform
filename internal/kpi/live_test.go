package kpi

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

// TestLiveMatchesBatch feeds one simulated day into the live tracker and
// the batch aggregator and checks that both agree, and that the live view
// is consistent at every hour of the day.
func TestLiveMatchesBatch(t *testing.T) {
	sc, err := scenario.Load(filepath.Join("..", "..", "scenarios", "outage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	th := ThresholdsFor(sc)
	live := NewLive(sc.Location(), th)
	batch := NewAggregator(sc.Location(), th)
	r := sim.NewRandom(1)
	m := genesys.Mapper{OrgID: sc.OrgID, Integration: "test", Account: "000000000000", Region: "eu-central-2",
		DivisionID: "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20", NewID: r.UUID}

	day := sc.StartTime()
	dayEnd := day.AddDate(0, 0, 1)
	compared := false
	compareDay := func(s LiveSnapshot) {
		compared = true
		want := batch.Totals(func(k Key) bool { return !k.Start.Before(day) && k.Start.Before(dayEnd) })
		if s.Today != want || want.Offered == 0 {
			t.Errorf("live today %+v\nbatch      %+v", s.Today, want)
		}
	}
	nextCheck := sc.StartTime().Add(8 * time.Hour)
	var checks, sawWaiting int
	_, err = sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(env)
		var back genesys.Envelope
		if err := json.Unmarshal(raw, &back); err != nil {
			return err
		}
		if e.Time.After(nextCheck) && e.Time.Before(sc.StartTime().Add(19*time.Hour)) {
			s := live.Snapshot()
			checks++
			nextCheck = nextCheck.Add(time.Hour)
			a := s.Agents
			if a.LoggedIn == 0 {
				t.Errorf("%s: no agent logged in during opening hours", s.AsOf)
			}
			if a.Idle+a.Interacting+a.OffQueue+a.Break+a.Meal != a.LoggedIn {
				t.Errorf("%s: agent states %+v do not add up", s.AsOf, a)
			}
			for _, q := range s.Queues {
				if q.Waiting < 0 || q.Today.Answered > q.Today.Offered+q.Today.FlowOut {
					t.Errorf("%s: queue %s inconsistent: %+v", s.AsOf, q.ID, q)
				}
				if q.Waiting > 0 {
					sawWaiting++
					if q.LongestWait <= 0 {
						t.Errorf("%s: queue %s has %d waiting but no wait time", s.AsOf, q.ID, q.Waiting)
					}
				}
			}
			if s.Agents.OccupancyToday <= 0 || s.Agents.OccupancyToday > 1 {
				t.Errorf("%s: occupancy %v out of range", s.AsOf, s.Agents.OccupancyToday)
			}
		}
		if !compared && !e.Time.Before(dayEnd) {
			compareDay(live.Snapshot())
		}
		live.Add(back)
		batch.Add(back)
		return nil
	})).Run()
	if err != nil {
		t.Fatal(err)
	}
	if checks < 10 {
		t.Fatalf("only %d hourly checks ran", checks)
	}
	if sawWaiting == 0 {
		t.Error("an outage day never had anyone waiting")
	}

	s := live.Snapshot()
	for _, q := range s.Queues {
		if q.Waiting != 0 {
			t.Errorf("queue %s still has %d waiting after the day closed", q.ID, q.Waiting)
		}
	}
	if !compared {
		compareDay(s)
	}
	if s.Events == 0 || s.Outcomes.Contacts == 0 {
		t.Errorf("empty snapshot: %+v", s)
	}
}
