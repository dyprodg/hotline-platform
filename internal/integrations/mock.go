package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// FaultConfig configures fault injection on MockResponder routes so retry logic,
// circuit breakers, and flow failure paths can be exercised deterministically.
type FaultConfig struct {
	Latency       time.Duration `json:"latency,omitempty"`
	Status        int           `json:"status,omitempty"`
	Timeout       bool          `json:"timeout,omitempty"`
	MalformedJSON bool          `json:"malformed_json,omitempty"`
	FailFirstN    int           `json:"fail_first_n,omitempty"`
}

// MockCall records a single in-process request handled by MockResponder.
// Headers are always redacted before being stored.
type MockCall struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	Status    int               `json:"status"`
	LatencyMs int64             `json:"latency_ms"`
	Fault     string            `json:"fault,omitempty"`
	Timestamp time.Time         `json:"timestamp"`
}

// MockHandler produces an in-memory status code and JSON body for a matched request.
type MockHandler func(req *http.Request, body []byte) (int, any)

type mockRoute struct {
	method  string // "" matches any method
	prefix  string
	exact   bool
	handler MockHandler
}

// MockResponder is an in-process http.RoundTripper that answers requests to
// api.MockHost (mock.hotline.internal) without opening any network socket.
// Requests targeting any other host are rejected with ErrNonMockHost.
type MockResponder struct {
	mu           sync.RWMutex
	routes       []mockRoute
	faults       map[string]*faultEntry
	calls        []MockCall
	now          func() time.Time
	maxLog       int
	defaultFault *FaultConfig
}

type faultEntry struct {
	cfg      FaultConfig
	attempts int
}

// NewMockResponder returns a MockResponder with no routes registered yet.
func NewMockResponder() *MockResponder {
	return &MockResponder{
		faults: make(map[string]*faultEntry),
		now:    time.Now,
		maxLog: 500,
	}
}

// SetClock overrides the clock used for call timestamps (for deterministic tests).
func (m *MockResponder) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now != nil {
		m.now = now
	}
}

// HandleExact registers a handler matching method (or "" for any) and exact path.
func (m *MockResponder) HandleExact(method, path string, h MockHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routes = append(m.routes, mockRoute{
		method:  strings.ToUpper(method),
		prefix:  path,
		exact:   true,
		handler: h,
	})
}

// HandlePrefix registers a handler matching method (or "" for any) and path prefix.
func (m *MockResponder) HandlePrefix(method, prefix string, h MockHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routes = append(m.routes, mockRoute{
		method:  strings.ToUpper(method),
		prefix:  prefix,
		exact:   false,
		handler: h,
	})
}

// SetFault installs a fault injection rule keyed by path prefix ("" for default).
func (m *MockResponder) SetFault(pathPrefix string, cfg FaultConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pathPrefix == "" {
		cp := cfg
		m.defaultFault = &cp
		return
	}
	m.faults[pathPrefix] = &faultEntry{cfg: cfg}
}

// ClearFault removes a fault injection rule for pathPrefix ("" clears default).
func (m *MockResponder) ClearFault(pathPrefix string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pathPrefix == "" {
		m.defaultFault = nil
		return
	}
	delete(m.faults, pathPrefix)
}

// ClearFaults removes all fault injection rules.
func (m *MockResponder) ClearFaults() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defaultFault = nil
	m.faults = make(map[string]*faultEntry)
}

// Calls returns a copy of recorded mock calls with redacted headers.
func (m *MockResponder) Calls() []MockCall {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MockCall, len(m.calls))
	copy(out, m.calls)
	return out
}

// ResetCalls clears the recorded call log.
func (m *MockResponder) ResetCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = nil
}

