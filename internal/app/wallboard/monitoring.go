package wallboard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	// promTimeout bounds both upstream calls together.
	promTimeout = 2 * time.Second
	// promCacheTTL is how long one answer, good or degraded, is served
	// again: browsers refreshing a page never reach Prometheus more often.
	promCacheTTL = 10 * time.Second
	// promMaxBody caps what is read from one upstream answer.
	promMaxBody = 4 << 20
	// promMaxAlerts caps the alerts passed on to the browser.
	promMaxAlerts = 50
	// promMaxLabel caps alert names and severities.
	promMaxLabel = 128
)

// monitors holds one Prometheus client per Service. wallboard.go, which
// declares Service, is shared by parallel work in this wave, so the state
// lives here, keyed by the service it belongs to.
var monitors sync.Map // *Service -> *promMonitor (nil: PROMETHEUS_URL invalid)

// monitoringStatus serves the reduced Prometheus summary. Without a
// Prometheus it reports configured: false, so the front end can hide the
// panel without an error. With one, it answers 200 even when Prometheus does
// not: a degraded summary (configured, nothing counted) and never an
// upstream error text.
func (s *Service) monitoringStatus(w http.ResponseWriter, r *http.Request) {
	st := api.MonitoringStatus{Alerts: []api.MonitoringAlert{}}
	if m := s.monitor(); m != nil {
		st = m.status(r.Context())
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(st)
}

// monitor returns the service's Prometheus client, or nil when none is
// configured or the configured URL is invalid (logged once).
func (s *Service) monitor() *promMonitor {
	if s.cfg.PrometheusURL == "" {
		return nil
	}
	if m, ok := monitors.Load(s); ok {
		return m.(*promMonitor)
	}
	m, err := newPromMonitor(s.cfg.PrometheusURL, s.log)
	if err != nil {
		s.log.Error("PROMETHEUS_URL is invalid, monitoring status disabled", "err", err)
	}
	actual, _ := monitors.LoadOrStore(s, m)
	return actual.(*promMonitor)
}

// ValidatePrometheusURL reports whether raw can serve as PROMETHEUS_URL: an
// absolute http(s) URL without credentials, query or fragment. A path is
// kept as a prefix (Prometheus behind --web.route-prefix).
func ValidatePrometheusURL(raw string) error {
	_, _, err := promEndpoints(raw)
	return err
}

// promEndpoints builds the only two URLs ever requested. Nothing in them
// comes from a request.
func promEndpoints(raw string) (targets, alerts string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", errors.New("not a URL")
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", "", errors.New("scheme must be http or https")
	case u.Host == "" || u.Opaque != "":
		return "", "", errors.New("host missing")
	case u.User != nil:
		return "", "", errors.New("credentials are not allowed in the URL")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", "", errors.New("query and fragment are not allowed")
	}
	t := u.JoinPath("api", "v1", "targets")
	t.RawQuery = "state=active"
	return t.String(), u.JoinPath("api", "v1", "alerts").String(), nil
}

// promMonitor fetches and reduces Prometheus' targets and alerts, at most
// once per TTL. The mutex is held during the fetch, so concurrent requests
// wait for one upstream call instead of starting their own.
type promMonitor struct {
	targetsURL, alertsURL string
	client                *http.Client
	timeout, ttl          time.Duration
	now                   func() time.Time
	log                   *slog.Logger

	mu     sync.Mutex
	cached api.MonitoringStatus
	at     time.Time
	have   bool
}

func newPromMonitor(raw string, log *slog.Logger) (*promMonitor, error) {
	targets, alerts, err := promEndpoints(raw)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // in-cluster: never through an environment proxy
	return &promMonitor{
		targetsURL: targets, alertsURL: alerts,
		client: &http.Client{
			Transport: transport,
			Timeout:   promTimeout,
			// A redirect could point anywhere; the fixed URLs are all we call.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		timeout: promTimeout, ttl: promCacheTTL, now: time.Now, log: log,
	}, nil
}

// status returns the cached summary, or fetches a new one. The upstream call
// does not depend on the browser request: a client that goes away does not
// cancel it, and its result is cached for everybody else.
func (m *promMonitor) status(ctx context.Context) api.MonitoringStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.have && m.now().Sub(m.at) < m.ttl {
		return m.cached
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.timeout)
	defer cancel()
	st, err := m.fetch(ctx)
	if err != nil {
		m.log.Warn("prometheus unavailable, serving a degraded monitoring status", "err", err)
		st = api.MonitoringStatus{Configured: true, Alerts: []api.MonitoringAlert{}}
	}
	m.cached, m.at, m.have = st, m.now(), true
	return st
}

type promTargetsResponse struct {
	Status string `json:"status"`
	Data   struct {
		ActiveTargets []struct {
			Health string `json:"health"`
		} `json:"activeTargets"`
	} `json:"data"`
}

type promAlertsResponse struct {
	Status string `json:"status"`
	Data   struct {
		Alerts []struct {
			Labels   map[string]string `json:"labels"`
			State    string            `json:"state"`
			ActiveAt string            `json:"activeAt"`
		} `json:"alerts"`
	} `json:"data"`
}

func (m *promMonitor) fetch(ctx context.Context) (api.MonitoringStatus, error) {
	st := api.MonitoringStatus{Configured: true, Alerts: []api.MonitoringAlert{}}

	var targets promTargetsResponse
	if err := m.get(ctx, m.targetsURL, &targets); err != nil {
		return st, fmt.Errorf("targets: %w", err)
	}
	for _, t := range targets.Data.ActiveTargets {
		switch t.Health {
		case "up":
			st.Targets.Up++
		case "down":
			st.Targets.Down++
		}
	}

	var alerts promAlertsResponse
	if err := m.get(ctx, m.alertsURL, &alerts); err != nil {
		return st, fmt.Errorf("alerts: %w", err)
	}
	for _, a := range alerts.Data.Alerts {
		if a.State != "firing" {
			continue
		}
		since := ""
		if t, err := time.Parse(time.RFC3339Nano, a.ActiveAt); err == nil {
			since = t.UTC().Format(time.RFC3339)
		}
		st.Alerts = append(st.Alerts, api.MonitoringAlert{
			Name: clean(a.Labels["alertname"]), Severity: clean(a.Labels["severity"]), Since: since,
		})
	}
	// Critical first, then the oldest, so a cap keeps what matters.
	slices.SortFunc(st.Alerts, func(a, b api.MonitoringAlert) int {
		return cmp.Or(
			cmp.Compare(severityRank(a.Severity), severityRank(b.Severity)),
			cmp.Compare(a.Since, b.Since),
			cmp.Compare(a.Name, b.Name),
		)
	})
	if len(st.Alerts) > promMaxAlerts {
		st.Alerts = st.Alerts[:promMaxAlerts]
	}
	return st, nil
}

func (m *promMonitor) get(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, promMaxBody))
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, promMaxBody)).Decode(into); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	var status string
	switch v := into.(type) {
	case *promTargetsResponse:
		status = v.Status
	case *promAlertsResponse:
		status = v.Status
	}
	if status != "success" {
		return errors.New("status is not success")
	}
	return nil
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 0
	case "warning":
		return 1
	}
	return 2
}

// clean keeps printable characters and caps the length: label values are
// shown in a browser and should never carry control characters.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	if len(s) > promMaxLabel {
		s = strings.ToValidUTF8(s[:promMaxLabel], "")
	}
	return s
}
