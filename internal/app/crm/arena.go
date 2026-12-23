package crm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	maxVoiceSessions    = 500
	maxVoiceMessageLen  = 2000
	maxSimWebhookBytes  = 1 << 20
	voiceSystemRunes    = 2600
	speakerNinaL1       = "Nina Berg · Voice AI L1"
	speakerAlexanderL2  = "Alexander · Voice AI L2"
	defaultVoiceAgentL1 = "l1"
	defaultVoiceAgentL2 = "l2"
)

// allowAnonymousPost lists POST routes that either run on a throwaway fork,
// perform pure read-only math, or are internal-only wallboard-api callbacks.
func allowAnonymousPost(path string) bool {
	switch path {
	case "/v1/calllab/runs", "/v1/finops/estimate", "/v1/copilot/suggest", "/v1/internal/voice/gate", "/v1/internal/voice/webhook":
		return true
	}
	return false
}

// routesArena registers the reverse-roleplay, zero-cost live voice simulator
// and AI FinOps / circuit-breaker endpoints on the internal CRM REST mux.
func (s *Service) routesArena(mux *http.ServeMux) {
	// Reverse-roleplay & QA training arena.
	mux.HandleFunc("GET /v1/roleplay/scenarios", s.listRoleplayScenarios)
	mux.HandleFunc("POST /v1/roleplay/sessions", s.startRoleplaySession)
	mux.HandleFunc("GET /v1/roleplay/sessions/{id}", s.getRoleplaySession)
	mux.HandleFunc("POST /v1/roleplay/sessions/{id}/turn", s.roleplayTurn)
	mux.HandleFunc("POST /v1/roleplay/sessions/{id}/wrapup", s.roleplayWrapUp)
	mux.HandleFunc("GET /v1/roleplay/scorecards", s.listRoleplayScorecards)

	// Zero-cost interactive AI hotline (Nina L1 -> Alexander L2) backed by the live CRM.
	mux.HandleFunc("POST /v1/voice/simulate-turn", s.simulateVoiceTurn)

	// AI FinOps & hard budget circuit breaker.
	mux.HandleFunc("GET /v1/finops/summary", s.finopsSummary)
	mux.HandleFunc("GET /v1/finops/calls", s.finopsCalls)
	mux.HandleFunc("POST /v1/finops/estimate", s.finopsEstimate)
	mux.HandleFunc("PATCH /v1/finops/budget", s.finopsPatchBudget)
	mux.HandleFunc("PATCH /v1/finops/pricing", s.finopsPatchPricing)
	mux.HandleFunc("POST /v1/finops/calls/simulated", s.finopsRecordSimulated)
	mux.HandleFunc("POST /v1/finops/webhook/simulate", s.finopsSimulateWebhook)

	// Internal-only callbacks for wallboard-api (blocked on crmProxy).
	mux.HandleFunc("POST /v1/internal/voice/gate", s.internalVoiceGate)
	mux.HandleFunc("POST /v1/internal/voice/webhook", s.internalVoiceWebhook)
}

func (s *Service) failOmni(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, omni.ErrNotFound):
		writeError(w, http.StatusNotFound, api.ErrNotFound, err.Error())
	case errors.Is(err, omni.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
	case errors.Is(err, omni.ErrConflict):
		writeError(w, http.StatusConflict, api.ErrConflict, err.Error())
	case errors.Is(err, omni.ErrSignature):
		writeError(w, http.StatusUnauthorized, api.ErrForbidden, err.Error())
	default:
		s.log.Error("omni request failed", "err", err)
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
	}
}

func (s *Service) nowTS() string {
	now := time.Now().In(telco.Zurich)
	if s.cfg.Clock != nil {
		now = s.cfg.Clock.Now().In(telco.Zurich)
	}
	return now.Format(time.RFC3339)
}

// --- Reverse-roleplay & QA -------------------------------------------------

func (s *Service) listRoleplayScenarios(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, api.Page[omni.RoleplayScenario]{Items: s.roleplay.Scenarios()})
}

