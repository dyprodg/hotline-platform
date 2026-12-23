package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

func TestMockResponderNeedsNoNetwork(t *testing.T) {
	mock := NewMockResponder()
	RegisterBlueprintRoutes(mock)

	exec := NewExecutor(mock)
	for _, action := range DefaultDataActions() {
		if err := exec.Register(action); err != nil {
			t.Fatalf("register %s: %v", action.ID, err)
		}
	}

	ctx := context.Background()

	// 1. HelvetiaTel CRM
	resp, err := exec.Invoke(ctx, api.ActionRequest{
		ActionID: "da_crm_customer_lookup",
		Inputs:   map[string]any{"customer_id": "C-0012"},
	})
	if err != nil {
		t.Fatalf("crm lookup failed: %v", err)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	if resp.Outputs["name"] != "Lukas Berger" || resp.Outputs["segment"] != "business" || resp.Outputs["open_cases"] != 2 {
		t.Fatalf("unexpected crm outputs: %#v", resp.Outputs)
	}

	// 2. Salesforce Query
	sfResp, err := exec.Invoke(ctx, api.ActionRequest{
		ActionID: "da_salesforce_account_query",
		Inputs:   map[string]any{"soql": "SELECT Id, Name FROM Account"},
	})
	if err != nil {
		t.Fatalf("salesforce lookup failed: %v", err)
	}
	if sfResp.Outputs["first_name"] != "Helvetia Fiber AG" {
		t.Fatalf("unexpected salesforce outputs: %#v", sfResp.Outputs)
	}

	// 3. ServiceNow Table API
	snResp, err := exec.Invoke(ctx, api.ActionRequest{ActionID: "da_servicenow_incidents"})
	if err != nil {
		t.Fatalf("servicenow lookup failed: %v", err)
	}
	if snResp.Outputs["count"] != 2 || snResp.Outputs["first_number"] != "INC0010421" {
		t.Fatalf("unexpected servicenow outputs: %#v", snResp.Outputs)
	}

	// 4. HubSpot CRM Search
	hsResp, err := exec.Invoke(ctx, api.ActionRequest{
		ActionID: "da_hubspot_contact_search",
		Inputs:   map[string]any{"email": "mara.keller@example.ch"},
	})
	if err != nil {
		t.Fatalf("hubspot lookup failed: %v", err)
	}
	if hsResp.Outputs["contact_id"] != "849201" || hsResp.Outputs["email"] != "mara.keller@example.ch" {
		t.Fatalf("unexpected hubspot outputs: %#v", hsResp.Outputs)
	}

	// 5. SAP OData
	sapResp, err := exec.Invoke(ctx, api.ActionRequest{ActionID: "da_sap_business_partner"})
	if err != nil {
		t.Fatalf("sap lookup failed: %v", err)
	}
	if sapResp.Outputs["partner_id"] != "100042" || sapResp.Outputs["full_name"] != "SwissGrid Telecom AG" {
		t.Fatalf("unexpected sap outputs: %#v", sapResp.Outputs)
	}
}

func TestNonMockHostBlocked(t *testing.T) {
	mock := NewMockResponder()
	client := NewMockHTTPClient(mock, 2*time.Second)

	for _, target := range []string{
		"https://example.com/api",
		"https://api.salesforce.com/services/data/v61.0/query",
		"http://127.0.0.1:8080/health",
		"https://169.254.169.254/latest/meta-data/",
	} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("new request %s: %v", target, err)
		}
		resp, err := client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrNonMockHost) {
			t.Fatalf("target %s: expected ErrNonMockHost, got %v", target, err)
		}
	}

	// Also verify MockResponder itself refuses non-mock hosts.
	req, _ := http.NewRequest(http.MethodGet, "https://example.org/", nil)
	resp, err := mock.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrNonMockHost) {
		t.Fatalf("direct RoundTrip expected ErrNonMockHost, got %v", err)
	}

	// WebhookHub must refuse non-mock subscription URLs.
	hub := NewWebhookHub(mock)
	if _, err := hub.Subscribe("sub-ext", "https://example.com/hook", []string{"*"}, "sec"); !errors.Is(err, ErrNonMockHost) {
		t.Fatalf("webhook subscribe expected ErrNonMockHost, got %v", err)
	}
}

