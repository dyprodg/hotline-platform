package wallboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/omni"
)

const (
	defaultElevenLabsBaseURL       = "https://api.elevenlabs.io"
	defaultElevenLabsAgentL1ID     = "agent_3501maez09pzfnkbzdp0rganpv8g"
	defaultElevenLabsAgentL2ID     = "agent_1801maeyzh4we7esmsq9qg31begn"
	defaultElevenLabsCallerAgentID = "agent_6901mafkb50sek3r65ss7zwyc4fa"

	voiceTimeout        = 10 * time.Second
	voiceMaxBody        = 4 << 10
	voiceMaxWebhookBody = 1 << 20
	voiceMaxRespBody    = 256 << 10
)

func newVoiceHTTPClient() *http.Client {
	return &http.Client{
		Timeout: voiceTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *Service) routesVoice(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/voice/signed-url", s.voiceSignedURL)
	mux.HandleFunc("POST /api/v1/voice/webhook", s.voiceWebhook)
}

type signedURLRequest struct {
	Agent string `json:"agent"` // "l1" | "l2" | "caller"
}

type signedURLResponse struct {
	Mode        string                `json:"mode"` // "simulated" | "live_elevenlabs"
	Allowed     bool                  `json:"allowed"`
	Reason      string                `json:"reason,omitempty"`
	SignedURL   string                `json:"signed_url,omitempty"`
	AgentID     string                `json:"agent_id,omitempty"`
	MaxCallSecs int64                 `json:"max_call_secs,omitempty"`
	Gate        *omni.VoiceGateResult `json:"gate,omitempty"`
}

func (s *Service) resolveVoiceAgent(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "l2":
		if s.cfg.ElevenLabsAgentL2ID != "" {
			return s.cfg.ElevenLabsAgentL2ID
		}
		return defaultElevenLabsAgentL2ID
	case "caller":
		if s.cfg.ElevenLabsCallerAgentID != "" {
			return strings.TrimSpace(s.cfg.ElevenLabsCallerAgentID)
		}
		return defaultElevenLabsCallerAgentID
	default:
		if s.cfg.ElevenLabsAgentL1ID != "" {
			return s.cfg.ElevenLabsAgentL1ID
		}
		return defaultElevenLabsAgentL1ID
	}
}

func (s *Service) voiceSignedURL(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, voiceMaxBody)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	var req signedURLRequest
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	agentID := s.resolveVoiceAgent(req.Agent)

	// 1. Check the hard FinOps budget circuit breaker in crm-service.
	hasAPIKey := strings.TrimSpace(s.cfg.ElevenLabsAPIKeyFile) != ""
	checkOnly := !hasAPIKey || agentID == ""
	gate, err := s.callCRMGate(r.Context(), UserFrom(r.Context()), checkOnly)
	if err != nil {
		s.log.Warn("voice budget gate unreachable, falling back to zero-cost simulator", "err", err)
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: false,
			Reason:  "crm_gate_unavailable",
			AgentID: agentID,
		})
		return
	}
	if !gate.Allowed {
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: false,
			Reason:  gate.Reason,
			AgentID: agentID,
			Gate:    &gate,
		})
		return
	}

	// 2. No ElevenLabs API key file mounted -> clean zero-cost simulator mode.
	if !hasAPIKey {
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: true,
			Reason:  "ElevenLabs API key not mounted; running zero-cost interactive simulator",
			AgentID: agentID,
			Gate:    &gate,
		})
		return
	}
	if agentID == "" {
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: true,
			Reason:  "Requested ElevenLabs agent is not configured; running zero-cost interactive simulator",
			Gate:    &gate,
		})
		return
	}

	// 3. Read secret from mounted file (never logged!) and mint signed URL.
	apiKey, err := readSecretFile(s.cfg.ElevenLabsAPIKeyFile)
	if err != nil {
		s.log.Warn("elevenlabs api key unreadable, falling back to simulator", "err", err)
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: true,
			Reason:  "ElevenLabs API key file unavailable; running zero-cost interactive simulator",
			AgentID: agentID,
			Gate:    &gate,
		})
		return
	}

	signedURL, err := s.fetchElevenLabsSignedURL(r.Context(), apiKey, agentID)
	if err != nil {
		s.log.Warn("elevenlabs signed-url request failed, falling back to simulator", "err", err)
		writeVoiceJSON(w, signedURLResponse{
			Mode:    "simulated",
			Allowed: false,
			Reason:  "elevenlabs_unavailable",
			AgentID: agentID,
			Gate:    &gate,
		})
		return
	}

	writeVoiceJSON(w, signedURLResponse{
		Mode:        "live_elevenlabs",
		Allowed:     true,
		SignedURL:   signedURL,
		AgentID:     agentID,
		MaxCallSecs: gate.MaxCallSecs,
		Gate:        &gate,
	})
}

