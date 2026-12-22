// Package crm is crm-service: the telco CRM of the fictional HelvetiaTel AG
// and its MCP server (docs/adr/0008-telco-crm-mcp.md). It has three ports:
//
//	:8080  internal REST and server-sent events (/v1/*), reached only through
//	       wallboard-api's proxy at /api/v1/crm/*
//	:8090  public MCP endpoint (POST /mcp, Streamable HTTP, bearer tokens)
//	:8081  operations (health, readiness, metrics)
//
// This is the contract stub: every route of the contract answers with the
// fixtures of internal/telco/api, and the MCP endpoint speaks the protocol
// but implements no tool yet. The domain replaces the stub behind the same
// constructor and handlers.
package crm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// maxBody caps every request body.
const maxBody = 64 << 10

// Config controls the service.
type Config struct {
	// DataDir holds the journal. Empty: in memory only.
	DataDir string
	// PublicWrites allows writes to the shared state without a signed-in
	// dashboard user. Off on the demo server while its login is off.
	PublicWrites bool
	// MCPTokensFile lists the accepted MCP bearer tokens as lines
	// "agent-id:sha256-hex". Empty or missing: every tool call is refused.
	MCPTokensFile string
	// MCPAllowedOrigins are the browser origins allowed on the MCP port.
	// Requests without an Origin header (server to server) always pass.
	MCPAllowedOrigins []string
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	var origins []string
	for o := range strings.SplitSeq(c.String("MCP_ALLOWED_ORIGINS", ""), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	return Config{
		DataDir:           c.String("CRM_DATA_DIR", ""),
		PublicWrites:      c.Bool("CRM_PUBLIC_WRITES", false),
		MCPTokensFile:     c.String("MCP_TOKENS_FILE", ""),
		MCPAllowedOrigins: origins,
	}
}

// Service serves the CRM.
type Service struct {
	cfg     Config
	log     *slog.Logger
	ready   *platform.Ready
	metrics *api.Metrics
}

// New returns a service and registers its metrics.
func New(cfg Config, log *slog.Logger, reg prometheus.Registerer, ready *platform.Ready) (*Service, error) {
	m, err := api.RegisterMetrics(reg)
	if err != nil {
		return nil, err
	}
	m.AuditChainValid.Set(1)
	return &Service{cfg: cfg, log: log, ready: ready, metrics: m}, nil
}

// Run marks the service ready and waits until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	s.ready.Set()
	s.log.Info("crm stub ready", "public_writes", s.cfg.PublicWrites)
	<-ctx.Done()
	return nil
}

// APIHandler returns the internal REST API (port 8080).
func (s *Service) APIHandler() http.Handler {
	mux := http.NewServeMux()
	fixture := func(pattern, name string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { serveFixture(w, name, false) })
	}
	first := func(pattern, name string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { serveFixture(w, name, true) })
	}
	fixture("GET /v1/customers", "customers.json")
	fixture("GET /v1/customers/{id}", "customer_overview.json")
	fixture("GET /v1/customers/{id}/invoices", "invoices.json")
	fixture("POST /v1/customers/{id}/devices/{dev}/diagnostics", "diagnostics_result.json")
	fixture("POST /v1/customers/{id}/devices/{dev}/actions", "remote_action_result.json")
	fixture("POST /v1/quotes", "quote_result.json")
	fixture("POST /v1/changes", "change_draft.json")
	fixture("POST /v1/changes/{id}/confirm", "receipt.json")
	fixture("GET /v1/cases", "cases.json")
	first("GET /v1/cases/{id}", "cases.json")
	first("POST /v1/cases/{id}/decision", "cases.json")
	fixture("GET /v1/agents", "agents.json")
	first("PATCH /v1/agents/{id}/policy", "agents.json")
	fixture("GET /v1/audit", "audit.json")
	fixture("GET /v1/audit/verify", "audit_verify.json")
	fixture("POST /v1/calllab/runs", "calllab_run_result.json")
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("POST /v1/demo/reset", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotImplemented, api.ErrNotImplemented, "not implemented yet")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
	})
	return s.count("api", limitBody(mux))
}

// serveFixture writes a fixture, or the first item of a list fixture.
func serveFixture(w http.ResponseWriter, name string, firstItem bool) {
	b, err := api.Fixtures.ReadFile("fixtures/" + name)
	if err == nil && firstItem {
		var page api.Page[json.RawMessage]
		if err = json.Unmarshal(b, &page); err == nil && len(page.Items) > 0 {
			b = page.Items[0]
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "fixture unavailable")
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(b))
}

