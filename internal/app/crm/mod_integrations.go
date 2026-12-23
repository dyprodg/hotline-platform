package crm

// /v1/integrations/*: API docking, MOCK-ONLY. Data Actions, blueprints
// (HelvetiaTel CRM, Salesforce, ServiceNow, HubSpot, SAP OData), signed
// webhooks with retry, dead-letter queue and replay, and write-only
// secrets shown as fingerprints. Every request goes to the in-process
// responder for mock.hotline.internal: no socket, no egress, no cost.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/integrations"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	maxDeliveryLog = 200
	maxMockCalls   = 400
)

// webhookEvents are the ops events forwarded to webhook subscribers.
var webhookEvents = map[string]bool{
	opsapi.EventInteractionAbandoned: true, opsapi.EventQueueSLABreach: true, opsapi.EventQueueEmergencyChanged: true,
	opsapi.EventAlertFired: true, opsapi.EventAlertResolved: true, opsapi.EventConfigPublished: true,
	opsapi.EventAdherenceExcused: true,
}

// seedSubscriptions are the demo receivers, all on the mock host. The
// legacy BI endpoint always fails so retry, DLQ and replay are visible.
var seedSubscriptions = []struct{ id, path, label string }{
	{"sub_crm_ticketing", "/hooks/crm-ticketing", "CRM ticketing"},
	{"sub_noc_pager", "/hooks/noc-pager", "NOC pager"},
	{"sub_legacy_bi", "/hooks/legacy-bi", "Legacy BI (failing)"},
}

type integrationsModule struct {
	mock    *integrations.MockResponder
	exec    *integrations.Executor
	secrets *integrations.SecretStore
	hooks   *integrations.WebhookHub
	bus     *opsbus.Bus
	now     func() time.Time

	mu         sync.Mutex
	deliveries []string // newest last, bounded
	subs       map[string]integrations.WebhookSubscription
	dlqSeen    map[string]bool
	sub        *opsbus.Subscription
}

// randomSecret makes a per-process secret. It never leaves the process;
// the API shows its fingerprint only.
func randomSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newIntegrationsModule(now func() time.Time, bus *opsbus.Bus) *integrationsModule {
	mock := integrations.NewMockResponder()
	mock.SetClock(now)
	integrations.RegisterBlueprintRoutes(mock)
	for _, s := range seedSubscriptions {
		mock.HandleExact(http.MethodPost, s.path, func(_ *http.Request, _ []byte) (int, any) {
			return http.StatusAccepted, map[string]any{"received": true}
		})
	}
	mock.SetFault("/hooks/legacy-bi", integrations.FaultConfig{Status: http.StatusServiceUnavailable})

	secrets := integrations.NewSecretStore()
	for _, p := range []integrations.AuthProfileInput{
		{ID: "auth_crm_bearer", Name: "HelvetiaTel CRM bearer", Type: integrations.AuthBearer, Backend: integrations.AuthBackendMemory},
		{ID: "auth_salesforce_oauth", Name: "Salesforce OAuth client", Type: integrations.AuthBearer, Backend: integrations.AuthBackendMemory},
		{ID: "auth_servicenow_basic", Name: "ServiceNow integration user", Type: integrations.AuthBasic, Backend: integrations.AuthBackendMemory, Username: "svc_hotline"},
	} {
		p.Secret = randomSecret()
		_, _ = secrets.Put(p)
	}

	m := &integrationsModule{
		mock:    mock,
		exec:    integrations.NewExecutor(mock, integrations.WithClock(now), integrations.WithSecretStore(secrets)),
		secrets: secrets,
		hooks: integrations.NewWebhookHub(mock, integrations.WithWebhookClock(now),
			integrations.WithWebhookJitter(func(time.Duration) time.Duration { return 0 })),
		bus:     bus,
		now:     now,
		subs:    map[string]integrations.WebhookSubscription{},
		dlqSeen: map[string]bool{},
	}
	for _, a := range integrations.DefaultDataActions() {
		_ = m.exec.Register(a)
	}
	for _, s := range seedSubscriptions {
		sub, err := m.hooks.Subscribe(s.id, "https://"+opsapi.MockHost+s.path, []string{"*"}, randomSecret())
		if err == nil {
			m.subs[s.id] = sub
		}
	}
	m.sub, _ = bus.Subscribe(context.Background(), bus.Seq(), nil)
	return m
}

// tick forwards ops events to the webhooks, runs due retries, reports new
// dead letters on the ops bus and keeps the logs bounded.
func (m *integrationsModule) tick(ctx context.Context) {
	if m.sub != nil {
	drain:
		for {
			select {
			case batch, ok := <-m.sub.Events():
				if !ok {
					m.sub, _ = m.bus.Subscribe(context.Background(), m.bus.Seq(), nil)
					break drain
				}
				for _, ev := range batch.Events {
					if webhookEvents[ev.Kind] {
						m.deliver(ctx, ev.Kind, ev)
					}
				}
			default:
				break drain
			}
		}
	}
	m.hooks.ProcessRetries(ctx)
	var events []opsapi.OpsEvent
	m.mu.Lock()
	for _, d := range m.hooks.DLQ() {
		if !m.dlqSeen[d.ID] {
			m.dlqSeen[d.ID] = true
			events = append(events, opsapi.OpsEvent{Kind: opsapi.EventWebhookDeadLettered, ID: d.ID,
				Why: d.SubscriptionID + ": " + d.Event, Data: map[string]any{"attempts": d.Attempts, "last_status": d.LastStatus}})
		}
	}
	m.mu.Unlock()
	if len(events) > 0 {
		m.bus.Publish(events...)
	}
	if len(m.mock.Calls()) > maxMockCalls {
		m.mock.ResetCalls()
	}
}