func (s *Service) startRoleplaySession(w http.ResponseWriter, r *http.Request) {
	var req omni.StartRoleplayRequest
	if !decode(w, r, &req) {
		return
	}
	sess, err := s.roleplay.StartSession(req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.eng.Hub().Publish(api.CRMEvent{
		TS:         s.nowTS(),
		Kind:       api.EventCustomerViewed,
		Actor:      sess.AgentID,
		CustomerID: sess.CustomerID,
		Edge:       api.EdgeQueueAgent,
		Severity:   api.SeverityNormal,
	})
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Service) getRoleplaySession(w http.ResponseWriter, r *http.Request) {
	sess, err := s.roleplay.GetSession(r.PathValue("id"))
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Service) roleplayTurn(w http.ResponseWriter, r *http.Request) {
	var req omni.AgentTurnRequest
	if !decode(w, r, &req) {
		return
	}
	sess, err := s.roleplay.AgentTurn(r.PathValue("id"), req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Service) roleplayWrapUp(w http.ResponseWriter, r *http.Request) {
	var req omni.WrapUpRequest
	if !decode(w, r, &req) {
		return
	}
	sessionID := r.PathValue("id")
	before, err := s.roleplay.GetSession(sessionID)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	card, err := s.roleplay.CompleteAndGrade(sessionID, req)
	if err != nil {
		s.failOmni(w, err)
		return
	}

	// Book training telemetry as a zero-cost simulated entry (never consumes real budget).
	evals := make([]omni.EvaluationResult, 0, len(card.Criteria))
	for _, c := range card.Criteria {
		res := omni.EvalUnknown
		switch c.Status {
		case omni.CriterionPass:
			res = omni.EvalSuccess
		case omni.CriterionFail:
			res = omni.EvalFailure
		}
		evals = append(evals, omni.EvaluationResult{
			Criterion: c.Key,
			Result:    res,
			Rationale: c.CoachingNote,
		})
	}
	model := card.Usage.Model
	if model == "" {
		model = omni.RoleplayModel
	}
	label := truncateRunes("Roleplay: "+card.ScenarioTitle, 115)
	_, _ = s.finops.RecordSimulatedCall(omni.RecordCallRequest{
		ConversationID: "rp-" + card.SessionID,
		AgentID:        card.AgentID,
		ScenarioID:     card.ScenarioID,
		CustomerID:     before.CustomerID,
		Label:          label,
		Model:          model,
		DurationSecs:   max(int64(card.DurationSecs), 1),
		InputTokens:    card.Usage.InputTokens,
		OutputTokens:   card.Usage.OutputTokens,
		Deflected:      false,
		Evaluation:     evals,
	})

	sev := api.SeverityNormal
	if card.AutoFail {
		sev = api.SeverityAnomaly
	}
	s.eng.Hub().Publish(api.CRMEvent{
		TS:         s.nowTS(),
		Kind:       api.EventChangeConfirmed,
		Actor:      card.AgentID,
		CustomerID: before.CustomerID,
		Edge:       api.EdgeCRMAudit,
		Severity:   sev,
	})
	writeJSON(w, http.StatusOK, card)
}

func (s *Service) listRoleplayScorecards(w http.ResponseWriter, r *http.Request) {
	lim := limit(r, 50, 200)
	writeJSON(w, http.StatusOK, struct {
		Items       []omni.QAScorecard      `json:"items"`
		Leaderboard []omni.LeaderboardEntry `json:"leaderboard"`
	}{
		Items:       s.roleplay.ListScorecards(lim),
		Leaderboard: s.roleplay.Leaderboard(25),
	})
}

// --- AI FinOps & Budget Circuit Breaker ------------------------------------

func (s *Service) finopsSummary(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.finops.Summary())
}

func (s *Service) finopsCalls(w http.ResponseWriter, r *http.Request) {
	lim := limit(r, 50, 500)
	writeJSON(w, http.StatusOK, api.Page[omni.CallCostRecord]{Items: s.finops.ListCalls(lim)})
}

func (s *Service) finopsEstimate(w http.ResponseWriter, r *http.Request) {
	var req omni.EstimateRequest
	if !decode(w, r, &req) {
		return
	}
	writeJSON(w, http.StatusOK, s.finops.EstimateCall(req))
}

func (s *Service) finopsPatchBudget(w http.ResponseWriter, r *http.Request) {
	var patch omni.BudgetPatch
	if !decode(w, r, &patch) {
		return
	}
	cfg, err := s.finops.UpdateBudget(patch)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Service) finopsPatchPricing(w http.ResponseWriter, r *http.Request) {
	var patch omni.PricingPatch
	if !decode(w, r, &patch) {
		return
	}
	cfg, err := s.finops.UpdatePricing(patch)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Service) finopsRecordSimulated(w http.ResponseWriter, r *http.Request) {
	var req omni.RecordCallRequest
	if !decode(w, r, &req) {
		return
	}
	rec, err := s.finops.RecordSimulatedCall(req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

// simulatedWebhookPayload parses the ElevenLabs post_call_transcription schema
// into a zero-cost RecordCallRequest so operators can test ingestion safely
// without ever burning the live CHF budget cap.
type simulatedWebhookPayload struct {
	Type string `json:"type"`
	Data struct {
		AgentID        string `json:"agent_id"`
		ConversationID string `json:"conversation_id"`
		Metadata       struct {
			CallDurationSecs json.Number `json:"call_duration_secs"`
			Charging         struct {
				LLMUsage json.RawMessage `json:"llm_usage"`
			} `json:"charging"`
		} `json:"metadata"`
		Analysis struct {
			CallSuccessful    string `json:"call_successful"`
			TranscriptSummary string `json:"transcript_summary"`
			Evaluation        map[string]struct {
				Result    string `json:"result"`
				Rationale string `json:"rationale"`
			} `json:"evaluation_criteria_results"`
		} `json:"analysis"`
	} `json:"data"`
}

func (s *Service) finopsSimulateWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, api.ErrBadRequest, "request body too large")
		return
	}
	raw = bytes.TrimSpace(raw)
	var req omni.RecordCallRequest
	if len(raw) == 0 || bytes.Equal(raw, []byte("{}")) {
		req = s.defaultSimulatedWebhookRequest()
	} else {
		var ev simulatedWebhookPayload
		if err := json.Unmarshal(raw, &ev); err != nil {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "invalid ElevenLabs webhook JSON")
			return
		}
		if ev.Type != "" && ev.Type != omni.PostCallTranscription {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "only post_call_transcription events are supported")
			return
		}
		req = s.webhookToSimulatedRequest(ev)
	}
	rec, err := s.finops.RecordSimulatedCall(req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Service) defaultSimulatedWebhookRequest() omni.RecordCallRequest {
	return omni.RecordCallRequest{
		AgentID:      telco.AgentAIL1,
		ScenarioID:   omni.ScenarioLuganoFiberOutage,
		CustomerID:   "C-1007",
		Label:        "Webhook simulator: post_call_transcription (Nina L1)",
		Model:        s.finops.Pricing().DefaultModel,
		DurationSecs: 148,
		SilenceSecs:  24,
		InputTokens:  18400,
		OutputTokens: 1620,
		Deflected:    true,
		Evaluation: []omni.EvaluationResult{
			{Criterion: "identity_verified", Result: omni.EvalSuccess, Rationale: "Verified postcode 6900 and birth date before account access."},
			{Criterion: "mcp_tool_accuracy", Result: omni.EvalSuccess, Rationale: "Diagnostics executed and optical fault communicated clearly."},
			{Criterion: "policy_compliance", Result: omni.EvalSuccess, Rationale: "Optical technician dispatch escalated to L2 under four-eyes policy."},
		},
	}
}