func (s *Service) callCRMGate(ctx context.Context, user string, checkOnly bool) (omni.VoiceGateResult, error) {
	if s.cfg.CRMAddr == "" {
		return omni.VoiceGateResult{}, fmt.Errorf("crm service not configured")
	}
	u := (&url.URL{Scheme: "http", Host: s.cfg.CRMAddr, Path: "/v1/internal/voice/gate"}).String()
	body := `{"check_only":false}`
	if checkOnly {
		body = `{"check_only":true}`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(body))
	if err != nil {
		return omni.VoiceGateResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if user == "" {
		user = "wallboard-voice"
	}
	req.Header.Set(userHeader, user)

	resp, err := s.voiceClient.Do(req)
	if err != nil {
		return omni.VoiceGateResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, voiceMaxRespBody))
		return omni.VoiceGateResult{}, fmt.Errorf("crm gate status %d", resp.StatusCode)
	}
	var gate omni.VoiceGateResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, voiceMaxRespBody)).Decode(&gate); err != nil {
		return omni.VoiceGateResult{}, err
	}
	return gate, nil
}

func (s *Service) fetchElevenLabsSignedURL(ctx context.Context, apiKey, agentID string) (string, error) {
	base := strings.TrimRight(s.voiceBaseURL, "/")
	endpoint := base + "/v1/convai/conversation/get-signed-url?agent_id=" + url.QueryEscape(agentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("xi-api-key", apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.voiceClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, voiceMaxRespBody))
		return "", fmt.Errorf("elevenlabs status %d", resp.StatusCode)
	}
	var payload struct {
		SignedURL string `json:"signed_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, voiceMaxRespBody)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.SignedURL == "" {
		return "", fmt.Errorf("elevenlabs response missing signed_url")
	}
	return payload.SignedURL, nil
}

// voiceWebhook receives post-call transcription webhooks from ElevenLabs,
// verifies the HMAC-SHA256 ElevenLabs-Signature header, and forwards verified
// payloads to crm-service for live FinOps ledger & budget ingestion.
func (s *Service) voiceWebhook(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(s.cfg.ElevenLabsWebhookSecretFile) == "" {
		jsonError(w, http.StatusServiceUnavailable, "elevenlabs webhook not configured")
		return
	}
	secret, err := readSecretFile(s.cfg.ElevenLabsWebhookSecretFile)
	if err != nil {
		s.log.Warn("elevenlabs webhook secret unreadable", "err", err)
		jsonError(w, http.StatusServiceUnavailable, "elevenlabs webhook secret unavailable")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, voiceMaxWebhookBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "webhook body too large")
		return
	}

	sig := r.Header.Get(omni.ElevenLabsSignatureHeader)
	if err := omni.VerifyElevenLabsWebhook(secret, sig, body, s.voiceNow()); err != nil {
		s.log.Warn("elevenlabs webhook signature rejected")
		jsonError(w, http.StatusUnauthorized, "invalid webhook signature")
		return
	}

	if s.cfg.CRMAddr == "" {
		jsonError(w, http.StatusServiceUnavailable, "crm service not configured")
		return
	}
	u := (&url.URL{Scheme: "http", Host: s.cfg.CRMAddr, Path: "/v1/internal/voice/webhook"}).String()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "failed to build crm webhook request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(userHeader, "elevenlabs-webhook")

	resp, err := s.voiceClient.Do(req)
	if err != nil {
		s.log.Warn("crm voice webhook forwarding failed", "err", err)
		jsonError(w, http.StatusBadGateway, "crm service unavailable")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, voiceMaxRespBody))
	if err != nil {
		jsonError(w, http.StatusBadGateway, "crm response unreadable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func readSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // path comes from operator configuration
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(b))
	if secret == "" {
		return "", fmt.Errorf("secret file is empty")
	}
	return secret, nil
}

func writeVoiceJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}
