package omni

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ElevenLabs post-call webhook constants.
const (
	// ElevenLabsSignatureHeader is the request header that carries the
	// signature: "t=<unix seconds>,v0=<hex HMAC-SHA256>".
	ElevenLabsSignatureHeader = "ElevenLabs-Signature"
	// WebhookTolerance is how far the signed timestamp may be from now, in
	// either direction, before the request counts as a replay.
	WebhookTolerance = 5 * time.Minute
	// PostCallTranscription is the event type IngestPostCallWebhook reads.
	PostCallTranscription = "post_call_transcription"

	maxWebhookBytes = 1 << 20
)

// VerifyElevenLabsWebhook checks the ElevenLabs-Signature header of a
// webhook request against its raw body. The header carries a Unix timestamp
// and one or more signatures: t=<unix>,v0=<hex>. A signature is the
// HMAC-SHA256 of "<t>.<body>" under the shared secret. The request is
// rejected when the secret is empty, the header is malformed, the timestamp
// is more than five minutes away from now, or no signature matches; the
// comparison takes constant time. Every error wraps ErrSignature.
func VerifyElevenLabsWebhook(secret, sigHeader string, body []byte, now time.Time) error {
	if secret == "" {
		return fmt.Errorf("%w: no webhook secret is configured", ErrSignature)
	}
	var timestamp string
	var signatures [][]byte
	for _, part := range strings.Split(sigHeader, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch key {
		case "t":
			timestamp = value
		case "v0":
			if raw, err := hex.DecodeString(value); err == nil && len(raw) == sha256.Size {
				signatures = append(signatures, raw)
			}
		}
	}
	if timestamp == "" || len(timestamp) > 12 || len(signatures) == 0 || strings.Trim(timestamp, "0123456789") != "" {
		return fmt.Errorf("%w: the signature header is malformed", ErrSignature)
	}
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: the signature header is malformed", ErrSignature)
	}
	if age := now.Sub(time.Unix(unix, 0)); age > WebhookTolerance || age < -WebhookTolerance {
		return fmt.Errorf("%w: the timestamp is outside the replay window", ErrSignature)
	}
	want := signElevenLabs(secret, timestamp, body)
	for _, got := range signatures {
		if hmac.Equal(got, want) {
			return nil
		}
	}
	return fmt.Errorf("%w: the signature does not match", ErrSignature)
}

func signElevenLabs(secret, timestamp string, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return mac.Sum(nil)
}

// SignElevenLabsWebhook returns the header value ElevenLabs would send for
// body at the given time. Simulators and tests use it to post a webhook
// that VerifyElevenLabsWebhook accepts.
func SignElevenLabsWebhook(secret string, body []byte, at time.Time) string {
	timestamp := strconv.FormatInt(at.Unix(), 10)
	return "t=" + timestamp + ",v0=" + hex.EncodeToString(signElevenLabs(secret, timestamp, body))
}

// postCallEvent is the part of the ElevenLabs post_call_transcription
// payload the ledger reads. Numbers stay json.Number: credits and prices
// must not pass through a float.
type postCallEvent struct {
	Type           string `json:"type"`
	EventTimestamp int64  `json:"event_timestamp"`
	Data           struct {
		AgentID        string `json:"agent_id"`
		ConversationID string `json:"conversation_id"`
		Transcript     []struct {
			Role string `json:"role"`
		} `json:"transcript"`
		Metadata struct {
			StartTimeUnixSecs int64       `json:"start_time_unix_secs"`
			CallDurationSecs  json.Number `json:"call_duration_secs"`
			Cost              json.Number `json:"cost"`
			Charging          struct {
				CallCharge json.Number     `json:"call_charge"`
				LLMPrice   json.Number     `json:"llm_price"`
				LLMUsage   json.RawMessage `json:"llm_usage"`
			} `json:"charging"`
		} `json:"metadata"`
		Analysis struct {
			CallSuccessful    string `json:"call_successful"`
			TranscriptSummary string `json:"transcript_summary"`
			Evaluation        map[string]struct {
				CriteriaID string `json:"criteria_id"`
				Result     string `json:"result"`
				Rationale  string `json:"rationale"`
			} `json:"evaluation_criteria_results"`
			DataCollection map[string]struct {
				Value json.RawMessage `json:"value"`
			} `json:"data_collection_results"`
		} `json:"analysis"`
	} `json:"data"`
}

// llmUsage is charging.llm_usage: token counts per model, once for what was
// generated and once for what was actually spoken.
type llmUsage map[string]struct {
	ModelUsage map[string]struct {
		Input           tokenCount `json:"input"`
		InputCacheRead  tokenCount `json:"input_cache_read"`
		InputCacheWrite tokenCount `json:"input_cache_write"`
		OutputTotal     tokenCount `json:"output_total"`
	} `json:"model_usage"`
}