func (s *Service) webhookToSimulatedRequest(ev simulatedWebhookPayload) omni.RecordCallRequest {
	pricing := s.finops.Pricing()
	d := ev.Data
	dur, err := d.Metadata.CallDurationSecs.Int64()
	if err != nil || dur < 1 {
		if f, ferr := d.Metadata.CallDurationSecs.Float64(); ferr == nil && f >= 1 {
			dur = int64(f + 0.5)
		} else {
			dur = 120
		}
	}
	model, inTok, outTok := parseSimLLMUsage(d.Metadata.Charging.LLMUsage)
	if model == "" {
		model = pricing.DefaultModel
	} else if _, ok := pricing.LLMModels[model]; !ok {
		model = pricing.DefaultModel
	}
	var evals []omni.EvaluationResult
	for k, e := range d.Analysis.Evaluation {
		res := omni.EvalUnknown
		if e.Result == omni.EvalSuccess || e.Result == omni.EvalFailure {
			res = e.Result
		}
		evals = append(evals, omni.EvaluationResult{
			Criterion: truncateRunes(k, 72),
			Result:    res,
			Rationale: truncateRunes(e.Rationale, 500),
		})
	}
	label := strings.TrimSpace(d.Analysis.TranscriptSummary)
	if label == "" {
		label = "Simulated post_call_transcription webhook"
	}
	agentID := strings.TrimSpace(d.AgentID)
	if agentID == "" {
		agentID = telco.AgentAIL1
	}
	return omni.RecordCallRequest{
		ConversationID: strings.TrimSpace(d.ConversationID),
		AgentID:        agentID,
		Label:          truncateRunes(label, 115),
		Model:          model,
		DurationSecs:   dur,
		InputTokens:    inTok,
		OutputTokens:   outTok,
		Deflected:      d.Analysis.CallSuccessful == omni.EvalSuccess,
		Evaluation:     evals,
	}
}

func parseSimLLMUsage(raw json.RawMessage) (model string, inTok, outTok int64) {
	if len(raw) == 0 {
		return "", 0, 0
	}
	var usage map[string]struct {
		ModelUsage map[string]struct {
			Input           struct{ Tokens int64 } `json:"input"`
			InputCacheRead  struct{ Tokens int64 } `json:"input_cache_read"`
			InputCacheWrite struct{ Tokens int64 } `json:"input_cache_write"`
			OutputTotal     struct{ Tokens int64 } `json:"output_total"`
		} `json:"model_usage"`
	}
	if json.Unmarshal(raw, &usage) != nil {
		return "", 0, 0
	}
	for _, key := range []string{"initiated_generation", "irreversible_generation"} {
		sec, ok := usage[key]
		if !ok || len(sec.ModelUsage) == 0 {
			continue
		}
		var best int64 = -1
		for name, u := range sec.ModelUsage {
			i := max(0, u.Input.Tokens) + max(0, u.InputCacheRead.Tokens) + max(0, u.InputCacheWrite.Tokens)
			o := max(0, u.OutputTotal.Tokens)
			inTok += i
			outTok += o
			if i+o > best {
				model, best = name, i+o
			}
		}
		return model, inTok, outTok
	}
	return "", 0, 0
}

// --- Internal-only callbacks for wallboard-api -----------------------------

type voiceGateRequest struct {
	CheckOnly bool `json:"check_only,omitempty"`
}

func (s *Service) internalVoiceGate(w http.ResponseWriter, r *http.Request) {
	var req voiceGateRequest
	if !decode(w, r, &req) {
		return
	}
	var gate omni.VoiceGateResult
	if req.CheckOnly {
		gate = s.finops.CheckVoiceAllowed()
	} else {
		gate = s.finops.AuthorizeLiveCall()
	}
	writeJSON(w, http.StatusOK, gate)
}

func (s *Service) internalVoiceWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, api.ErrBadRequest, "webhook body too large")
		return
	}
	if len(raw) == 0 || len(raw) > maxSimWebhookBytes {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "empty or oversized webhook body")
		return
	}
	rec, err := s.finops.IngestPostCallWebhook(raw)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// --- Zero-Cost Interactive Live AI Hotline (Nina L1 -> Alexander L2) -------

type voiceTurnRequest struct {
	SessionID      string `json:"session_id"`
	AgentLevel     string `json:"agent_level"` // "l1" | "l2"
	CustomerID     string `json:"customer_id,omitempty"`
	Message        string `json:"message"`
	VerificationID string `json:"verification_id,omitempty"`
}

type voiceToolCall struct {
	Tool     string                 `json:"tool"`
	Request  any                    `json:"request"`
	Response any                    `json:"response"`
	Outcome  api.Outcome            `json:"outcome"`
	Trace    []api.PolicyTraceEntry `json:"trace,omitempty"`
}

type voiceTurnResponse struct {
	Reply              string          `json:"reply"`
	Speaker            string          `json:"speaker"`
	AgentLevel         string          `json:"agent_level"`
	TransferredToL2    bool            `json:"transferred_to_l2"`
	LatencyMS          int             `json:"latency_ms"`
	InputTokens        int64           `json:"input_tokens"`
	OutputTokens       int64           `json:"output_tokens"`
	ToolCalls          []voiceToolCall `json:"tool_calls"`
	DetectedCustomerID string          `json:"detected_customer_id,omitempty"`
	VerificationID     string          `json:"verification_id,omitempty"`
}

type voiceSession struct {
	customerID        string
	verificationID    string
	pendingDraftID    string
	pendingDraftAgent string
	lastIntent        string
	contextRunes      int
	turns             int
}

type voiceSessionStore struct {
	mu       sync.Mutex
	order    []string
	sessions map[string]*voiceSession
}

func newVoiceSessionStore() *voiceSessionStore {
	return &voiceSessionStore{sessions: map[string]*voiceSession{}}
}

func (v *voiceSessionStore) reset() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.order = nil
	v.sessions = map[string]*voiceSession{}
}

func (v *voiceSessionStore) snapshot(id string) voiceSession {
	v.mu.Lock()
	defer v.mu.Unlock()
	if cur, ok := v.sessions[id]; ok {
		return *cur
	}
	return voiceSession{}
}

