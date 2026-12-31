package wallboard

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco"
)

func startTestCRM(t *testing.T) (*crm.Service, *httptest.Server, string) {
	t.Helper()
	svc, err := crm.New(crm.Config{
		PublicWrites: true,
		Clock:        telco.NewStepClock(telco.SeedTime, time.Second),
		Tokens:       telco.NewSequentialTokens("VOICE"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("crm"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(svc.APIHandler())
	t.Cleanup(ts.Close)
	return svc, ts, strings.TrimPrefix(ts.URL, "http://")
}

func TestVoiceSignedURLSimulatedAndCircuitBreaker(t *testing.T) {
	_, _, crmAddr := startTestCRM(t)
	s, err := New(Config{MaxClients: 2, CRMAddr: crmAddr},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("wb"))
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	// Without ElevenLabsAPIKeyFile -> zero-cost simulated mode, allowed: true, does not burn live calls.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/voice/signed-url", strings.NewReader(`{"agent":"l1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("signed-url = %d %s", rec.Code, rec.Body)
	}
	var body signedURLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Mode != "simulated" || !body.Allowed || body.AgentID != defaultElevenLabsAgentL1ID || body.Gate == nil || body.Gate.LiveCallsToday != 0 {
		t.Fatalf("unexpected simulated response: %+v", body)
	}

	// Trip the FinOps circuit breaker via /api/v1/crm/finops/budget.
	tripReq := httptest.NewRequest(http.MethodPatch, "/api/v1/crm/finops/budget", strings.NewReader(`{"voice_enabled":false}`))
	tripReq.Header.Set("Content-Type", "application/json")
	tripRec := httptest.NewRecorder()
	h.ServeHTTP(tripRec, tripReq)
	if tripRec.Code != http.StatusOK {
		t.Fatalf("trip budget = %d %s", tripRec.Code, tripRec.Body)
	}

	// Signed URL now returns allowed: false and gate reason voice_disabled.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/voice/signed-url", strings.NewReader(`{"agent":"l2"}`))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	var body2 signedURLResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &body2); err != nil {
		t.Fatal(err)
	}
	if body2.Mode != "simulated" || body2.Allowed || body2.Reason != omni.GateVoiceDisabled || body2.AgentID != defaultElevenLabsAgentL2ID {
		t.Fatalf("expected tripped circuit breaker response, got %+v", body2)
	}
}

func TestVoiceSignedURLLiveElevenLabsBridge(t *testing.T) {
	_, _, crmAddr := startTestCRM(t)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "xi-key")
	writeFile(t, keyFile, "test-elevenlabs-key-value\n")

	var gotKey, gotAgent string
	fakeEL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("xi-api-key")
		gotAgent = r.URL.Query().Get("agent_id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"signed_url":"wss://api.elevenlabs.io/v1/convai/conversation?signature=ok"}`)
	}))
	defer fakeEL.Close()

	s, err := New(Config{
		MaxClients:           2,
		CRMAddr:              crmAddr,
		ElevenLabsAPIKeyFile: keyFile,
		ElevenLabsAgentL1ID:  "agent_custom_l1",
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("wb"))
	if err != nil {
		t.Fatal(err)
	}
	s.voiceBaseURL = fakeEL.URL

	req := httptest.NewRequest(http.MethodPost, "/api/v1/voice/signed-url", strings.NewReader(`{"agent":"l1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("live signed-url = %d %s", rec.Code, rec.Body)
	}
	var resp signedURLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Mode != "live_elevenlabs" || !resp.Allowed || !strings.HasPrefix(resp.SignedURL, "wss://api.elevenlabs.io/") || resp.MaxCallSecs <= 0 {
		t.Fatalf("unexpected live response: %+v", resp)
	}
	if gotKey != "test-elevenlabs-key-value" || gotAgent != "agent_custom_l1" {
		t.Errorf("upstream got key=%q agent=%q", gotKey, gotAgent)
	}
	if resp.Gate == nil || resp.Gate.LiveCallsToday != 1 {
		t.Errorf("expected live call counter incremented to 1, got %+v", resp.Gate)
	}
}

func TestVoiceWebhookHMACAndAuthBypass(t *testing.T) {
	_, _, crmAddr := startTestCRM(t)
	dir := t.TempDir()
	secret := "whsec_test_hmac_secret_1234567890"
	secretFile := filepath.Join(dir, "webhook-secret")
	writeFile(t, secretFile, secret+"\n")

	authCfg := AuthConfig{
		UsersFile:      filepath.Join(dir, "users"),
		SessionKeyFile: filepath.Join(dir, "session-key"),
		SessionTTL:     time.Hour,
		SecureCookie:   true,
		LoginBurst:     5,
		LoginEvery:     12 * time.Second,
	}
	writeFile(t, authCfg.UsersFile, usersFile(t, testPassword))
	writeFile(t, authCfg.SessionKeyFile, keyA+"\n")

	now := telco.SeedTime

	// 1. Without webhook secret file -> 503 when auth is off, 401 when auth is on without session.
	sNoSec, err := New(Config{MaxClients: 2, CRMAddr: crmAddr},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("wb"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	sNoSec.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/voice/webhook", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("webhook without secret = %d, want 503", rec.Code)
	}

	// 2. With auth enabled + webhook secret file configured:
	//    - /api/v1/voice/signed-url still requires login (401).
	//    - /api/v1/voice/webhook bypasses cookie auth, verifies HMAC, forwards to crm-service.
	sAuth, err := New(Config{
		MaxClients:                  2,
		CRMAddr:                     crmAddr,
		Auth:                        authCfg,
		ElevenLabsWebhookSecretFile: secretFile,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("wb"))
	if err != nil {
		t.Fatal(err)
	}
	sAuth.voiceNow = func() time.Time { return now }
	h := sAuth.Handler()

	// Signed-url must require authentication.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/voice/signed-url", strings.NewReader(`{}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated signed-url = %d, want 401", rec.Code)
	}

	payload := []byte(`{"type":"post_call_transcription","event_timestamp":1797843600,"data":{"agent_id":"agent_3501maez09pzfnkbzdp0rganpv8g","conversation_id":"conv_signed_001","transcript":[{"role":"user"},{"role":"agent"}],"metadata":{"call_duration_secs":90,"cost":546,"charging":{"call_charge":546,"llm_price":0.008,"llm_usage":{"initiated_generation":{"model_usage":{"gemini-3.5-flash":{"input":{"tokens":9000},"output_total":{"tokens":800}}}}}}},"analysis":{"call_successful":"success","transcript_summary":"Verified signed webhook call."}}}`)

	// Invalid signature -> 401.
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/voice/webhook", strings.NewReader(string(payload)))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set(omni.ElevenLabsSignatureHeader, "t=1797843600,v0=deadbeef")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad webhook signature = %d, want 401", rec.Code)
	}

	// Valid signature -> 200 and recorded in crm-service as elevenlabs_live!
	goodReq := httptest.NewRequest(http.MethodPost, "/api/v1/voice/webhook", strings.NewReader(string(payload)))
	goodReq.Header.Set("Content-Type", "application/json")
	goodReq.Header.Set(omni.ElevenLabsSignatureHeader, omni.SignElevenLabsWebhook(secret, payload, now))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, goodReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid signed webhook = %d %s", rec.Code, rec.Body)
	}
	var booked omni.CallCostRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &booked); err != nil {
		t.Fatal(err)
	}
	if booked.Source != omni.SourceElevenLabsLive || !booked.CountsAgainstBudget || booked.ConversationID != "conv_signed_001" {
		t.Fatalf("unexpected webhook record: %+v", booked)
	}
}

func TestCRMProxyBlocksInternalVoiceRoutesAndServesWaveDPages(t *testing.T) {
	h := crmService(t, "127.0.0.1:1").crmProxy()
	for _, p := range []string{"/api/v1/crm/internal", "/api/v1/crm/internal/voice/gate", "/api/v1/crm/internal/voice/webhook"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{}`)))
		if rec.Code != http.StatusNotFound {
			t.Errorf("proxy %s = %d, want 404", p, rec.Code)
		}
	}

	web := webService(t, site)
	for _, page := range []string{"/workspace", "/voice", "/finops"} {
		rec := get(web, page)
		if rec.Code != http.StatusOK || rec.Body.String() != "<html>" {
			t.Errorf("page %s = %d %q", page, rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "wss://api.elevenlabs.io") {
			t.Errorf("page %s missing wss://api.elevenlabs.io in CSP", page)
		}
		// Live voice on /voice needs the microphone.
		if got := rec.Header().Get("Permissions-Policy"); !strings.Contains(got, "microphone=(self)") {
			t.Errorf("page %s: Permissions-Policy = %q", page, got)
		}
	}
}