func TestEgressBlocksPrivateRanges(t *testing.T) {
	guard := &EgressGuard{AllowMockHost: true}
	ctrl := guard.ControlFunc()

	cases := []struct {
		addr    string
		blocked bool
	}{
		{"127.0.0.1:443", true},
		{"127.0.1.1:443", true},
		{"0.0.0.0:443", true},
		{"10.0.0.1:443", true},
		{"172.16.5.4:443", true},
		{"192.168.1.10:443", true},
		{"100.64.0.1:443", true},
		{"169.254.169.254:443", true},
		{"224.0.0.1:443", true},
		{"240.0.0.1:443", true},
		{"[::1]:443", true},
		{"[::]:443", true},
		{"[fe80::1]:443", true},
		{"[fc00::1]:443", true},
		{"[fd12:3456::1]:443", true},
		{"[::ffff:127.0.0.1]:443", true},
		{"[::ffff:10.0.0.1]:443", true},
		{"[::ffff:8.8.8.8]:443", true},
		{"[64:ff9b::192.0.2.1]:443", true},
		{"[ff02::1]:443", true},
		{"93.184.216.34:443", false},
		{"[2606:2800:220:1:248:1893:25c8:1946]:443", false},
	}

	for _, tc := range cases {
		err := ctrl("tcp", tc.addr, nil)
		if tc.blocked && !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("addr %s: expected ErrBlockedAddress, got %v", tc.addr, err)
		}
		if !tc.blocked && err != nil {
			t.Errorf("addr %s: expected allowed, got %v", tc.addr, err)
		}
	}

	for _, host := range []string{"localhost", "api.localhost", "crm.default.svc", "crm.default.svc.cluster.local", "metadata.google.internal"} {
		if !IsBlockedHost(host) {
			t.Errorf("host %s: expected blocked", host)
		}
	}

	// Verify URL validation rules.
	if err := guard.CheckURL("https://user:pass@example.com/a"); err == nil {
		t.Error("expected userinfo URL to be rejected")
	}
	if err := guard.CheckURL("http://example.com/a"); err == nil {
		t.Error("expected http URL to be rejected")
	}
	if err := guard.CheckURL("https://example.com:8443/a"); err == nil {
		t.Error("expected non-443 port to be rejected")
	}
	if err := guard.CheckURL("https://" + api.MockHost + "/v1/customers/C-0012"); err != nil {
		t.Errorf("expected mock host URL to be allowed: %v", err)
	}

	// Verify redirects are never followed.
	if err := NoRedirect(nil, nil); !errors.Is(err, ErrRedirectBlocked) {
		t.Errorf("expected ErrRedirectBlocked, got %v", err)
	}
}

