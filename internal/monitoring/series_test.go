package monitoring

import (
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// played is one simulated run: every event in the Genesys format with its time.
type played struct {
	sc     *scenario.Scenario
	events []genesys.Envelope
	times  []time.Time
}

func play(t *testing.T, path string) played {
	t.Helper()
	sc, err := scenario.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := played{sc: sc}
	ids := sim.NewRandom(sc.Seed)
	m := genesys.Mapper{NewID: ids.UUID}
	if _, err := sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		p.events, p.times = append(p.events, env), append(p.times, e.Time)
		return err
	})).Run(); err != nil {
		t.Fatal(err)
	}
	return p
}

// world is what the services outside the KPI service would report at one
// moment. Incidents change it.
type world struct {
	// stalled stops the flow of events: nothing new reaches the KPI service.
	stalled bool
	// invalidShare of the events that reach the gateway break the contract.
	invalidShare float64
	// down and missing are scrape targets that fail or are gone.
	down, missing map[string]bool
	// Requests per minute to the wallboard API, by status class.
	requests5xx, requestsOK float64
	// Login attempts per minute refused by the rate limit.
	rateLimited float64
	// backlog is the number of raw events the gateway has not processed.
	backlog float64
}

var jobs = []string{"simulator", "event-gateway", "kpi-service", "wallboard-api"}

// recorder samples metrics once per step, the way Prometheus scrapes them.
type recorder struct {
	series map[string][]float64 // promtool series notation -> values, NaN where absent
	steps  int
}

func (r *recorder) set(key string, v float64) {
	s := r.series[key]
	for len(s) < r.steps {
		s = append(s, math.NaN())
	}
	r.series[key] = append(s, v)
}

func (r *recorder) gather(t *testing.T, reg *prometheus.Registry) {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			var v float64
			switch f.GetType() {
			case dto.MetricType_COUNTER:
				v = m.GetCounter().GetValue()
			case dto.MetricType_GAUGE:
				v = m.GetGauge().GetValue()
			default:
				continue
			}
			r.set(seriesKey(f.GetName(), m.GetLabel()), v)
		}
	}
}

func seriesKey(name string, labels []*dto.LabelPair) string {
	if len(labels) == 0 {
		return name
	}
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		parts = append(parts, fmt.Sprintf("%s=%q", l.GetName(), l.GetValue()))
	}
	sort.Strings(parts)
	return name + "{" + strings.Join(parts, ",") + "}"
}

// record plays p and samples it once per step from from for length. Events
// before from are consumed without samples, so the figures carry the day so
// far. At each step, incident may change the world before it is sampled.
func record(t *testing.T, p played, from time.Time, length, step time.Duration, incident func(at time.Time, w *world)) *recorder {
	t.Helper()
	live := kpi.NewLive(p.sc.Location(), kpi.ThresholdsFor(p.sc))
	reg := prometheus.NewRegistry()
	reg.MustRegister(kpiservice.NewCollector(live))
	r := &recorder{series: map[string][]float64{}}
	var valid, invalid, ok, failed, limited float64
	next := 0
	for next < len(p.events) && p.times[next].Before(from) {
		live.Add(p.events[next])
		next++
		valid++
	}
	for at := from; !at.After(from.Add(length)); at = at.Add(step) {
		w := world{down: map[string]bool{}, missing: map[string]bool{}, requestsOK: 30}
		if incident != nil {
			incident(at, &w)
		}
		for !w.stalled && next < len(p.events) && !p.times[next].After(at) {
			live.Add(p.events[next])
			next++
			// The gateway counts every raw event; a share breaks the contract.
			if w.invalidShare > 0 && float64(next%100) < w.invalidShare*100 {
				invalid++
			} else {
				valid++
			}
		}
		minutes := step.Minutes()
		ok += w.requestsOK * minutes
		failed += w.requests5xx * minutes
		limited += w.rateLimited * minutes

		r.gather(t, reg)
		for _, job := range jobs {
			if w.missing[job] {
				continue
			}
			up := 1.0
			if w.down[job] {
				up = 0
			}
			r.set(fmt.Sprintf(`up{job=%q}`, job), up)
		}
		r.set(`hotline_gateway_events_total{result="valid"}`, valid)
		r.set(`hotline_gateway_events_total{result="invalid"}`, invalid)
		r.set(`hotline_wallboard_http_responses_total{code="2xx"}`, ok)
		r.set(`hotline_wallboard_http_responses_total{code="5xx"}`, failed)
		r.set(`hotline_wallboard_logins_total{result="rate_limited"}`, limited)
		r.set(`hotline_gateway_pending_events`, w.backlog)
		r.set(`hotline_kpi_pending_events`, 0)
		r.steps++
	}
	return r
}

// values writes a series in promtool's notation, folding runs with a
// constant step into "a+bxn" and gaps into "_xn".
func values(vs []float64, steps int) string {
	for len(vs) < steps {
		vs = append(vs, math.NaN())
	}
	var out []string
	num := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
	for i := 0; i < len(vs); {
		if math.IsNaN(vs[i]) {
			j := i
			for j+1 < len(vs) && math.IsNaN(vs[j+1]) {
				j++
			}
			out = append(out, fmt.Sprintf("_x%d", j-i+1))
			i = j + 1
			continue
		}
		j := i
		if i+1 < len(vs) && !math.IsNaN(vs[i+1]) {
			d := vs[i+1] - vs[i]
			for j+1 < len(vs) && !math.IsNaN(vs[j+1]) && vs[j+1]-vs[j] == d {
				j++
			}
			if j > i {
				sign := "+"
				if d < 0 {
					sign = ""
				}
				out = append(out, fmt.Sprintf("%s%s%sx%d", num(vs[i]), sign, num(d), j-i))
				i = j + 1
				continue
			}
		}
		out = append(out, num(vs[i]))
		i++
	}
	return strings.Join(out, " ")
}

func TestValuesNotation(t *testing.T) {
	nan := math.NaN()
	for _, tc := range []struct {
		in   []float64
		want string
	}{
		{[]float64{1, 1, 1, 1}, "1+0x3"},
		{[]float64{0, 2, 4, 5}, "0+2x2 5"},
		{[]float64{nan, nan, 3}, "_x2 3"},
		{[]float64{5, 4, 3}, "5-1x2"},
		{[]float64{0.25}, "0.25"},
	} {
		if got := values(tc.in, len(tc.in)); got != tc.want {
			t.Errorf("values(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := values([]float64{1}, 3); got != "1 _x2" {
		t.Errorf("padding: %q", got)
	}
}

// keys lists the recorded series in a stable order.
func (r *recorder) keys() []string {
	k := make([]string, 0, len(r.series))
	for key := range r.series {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}
