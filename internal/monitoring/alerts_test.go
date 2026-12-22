// Package monitoring tests the alert rules in deploy/monitoring/alerts.yaml.
//
// The simulator plays real scenarios into the KPI service's own metrics
// collector, once per simulated minute, the way Prometheus would scrape it.
// Incidents are planted on top: a stall of the event stream, broken events,
// a failing or vanished pod, 5xx answers, a password-guessing client. promtool
// then evaluates the rules over the recorded series and checks that
//
//   - the normal week raises no alert at all,
//   - nothing fires before an incident starts, and
//   - exactly the expected alerts fire within the stated detection time.
//
// promtool comes from the pinned Prometheus module (see .github/workflows/ci.yml):
//
//	go install github.com/prometheus/prometheus/cmd/promtool@v0.317.0
//	go test ./internal/monitoring/ -args -promtool "$(go env GOPATH)/bin/promtool"
//
// Without promtool the evaluation is skipped, unless REQUIRE_PROMTOOL is set.
package monitoring

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"gopkg.in/yaml.v3"

	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/app/gateway"
	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/app/simulator"
	"github.com/dyprodg/hotline-platform/internal/app/wallboard"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

const (
	rulesPath      = "../../deploy/monitoring/alerts.yaml"
	chartRulesPath = "../../deploy/helm/hotline-platform/files/alerts.yaml"
	runbookPath    = "../../docs/monitoring.md"
	scenarios      = "../../scenarios/"
)

var promtoolPath = flag.String("promtool", "", "promtool binary (default: $PROMTOOL, then PATH)")

type ruleFile struct {
	Groups []struct {
		Name     string `yaml:"name"`
		Interval string `yaml:"interval"`
		Rules    []rule `yaml:"rules"`
	} `yaml:"groups"`
}

type rule struct {
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	For         string            `yaml:"for"`
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations"`
}

func loadRules(t *testing.T) []rule {
	t.Helper()
	b, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	var f ruleFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		t.Fatal(err)
	}
	var out []rule
	for _, g := range f.Groups {
		out = append(out, g.Rules...)
	}
	return out
}

func TestRulesAreComplete(t *testing.T) {
	rules := loadRules(t)
	runbook, err := os.ReadFile(runbookPath)
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, in := range incidents() {
		for _, a := range in.want {
			covered[a] = true
		}
	}
	for _, r := range rules {
		if !strings.HasPrefix(r.Alert, "Hotline") || r.Expr == "" || r.For == "" {
			t.Errorf("%q: needs a Hotline name, an expression and a for duration", r.Alert)
		}
		if s := r.Labels["severity"]; s != "critical" && s != "warning" {
			t.Errorf("%s: severity %q", r.Alert, s)
		}
		if r.Annotations["summary"] == "" || r.Annotations["description"] == "" {
			t.Errorf("%s: summary and description are required", r.Alert)
		}
		anchor := strings.ToLower(r.Alert)
		if !strings.HasSuffix(r.Annotations["runbook_url"], "docs/monitoring.md#"+anchor) {
			t.Errorf("%s: runbook_url %q", r.Alert, r.Annotations["runbook_url"])
		}
		if !bytes.Contains(runbook, []byte("\n### "+r.Alert+"\n")) {
			t.Errorf("%s: no section in docs/monitoring.md", r.Alert)
		}
		if !covered[r.Alert] {
			t.Errorf("%s: no planted incident raises it", r.Alert)
		}
	}
}

// TestChartShipsTheSameRules keeps the chart's copy in step: Helm cannot
// read files outside the chart.
func TestChartShipsTheSameRules(t *testing.T) {
	want, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(chartRulesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from %s: cp %s %s", chartRulesPath, rulesPath,
			strings.TrimPrefix(rulesPath, "../../"), strings.TrimPrefix(chartRulesPath, "../../"))
	}
}

// TestRulesUseRealMetrics fails when a rule names a metric that no service
// exports, for example after a rename.
func TestRulesUseRealMetrics(t *testing.T) {
	known := exportedMetrics(t)
	name := regexp.MustCompile(`\bhotline_[a-z_]+\b`)
	for _, r := range loadRules(t) {
		for _, m := range name.FindAllString(r.Expr, -1) {
			if !known[m] {
				t.Errorf("%s uses %s, which no service exports", r.Alert, m)
			}
		}
	}
}