func (m *integrationsModule) deliver(ctx context.Context, kind string, payload any) []integrations.WebhookDelivery {
	body, err := json.Marshal(map[string]any{"event": kind, "data": payload, "source": "hotline-platform"})
	if err != nil {
		return nil
	}
	ds, _ := m.hooks.Publish(ctx, kind, body)
	m.mu.Lock()
	for _, d := range ds {
		m.deliveries = append(m.deliveries, d.ID)
	}
	if n := len(m.deliveries); n > maxDeliveryLog {
		m.deliveries = append([]string(nil), m.deliveries[n-maxDeliveryLog:]...)
	}
	m.mu.Unlock()
	return ds
}

// deliveryView is a delivery with its payload as text and without secrets.
type deliveryView struct {
	ID              string    `json:"id"`
	SubscriptionID  string    `json:"subscription_id"`
	Event           string    `json:"event"`
	Sequence        uint64    `json:"sequence"`
	Timestamp       int64     `json:"timestamp"`
	Payload         string    `json:"payload"`
	SignatureHeader string    `json:"signature_header"`
	Attempts        int       `json:"attempts"`
	LastStatus      int       `json:"last_status,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	State           string    `json:"state"`
	NextRetryAt     time.Time `json:"next_retry_at,omitzero"`
	DeliveredAt     time.Time `json:"delivered_at,omitzero"`
}

func viewDelivery(d integrations.WebhookDelivery) deliveryView {
	return deliveryView{
		ID: d.ID, SubscriptionID: d.SubscriptionID, Event: d.Event, Sequence: d.Sequence, Timestamp: d.Timestamp,
		Payload: string(d.Payload), SignatureHeader: d.SignatureHeader, Attempts: d.Attempts, LastStatus: d.LastStatus,
		LastError: d.LastError, State: string(d.State), NextRetryAt: d.NextRetryAt, DeliveredAt: d.DeliveredAt,
	}
}

func (s *Service) routesIntegrations(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/integrations/overview", s.integOverview)
	mux.HandleFunc("GET /v1/integrations/blueprints", s.integBlueprints)
	mux.HandleFunc("GET /v1/integrations/actions", s.integActions)
	mux.HandleFunc("POST /v1/integrations/actions/{id}/execute", s.integExecute)
	mux.HandleFunc("POST /v1/integrations/faults", s.integFault)
	mux.HandleFunc("GET /v1/integrations/secrets", s.integSecrets)
	mux.HandleFunc("POST /v1/integrations/secrets/{id}/rotate", s.integRotate)
	mux.HandleFunc("GET /v1/integrations/webhooks", s.integWebhooks)
	mux.HandleFunc("POST /v1/integrations/webhooks/test", s.integWebhookTest)
	mux.HandleFunc("GET /v1/integrations/dlq", s.integDLQ)
	mux.HandleFunc("POST /v1/integrations/dlq/replay", s.integReplay)
	mux.HandleFunc("GET /v1/integrations/calls", s.integCalls)
}

func (s *Service) integOverview(w http.ResponseWriter, _ *http.Request) {
	m := s.v4.integ
	breakers := map[string]string{}
	for _, bp := range integrations.Blueprints() {
		breakers[bp.ID] = string(m.exec.BreakerFor(bp.ID).State())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "mock_only", "mock_host": opsapi.MockHost, "egress": false,
		"blueprints": integrations.Blueprints(), "actions": m.exec.List(), "breakers": breakers,
		"secrets": m.secrets.List(), "dlq": len(m.hooks.DLQ()),
	})
}

func (s *Service) integBlueprints(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, integrations.Blueprints())
}

func (s *Service) integActions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.integ.exec.List())
}

// integExecute runs a Data Action against the mock responder and returns
// the response together with the mock calls it made (retries included).
func (s *Service) integExecute(w http.ResponseWriter, r *http.Request) {
	m := s.v4.integ
	id := r.PathValue("id")
	if _, ok := m.exec.Get(id); !ok {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such data action")
		return
	}
	var body struct {
		Inputs map[string]any `json:"inputs"`
	}
	if !decode(w, r, &body) {
		return
	}
	before := len(m.mock.Calls())
	resp, err := m.exec.Invoke(r.Context(), opsapi.ActionRequest{ActionID: id, Inputs: body.Inputs, TraceID: "tester"})
	calls := m.mock.Calls()
	if before <= len(calls) {
		calls = calls[before:]
	}
	if err != nil && resp.Error == "" {
		resp.Error = err.Error()
	}
	m.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventIntegrationActionExecuted, ID: id,
		Data: map[string]any{"status": resp.Status, "latency_ms": resp.LatencyMs, "error": resp.Error}})
	writeJSON(w, http.StatusOK, map[string]any{"response": resp, "calls": calls,
		"breaker": string(m.exec.BreakerFor(mustAction(m, id).IntegrationID).State())})
}

func mustAction(m *integrationsModule, id string) integrations.DataAction {
	a, _ := m.exec.Get(id)
	return a
}

// integFault sets or clears a failure mode on a mock path (latency, HTTP
// status, timeout, broken JSON) so retries and circuit breakers show.
func (s *Service) integFault(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		PathPrefix    string `json:"path_prefix"`
		Clear         bool   `json:"clear"`
		LatencyMs     int    `json:"latency_ms"`
		Status        int    `json:"status"`
		Timeout       bool   `json:"timeout"`
		MalformedJSON bool   `json:"malformed_json"`
		FailFirstN    int    `json:"fail_first_n"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.PathPrefix == "" || body.PathPrefix[0] != '/' || len(body.PathPrefix) > 120 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "path_prefix must start with /")
		return
	}
	if body.LatencyMs < 0 || body.LatencyMs > 5000 || (body.Status != 0 && (body.Status < 400 || body.Status > 599)) || body.FailFirstN < 0 || body.FailFirstN > 20 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "latency 0..5000 ms, status 400..599, fail_first_n 0..20")
		return
	}
	m := s.v4.integ
	if body.Clear {
		m.mock.ClearFault(body.PathPrefix)
	} else {
		m.mock.SetFault(body.PathPrefix, integrations.FaultConfig{
			Latency: time.Duration(body.LatencyMs) * time.Millisecond, Status: body.Status, Timeout: body.Timeout,
			MalformedJSON: body.MalformedJSON, FailFirstN: body.FailFirstN,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"path_prefix": body.PathPrefix, "cleared": body.Clear})
}