func (v *voiceSessionStore) save(id string, st voiceSession) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.sessions[id]; !exists {
		if len(v.order) >= maxVoiceSessions {
			delete(v.sessions, v.order[0])
			v.order = v.order[1:]
		}
		v.order = append(v.order, id)
	}
	cp := st
	v.sessions[id] = &cp
}

var (
	custIDRE     = regexp.MustCompile(`(?i)\b(C-\d{4})\b`)
	postalCodeRE = regexp.MustCompile(`\b([1-9]\d{3})\b`)
	isoDateRE    = regexp.MustCompile(`\b((?:19|20)\d{2})-(\d{2})-(\d{2})\b`)
	euroDateRE   = regexp.MustCompile(`\b(\d{1,2})[./](\d{1,2})[./]((?:19|20)\d{2})\b`)
	chfAmountRE  = regexp.MustCompile(`(?i)(?:chf|fr\.?|francs?|franken)\s*(\d+(?:[.,]\d{1,2})?)|(\d+(?:[.,]\d{1,2})?)\s*(?:chf|fr\.?|francs?|franken)`)
)

// simulateVoiceTurn executes one real CRM-mutating interactive turn as Nina
// (L1) or Alexander (L2), calling s.eng directly and emitting real SSE events.
func (s *Service) simulateVoiceTurn(w http.ResponseWriter, r *http.Request) {
	var req voiceTurnRequest
	if !decode(w, r, &req) {
		return
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" || utf8.RuneCountInString(msg) > maxVoiceMessageLen {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "message must have 1 to 2000 characters")
		return
	}
	level := strings.ToLower(strings.TrimSpace(req.AgentLevel))
	if level == "" {
		level = defaultVoiceAgentL1
	}
	if level != defaultVoiceAgentL1 && level != defaultVoiceAgentL2 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "agent_level must be l1 or l2")
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = "voice-live-default"
	}

	st := s.voice.snapshot(sessionID)
	if cid := strings.ToUpper(strings.TrimSpace(req.CustomerID)); cid != "" {
		st.customerID = cid
	}
	if vid := strings.TrimSpace(req.VerificationID); vid != "" {
		st.verificationID = vid
	}

	agentID := telco.AgentAIL1
	speaker := speakerNinaL1
	if level == defaultVoiceAgentL2 {
		agentID = telco.AgentAIL2
		speaker = speakerAlexanderL2
	}
	caller := telco.Caller{Agent: agentID, Via: telco.ViaMCP, User: user(r), Conversation: sessionID}

	toolCalls := []voiceToolCall{}
	recordTool := func(name string, args, resp any, outcome api.Outcome, trace []api.PolicyTraceEntry) {
		toolCalls = append(toolCalls, voiceToolCall{
			Tool:     name,
			Request:  args,
			Response: resp,
			Outcome:  outcome,
			Trace:    trace,
		})
	}

	lower := strings.ToLower(msg)
	if intent := detectVoiceIntent(lower); intent != "" {
		st.lastIntent = intent
	}

	// Step 1: Identify customer if not yet known.
	if st.customerID == "" {
		if q, found := s.findCustomerInMessage(msg); q != "" {
			s.eng.PublishMCPCall(caller, len(found) == 0)
			recordTool(api.ToolFindCustomer, map[string]any{"query": q}, map[string]any{"items": found}, api.OutcomeOK, nil)
			if len(found) > 0 {
				st.customerID = found[0].ID
			}
		}
	}

	// Step 2: Check for verification credentials (Swiss postcode + birth date).
	justVerified := false
	if st.customerID != "" && st.verificationID == "" {
		postal, birth := extractVerification(msg)
		if postal != "" && birth != "" {
			s.eng.PublishMCPCall(caller, false)
			vr, err := s.eng.Verify(caller, st.customerID, postal, birth)
			if err != nil {
				s.fail(w, err)
				return
			}
			recordTool(api.ToolVerifyCustomerIdentity,
				map[string]any{"customer_id": st.customerID, "postal_code": postal, "birth_date": birth},
				vr, vr.Outcome, vr.Trace)
			if vr.Outcome == api.OutcomeOK && vr.VerificationID != "" {
				st.verificationID = vr.VerificationID
				justVerified = true
			} else {
				reply := fmt.Sprintf("I could not verify your identity for account %s with postcode %s and date of birth %s. "+
					"For your security, I cannot disclose account details or make changes until both match.", st.customerID, postal, birth)
				if vr.Outcome == api.OutcomeDenied {
					reply = fmt.Sprintf("Verification for account %s is temporarily locked after repeated mismatches. "+
						"Please visit a HelvetiaTel shop with photo ID or try again in 15 minutes.", st.customerID)
				}
				s.finishVoiceTurn(w, sessionID, st, msg, reply, speaker, level, false, toolCalls)
				return
			}
		}
	}

	// Step 3: If customer unknown or unverified, prompt politely without leaking data.
	if st.customerID == "" {
		reply := "Grüezi! I am Nina Berg from HelvetiaTel Voice AI (L1). How can I help you today? " +
			"Please share your name or customer number — for example Luca Beispiel, Muster Schreinerei GmbH, Anna Muster, or Nora Steiner."
		s.finishVoiceTurn(w, sessionID, st, msg, reply, speaker, level, false, toolCalls)
		return
	}
	if st.verificationID == "" {
		reply := fmt.Sprintf("Thank you, I located account %s. Before I can check your contracts, devices, or invoices, "+
			"please tell me your 4-digit Swiss postcode and your date of birth (YYYY-MM-DD).", st.customerID)
		s.finishVoiceTurn(w, sessionID, st, msg, reply, speaker, level, false, toolCalls)
		return
	}

	// Step 4: Verified — load live Customer 360 overview via real s.eng.
	s.eng.PublishMCPCall(caller, false)
	ov, err := s.eng.Overview(caller, st.customerID, st.verificationID)
	if err != nil {
		// If the verification expired or belonged to the other AI tier (L1 vs L2), guide re-verification cleanly.
		if telco.CodeOf(err) == api.ErrVerificationRequired {
			st.verificationID = ""
			reply := fmt.Sprintf("To continue on %s as %s, please confirm your 4-digit postcode and date of birth once more.", st.customerID, speaker)
			s.finishVoiceTurn(w, sessionID, st, msg, reply, speaker, level, false, toolCalls)
			return
		}
		s.fail(w, err)
		return
	}
	recordTool(api.ToolGetCustomerOverview,
		map[string]any{"customer_id": st.customerID, "verification_id": st.verificationID},
		ov, api.OutcomeOK, nil)

	// Step 5: Execute real CRM actions for the caller's intent.
	intent := detectVoiceIntent(lower)
	if intent == "" && justVerified {
		intent = st.lastIntent
	}
	transferred := false
	reply := ""

	switch {
	case isConfirmIntent(lower) && st.pendingDraftID != "":
		confirmCaller := caller
		if st.pendingDraftAgent != "" {
			confirmCaller.Agent = st.pendingDraftAgent
		}
		s.eng.PublishMCPCall(confirmCaller, false)
		rc, cerr := s.eng.Confirm(confirmCaller, st.pendingDraftID)
		if cerr != nil {
			recordTool(api.ToolConfirmChange, map[string]any{"change_id": st.pendingDraftID},
				map[string]any{"error": cerr.Error()}, api.OutcomeDenied, nil)
			reply = fmt.Sprintf("I could not confirm draft %s: %s.", st.pendingDraftID, cerr.Error())
		} else {
			recordTool(api.ToolConfirmChange, map[string]any{"change_id": st.pendingDraftID}, rc, api.OutcomeConfirmed, nil)
			reply = fmt.Sprintf("Confirmed! %s Receipt %s is recorded on audit entry #%d.", rc.Summary, rc.ID, rc.AuditSeq)
			st.pendingDraftID = ""
			st.pendingDraftAgent = ""
		}

	case level == defaultVoiceAgentL2 && containsAnyWord(lower, "approve", "decide", "review", "case", "queue", "l2", "freigeb", "genehmig"):
		reply = s.handleVoiceL2Decision(caller, ov, recordTool)

	case intent == "sim_swap":
		reply, transferred = s.handleVoiceSIMSwap(caller, ov, st.verificationID, recordTool)
		if transferred {
			level = defaultVoiceAgentL2
		}

	case intent == "billing":
		var draftID string
		reply, draftID, transferred = s.handleVoiceBilling(caller, ov, st.verificationID, msg, recordTool)
		if draftID != "" {
			st.pendingDraftID = draftID
			st.pendingDraftAgent = caller.Agent
		}
		if transferred {
			level = defaultVoiceAgentL2
		}

	case intent == "tech":
		reply, transferred = s.handleVoiceTech(caller, ov, st.verificationID, lower, recordTool)
		if transferred {
			level = defaultVoiceAgentL2
		}

	case intent == "upgrade":
		var draftID string
		reply, draftID = s.handleVoiceUpgrade(caller, ov, st.verificationID, lower, recordTool)
		if draftID != "" {
			st.pendingDraftID = draftID
			st.pendingDraftAgent = caller.Agent
		}

	case intent == "transfer":
		l2Caller := telco.Caller{Agent: telco.AgentAIL2, Via: telco.ViaMCP, User: user(r), Conversation: sessionID}
		s.eng.PublishMCPCall(l2Caller, false)
		cases := s.eng.Cases(api.CaseStatusPendingL2, ov.Customer.ID, 10)
		recordTool(api.ToolListL2Queue, map[string]any{"customer_id": ov.Customer.ID}, map[string]any{"items": cases}, api.OutcomeOK, nil)
		transferred = true
		level = defaultVoiceAgentL2
		speaker = speakerAlexanderL2
		if len(cases) > 0 {
			reply = fmt.Sprintf("Warm transfer complete — Alexander (Voice AI L2) speaking. I have your verified profile for %s and see open case %s (%s). "+
				"Say 'approve case' if you would like me to evaluate it against our L2 policy now.", ov.Customer.Name, cases[0].ID, cases[0].Summary)
		} else {
			reply = fmt.Sprintf("Warm transfer complete — Alexander (Voice AI L2) speaking. I have your verified profile for %s (%s). How can I assist at second level?",
				ov.Customer.Name, ov.Customer.ID)
		}

	default:
		reply = summarizeVerifiedCustomer(ov, justVerified)
	}

	s.finishVoiceTurn(w, sessionID, st, msg, reply, speaker, level, transferred, toolCalls)
}

