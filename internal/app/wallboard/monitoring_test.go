package wallboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestMonitoringStatusWithoutPrometheus(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestService(1).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/status", nil))
	want := `{"configured":false,"targets":{"up":0,"down":0},"alerts":[]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
}

// fakeProm is a Prometheus that answers the two read endpoints and counts
// every request it receives.
type fakeProm struct {
	*httptest.Server
	targets, alerts atomic.Int64
	mu              sync.Mutex
	paths           []string // every path?query requested
}

const promTargetsBody = `{"status":"success","data":{"activeTargets":[
 {"labels":{"job":"kpi-service","instance":"hp-kpi-service-0"},"health":"up","lastError":""},
 {"labels":{"job":"wallboard-api"},"health":"up"},
 {"labels":{"job":"crm-service"},"health":"up"},
 {"labels":{"job":"simulator"},"health":"down","lastError":"dial tcp 10.42.0.7:8081: connection refused"},
 {"labels":{"job":"event-gateway"},"health":"unknown"}],"droppedTargets":[]}}`

const promAlertsBody = `{"status":"success","data":{"alerts":[
 {"labels":{"alertname":"HotlineL2QueueBacklog","severity":"warning"},"annotations":{"summary":"internal detail"},"state":"firing","activeAt":"2026-12-22T09:30:00.123456789Z","value":"2.5e+01"},
 {"labels":{"alertname":"HotlineTargetDown","severity":"critical","instance":"hp-simulator-0"},"state":"firing","activeAt":"2026-12-22T10:00:00Z"},
 {"labels":{"alertname":"HotlineMCPAuthFailures","severity":"warning"},"state":"pending","activeAt":"2026-12-22T10:01:00Z"}]}}`

func newFakeProm(t *testing.T, handler func(w http.ResponseWriter, r *http.Request) bool) *fakeProm {
	t.Helper()
	f := &fakeProm{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.RequestURI())
		f.mu.Unlock()
		if handler != nil && handler(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/targets":
			f.targets.Add(1)
			_, _ = io.WriteString(w, promTargetsBody)
		case "/api/v1/alerts":
			f.alerts.Add(1)
			_, _ = io.WriteString(w, promAlertsBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func monitoringService(t *testing.T, promURL string) *Service {
	t.Helper()
	s, err := New(Config{PrometheusURL: promURL, MaxClients: 1},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func getStatus(t *testing.T, h http.Handler) (api.MonitoringStatus, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/status", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, headers %v", rec.Code, rec.Header())
	}
	var st api.MonitoringStatus
	dec := json.NewDecoder(strings.NewReader(rec.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return st, rec.Body.String()
}

func TestMonitoringStatusSummarisesPrometheus(t *testing.T) {
	prom := newFakeProm(t, nil)
	st, body := getStatus(t, monitoringService(t, prom.URL).Handler())

	want := api.MonitoringStatus{
		Configured: true,
		Targets:    api.MonitoringTargets{Up: 3, Down: 1},
		Alerts: []api.MonitoringAlert{ // firing only, critical first
			{Name: "HotlineTargetDown", Severity: "critical", Since: "2026-12-22T10:00:00Z"},
			{Name: "HotlineL2QueueBacklog", Severity: "warning", Since: "2026-12-22T09:30:00Z"},
		},
	}
	if fmt.Sprint(st) != fmt.Sprint(want) {
		t.Fatalf("got  %+v\nwant %+v", st, want)
	}
	// A reduced summary, not a passthrough: nothing else reaches the browser.
	for _, leak := range []string{"instance", "lastError", "10.42.0.7", "annotations", "internal detail", "value", "HotlineMCPAuthFailures"} {
		if strings.Contains(body, leak) {
			t.Errorf("response contains %q: %s", leak, body)
		}
	}
	prom.mu.Lock()
	defer prom.mu.Unlock()
	if got := strings.Join(prom.paths, " "); got != "/api/v1/targets?state=active /api/v1/alerts" {
		t.Errorf("requested %q", got)
	}
}

func TestMonitoringStatusIgnoresTheRequest(t *testing.T) {
	prom := newFakeProm(t, nil)
	h := monitoringService(t, prom.URL).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/monitoring/status?url=http://evil.test/&path=/api/v1/query&query=up", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	prom.mu.Lock()
	defer prom.mu.Unlock()
	for _, p := range prom.paths {
		if p != "/api/v1/targets?state=active" && p != "/api/v1/alerts" {
			t.Errorf("unexpected upstream request %q", p)
		}
	}
}

func TestMonitoringStatusIsCached(t *testing.T) {
	prom := newFakeProm(t, nil)
	m, err := newPromMonitor(prom.URL, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	for range 5 {
		m.status(context.Background())
	}
	if prom.targets.Load() != 1 || prom.alerts.Load() != 1 {
		t.Fatalf("5 calls within the TTL reached Prometheus %d/%d times", prom.targets.Load(), prom.alerts.Load())
	}
	now = now.Add(promCacheTTL - time.Millisecond)
	m.status(context.Background())
	if prom.targets.Load() != 1 {
		t.Fatal("refetched before the TTL ended")
	}
	now = now.Add(time.Millisecond)
	m.status(context.Background())
	if prom.targets.Load() != 2 || prom.alerts.Load() != 2 {
		t.Fatalf("not refetched after the TTL: %d/%d", prom.targets.Load(), prom.alerts.Load())
	}
}

func TestMonitoringStatusConcurrentRequestsShareOneFetch(t *testing.T) {
	prom := newFakeProm(t, func(http.ResponseWriter, *http.Request) bool {
		time.Sleep(20 * time.Millisecond) // concurrent callers arrive meanwhile
		return false
	})
	h := monitoringService(t, prom.URL).Handler()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/status", nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"up":3`) {
				t.Errorf("status %d %s", rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
	if prom.targets.Load() != 1 || prom.alerts.Load() != 1 {
		t.Fatalf("20 concurrent requests reached Prometheus %d/%d times", prom.targets.Load(), prom.alerts.Load())
	}
}

func degraded(t *testing.T, st api.MonitoringStatus, body string) {
	t.Helper()
	if !st.Configured || st.Targets != (api.MonitoringTargets{}) || len(st.Alerts) != 0 {
		t.Fatalf("not a degraded status: %+v", st)
	}
	if want := `{"configured":true,"targets":{"up":0,"down":0},"alerts":[]}`; strings.TrimSpace(body) != want {
		t.Fatalf("body %s, want %s", body, want)
	}
}

func TestMonitoringStatusDegradesOnUpstreamErrors(t *testing.T) {
	for name, handler := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"500": func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "query engine exploded at /var/lib/secret", http.StatusInternalServerError)
			return true
		},
		"not json": func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = io.WriteString(w, "<html>proxy login</html>")
			return true
		},
		"status error": func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = io.WriteString(w, `{"status":"error","errorType":"internal","error":"boom"}`)
			return true
		},
		"alerts fail": func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/api/v1/alerts" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
			return false
		},
	} {
		t.Run(name, func(t *testing.T) {
			prom := newFakeProm(t, handler)
			st, body := getStatus(t, monitoringService(t, prom.URL).Handler())
			degraded(t, st, body)
		})
	}
}