// events streams CRM events. The stub sends keep-alives only.
func (s *Service) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	s.metrics.EventStreamClients.Inc()
	defer s.metrics.EventStreamClients.Dec()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "retry: 3000\n: connected\n\n"); err != nil {
		return
	}
	_ = rc.Flush()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

// MCPHandler returns the MCP endpoint (port 8090): JSON-RPC 2.0 over
// Streamable HTTP, stateless, JSON answers only.
func (s *Service) MCPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, api.ErrBadRequest, "use POST")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
	})
	return s.count("mcp", s.checkOrigin(limitBody(mux)))
}

// checkOrigin refuses browsers from unknown origins (DNS rebinding).
func (s *Service) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && !slices.Contains(s.cfg.MCPAllowedOrigins, o) {
			writeError(w, http.StatusForbidden, api.ErrForbidden, "origin not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var null = json.RawMessage("null")

func (s *Service) mcp(w http.ResponseWriter, r *http.Request) {
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(api.MCPProtocolVersions, v) {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: null,
			Error: &rpcError{Code: api.RPCInvalidRequest, Message: "unsupported MCP-Protocol-Version"}})
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResponse{JSONRPC: "2.0", ID: null,
			Error: &rpcError{Code: api.RPCInvalidRequest, Message: "request too large"}})
		return
	}
	body = bytes.TrimSpace(body)
	batch := len(body) > 0 && body[0] == '['
	var msgs []json.RawMessage
	if batch {
		err = json.Unmarshal(body, &msgs)
	} else {
		var one json.RawMessage
		err = json.Unmarshal(body, &one)
		msgs = []json.RawMessage{one}
	}
	if err != nil || len(msgs) == 0 {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: null,
			Error: &rpcError{Code: api.RPCParseError, Message: "parse error"}})
		return
	}
	var out []rpcResponse
	for _, m := range msgs {
		if resp, ok := s.handleRPC(m); ok {
			out = append(out, resp)
		}
	}
	switch {
	case len(out) == 0: // notifications and responses only
		w.WriteHeader(http.StatusAccepted)
	case batch:
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusOK, out[0])
	}
}

// handleRPC answers one message; ok is false for notifications.
func (s *Service) handleRPC(raw json.RawMessage) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" {
		return rpcResponse{JSONRPC: "2.0", ID: null, Error: &rpcError{Code: api.RPCInvalidRequest, Message: "invalid request"}}, true
	}
	if req.ID == nil { // a notification, or a response from the client
		return rpcResponse{}, false
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := api.MCPDefaultProtocolVersion
		if slices.Contains(api.MCPProtocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": api.MCPServerName, "version": platform.Version},
			"instructions":    "CRM of HelvetiaTel AG, a fictional Swiss telco. Verify the caller before any customer-specific change.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		tools := make([]map[string]any, 0, len(api.AllTools))
		for _, name := range api.AllTools {
			tools = append(tools, map[string]any{
				"name":        name,
				"description": "Not implemented yet.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				"annotations": map[string]any{"readOnlyHint": slices.Contains(api.ReadOnlyTools, name)},
			})
		}
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if slices.Contains(api.AllTools, p.Name) {
			s.metrics.MCPCalls.WithLabelValues(p.Name, api.MCPCallError).Inc()
		}
		resp.Error = &rpcError{Code: api.RPCInternalError, Message: "not implemented"}
	default:
		resp.Error = &rpcError{Code: api.RPCMethodNotFound, Message: "method not found"}
	}
	return resp, true
}

// count records the status class of every response.
func (s *Service) count(listener string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			code := sw.code
			if code == 0 {
				code = http.StatusOK
			}
			s.metrics.HTTPResponses.WithLabelValues(listener, strconv.Itoa(code/100)+"xx").Inc()
		}()
		next.ServeHTTP(sw, r)
	})
}

// statusWriter remembers the status code; Unwrap keeps Flush working.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		code, b = http.StatusInternalServerError, []byte(`{"error":"internal error","code":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(append(b, '\n'))
}

func writeError(w http.ResponseWriter, code int, c api.ErrorCode, msg string) {
	writeJSON(w, code, api.Error{Error: msg, Code: c})
}