func TestTemplateEscaping(t *testing.T) {
	vars := map[string]any{
		"base_url": "https://" + api.MockHost,
		"input": map[string]any{
			"id":     "a/b?c=1&d=2",
			"query":  "foo bar & baz=1",
			"name":   "Alice \"O'Brien\"\nnewline",
			"count":  42,
			"header": "ok\r\nX-Injected: evil",
		},
	}

	renderedURL, err := RenderURL("{{base_url}}/v1/items/{{input.id}}?q={{input.query}}", vars)
	if err != nil {
		t.Fatalf("RenderURL failed: %v", err)
	}
	if strings.Contains(renderedURL, "/v1/items/a/b") {
		t.Fatalf("path segment was not escaped: %s", renderedURL)
	}
	if !strings.Contains(renderedURL, "a%2Fb%3Fc=1&d=2") && !strings.Contains(renderedURL, "a%2Fb%3Fc%3D1%26d%3D2") {
		t.Fatalf("unexpected escaped path: %s", renderedURL)
	}
	if !strings.Contains(renderedURL, "q=foo+bar+%26+baz%3D1") {
		t.Fatalf("unexpected escaped query: %s", renderedURL)
	}

	body, err := RenderBody(`{"name":"{{input.name}}","count":{{input.count}}}`, vars)
	if err != nil {
		t.Fatalf("RenderBody failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("rendered body is not valid JSON (%s): %v", body, err)
	}
	if parsed["name"] != "Alice \"O'Brien\"\nnewline" || parsed["count"] != float64(42) {
		t.Fatalf("unexpected parsed body: %#v", parsed)
	}

	if _, err := RenderHeaders(map[string]string{"X-Note": "{{input.header}}"}, vars); !errors.Is(err, ErrHeaderInjection) {
		t.Fatalf("expected ErrHeaderInjection for CRLF header value, got %v", err)
	}

	// JSONPath subset checks.
	doc := map[string]any{
		"customer": map[string]any{"name": "Lukas", "segment": "business"},
		"cases": []any{
			map[string]any{"id": "CASE-1"},
			map[string]any{"id": "CASE-2"},
		},
	}
	if v, err := EvalJSONPath(doc, "$.customer.name"); err != nil || v != "Lukas" {
		t.Fatalf("$.customer.name => (%v, %v)", v, err)
	}
	if v, err := EvalJSONPath(doc, "$.cases[0].id"); err != nil || v != "CASE-1" {
		t.Fatalf("$.cases[0].id => (%v, %v)", v, err)
	}
	if v, err := EvalJSONPath(doc, "$.cases[*].id"); err != nil {
		t.Fatalf("$.cases[*].id error: %v", err)
	} else {
		list := v.([]any)
		if len(list) != 2 || list[0] != "CASE-1" || list[1] != "CASE-2" {
			t.Fatalf("$.cases[*].id => %#v", list)
		}
	}
	if v, err := EvalJSONPath(doc, "$.cases.length()"); err != nil || v != 2 {
		t.Fatalf("$.cases.length() => (%v, %v)", v, err)
	}
}

func TestSecretsNeverSerialized(t *testing.T) {
	const rawSecret = "sk-super-secret-value-99999"

	store := NewSecretStore()
	input := AuthProfileInput{
		ID:      "auth_crm_bearer",
		Name:    "CRM Bearer",
		Type:    AuthBearer,
		Backend: AuthBackendMemory,
		Secret:  rawSecret,
	}
	if strings.Contains(fmt.Sprintf("%v %#v", input, input), rawSecret) {
		t.Fatal("AuthProfileInput leaked raw secret via fmt")
	}

	prof, err := store.Put(input)
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if !strings.HasPrefix(prof.Fingerprint, "sha256:") {
		t.Fatalf("expected sha256 fingerprint, got %q", prof.Fingerprint)
	}

	b, err := json.Marshal(prof)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if strings.Contains(string(b), rawSecret) {
		t.Fatalf("serialized AuthProfile leaked raw secret: %s", b)
	}
	if strings.Contains(fmt.Sprintf("%+v", prof), rawSecret) {
		t.Fatal("AuthProfile leaked raw secret via verbose formatting")
	}

	// Ensure MockResponder call log redacts Authorization and X-Api-Key.
	mock := NewMockResponder()
	RegisterBlueprintRoutes(mock)
	exec := NewExecutor(mock, WithSecretStore(store))
	action := DefaultDataActions()[0]
	action.AuthProfileID = prof.ID
	_ = exec.Register(action)

	if _, err := exec.Invoke(context.Background(), api.ActionRequest{
		ActionID: action.ID,
		Inputs:   map[string]any{"customer_id": "C-0012"},
	}); err != nil {
		t.Fatalf("invoke failed: %v", err)
	}
	calls := mock.Calls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 recorded call, got %d", len(calls))
	}
	if got := calls[0].Headers["Authorization"]; got != "[REDACTED]" {
		t.Fatalf("expected redacted Authorization header, got %q", got)
	}

	// Recursive map redaction.
	redacted := RedactMap(map[string]any{
		"ok":     "visible",
		"secret": rawSecret,
		"nested": map[string]any{"api_key": rawSecret, "keep": 1},
	})
	rawJSON, _ := json.Marshal(redacted)
	if strings.Contains(string(rawJSON), rawSecret) {
		t.Fatalf("RedactMap leaked secret: %s", rawJSON)
	}
}

