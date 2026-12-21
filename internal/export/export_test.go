package export_test

import (
	"bytes"
	"io"
	"math"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/export"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

func simulate(t *testing.T, name string) (*scenario.Scenario, *kpi.Aggregator) {
	t.Helper()
	sc, err := scenario.Load(filepath.Join("..", "..", "scenarios", name))
	if err != nil {
		t.Fatal(err)
	}
	agg := kpi.NewAggregator(sc.Location(), kpi.ThresholdsFor(sc))
	m := genesys.Mapper{NewID: func() string { return "id" }}
	if _, err := sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		agg.Add(env)
		return err
	})).Run(); err != nil {
		t.Fatal(err)
	}
	agg.Close()
	return sc, agg
}

// figures computes the key figures from table rows only, the way a SQL query
// does: sum the counters, then divide.
func figures(rows []export.Row, keep func(export.Row) bool) kpi.HotlineFigures {
	var s export.Row
	for _, r := range rows {
		if !keep(r) {
			continue
		}
		s.Offered += r.Offered
		s.Answered += r.Answered
		s.AnsweredInSL += r.AnsweredInSL
		s.Abandoned += r.Abandoned
		s.ShortAbandoned += r.ShortAbandoned
		s.FlowOut += r.FlowOut
		s.Transfers += r.Transfers
		s.Handled += r.Handled
		s.AnswerWait += r.AnswerWait
		s.Talk += r.Talk
		s.ACW += r.ACW
		s.Idle += r.Idle
		s.Interacting += r.Interacting
		s.Contacts += r.Contacts
		s.Repeats += r.Repeats
		s.AgentHandled += r.AgentHandled
		s.Resolved += r.Resolved
		s.Surveys += r.Surveys
		s.CSATSum += r.CSATSum
	}
	div := func(a, b int64) float64 {
		if b == 0 {
			return 0
		}
		return float64(a) / float64(b)
	}
	return kpi.HotlineFigures{
		Figures: kpi.Figures{
			Offered: int(s.Offered), Answered: int(s.Answered), Abandoned: int(s.Abandoned), Handled: int(s.Handled),
			Transfers: int(s.Transfers), Overflow: int(s.FlowOut),
			ServiceLevel: div(s.AnsweredInSL, s.Answered+s.Abandoned-s.ShortAbandoned),
			AbandonRate:  div(s.Abandoned, s.Answered+s.Abandoned),
			ASAMs:        div(s.AnswerWait, s.Answered),
			AHTMs:        div(s.Talk+s.ACW, s.Handled),
		},
		Occupancy: div(s.Interacting, s.Idle+s.Interacting),
		Contacts:  int(s.Contacts), FCR: div(s.Resolved, s.AgentHandled), RepeatShare: div(s.Repeats, s.Contacts),
		CSAT: div(s.CSATSum, s.Surveys), Surveys: int(s.Surveys),
	}
}

func compare(t *testing.T, what string, got, want kpi.HotlineFigures) {
	t.Helper()
	near := func(name string, a, b, tolerance float64) {
		if math.Abs(a-b) > tolerance {
			t.Errorf("%s: %s = %v, want %v", what, name, a, b)
		}
	}
	near("service level", got.ServiceLevel, want.ServiceLevel, 1e-12)
	near("abandon rate", got.AbandonRate, want.AbandonRate, 1e-12)
	near("ASA", got.ASAMs, want.ASAMs, 1e-3)
	near("AHT", got.AHTMs, want.AHTMs, 1e-3)
	near("occupancy", got.Occupancy, want.Occupancy, 1e-8)
	near("FCR", got.FCR, want.FCR, 1e-12)
	near("repeat share", got.RepeatShare, want.RepeatShare, 1e-12)
	near("CSAT", got.CSAT, want.CSAT, 1e-12)
	// The ratios are checked; what is left must be equal.
	for _, f := range []*kpi.HotlineFigures{&got, &want} {
		f.ServiceLevel, f.AbandonRate, f.ASAMs, f.AHTMs = 0, 0, 0, 0
		f.Occupancy, f.FCR, f.RepeatShare, f.CSAT = 0, 0, 0, 0
	}
	if got != want {
		t.Errorf("%s: counters %+v, want %+v", what, got, want)
	}
}

func TestParquetReproducesTheKPIs(t *testing.T) {
	for _, name := range []string{"normal-week.yaml", "outage.yaml"} {
		t.Run(name, func(t *testing.T) {
			sc, agg := simulate(t, name)
			var file bytes.Buffer
			if err := export.WriteParquet(&file, sc, agg); err != nil {
				t.Fatal(err)
			}
			r := parquet.NewGenericReader[export.Row](bytes.NewReader(file.Bytes()))
			defer func() { _ = r.Close() }()
			rows := make([]export.Row, r.NumRows())
			if n, err := r.Read(rows); n != len(rows) || (err != nil && err != io.EOF) { //nolint:errorlint // Read returns io.EOF as is
				t.Fatalf("read %d of %d rows: %v", n, len(rows), err)
			}

			want := agg.Summary()
			if want.Total.Offered < 1000 || want.Total.Surveys == 0 || want.Total.Occupancy == 0 || len(want.Queues) < 5 {
				t.Fatalf("the scenario is too small to prove anything: %+v", want.Total)
			}
			compare(t, "total", figures(rows, func(export.Row) bool { return true }), want.Total)
			for q, f := range want.Queues {
				compare(t, q, figures(rows, func(r export.Row) bool { return r.QueueID == q }), kpi.HotlineFigures{Figures: f})
			}
			for d, f := range want.Days {
				compare(t, d, figures(rows, func(r export.Row) bool { return r.Day == d }), f)
				for q, f := range want.ByDay[d] {
					compare(t, d+" "+q, figures(rows, func(r export.Row) bool { return r.Day == d && r.QueueID == q }), kpi.HotlineFigures{Figures: f})
				}
			}
		})
	}
}

func TestParquetIsReproducible(t *testing.T) {
	sc, agg := simulate(t, "outage.yaml")
	var a, b bytes.Buffer
	for _, w := range []*bytes.Buffer{&a, &b} {
		if err := export.WriteParquet(w, sc, agg); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("two exports of the same run differ")
	}
}
