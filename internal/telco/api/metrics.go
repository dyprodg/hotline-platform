package api

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
)

// Frozen metric names of crm-service. Alert rules (deploy/monitoring/alerts.yaml)
// may use exactly these; TestRulesUseRealMetrics checks it.
const (
	MetricHTTPResponses      = "hotline_crm_http_responses_total"
	MetricMCPCalls           = "hotline_crm_mcp_calls_total"
	MetricMCPCallDuration    = "hotline_crm_mcp_call_duration_seconds"
	MetricMCPAuthFailures    = "hotline_crm_mcp_auth_failures_total"
	MetricCasesPending       = "hotline_crm_cases_pending"
	MetricChanges            = "hotline_crm_changes_total"
	MetricAuditEntries       = "hotline_crm_audit_entries_total"
	MetricAuditChainValid    = "hotline_crm_audit_chain_valid"
	MetricEventStreamClients = "hotline_crm_event_stream_clients"
)

// MetricNames lists every frozen metric name.
var MetricNames = []string{
	MetricHTTPResponses, MetricMCPCalls, MetricMCPCallDuration, MetricMCPAuthFailures,
	MetricCasesPending, MetricChanges, MetricAuditEntries, MetricAuditChainValid,
	MetricEventStreamClients,
}

// MCPCallError is the outcome label of a tool call that failed as a call
// (bad input, unknown tool, internal error), not as a business decision.
const MCPCallError = "error"

// Metrics are crm-service's own metrics.
type Metrics struct {
	// HTTPResponses counts answers of the REST and MCP ports by listener
	// (api | mcp) and status class (2xx..5xx).
	HTTPResponses *prometheus.CounterVec
	// MCPCalls counts tool calls by tool and outcome (an Outcome or "error").
	MCPCalls *prometheus.CounterVec
	// MCPCallDuration observes tool call latency by tool.
	MCPCallDuration *prometheus.HistogramVec
	// MCPAuthFailures counts refused MCP requests (missing, unknown or
	// rate-limited bearer tokens).
	MCPAuthFailures prometheus.Counter
	// CasesPending is the length of the level-2 queue.
	CasesPending prometheus.Gauge
	// Changes counts change requests by kind and outcome.
	Changes *prometheus.CounterVec
	// AuditEntries counts journal lines written since start.
	AuditEntries prometheus.Counter
	// AuditChainValid is 1 while the journal's hash chain verifies, else 0.
	AuditChainValid prometheus.Gauge
	// EventStreamClients counts open /v1/events streams.
	EventStreamClients prometheus.Gauge
}

// RegisterMetrics creates the metrics, registers them and initialises every
// known label combination, so each series exists from the start (rate() and
// absent() work, and every name is exported before the first request).
func RegisterMetrics(reg prometheus.Registerer) (*Metrics, error) {
	m := &Metrics{
		HTTPResponses: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: MetricHTTPResponses, Help: "HTTP responses of the API and MCP ports, by listener and status class.",
		}, []string{"listener", "code"}),
		MCPCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: MetricMCPCalls, Help: "MCP tool calls, by tool and outcome.",
		}, []string{"tool", "outcome"}),
		MCPCallDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: MetricMCPCallDuration, Help: "Duration of MCP tool calls, by tool.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
		}, []string{"tool"}),
		MCPAuthFailures: prometheus.NewCounter(prometheus.CounterOpts{
			Name: MetricMCPAuthFailures, Help: "MCP requests refused for a missing, unknown or rate-limited bearer token.",
		}),
		CasesPending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: MetricCasesPending, Help: "Cases waiting for a level-2 decision.",
		}),
		Changes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: MetricChanges, Help: "Change requests, by kind and outcome.",
		}, []string{"kind", "outcome"}),
		AuditEntries: prometheus.NewCounter(prometheus.CounterOpts{
			Name: MetricAuditEntries, Help: "Lines appended to the audit journal since start.",
		}),
		AuditChainValid: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: MetricAuditChainValid, Help: "1 while the audit journal's hash chain verifies, else 0.",
		}),
		EventStreamClients: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: MetricEventStreamClients, Help: "Open CRM event streams.",
		}),
	}
	for _, c := range []prometheus.Collector{
		m.HTTPResponses, m.MCPCalls, m.MCPCallDuration, m.MCPAuthFailures, m.CasesPending,
		m.Changes, m.AuditEntries, m.AuditChainValid, m.EventStreamClients,
	} {
		if err := reg.Register(c); err != nil {
			return nil, err
		}
	}
	for _, listener := range []string{"api", "mcp"} {
		for class := 2; class <= 5; class++ {
			m.HTTPResponses.WithLabelValues(listener, strconv.Itoa(class)+"xx")
		}
	}
	for _, tool := range AllTools {
		m.MCPCallDuration.WithLabelValues(tool)
		m.MCPCalls.WithLabelValues(tool, MCPCallError)
		for _, o := range Outcomes {
			m.MCPCalls.WithLabelValues(tool, string(o))
		}
	}
	for _, k := range ChangeKinds {
		for _, o := range []Outcome{OutcomeDraft, OutcomeConfirmed, OutcomeEscalated, OutcomeDenied, OutcomeApproved, OutcomeRejected} {
			m.Changes.WithLabelValues(string(k), string(o))
		}
	}
	return m, nil
}