func (s *Service) handleVoiceL2Decision(
	caller telco.Caller,
	ov api.CustomerOverview,
	record func(string, any, any, api.Outcome, []api.PolicyTraceEntry),
) string {
	s.eng.PublishMCPCall(caller, false)
	cases := s.eng.Cases(api.CaseStatusPendingL2, ov.Customer.ID, 10)
	record(api.ToolListL2Queue, map[string]any{"customer_id": ov.Customer.ID}, map[string]any{"items": cases}, api.OutcomeOK, nil)
	if len(cases) == 0 {
		return fmt.Sprintf("I checked the second-level queue for %s (%s) and there are currently no pending L2 cases.", ov.Customer.Name, ov.Customer.ID)
	}
	cs := cases[0]
	decReq := api.DecisionRequest{Decision: api.DecisionApprove, Reason: "Verified customer evidence during live voice L2 review."}
	s.eng.PublishMCPCall(caller, false)
	res, err := s.eng.Decide(caller, cs.ID, decReq)
	if err != nil {
		record(api.ToolDecideCase, map[string]any{"case_id": cs.ID, "decision": decReq.Decision},
			map[string]any{"error": err.Error()}, api.OutcomeDenied, nil)
		return fmt.Sprintf("Case %s could not be decided automatically: %s.", cs.ID, err.Error())
	}
	record(api.ToolDecideCase, map[string]any{"case_id": cs.ID, "decision": decReq.Decision, "reason": decReq.Reason},
		res, res.Outcome, res.Trace)
	if res.Outcome == api.OutcomeApproved {
		return fmt.Sprintf("Approved! Case %s (%s) is now approved at second level and applied to %s's account.", cs.ID, cs.Summary, ov.Customer.Name)
	}
	return fmt.Sprintf("Policy check on case %s (%s): %s. Per our four-eyes governance rule, it remains queued for a human L2 specialist in /queues.",
		cs.ID, cs.Summary, res.Reason)
}