func TestMonitoringStatusDegradesOnTimeout(t *testing.T) {
	release := make(chan struct{})
	prom := newFakeProm(t, func(http.ResponseWriter, *http.Request) bool {
		<-release
		return false
	})
	t.Cleanup(func() { close(release) }) // runs before the server closes

	m, err := newPromMonitor(prom.URL, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	m.timeout = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a browser that already left must not cancel the shared fetch early
	start := time.Now()
	st := m.status(ctx)
	if elapsed := time.Since(start); elapsed < m.timeout || elapsed > time.Second {
		t.Fatalf("returned after %v, want about %v", elapsed, m.timeout)
	}
	if !st.Configured || st.Targets.Up != 0 || len(st.Alerts) != 0 {
		t.Fatalf("status %+v", st)
	}
	// The degraded answer is cached too: Prometheus is not hammered while down.
	start = time.Now()
	m.status(context.Background())
	if time.Since(start) > 10*time.Millisecond {
		t.Fatal("the degraded status was not cached")
	}
}

func TestMonitoringStatusDefaultTimeout(t *testing.T) {
	m, err := newPromMonitor("http://prometheus.monitoring.svc.cluster.local:9090", quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if m.timeout != 2*time.Second || m.client.Timeout != 2*time.Second || m.ttl != 10*time.Second {
		t.Fatalf("timeout %v / %v, ttl %v", m.timeout, m.client.Timeout, m.ttl)
	}
}

func TestMonitoringStatusDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		_, _ = io.WriteString(w, promTargetsBody)
	}))
	t.Cleanup(other.Close)
	prom := newFakeProm(t, func(w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusFound)
		return true
	})
	st, body := getStatus(t, monitoringService(t, prom.URL).Handler())
	degraded(t, st, body)
	if elsewhere.Load() != 0 {
		t.Fatal("followed a redirect")
	}
}