func (s *Service) integSecrets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.integ.secrets.List())
}

// integRotate rotates a secret. Without a value the server makes one; the
// answer carries the new fingerprint only.
func (s *Service) integRotate(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Secret string `json:"secret"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Secret == "" {
		body.Secret = randomSecret()
	}
	if len(body.Secret) < 16 || len(body.Secret) > 256 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "secret must be 16..256 characters")
		return
	}
	p, err := s.v4.integ.secrets.Rotate(r.PathValue("id"), body.Secret)
	if err != nil {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such auth profile")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Service) integWebhooks(w http.ResponseWriter, _ *http.Request) {
	m := s.v4.integ
	m.mu.Lock()
	ids := append([]string(nil), m.deliveries...)
	subs := make([]map[string]any, 0, len(seedSubscriptions))
	for _, sd := range seedSubscriptions {
		if sub, ok := m.subs[sd.id]; ok {
			subs = append(subs, map[string]any{"subscription": sub, "label": sd.label})
		}
	}
	m.mu.Unlock()
	out := make([]deliveryView, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if d, ok := m.hooks.Delivery(ids[i]); ok {
			out = append(out, viewDelivery(d))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs, "deliveries": out})
}

// integWebhookTest sends a sample event to every subscriber.
func (s *Service) integWebhookTest(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Event string `json:"event"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Event == "" {
		body.Event = opsapi.EventQueueSLABreach
	}
	if !opsapi.ValidEventKind(body.Event) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown event kind")
		return
	}
	ds := s.v4.integ.deliver(r.Context(), body.Event, map[string]any{"test": true, "vq": "VQ_FIBER_TECH_DE"})
	out := make([]deliveryView, 0, len(ds))
	for _, d := range ds {
		out = append(out, viewDelivery(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) integDLQ(w http.ResponseWriter, _ *http.Request) {
	dlq := s.v4.integ.hooks.DLQ()
	out := make([]deliveryView, 0, len(dlq))
	for _, d := range dlq {
		out = append(out, viewDelivery(d))
	}
	writeJSON(w, http.StatusOK, out)
}

// integReplay redelivers one dead letter, or all of them without an id.
func (s *Service) integReplay(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		DeliveryID string `json:"delivery_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	m := s.v4.integ
	var ds []integrations.WebhookDelivery
	if body.DeliveryID != "" {
		d, err := m.hooks.Replay(r.Context(), body.DeliveryID)
		if err != nil {
			writeError(w, http.StatusNotFound, api.ErrNotFound, "no such dead letter")
			return
		}
		ds = []integrations.WebhookDelivery{d}
	} else {
		ds, _ = m.hooks.ReplayAll(r.Context())
	}
	m.mu.Lock()
	for _, d := range ds {
		delete(m.dlqSeen, d.ID)
	}
	m.mu.Unlock()
	out := make([]deliveryView, 0, len(ds))
	for _, d := range ds {
		out = append(out, viewDelivery(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) integCalls(w http.ResponseWriter, r *http.Request) {
	calls := s.v4.integ.mock.Calls()
	n := limit(r, 50, 200)
	if len(calls) > n {
		calls = calls[len(calls)-n:]
	}
	writeJSON(w, http.StatusOK, calls)
}