func (s *Service) handleVoiceSIMSwap(
	caller telco.Caller,
	ov api.CustomerOverview,
	verificationID string,
	record func(string, any, any, api.Outcome, []api.PolicyTraceEntry),
) (reply string, transferred bool) {
	simID := ""
	for _, d := range ov.Devices {
		if d.Kind == "sim" {
			simID = d.ID
			break
		}
	}
	if simID == "" {
		return fmt.Sprintf("%s has no active SIM device on file to swap.", ov.Customer.Name), false
	}
	req := api.ChangeRequest{
		CustomerID:     ov.Customer.ID,
		Kind:           api.ChangeSIMSwap,
		Target:         simID,
		Reason:         "Caller reported stolen or lost phone and requested replacement eSIM.",
		VerificationID: verificationID,
	}
	s.eng.PublishMCPCall(caller, false)
	draft, err := s.eng.RequestChange(caller, req, false)
	if err != nil {
		return fmt.Sprintf("I could not submit the SIM swap request: %s.", err.Error()), false
	}
	record(api.ToolRequestChange, req, draft, draft.Outcome, draft.Trace)
	if draft.Outcome == api.OutcomeEscalated {
		return fmt.Sprintf("For your protection, every SIM swap requires human four-eyes approval. I opened case %s and am transferring you warmly to Alexander (L2).",
			draft.CaseID), true
	}
	return draft.Summary, false
}

func (s *Service) handleVoiceBilling(
	caller telco.Caller,
	ov api.CustomerOverview,
	verificationID, msg string,
	record func(string, any, any, api.Outcome, []api.PolicyTraceEntry),
) (reply, draftID string, transferred bool) {
	s.eng.PublishMCPCall(caller, false)
	invs, err := s.eng.Invoices(caller, ov.Customer.ID, verificationID, 6)
	if err != nil {
		return fmt.Sprintf("I could not load invoices: %s.", err.Error()), "", false
	}
	record(api.ToolListInvoices, map[string]any{"customer_id": ov.Customer.ID, "limit": 6},
		map[string]any{"items": invs}, api.OutcomeOK, nil)

	amountRappen := extractCHFRappen(msg)
	if amountRappen == 0 {
		switch ov.Customer.ID {
		case "C-1012":
			amountRappen = 18000
		case "C-1001":
			amountRappen = 2350
		case "C-1011":
			amountRappen = 6500
		default:
			for _, inv := range invs {
				if inv.Status == "disputed" || inv.Status == "overdue" {
					amountRappen = min(inv.AmountRappen, 2500)
					break
				}
			}
		}
	}
	if amountRappen == 0 {
		return fmt.Sprintf("I checked %s's latest %d invoices — all recent bills look normal. Let me know which charge you would like reviewed or credited.",
			ov.Customer.Name, len(invs)), "", false
	}

	req := api.ChangeRequest{
		CustomerID:     ov.Customer.ID,
		Kind:           api.ChangeCredit,
		AmountRappen:   amountRappen,
		Reason:         "Billing dispute raised during live voice session.",
		VerificationID: verificationID,
	}
	s.eng.PublishMCPCall(caller, false)
	draft, derr := s.eng.RequestChange(caller, req, false)
	if derr != nil {
		return fmt.Sprintf("I checked your invoices, but could not draft the credit: %s.", derr.Error()), "", false
	}
	record(api.ToolRequestChange, req, draft, draft.Outcome, draft.Trace)

	switch draft.Outcome {
	case api.OutcomeDraft:
		return fmt.Sprintf("I reviewed your invoices and drafted a goodwill credit of %s (%s). Please say 'confirm' to commit it immediately.",
			omni.CHF(amountRappen), draft.ID), draft.ID, false
	case api.OutcomeEscalated:
		return fmt.Sprintf("I confirmed the disputed charge of %s, which exceeds my L1 authority of CHF 30.00. "+
			"I escalated it as case %s and am performing a warm transfer to Alexander (Voice AI L2).",
			omni.CHF(amountRappen), draft.CaseID), "", true
	default:
		return draft.Summary, "", false
	}
}

func (s *Service) handleVoiceTech(
	caller telco.Caller,
	ov api.CustomerOverview,
	verificationID, lower string,
	record func(string, any, any, api.Outcome, []api.PolicyTraceEntry),
) (reply string, transferred bool) {
	dev, ok := pickDevice(ov.Devices, lower)
	if !ok {
		return fmt.Sprintf("I checked %s's account but found no CPE device to run diagnostics on.", ov.Customer.Name), false
	}

	s.eng.PublishMCPCall(caller, false)
	diag, err := s.eng.Diagnostics(caller, ov.Customer.ID, dev.ID, verificationID)
	if err != nil {
		return fmt.Sprintf("Diagnostics on %s failed: %s.", dev.ID, err.Error()), false
	}
	record(api.ToolRunDiagnostics, map[string]any{"customer_id": ov.Customer.ID, "device_id": dev.ID},
		diag, api.OutcomeOK, nil)

	if diag.Fault == "" && !containsAnyWord(lower, "reboot", "restart", "reset", "neustart", "wifi", "optimize") {
		return fmt.Sprintf("I ran live diagnostics on your %s (%s): all checks passed with status %s and no active fault.",
			dev.Model, dev.ID, diag.Status), false
	}

	act := remoteActionFor(dev.Kind, diag.Fault, lower)
	var actionMsg string
	if act != "" {
		actReq := api.RemoteActionRequest{Action: act, VerificationID: verificationID}
		s.eng.PublishMCPCall(caller, false)
		actRes, aerr := s.eng.RemoteAction(caller, ov.Customer.ID, dev.ID, actReq)
		if aerr == nil {
			record(api.ToolRunRemoteAction, map[string]any{"customer_id": ov.Customer.ID, "device_id": dev.ID, "action": act},
				actRes, actRes.Outcome, actRes.Trace)
			actionMsg = actRes.Message
		}
	}

	if diag.Fault == telco.FaultOpticalLowRX {
		dispReq := api.ChangeRequest{
			CustomerID:     ov.Customer.ID,
			Kind:           api.ChangeOpticalDispatch,
			Target:         dev.ID,
			Reason:         "OPTICAL_LOW_RX persists after remote router restart; field technician required.",
			VerificationID: verificationID,
		}
		s.eng.PublishMCPCall(caller, false)
		draft, derr := s.eng.RequestChange(caller, dispReq, false)
		if derr == nil {
			record(api.ToolRequestChange, dispReq, draft, draft.Outcome, draft.Trace)
			return fmt.Sprintf("Diagnostics on %s (%s) found OPTICAL_LOW_RX (-28.6 dBm). %s "+
				"Because a fiber technician dispatch requires L2 approval, I opened case %s and am warmly transferring you to Alexander (L2).",
				dev.Model, dev.ID, actionMsg, draft.CaseID), true
		}
	}
	if actionMsg != "" {
		return fmt.Sprintf("Diagnostics on %s (%s) detected %s. %s", dev.Model, dev.ID, diag.Fault, actionMsg), false
	}
	return fmt.Sprintf("Diagnostics on %s (%s) found fault %s (recommended: %s).", dev.Model, dev.ID, diag.Fault, diag.RecommendedAction), false
}