type tokenCount struct {
	Tokens int64 `json:"tokens"`
}

// usageKeys are the sections of llm_usage, most complete first: tokens of
// every generation that was started, then of those that were spoken.
var usageKeys = []string{"initiated_generation", "irreversible_generation"}

// tokensByModel reads charging.llm_usage. The shape is lenient on purpose:
// an unknown or missing section yields no tokens, not an error.
func tokensByModel(raw json.RawMessage) (model string, in, out int64) {
	var usage llmUsage
	if len(raw) == 0 || json.Unmarshal(raw, &usage) != nil {
		return "", 0, 0
	}
	for _, key := range usageKeys {
		section, ok := usage[key]
		if !ok || len(section.ModelUsage) == 0 {
			continue
		}
		names := make([]string, 0, len(section.ModelUsage))
		for name := range section.ModelUsage {
			names = append(names, name)
		}
		slices.Sort(names)
		var most int64 = -1
		for _, name := range names {
			u := section.ModelUsage[name]
			i := bounded(u.Input.Tokens, maxTokens) + bounded(u.InputCacheRead.Tokens, maxTokens) +
				bounded(u.InputCacheWrite.Tokens, maxTokens)
			o := bounded(u.OutputTotal.Tokens, maxTokens)
			in, out = in+i, out+o
			if i+o > most {
				model, most = name, i+o
			}
		}
		return model, min(in, maxTokens), min(out, maxTokens)
	}
	return "", 0, 0
}

// decimalToMicro converts a JSON number such as 0.004215 to millionths,
// rounded half up, without a float in between. It reports false for an
// absent, malformed, negative or absurdly large number.
func decimalToMicro(n json.Number) (int64, bool) {
	s := n.String()
	if s == "" || len(s) > 40 || strings.Trim(s, "0123456789.eE+-") != "" {
		return 0, false // decimal notation only
	}
	// A price may come as 4.2e-05; an exponent that only serves to make the
	// conversion expensive does not.
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if exp, err := strconv.Atoi(s[i+1:]); err != nil || exp < -30 || exp > 30 {
			return 0, false
		}
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() < 0 {
		return 0, false
	}
	r.Mul(r, big.NewRat(1_000_000, 1))
	num := new(big.Int).Mul(r.Num(), big.NewInt(2))
	num.Add(num, r.Denom())
	num.Quo(num, new(big.Int).Mul(r.Denom(), big.NewInt(2)))
	if !num.IsInt64() || num.Int64() > 1_000_000*1_000_000_000 {
		return 0, false
	}
	return num.Int64(), true
}

// wholeNumber reads a JSON number as a non-negative integer, rounding a
// fraction half up.
func wholeNumber(n json.Number) (int64, bool) {
	micro, ok := decimalToMicro(n)
	if !ok {
		return 0, false
	}
	return ratio([]int64{micro}, []int64{1_000_000}), true
}