// exportedMetrics builds every service the way main does and gathers the
// names of what it exports.
func exportedMetrics(t *testing.T) map[string]bool {
	t.Helper()
	reg := prometheus.NewRegistry()
	ready := platform.NewReady("test")
	if _, err := gateway.New(gateway.Config{}, quiet, nil, reg, ready); err != nil {
		t.Fatal(err)
	}
	simulator.New(simulator.Config{}, quiet, nil, reg, ready)
	if _, err := kpiservice.New(kpiservice.Config{Scenario: scenarios + "normal-week.yaml", GRPCAddr: "127.0.0.1:0"}, quiet, nil, reg, ready); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hash, err := wallboard.HashPassword("x")
	if err != nil {
		t.Fatal(err)
	}
	cfg := wallboard.AuthConfig{
		UsersFile: filepath.Join(dir, "users"), SessionKeyFile: filepath.Join(dir, "key"),
		SessionTTL: time.Hour, LoginBurst: 1, LoginEvery: time.Second,
	}
	for file, body := range map[string]string{cfg.UsersFile: "u:" + hash, cfg.SessionKeyFile: strings.Repeat("k", 32)} {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := wallboard.New(wallboard.Config{Auth: cfg}, quiet, reg, ready); err != nil {
		t.Fatal(err)
	}
	if _, err := crm.New(crm.Config{}, quiet, reg, ready); err != nil {
		t.Fatal(err)
	}

	// The KPI figures exist once events have arrived.
	p := play(t, scenarios+"outage.yaml")
	live := kpi.NewLive(p.sc.Location(), kpi.ThresholdsFor(p.sc))
	for _, e := range p.events[:len(p.events)/2] {
		live.Add(e)
	}
	kpiReg := prometheus.NewRegistry()
	kpiReg.MustRegister(kpiservice.NewCollector(live))

	known := map[string]bool{}
	for _, g := range []*prometheus.Registry{reg, kpiReg} {
		families, err := g.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range families {
			known[f.GetName()] = true
			// A histogram is scraped as these series.
			if f.GetType() == dto.MetricType_HISTOGRAM {
				for _, s := range []string{"_bucket", "_count", "_sum"} {
					known[f.GetName()+s] = true
				}
			}
		}
	}
	return known
}

// incident is one recorded stretch of time and what the rules must make of it.
type incident struct {
	name     string
	scenario string
	from     time.Duration // after the scenario start
	length   time.Duration
	at       time.Duration // incident start, after from; 0: no incident
	within   time.Duration // detection time
	want     []string      // alerts that fire by at+within, and no others
	plant    func(w *world)
}

func incidents() []incident {
	wednesday := 2*24*time.Hour + 8*time.Hour // Wednesday 08:00
	synthetic := func(name string, within time.Duration, want string, plant func(w *world)) incident {
		return incident{name: name, scenario: "normal-week", from: wednesday, length: 3 * time.Hour,
			at: 2 * time.Hour, within: within, want: []string{want}, plant: plant}
	}
	return []incident{
		{name: "normal week", scenario: "normal-week", length: 7 * 24 * time.Hour},
		{
			// Planted in the scenario: a grid outage on Monday at 10:15.
			name: "grid outage", scenario: "outage", length: 24 * time.Hour,
			at: 10*time.Hour + 15*time.Minute, within: 30 * time.Minute, want: []string{"HotlineOutageCallSurge"},
		},
		{
			// Planted in the scenario: the annual bills, Monday of week two at 07:00.
			name: "billing run", scenario: "billing-run", from: 7*24*time.Hour - time.Hour, length: 12 * time.Hour,
			at: 8 * time.Hour, within: 90 * time.Minute, want: []string{"HotlineHighAbandonRate", "HotlineServiceLevelBreach"},
		},
		{
			name: "simulator stalls", scenario: "normal-week", from: 24 * time.Hour, length: 12 * time.Hour,
			at: 10 * time.Hour, within: 25 * time.Minute, want: []string{"HotlineNoEventsIngested"},
			plant: func(w *world) { w.stalled = true },
		},
		synthetic("broken events", 15*time.Minute, "HotlineDeadLetters", func(w *world) { w.invalidShare = 0.1 }),
		synthetic("gateway backlog", 12*time.Minute, "HotlineEventBacklog", func(w *world) { w.backlog = 5000 }),
		synthetic("kpi-service down", 4*time.Minute, "HotlineTargetDown", func(w *world) { w.down["kpi-service"] = true }),
		synthetic("wallboard-api gone", 9*time.Minute, "HotlineTargetMissing", func(w *world) { w.missing["wallboard-api"] = true }),
		synthetic("wallboard 5xx", 10*time.Minute, "HotlineWallboardErrors", func(w *world) { w.requests5xx = 10 }),
		synthetic("password guessing", 5*time.Minute, "HotlineLoginRateLimited", func(w *world) { w.rateLimited = 10 }),

		// crm-service. It is optional: where it is switched off (the demo
		// server, crmService.enabled: false) nothing may fire.
		{
			name: "crm-service off", scenario: "normal-week", from: wednesday, length: 3 * time.Hour,
			plant: func(w *world) { w.missing["crm-service"] = true },
		},
		synthetic("crm-service down", 4*time.Minute, "HotlineTargetDown", func(w *world) { w.down["crm-service"] = true }),
		synthetic("crm 5xx", 10*time.Minute, "HotlineCRMErrors", func(w *world) { w.crm5xx = 10 }),
		synthetic("mcp token probing", 5*time.Minute, "HotlineMCPAuthFailures", func(w *world) { w.mcpAuthFailures = 10 }),
		synthetic("mcp tool errors", 10*time.Minute, "HotlineMCPToolErrors", func(w *world) { w.mcpErrorShare = 0.3 }),
		synthetic("slow mcp tools", 10*time.Minute, "HotlineMCPSlowToolCalls", func(w *world) { w.mcpCallSeconds = 0.9 }),
		synthetic("level-2 backlog", 35*time.Minute, "HotlineL2QueueBacklog", func(w *world) { w.casesPending = 25 }),
		synthetic("audit chain broken", 3*time.Minute, "HotlineAuditChainBroken", func(w *world) { w.auditChainBroken = true }),
	}
}

func TestAlertsFireOnPlantedIncidents(t *testing.T) {
	tool := findPromtool(t)
	rules, err := filepath.Abs(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(tool, "check", "rules", rules).CombinedOutput(); err != nil {
		t.Fatalf("promtool check rules: %v\n%s", err, out)
	}

	plays := map[string]played{}
	var groups []map[string]any
	for _, in := range incidents() {
		p, ok := plays[in.scenario]
		if !ok {
			p = play(t, scenarios+in.scenario+".yaml")
			plays[in.scenario] = p
		}
		from := p.sc.StartTime().Add(in.from)
		start := from.Add(in.at)
		r := record(t, p, from, in.length, time.Minute, func(at time.Time, w *world) {
			if in.plant != nil && !at.Before(start) {
				in.plant(w)
			}
		})
		groups = append(groups, testGroup(in, r))
	}

	file := filepath.Join(t.TempDir(), "alerts.test.yaml")
	b, err := yaml.Marshal(map[string]any{"rule_files": []string{rules}, "evaluation_interval": "1m", "tests": groups})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(tool, "test", "rules", file).CombinedOutput()
	if err != nil {
		t.Fatalf("promtool test rules: %v\n%s", err, out)
	}
	t.Logf("%s", out)
	for _, in := range incidents() {
		if in.at == 0 {
			t.Logf("%-18s no alert in %v", in.name, in.length)
		} else {
			t.Logf("%-18s %v within %v", in.name, in.want, in.within)
		}
	}
}

// firedBy lists the alerts that fired at any time up to minute m.
func firedBy(m int) string {
	return fmt.Sprintf(`count by (alertname) (max_over_time(ALERTS{alertstate="firing"}[%dm]))`, m)
}

func testGroup(in incident, r *recorder) map[string]any {
	var series []map[string]string
	for _, k := range r.keys() {
		series = append(series, map[string]string{"series": k, "values": values(r.series[k], r.steps)})
	}
	end := int(in.length.Minutes())
	var checks []map[string]any
	if in.at == 0 {
		checks = append(checks, map[string]any{"expr": firedBy(end), "eval_time": fmt.Sprintf("%dm", end), "exp_samples": []any{}})
	} else {
		start, deadline := int(in.at.Minutes()), int((in.at + in.within).Minutes())
		want := slices.Clone(in.want)
		slices.Sort(want)
		var samples []map[string]any
		for _, a := range want {
			samples = append(samples, map[string]any{"labels": fmt.Sprintf(`{alertname=%q}`, a), "value": 1})
		}
		checks = append(checks,
			map[string]any{"expr": firedBy(start), "eval_time": fmt.Sprintf("%dm", start), "exp_samples": []any{}},
			map[string]any{"expr": firedBy(deadline), "eval_time": fmt.Sprintf("%dm", deadline), "exp_samples": samples},
		)
	}
	return map[string]any{"name": in.name, "interval": "1m", "input_series": series, "promql_expr_test": checks}
}

func findPromtool(t *testing.T) string {
	t.Helper()
	for _, p := range []string{*promtoolPath, os.Getenv("PROMTOOL")} {
		if p != "" {
			return p
		}
	}
	if p, err := exec.LookPath("promtool"); err == nil {
		return p
	}
	if os.Getenv("REQUIRE_PROMTOOL") != "" {
		t.Fatal("promtool not found; set PROMTOOL or -promtool")
	}
	t.Skip("promtool not found; CI runs this test with it")
	return ""
}
