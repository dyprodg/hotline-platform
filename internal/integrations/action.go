package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Compile-time check that Executor satisfies api.ActionInvoker.
var _ api.ActionInvoker = (*Executor)(nil)

// ErrActionNotFound is returned when invoking an unregistered action ID.
var ErrActionNotFound = errors.New("integrations: data action not found")

// RetryPolicy configures bounded retries on transient HTTP failures.
type RetryPolicy struct {
	Max       int `json:"max"`
	BackoffMs int `json:"backoff_ms"`
}

// PropertySchema defines minimal validation rules for one input field.
type PropertySchema struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern,omitempty"`
}

// InputSchema validates action request inputs before template rendering.
type InputSchema struct {
	Type       string                    `json:"type"`
	Required   []string                  `json:"required,omitempty"`
	Properties map[string]PropertySchema `json:"properties,omitempty"`
}

// DataAction defines a declarative HTTP request and JSONPath output mapping
// executed exclusively against api.MockHost in mock-only mode.
type DataAction struct {
	ID            string            `json:"id"`
	IntegrationID string            `json:"integration_id"`
	Version       int               `json:"version"`
	State         string            `json:"state"`
	Method        string            `json:"method"`
	URLTemplate   string            `json:"url_template"`
	Headers       map[string]string `json:"headers,omitempty"`
	BodyTemplate  string            `json:"body_template,omitempty"`
	AuthProfileID string            `json:"auth_profile_id,omitempty"`
	InputSchema   *InputSchema      `json:"input_schema,omitempty"`
	OutputMap     map[string]string `json:"output_map,omitempty"`
	TimeoutMs     int               `json:"timeout_ms,omitempty"`
	Retry         RetryPolicy       `json:"retry,omitempty"`
	CacheTTLS     int               `json:"cache_ttl_s,omitempty"`
}

// Executor runs registered DataActions via an in-process mock RoundTripper,
// enforcing mock-only egress, template escaping, secret redaction, retries,
// and per-integration circuit breaking.
type Executor struct {
	mu       sync.RWMutex
	actions  map[string]DataAction
	secrets  *SecretStore
	breakers *CircuitBreakerRegistry
	rt       http.RoundTripper
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
}

// ExecutorOption customizes an Executor.
type ExecutorOption func(*Executor)

// WithSecretStore attaches a SecretStore for write-only auth profiles.
func WithSecretStore(s *SecretStore) ExecutorOption {
	return func(e *Executor) {
		if s != nil {
			e.secrets = s
		}
	}
}

// WithBreakerRegistry attaches a custom CircuitBreakerRegistry.
func WithBreakerRegistry(r *CircuitBreakerRegistry) ExecutorOption {
	return func(e *Executor) {
		if r != nil {
			e.breakers = r
		}
	}
}

// WithClock overrides the clock used for latency and circuit breaker timing.
func WithClock(now func() time.Time) ExecutorOption {
	return func(e *Executor) {
		if now != nil {
			e.now = now
		}
	}
}

// WithSleep overrides retry backoff sleep (for fast deterministic tests).
func WithSleep(fn func(ctx context.Context, d time.Duration) error) ExecutorOption {
	return func(e *Executor) {
		if fn != nil {
			e.sleep = fn
		}
	}
}

// NewExecutor creates a mock-only DataAction Executor backed by responder.
func NewExecutor(responder http.RoundTripper, opts ...ExecutorOption) *Executor {
	e := &Executor{
		actions: make(map[string]DataAction),
		secrets: NewSecretStore(),
		rt:      &MockOnlyRoundTripper{Next: responder},
		now:     time.Now,
		sleep:   sleepWithContext,
	}
	for _, opt := range opts {
		opt(e)
	}
	if e.breakers == nil {
		e.breakers = NewCircuitBreakerRegistry(DefaultBreakerThreshold, DefaultBreakerResetTimeout, e.now)
	}
	return e
}

// Register adds or replaces a DataAction definition.
func (e *Executor) Register(a DataAction) error {
	if strings.TrimSpace(a.ID) == "" {
		return errors.New("integrations: action id required")
	}
	if strings.TrimSpace(a.Method) == "" {
		a.Method = http.MethodGet
	}
	a.Method = strings.ToUpper(a.Method)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.actions[a.ID] = a
	return nil
}