// IngestPostCallWebhook books a live call from the body of an ElevenLabs
// post_call_transcription webhook. Verify the signature first: this method
// trusts the body. It reads the conversation and agent ids, the duration,
// the credits ElevenLabs charged (metadata.cost, charging.call_charge), the
// LLM price and token usage, the evaluation and data collection results and
// the length of the transcript, converts the bill to micro-CHF and files a
// SourceElevenLabsLive record that counts against the budget caps.
//
// The method is idempotent: ElevenLabs repeats a webhook that was not
// acknowledged, and a conversation that is already booked returns its
// record without booking it twice. The transcript itself is not stored.
func (s *FinOpsStore) IngestPostCallWebhook(raw []byte) (CallCostRecord, error) {
	if len(raw) == 0 || len(raw) > maxWebhookBytes {
		return CallCostRecord{}, fmt.Errorf("%w: the webhook body must have 1 to %d bytes", ErrInvalid, maxWebhookBytes)
	}
	var ev postCallEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return CallCostRecord{}, fmt.Errorf("%w: the webhook body is not the expected JSON", ErrInvalid)
	}
	d := ev.Data
	duration, _ := wholeNumber(d.Metadata.CallDurationSecs)
	switch {
	case ev.Type != PostCallTranscription:
		return CallCostRecord{}, fmt.Errorf("%w: only %s events are booked", ErrInvalid, PostCallTranscription)
	case !refRE.MatchString(d.ConversationID):
		return CallCostRecord{}, fmt.Errorf("%w: the conversation id is missing or malformed", ErrInvalid)
	case !optionalRef(d.AgentID):
		return CallCostRecord{}, fmt.Errorf("%w: the agent id is malformed", ErrInvalid)
	case duration > maxCallSecs:
		return CallCostRecord{}, fmt.Errorf("%w: the call duration is out of range", ErrInvalid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.calls {
		if c.ConversationID == d.ConversationID && c.Source == SourceElevenLabsLive {
			return c.clone(), nil
		}
	}
	now := s.clock.Now()
	p := s.pricing
	model, in, out := tokensByModel(d.Metadata.Charging.LLMUsage)
	cost := p.estimate(EstimateRequest{DurationSecs: duration, Model: model, InputTokens: in, OutputTokens: out})
	cost.UnknownModel = model != "" && cost.UnknownModel

	// What ElevenLabs charged wins over the estimate.
	total, hasTotal := wholeNumber(d.Metadata.Cost)
	voice, hasVoice := wholeNumber(d.Metadata.Charging.CallCharge)
	if !hasVoice {
		voice, hasVoice = total, hasTotal
	}
	if hasVoice {
		cost.VoiceMicroCHF = ratio([]int64{voice, p.VoiceOverageMicroUSDPerMin, p.USDToCHFMilli}, []int64{p.CreditsPerMinute, 1000})
		cost.ElevenLabsCredits = voice
	}
	if hasTotal {
		cost.ElevenLabsCredits = total
	}
	if llmMicroUSD, ok := decimalToMicro(d.Metadata.Charging.LLMPrice); ok {
		cost.LLMMicroCHF = ratio([]int64{llmMicroUSD, p.USDToCHFMilli}, []int64{1000})
	}
	cost.TotalMicroCHF = cost.VoiceMicroCHF + cost.LLMMicroCHF
	cost.TotalRappen = MicroCHFToRappen(cost.TotalMicroCHF)
	cost.SavingsVsHumanRappen = cost.HumanBaselineRappen - cost.TotalRappen

	started := now.Add(-time.Duration(duration) * time.Second)
	switch {
	case d.Metadata.StartTimeUnixSecs > 0:
		started = time.Unix(d.Metadata.StartTimeUnixSecs, 0).In(Zurich)
	case ev.EventTimestamp > 0:
		started = time.Unix(ev.EventTimestamp, 0).In(Zurich).Add(-time.Duration(duration) * time.Second)
	}
	if started.After(now) {
		started = now // a clock ahead of ours must not move spend into tomorrow
	}

	rec := CallCostRecord{
		Source: SourceElevenLabsLive, ConversationID: d.ConversationID, AgentID: d.AgentID, Label: "Live voice call",
		Model: model, StartedAt: started, RecordedAt: now, InputTokens: in, OutputTokens: out, Cost: cost,
		BilledCredits: cost.ElevenLabsCredits, CountsAgainstBudget: true, TranscriptTurns: len(d.Transcript),
		CallSuccessful: EvalUnknown, Summary: truncate(strings.TrimSpace(d.Analysis.TranscriptSummary), maxNotesLen),
		DataCollected: map[string]string{},
	}
	if rec.Model == "" {
		rec.Model = "unknown"
	}
	switch d.Analysis.CallSuccessful {
	case EvalSuccess, EvalFailure:
		rec.CallSuccessful = d.Analysis.CallSuccessful
	}
	// A call the AI closed successfully needed no human agent.
	rec.Deflected = rec.CallSuccessful == EvalSuccess

	ids := make([]string, 0, len(d.Analysis.Evaluation))
	for id := range d.Analysis.Evaluation {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids[:min(len(ids), maxEvaluations)] {
		e := d.Analysis.Evaluation[id]
		result := EvalUnknown
		if e.Result == EvalSuccess || e.Result == EvalFailure {
			result = e.Result
		}
		rec.Evaluation = append(rec.Evaluation, EvaluationResult{
			Criterion: truncate(id, 80), Result: result, Rationale: truncate(e.Rationale, maxNotesLen),
		})
	}
	rec.EvaluationScore = evaluationScore(rec.Evaluation)

	keys := make([]string, 0, len(d.Analysis.DataCollection))
	for key := range d.Analysis.DataCollection {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys[:min(len(keys), maxEvaluations)] {
		if v := collectedValue(d.Analysis.DataCollection[key].Value); v != "" {
			rec.DataCollected[truncate(key, 80)] = v
		}
	}
	return s.append(rec).clone(), nil
}

// collectedValue renders a data collection value: a string as it is, any
// other JSON value in its compact form, null as nothing.
func collectedValue(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return truncate(s, 500)
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return ""
	}
	return truncate(compact.String(), 500)
}

// truncate cuts s to at most n characters.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