func TestWebhookSignatureAndRotation(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	mock := NewMockResponder()

	var mu sync.Mutex
	var gotHeaders []http.Header
	mock.HandleExact(http.MethodPost, "/hooks/ops", func(req *http.Request, _ []byte) (int, any) {
		mu.Lock()
		gotHeaders = append(gotHeaders, req.Header.Clone())
		mu.Unlock()
		return http.StatusOK, map[string]any{"ok": true}
	})

	hub := NewWebhookHub(mock, WithWebhookClock(func() time.Time { return now }))
	sub, err := hub.Subscribe("sub-1", "https://"+api.MockHost+"/hooks/ops", []string{"queue.*"}, "old-secret")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if strings.Contains(fmt.Sprintf("%+v", sub), "old-secret") {
		t.Fatal("subscription leaked secret")
	}

	body := []byte(`{"vq":"VQ_FIBER_TECH_DE"}`)

	// 1. Single signature before rotation.
	d1, err := hub.Publish(context.Background(), api.EventQueueSLABreach, body)
	if err != nil || len(d1) != 1 || d1[0].State != DeliveryDelivered {
		t.Fatalf("publish 1 failed: %v %+v", err, d1)
	}
	if !VerifyWebhookSignature(d1[0].SignatureHeader, "old-secret", d1[0].Timestamp, body) {
		t.Fatal("old-secret failed to verify initial signature")
	}
	if strings.Contains(d1[0].SignatureHeader, ",") {
		t.Fatalf("expected single signature before rotation, got %q", d1[0].SignatureHeader)
	}

	// 2. Rotate secret with 1h grace window -> dual signatures!
	if _, err := hub.RotateSecret("sub-1", "new-secret", time.Hour); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	now = now.Add(5 * time.Minute)
	d2, err := hub.Publish(context.Background(), api.EventQueueSLABreach, body)
	if err != nil || len(d2) != 1 {
		t.Fatalf("publish 2 failed: %v %+v", err, d2)
	}
	if !strings.Contains(d2[0].SignatureHeader, ",") {
		t.Fatalf("expected dual signatures during rotation, got %q", d2[0].SignatureHeader)
	}
	if !VerifyWebhookSignature(d2[0].SignatureHeader, "new-secret", d2[0].Timestamp, body) {
		t.Fatal("new-secret failed to verify dual signature")
	}
	if !VerifyWebhookSignature(d2[0].SignatureHeader, "old-secret", d2[0].Timestamp, body) {
		t.Fatal("old-secret failed to verify dual signature during grace window")
	}

	// 3. After grace window expires -> only new signature.
	now = now.Add(2 * time.Hour)
	d3, err := hub.Publish(context.Background(), api.EventQueueSLABreach, body)
	if err != nil || len(d3) != 1 {
		t.Fatalf("publish 3 failed: %v %+v", err, d3)
	}
	if !VerifyWebhookSignature(d3[0].SignatureHeader, "new-secret", d3[0].Timestamp, body) {
		t.Fatal("new-secret failed to verify after grace window")
	}
	if VerifyWebhookSignature(d3[0].SignatureHeader, "old-secret", d3[0].Timestamp, body) {
		t.Fatal("old-secret must not verify after grace window")
	}

	// Verify required headers were sent on the wire.
	mu.Lock()
	defer mu.Unlock()
	if len(gotHeaders) != 3 {
		t.Fatalf("expected 3 deliveries, got %d", len(gotHeaders))
	}
	if gotHeaders[0].Get("X-Hotline-Delivery") == "" || gotHeaders[0].Get("X-Hotline-Timestamp") == "" {
		t.Fatalf("missing required webhook headers: %v", gotHeaders[0])
	}
}