// List returns all registered DataActions sorted by ID.
func (e *Executor) List() []DataAction {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]DataAction, 0, len(e.actions))
	for _, a := range e.actions {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get returns a registered DataAction by ID.
func (e *Executor) Get(id string) (DataAction, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	a, ok := e.actions[id]
	return a, ok
}

// BreakerFor returns the CircuitBreaker for an integration ID.
func (e *Executor) BreakerFor(integrationID string) *CircuitBreaker {
	return e.breakers.For(integrationID)
}

// Invoke implements api.ActionInvoker.
func (e *Executor) Invoke(ctx context.Context, req api.ActionRequest) (api.ActionResponse, error) {
	ctx = ContextOrBackground(ctx)
	start := e.now()

	action, ok := e.Get(req.ActionID)
	if !ok {
		return api.ActionResponse{
			ActionID:  req.ActionID,
			Error:     ErrActionNotFound.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, ErrActionNotFound
	}

	if err := validateInputs(action.InputSchema, req.Inputs); err != nil {
		return api.ActionResponse{
			ActionID:  action.ID,
			Error:     err.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, err
	}

	breaker := e.breakers.For(action.IntegrationID)
	if err := breaker.Allow(); err != nil {
		return api.ActionResponse{
			ActionID:  action.ID,
			Error:     err.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, err
	}

	vars := map[string]any{
		"base_url": "https://" + api.MockHost,
		"input":    req.Inputs,
	}

	targetURL, err := RenderURL(action.URLTemplate, vars)
	if err != nil {
		return api.ActionResponse{
			ActionID:  action.ID,
			Error:     err.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, err
	}

	headers, err := RenderHeaders(action.Headers, vars)
	if err != nil {
		return api.ActionResponse{
			ActionID:  action.ID,
			Error:     err.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, err
	}

	bodyStr, err := RenderBody(action.BodyTemplate, vars)
	if err != nil {
		return api.ActionResponse{
			ActionID:  action.ID,
			Error:     err.Error(),
			LatencyMs: e.now().Sub(start).Milliseconds(),
		}, err
	}

	timeout := time.Duration(action.TimeoutMs) * time.Millisecond
	if timeout <= 0 || timeout > MaxRequestTimeout {
		timeout = MaxRequestTimeout
	}
	client := &http.Client{
		Transport:     e.rt,
		CheckRedirect: NoRedirect,
		Timeout:       timeout,
	}

	maxAttempts := action.Retry.Max + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	var lastStatus int
	var lastBody []byte
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 && action.Retry.BackoffMs > 0 {
			backoff := time.Duration(action.Retry.BackoffMs*(1<<(attempt-1))) * time.Millisecond
			if err := e.sleep(ctx, backoff); err != nil {
				lastErr = err
				break
			}
		}

		safeURL, err := mockTargetURL(targetURL)
		if err != nil {
			lastErr = err
			break
		}
		httpReq, err := http.NewRequestWithContext(ctx, action.Method, safeURL, bytes.NewBufferString(bodyStr))
		if err != nil {
			lastErr = err
			break
		}
		for k, vals := range headers {
			for _, v := range vals {
				httpReq.Header.Add(k, v)
			}
		}
		if action.AuthProfileID != "" {
			if err := e.secrets.apply(action.AuthProfileID, httpReq); err != nil {
				lastErr = err
				break
			}
		}

		// Explicit egress guard right before the request leaves the executor:
		// only https to api.MockHost is ever sent, whatever the transport.
		if httpReq.URL.Scheme != "https" || !strings.EqualFold(httpReq.URL.Host, api.MockHost) {
			lastErr = fmt.Errorf("%w: %q (only %q allowed)", ErrNonMockHost, httpReq.URL.Host, api.MockHost)
			break
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			lastErr = err
			continue
		}
		bodyBytes, readErr := ReadLimitedBody(resp.Body, MaxResponseBytes)
		_ = resp.Body.Close()
		lastStatus = resp.StatusCode
		lastBody = bodyBytes
		if readErr != nil {
			lastErr = readErr
			break
		}
		lastErr = nil

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError {
			lastErr = fmt.Errorf("integrations: upstream status %d", resp.StatusCode)
			continue
		}
		break
	}

	latency := e.now().Sub(start).Milliseconds()

	if lastErr != nil {
		breaker.RecordFailure()
		return api.ActionResponse{
			ActionID:  action.ID,
			Status:    lastStatus,
			Error:     lastErr.Error(),
			LatencyMs: latency,
		}, lastErr
	}

	var doc any
	if len(bytes.TrimSpace(lastBody)) > 0 {
		if err := json.Unmarshal(lastBody, &doc); err != nil {
			breaker.RecordFailure()
			err = fmt.Errorf("integrations: malformed JSON response: %w", err)
			return api.ActionResponse{
				ActionID:  action.ID,
				Status:    lastStatus,
				Error:     err.Error(),
				LatencyMs: latency,
			}, err
		}
	}

	outputs := make(map[string]any, len(action.OutputMap))
	for outKey, expr := range action.OutputMap {
		val, err := EvalJSONPath(doc, expr)
		if err != nil {
			breaker.RecordFailure()
			return api.ActionResponse{
				ActionID:  action.ID,
				Status:    lastStatus,
				Error:     err.Error(),
				LatencyMs: latency,
			}, err
		}
		outputs[outKey] = val
	}

	breaker.RecordSuccess()
	return api.ActionResponse{
		ActionID:  action.ID,
		Status:    lastStatus,
		Outputs:   outputs,
		LatencyMs: latency,
	}, nil
}

func validateInputs(schema *InputSchema, inputs map[string]any) error {
	if schema == nil {
		return nil
	}
	for _, reqKey := range schema.Required {
		if _, ok := inputs[reqKey]; !ok {
			return fmt.Errorf("integrations: missing required input %q", reqKey)
		}
	}
	for name, prop := range schema.Properties {
		val, ok := inputs[name]
		if !ok {
			continue
		}
		if prop.Type == "string" {
			s, isStr := val.(string)
			if !isStr {
				return fmt.Errorf("integrations: input %q must be a string", name)
			}
			if prop.Pattern != "" {
				re, err := regexp.Compile(prop.Pattern)
				if err != nil {
					return fmt.Errorf("integrations: invalid pattern for %q: %w", name, err)
				}
				if !re.MatchString(s) {
					return fmt.Errorf("integrations: input %q does not match pattern %q", name, prop.Pattern)
				}
			}
		}
	}
	return nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// mockOrigin is the only origin actions may reach. It ends in "/" so the
// host is fixed before any rendered path is appended.
const mockOrigin = "https://" + api.MockHost + "/"

// mockTargetURL checks that rendered targets https://api.MockHost without
// userinfo or port and rebuilds it on the constant mockOrigin, so the host of
// the outgoing request never comes from user input.
func mockTargetURL(rendered string) (string, error) {
	u, err := url.Parse(rendered)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	if u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Host, api.MockHost) {
		return "", fmt.Errorf("%w: %q (only %q allowed)", ErrNonMockHost, u.Host, api.MockHost)
	}
	return mockOrigin + strings.TrimPrefix(u.RequestURI(), "/"), nil
}