func TestMonitoringStatusCapsAndCleansAlerts(t *testing.T) {
	var alerts []string
	for i := range 2 * promMaxAlerts {
		alerts = append(alerts, fmt.Sprintf(
			`{"labels":{"alertname":"Hotline\u0007Alert%03d%s","severity":"warning"},"state":"firing","activeAt":"2026-12-22T10:%02d:00Z"}`,
			i, strings.Repeat("x", 200), i%60))
	}
	prom := newFakeProm(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/alerts" {
			return false
		}
		_, _ = io.WriteString(w, `{"status":"success","data":{"alerts":[`+strings.Join(alerts, ",")+`]}}`)
		return true
	})
	st, _ := getStatus(t, monitoringService(t, prom.URL).Handler())
	if len(st.Alerts) != promMaxAlerts {
		t.Fatalf("%d alerts, want %d", len(st.Alerts), promMaxAlerts)
	}
	for _, a := range st.Alerts {
		if len(a.Name) > promMaxLabel || strings.ContainsRune(a.Name, '\a') || !strings.HasPrefix(a.Name, "HotlineAlert") {
			t.Fatalf("name not cleaned: %q", a.Name)
		}
	}
	if st.Alerts[0].Since != "2026-12-22T10:00:00Z" {
		t.Errorf("oldest first: %+v", st.Alerts[0])
	}
}

func TestMonitoringStatusWithInvalidURL(t *testing.T) {
	st, body := getStatus(t, monitoringService(t, "ftp://prometheus:9090").Handler())
	if st.Configured || strings.TrimSpace(body) != `{"configured":false,"targets":{"up":0,"down":0},"alerts":[]}` {
		t.Fatalf("status %s", body)
	}
}

func TestValidatePrometheusURL(t *testing.T) {
	for raw, want := range map[string]string{
		"http://prometheus.monitoring.svc.cluster.local:9090": "http://prometheus.monitoring.svc.cluster.local:9090/api/v1/targets?state=active http://prometheus.monitoring.svc.cluster.local:9090/api/v1/alerts",
		"https://prom.test/prefix/":                           "https://prom.test/prefix/api/v1/targets?state=active https://prom.test/prefix/api/v1/alerts",
		"http://10.43.0.10:9090":                              "http://10.43.0.10:9090/api/v1/targets?state=active http://10.43.0.10:9090/api/v1/alerts",
		"ftp://prom.test":                                     "",
		"prom.test:9090":                                      "",
		"http://":                                             "",
		"http:prom.test":                                      "",
		"http://user:pw@prom.test":                            "",
		"http://prom.test/?x=1":                               "",
		"http://prom.test/?":                                  "",
		"http://prom.test/#f":                                 "",
		"://broken":                                           "",
	} {
		targets, alerts, err := promEndpoints(raw)
		if want == "" {
			if err == nil || ValidatePrometheusURL(raw) == nil {
				t.Errorf("%q accepted as %s %s", raw, targets, alerts)
			}
			continue
		}
		if err != nil || ValidatePrometheusURL(raw) != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		if got := targets + " " + alerts; got != want {
			t.Errorf("%q: %s, want %s", raw, got, want)
		}
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