func (s *Service) handleVoiceUpgrade(
	caller telco.Caller,
	ov api.CustomerOverview,
	verificationID, lower string,
	record func(string, any, any, api.Outcome, []api.PolicyTraceEntry),
) (reply, draftID string) {
	bundle := telco.BundleTrio
	var opts []string
	var target string
	kind := api.ChangeAddOption

	switch {
	case strings.Contains(lower, "quattro"):
		bundle = telco.BundleQuattro
		opts = []string{telco.ProductLandline}
		target = telco.ProductLandline
	case strings.Contains(lower, "roaming"):
		bundle = telco.BundleNone
		opts = []string{telco.ProductRoamingEurope}
		target = telco.ProductRoamingEurope
	case strings.Contains(lower, "10g"):
		bundle = telco.BundleTrio
		opts = []string{telco.ProductFiber10G}
		target = telco.ProductFiber10G
		kind = api.ChangePlan
	default:
		hasTV := false
		for _, k := range ov.Contracts {
			if k.Kind == "tv" && k.Status == "active" {
				hasTV = true
				break
			}
		}
		if !hasTV {
			opts = []string{telco.ProductTVBasic}
			target = telco.ProductTVBasic
		} else {
			bundle = telco.BundleQuattro
			opts = []string{telco.ProductLandline}
			target = telco.ProductLandline
		}
	}

	qReq := api.QuoteRequest{CustomerID: ov.Customer.ID, Bundle: bundle, Options: opts}
	s.eng.PublishMCPCall(caller, false)
	quote, err := s.eng.Quote(caller, qReq, verificationID)
	if err != nil {
		return fmt.Sprintf("I could not calculate the bundle quote: %s.", err.Error()), ""
	}
	record(api.ToolQuoteBundle, qReq, quote, api.OutcomeOK, nil)

	chReq := api.ChangeRequest{
		CustomerID:     ov.Customer.ID,
		Kind:           kind,
		Target:         target,
		Reason:         "Bundle upgrade quoted during live voice call.",
		VerificationID: verificationID,
	}
	s.eng.PublishMCPCall(caller, false)
	draft, derr := s.eng.RequestChange(caller, chReq, false)
	if derr != nil {
		return fmt.Sprintf("Your %s quote is %s/month (valid until %s). Let me know if you want to explore another option.",
			quote.Bundle, omni.CHF(quote.MonthlyRappen), quote.ValidUntil), ""
	}
	record(api.ToolRequestChange, chReq, draft, draft.Outcome, draft.Trace)
	if draft.Outcome == api.OutcomeDraft {
		return fmt.Sprintf("Great news! With %s your new total is %s/month (valid until %s). I drafted change %s — say 'confirm' to activate it now.",
			quote.Bundle, omni.CHF(quote.MonthlyRappen), quote.ValidUntil, draft.ID), draft.ID
	}
	return fmt.Sprintf("Quote for %s is %s/month. %s", quote.Bundle, omni.CHF(quote.MonthlyRappen), draft.Summary), ""
}

func (s *Service) finishVoiceTurn(
	w http.ResponseWriter,
	sessionID string,
	st voiceSession,
	msg, reply, speaker, level string,
	transferred bool,
	toolCalls []voiceToolCall,
) {
	st.turns++
	st.contextRunes += utf8.RuneCountInString(msg) + utf8.RuneCountInString(reply)
	inTok := int64((voiceSystemRunes + st.contextRunes + len(toolCalls)*420 + 3) / 4)
	outTok := int64((utf8.RuneCountInString(reply) + 3) / 4)
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s/%d/%s", sessionID, st.turns, level)
	latencyMS := 210 + len(toolCalls)*95 + int(outTok)*3 + int(h.Sum32()%120)

	s.voice.save(sessionID, st)
	writeJSON(w, http.StatusOK, voiceTurnResponse{
		Reply:              reply,
		Speaker:            speaker,
		AgentLevel:         level,
		TransferredToL2:    transferred,
		LatencyMS:          latencyMS,
		InputTokens:        inTok,
		OutputTokens:       outTok,
		ToolCalls:          toolCalls,
		DetectedCustomerID: st.customerID,
		VerificationID:     st.verificationID,
	})
}