func TestRetryThenDLQThenReplay(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	mock := NewMockResponder()
	mock.HandleExact(http.MethodPost, "/hooks/retry", func(_ *http.Request, _ []byte) (int, any) {
		return http.StatusOK, map[string]any{"ok": true}
	})
	mock.SetFault("/hooks/retry", FaultConfig{Status: http.StatusInternalServerError})

	hub := NewWebhookHub(mock,
		WithWebhookClock(func() time.Time { return now }),
		WithWebhookJitter(func(time.Duration) time.Duration { return 0 }),
	)
	if _, err := hub.Subscribe("sub-r", "https://"+api.MockHost+"/hooks/retry", []string{"*"}, "sec"); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// Attempt 1 fails immediately -> retrying.
	pub, err := hub.Publish(context.Background(), api.EventAlertFired, []byte(`{"id":"a1"}`))
	if err != nil || len(pub) != 1 {
		t.Fatalf("publish failed: %v %+v", err, pub)
	}
	delID := pub[0].ID
	if pub[0].State != DeliveryRetrying || pub[0].Attempts != 1 {
		t.Fatalf("expected retrying attempt 1, got %+v", pub[0])
	}

	// Advance through remaining 7 attempts (total 8 -> DLQ).
	for attempt := 2; attempt <= MaxWebhookAttempts; attempt++ {
		del, _ := hub.Delivery(delID)
		now = del.NextRetryAt
		processed := hub.ProcessRetries(context.Background())
		if processed != 1 {
			t.Fatalf("attempt %d: expected 1 retry processed, got %d", attempt, processed)
		}
	}

	dlq := hub.DLQ()
	if len(dlq) != 1 || dlq[0].ID != delID || dlq[0].Attempts != MaxWebhookAttempts || dlq[0].State != DeliveryDLQ {
		t.Fatalf("expected 1 DLQ entry after %d attempts, got %+v", MaxWebhookAttempts, dlq)
	}

	// Clear fault and verify single replay succeeds.
	mock.ClearFault("/hooks/retry")
	replayed, err := hub.Replay(context.Background(), delID)
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	if replayed.State != DeliveryDelivered || replayed.LastStatus != http.StatusOK {
		t.Fatalf("expected delivered after replay, got %+v", replayed)
	}
	if len(hub.DLQ()) != 0 {
		t.Fatalf("expected empty DLQ after replay, got %d", len(hub.DLQ()))
	}

	// Verify batch ReplayAll.
	mock.SetFault("/hooks/retry", FaultConfig{Status: http.StatusTooManyRequests})
	p2, _ := hub.Publish(context.Background(), api.EventAlertFired, []byte(`{"id":"a2"}`))
	p3, _ := hub.Publish(context.Background(), api.EventAlertFired, []byte(`{"id":"a3"}`))
	for i := 2; i <= MaxWebhookAttempts; i++ {
		now = now.Add(2 * time.Hour)
		hub.ProcessRetries(context.Background())
	}
	if len(hub.DLQ()) != 2 {
		t.Fatalf("expected 2 items in DLQ (%s, %s), got %d", p2[0].ID, p3[0].ID, len(hub.DLQ()))
	}
	mock.ClearFault("/hooks/retry")
	batch, err := hub.ReplayAll(context.Background())
	if err != nil || len(batch) != 2 {
		t.Fatalf("ReplayAll failed: err=%v len=%d", err, len(batch))
	}
	if len(hub.DLQ()) != 0 {
		t.Fatalf("expected empty DLQ after ReplayAll, got %d", len(hub.DLQ()))
	}
}