// RoundTrip implements http.RoundTripper entirely in memory with zero sockets.
func (m *MockResponder) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, ErrInvalidURL
	}
	host := strings.ToLower(req.URL.Hostname())
	if host != api.MockHost {
		return nil, fmt.Errorf("%w: %q (only %q allowed)", ErrNonMockHost, host, api.MockHost)
	}

	start := m.now()
	ctx := req.Context()

	var body []byte
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
		var err error
		body, err = io.ReadAll(io.LimitReader(req.Body, MaxResponseBytes))
		if err != nil {
			return nil, err
		}
	}

	fault, faultActive := m.matchAndConsumeFault(req.URL.Path)
	if faultActive {
		if fault.Latency > 0 {
			timer := time.NewTimer(fault.Latency)
			select {
			case <-ctx.Done():
				timer.Stop()
				m.recordCall(req, 0, start, "context_cancelled")
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		if fault.Timeout {
			m.recordCall(req, 0, start, "timeout")
			return nil, context.DeadlineExceeded
		}
		if fault.MalformedJSON {
			resp := jsonResponse(req, http.StatusOK, `{"truncated": true, "bad":`)
			m.recordCall(req, http.StatusOK, start, "malformed_json")
			return resp, nil
		}
		if fault.Status > 0 {
			payload := fmt.Sprintf(`{"error":"injected fault","status":%d}`, fault.Status)
			resp := jsonResponse(req, fault.Status, payload)
			m.recordCall(req, fault.Status, start, fmt.Sprintf("status_%d", fault.Status))
			return resp, nil
		}
	}

	handler := m.matchRoute(req.Method, req.URL.Path)
	if handler == nil {
		payload := fmt.Sprintf(`{"error":"no mock route for %s %s"}`, req.Method, req.URL.Path)
		resp := jsonResponse(req, http.StatusNotFound, payload)
		m.recordCall(req, http.StatusNotFound, start, "")
		return resp, nil
	}

	status, respBody := handler(req, body)
	if status == 0 {
		status = http.StatusOK
	}

	var raw string
	switch tv := respBody.(type) {
	case string:
		raw = tv
	case []byte:
		raw = string(tv)
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			status = http.StatusInternalServerError
			raw = fmt.Sprintf(`{"error":%q}`, err.Error())
		} else {
			raw = string(b)
		}
	}

	resp := jsonResponse(req, status, raw)
	m.recordCall(req, status, start, "")
	return resp, nil
}

func (m *MockResponder) matchAndConsumeFault(path string) (FaultConfig, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var bestPrefix string
	var best *faultEntry
	for prefix, entry := range m.faults {
		if strings.HasPrefix(path, prefix) && len(prefix) >= len(bestPrefix) {
			bestPrefix = prefix
			best = entry
		}
	}
	if best == nil {
		if m.defaultFault != nil {
			return *m.defaultFault, true
		}
		return FaultConfig{}, false
	}

	best.attempts++
	if best.cfg.FailFirstN > 0 && best.attempts > best.cfg.FailFirstN {
		return FaultConfig{}, false
	}
	return best.cfg, true
}

func (m *MockResponder) matchRoute(method, path string) MockHandler {
	m.mu.RLock()
	defer m.mu.RUnlock()

	method = strings.ToUpper(method)
	for _, r := range m.routes {
		if r.method != "" && r.method != method {
			continue
		}
		if r.exact && r.prefix == path {
			return r.handler
		}
		if !r.exact && strings.HasPrefix(path, r.prefix) {
			return r.handler
		}
	}
	return nil
}

func (m *MockResponder) recordCall(req *http.Request, status int, start time.Time, fault string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entry := MockCall{
		Method:    req.Method,
		URL:       req.URL.String(),
		Headers:   RedactHeaders(req.Header),
		Status:    status,
		LatencyMs: m.now().Sub(start).Milliseconds(),
		Fault:     fault,
		Timestamp: m.now(),
	}
	m.calls = append(m.calls, entry)
	if m.maxLog > 0 && len(m.calls) > m.maxLog {
		m.calls = m.calls[len(m.calls)-m.maxLog:]
	}
}

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	hdr := make(http.Header)
	hdr.Set("Content-Type", "application/json")
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        hdr,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}