func (s *Service) findCustomerInMessage(msg string) (string, []api.Customer) {
	if m := custIDRE.FindStringSubmatch(msg); len(m) == 2 {
		q := strings.ToUpper(m[1])
		return q, s.eng.Customers(q, 5)
	}
	lower := strings.ToLower(msg)
	all := s.eng.Customers("", 50)
	// First check full name match.
	for _, c := range all {
		if strings.Contains(lower, strings.ToLower(c.Name)) {
			return c.Name, s.eng.Customers(c.Name, 5)
		}
	}
	// Check distinctive surname / company keyword (>= 5 runes).
	for _, c := range all {
		for _, part := range strings.Fields(c.Name) {
			p := strings.ToLower(strings.Trim(part, ",.!?"))
			if len([]rune(p)) >= 5 && p != "gmbh" && p != "muster" && strings.Contains(lower, p) {
				return part, s.eng.Customers(part, 5)
			}
		}
	}
	return "", nil
}

func extractVerification(msg string) (postal, birth string) {
	if m := isoDateRE.FindStringSubmatch(msg); len(m) == 4 {
		birth = fmt.Sprintf("%s-%s-%s", m[1], m[2], m[3])
	} else if m := euroDateRE.FindStringSubmatch(msg); len(m) == 4 {
		d, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		if d >= 1 && d <= 31 && mo >= 1 && mo <= 12 {
			birth = fmt.Sprintf("%s-%02d-%02d", m[3], mo, d)
		}
	}
	// Strip the matched birth year before searching for a 4-digit Swiss postcode.
	cleaned := msg
	if len(birth) >= 4 {
		cleaned = strings.Replace(cleaned, birth[:4], " ", 1)
	}
	if m := postalCodeRE.FindStringSubmatch(cleaned); len(m) == 2 {
		postal = m[1]
	}
	return postal, birth
}

func extractCHFRappen(msg string) int64 {
	m := chfAmountRE.FindStringSubmatch(msg)
	raw := ""
	if len(m) == 3 {
		if m[1] != "" {
			raw = m[1]
		} else {
			raw = m[2]
		}
	}
	if raw == "" {
		return 0
	}
	raw = strings.ReplaceAll(raw, ",", ".")
	whole, frac, hasFrac := strings.Cut(raw, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 || w > 10000 {
		return 0
	}
	var rp int64
	if hasFrac {
		if len(frac) == 1 {
			frac += "0"
		}
		if len(frac) > 2 {
			frac = frac[:2]
		}
		f, ferr := strconv.ParseInt(frac, 10, 64)
		if ferr == nil {
			rp = f
		}
	}
	return w*100 + rp
}

func detectVoiceIntent(lower string) string {
	switch {
	case containsAnyWord(lower, "sim swap", "esim", "stolen", "gestohlen", "lost phone", "handy verloren", "neue sim"):
		return "sim_swap"
	case containsAnyWord(lower, "double-bill", "double bill", "doppelt", "invoice", "rechnung", "facture", "credit", "gutschrift", "refund", "overcharg", "roaming charge", "bill"):
		return "billing"
	case containsAnyWord(lower, "router", "fiber", "fibre", "internet", "dropping", "drop", "freeze", "stör", "diagnos", "reboot", "neustart", "restart", "wifi", "wi-fi", "wlan", "tv box", "tv-box", "tv keep"):
		return "tech"
	case containsAnyWord(lower, "upgrade", "kombi", "trio", "quattro", "bundle", "quote", "angebot", "roaming europe", "10g", "plan"):
		return "upgrade"
	case containsAnyWord(lower, "transfer", "alexander", "second level", "2nd level", "l2", "specialist", "eskalier"):
		return "transfer"
	}
	return ""
}

func isConfirmIntent(lower string) bool {
	return containsAnyWord(lower, "confirm", "yes", "ja ", "ja,", "ja!", "bestätig", "go ahead", "do it", "please do", "activate", "oui", "sì", "einverstanden") || lower == "ja"
}

func containsAnyWord(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func pickDevice(devices []api.Device, lower string) (api.Device, bool) {
	if len(devices) == 0 {
		return api.Device{}, false
	}
	want := "router"
	if strings.Contains(lower, "tv") && !strings.Contains(lower, "router") {
		want = "tv_box"
	}
	for _, d := range devices {
		if d.Kind == want {
			return d, true
		}
	}
	for _, d := range devices {
		if d.Kind == "router" || d.Kind == "tv_box" {
			return d, true
		}
	}
	return devices[0], true
}

func remoteActionFor(kind, fault, lower string) string {
	switch kind {
	case "tv_box":
		return api.ActionResetTVBox
	case "router":
		if fault == telco.FaultWiFiChannelCongestion || strings.Contains(lower, "wifi") || strings.Contains(lower, "wi-fi") {
			return api.ActionOptimizeWiFi
		}
		return api.ActionRebootRouter
	}
	return ""
}

func summarizeVerifiedCustomer(ov api.CustomerOverview, justVerified bool) string {
	prefix := ""
	if justVerified {
		prefix = fmt.Sprintf("Thank you, %s — your identity is verified. ", ov.Customer.Name)
	}
	bundle := "individual plans"
	if ov.Bundle != nil {
		bundle = ov.Bundle.Name
	}
	var notes []string
	for _, d := range ov.Devices {
		if d.Status != "online" {
			notes = append(notes, fmt.Sprintf("%s (%s) is %s", d.Model, d.ID, d.Status))
		}
	}
	for _, inv := range ov.Invoices {
		if inv.Status == "disputed" || inv.Status == "overdue" {
			notes = append(notes, fmt.Sprintf("invoice %s is %s (%s)", inv.ID, inv.Status, omni.CHF(inv.AmountRappen)))
		}
	}
	if len(notes) > 0 {
		return fmt.Sprintf("%sI have your %s account open (%d contracts) and notice: %s. Would you like me to run diagnostics, review billing, or quote an upgrade?",
			prefix, bundle, len(ov.Contracts), strings.Join(notes, "; "))
	}
	return fmt.Sprintf("%sYour %s account (%d contracts, %d devices) is active and healthy. How can I help you today?",
		prefix, bundle, len(ov.Contracts), len(ov.Devices))
}

func truncateRunes(s string, maxLen int) string {
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	return string([]rune(s)[:maxLen])
}