func TestCircuitBreakerOpensAndRecovers(t *testing.T) {
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	mock := NewMockResponder()
	RegisterBlueprintRoutes(mock)
	mock.SetFault("/v1/customers/", FaultConfig{Status: http.StatusInternalServerError})

	exec := NewExecutor(mock,
		WithClock(func() time.Time { return now }),
		WithSleep(func(context.Context, time.Duration) error { return nil }),
	)
	action := DefaultDataActions()[0]
	action.Retry = RetryPolicy{Max: 0} // 1 attempt per invoke
	_ = exec.Register(action)

	req := api.ActionRequest{
		ActionID: action.ID,
		Inputs:   map[string]any{"customer_id": "C-0012"},
	}

	// 5 consecutive failures open the breaker.
	for i := 1; i <= DefaultBreakerThreshold; i++ {
		if _, err := exec.Invoke(context.Background(), req); err == nil {
			t.Fatalf("failure %d: expected error", i)
		}
	}
	cb := exec.BreakerFor(action.IntegrationID)
	if cb.State() != BreakerOpen {
		t.Fatalf("expected breaker open, got %s", cb.State())
	}

	// Subsequent call fast-fails with ErrCircuitOpen before hitting mock.
	callsBefore := len(mock.Calls())
	if _, err := exec.Invoke(context.Background(), req); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}
	if len(mock.Calls()) != callsBefore {
		t.Fatal("open circuit breaker must not dispatch mock request")
	}

	// Advance clock by 30s -> half-open probe fails -> re-opens.
	now = now.Add(DefaultBreakerResetTimeout)
	if cb.State() != BreakerHalfOpen {
		t.Fatalf("expected half_open after 30s, got %s", cb.State())
	}
	if _, err := exec.Invoke(context.Background(), req); err == nil {
		t.Fatal("expected probe failure while fault active")
	}
	if cb.State() != BreakerOpen {
		t.Fatalf("expected breaker to re-open after failed probe, got %s", cb.State())
	}

	// Advance another 30s, clear fault -> half-open probe succeeds -> closed.
	now = now.Add(DefaultBreakerResetTimeout)
	mock.ClearFault("/v1/customers/")
	resp, err := exec.Invoke(context.Background(), req)
	if err != nil {
		t.Fatalf("recovery probe failed: %v", err)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("expected 200 on recovery, got %d", resp.Status)
	}
	if cb.State() != BreakerClosed {
		t.Fatalf("expected breaker closed after recovery, got %s", cb.State())
	}
}

func TestFaultInjectionModes(t *testing.T) {
	mock := NewMockResponder()
	RegisterBlueprintRoutes(mock)
	exec := NewExecutor(mock, WithSleep(func(context.Context, time.Duration) error { return nil }))
	action := DefaultDataActions()[0]
	_ = exec.Register(action)
	req := api.ActionRequest{ActionID: action.ID, Inputs: map[string]any{"customer_id": "C-0012"}}

	// Malformed JSON
	mock.SetFault("/v1/customers/", FaultConfig{MalformedJSON: true})
	if _, err := exec.Invoke(context.Background(), req); err == nil || !strings.Contains(err.Error(), "malformed JSON") {
		t.Fatalf("expected malformed JSON error, got %v", err)
	}

	// Timeout
	mock.SetFault("/v1/customers/", FaultConfig{Timeout: true})
	if _, err := exec.Invoke(context.Background(), req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// FailFirstN recovers via retries
	mock.SetFault("/v1/customers/", FaultConfig{Status: http.StatusTooManyRequests, FailFirstN: 2})
	resp, err := exec.Invoke(context.Background(), req)
	if err != nil || resp.Status != http.StatusOK {
		t.Fatalf("expected retry recovery after 2x429, got resp=%+v err=%v", resp, err)
	}
}
