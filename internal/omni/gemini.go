package omni

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultGeminiEndpoint is the Generative Language API base URL.
const DefaultGeminiEndpoint = "https://generativelanguage.googleapis.com/v1beta"

const (
	geminiTimeout      = 10 * time.Second
	maxGeminiResponse  = 64 << 10
	maxPromptTicketLen = 4000
	maxLLMSummaryLen   = 400
	maxLLMReplyLen     = 4000
	// Token estimate the FinOps gate prices before a request is sent.
	geminiEstimateIn  int64 = 1500
	geminiEstimateOut int64 = 600
)

// LLMAssessment is what a live model may contribute to a preview.
type LLMAssessment struct {
	Summary string `json:"summary"`
	Reply   string `json:"reply"`
	// Confidence is nil when the model gave none; it then stays as it is.
	Confidence   *int  `json:"confidence"`
	InputTokens  int64 `json:"-"`
	OutputTokens int64 `json:"-"`
}

// GeminiClient calls the Gemini generateContent API with the standard
// library only. The key travels in the x-goog-api-key header, never in
// the URL, so it does not end up in access logs.
type GeminiClient struct {
	Endpoint string
	Model    string
	APIKey   string
	HTTP     *http.Client
}

var errGemini = errors.New("omni: gemini request failed")

// Assess asks the model to rewrite the summary and the reply of a preview.
// The policy decision (verdict, action, credit) is part of the prompt and
// is not up for change; the caller keeps it whatever the model answers.
// Only the subject and the customer's messages are sent, never the name
// or the customer id.
func (g GeminiClient) Assess(ctx context.Context, t Ticket, p AutoResolvePreview) (LLMAssessment, error) {
	endpoint := strings.TrimRight(g.Endpoint, "/")
	if endpoint == "" {
		endpoint = DefaultGeminiEndpoint
	}
	client := g.HTTP
	if client == nil {
		client = &http.Client{Timeout: geminiTimeout}
	}
	body, err := json.Marshal(geminiRequest{
		SystemInstruction: geminiContent{Parts: []geminiPart{{Text: geminiSystemPrompt}}},
		Contents:          []geminiContent{{Role: "user", Parts: []geminiPart{{Text: geminiPrompt(t, p)}}}},
		GenerationConfig:  geminiGenConfig{ResponseMIMEType: "application/json", Temperature: 0.2, MaxOutputTokens: 800},
	})
	if err != nil {
		return LLMAssessment{}, err
	}
	u := endpoint + "/models/" + url.PathEscape(g.Model) + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return LLMAssessment{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.APIKey)
	res, err := client.Do(req)
	if err != nil {
		return LLMAssessment{}, fmt.Errorf("%w: %w", errGemini, redactErr(err))
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxGeminiResponse))
	if err != nil {
		return LLMAssessment{}, fmt.Errorf("%w: reading the answer", errGemini)
	}
	if res.StatusCode != http.StatusOK {
		return LLMAssessment{}, fmt.Errorf("%w: status %d", errGemini, res.StatusCode)
	}
	var gr geminiResponse
	if err := json.Unmarshal(raw, &gr); err != nil || len(gr.Candidates) == 0 || len(gr.Candidates[0].Content.Parts) == 0 {
		return LLMAssessment{}, fmt.Errorf("%w: malformed answer", errGemini)
	}
	var a LLMAssessment
	text := strings.TrimSpace(gr.Candidates[0].Content.Parts[0].Text)
	text = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(text, "```json"), "```"), "```")
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &a); err != nil {
		return LLMAssessment{}, fmt.Errorf("%w: the answer is not the requested JSON", errGemini)
	}
	a.InputTokens = gr.Usage.PromptTokenCount
	a.OutputTokens = gr.Usage.CandidatesTokenCount
	return a, nil
}

// redactErr drops the URL from a transport error.
func redactErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

const geminiSystemPrompt = "You are the level-1 written support assistant of HelvetiaTel AG, a Swiss telecom. " +
	"You only rewrite text. The policy decision you are given (action, credit, verdict) is final and must be " +
	"reflected exactly: never promise another amount, never promise anything the action does not do. " +
	"Answer with JSON only: {\"summary\": string (one English sentence for the agent), " +
	"\"reply\": string (the customer reply in the requested language, with salutation and sign-off " +
	"'HelvetiaTel AG'), \"confidence\": integer 0-100 (how sure you are the action fits the request)}."

func geminiPrompt(t Ticket, p AutoResolvePreview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Language: %s\nTemper: %s\nSegment tier: %s\nAction: %s\nVerdict: %s\n", p.Language, p.Temper, p.TierLabel, p.Action, p.Verdict)
	if p.ProposedCreditRappen > 0 {
		fmt.Fprintf(&b, "Goodwill credit: %s\n", CHF(p.ProposedCreditRappen))
	} else {
		b.WriteString("Goodwill credit: none\n")
	}
	fmt.Fprintf(&b, "Subject: %s\n\nCustomer messages:\n", t.Subject)
	n := 0
	for _, m := range t.Messages {
		if m.Sender != SenderCustomer {
			continue
		}
		body := m.Body
		if left := maxPromptTicketLen - n; utf8.RuneCountInString(body) > left {
			body = string([]rune(body)[:max(0, left)])
		}
		n += utf8.RuneCountInString(body)
		b.WriteString(body + "\n---\n")
		if n >= maxPromptTicketLen {
			break
		}
	}
	return b.String()
}

// mergeLLM folds a model answer into a preview: summary and reply when
// they are well-formed, and the confidence only downwards. A confidence
// below the tier threshold turns an auto-resolve into an escalation; the
// model can make the verdict more careful, never less.
func mergeLLM(t Ticket, p AutoResolvePreview, a LLMAssessment) AutoResolvePreview {
	if s := strings.TrimSpace(a.Summary); s != "" && utf8.RuneCountInString(s) <= maxLLMSummaryLen {
		p.Summary = s
	}
	if c := a.Confidence; c != nil && *c >= 0 && *c <= 100 && *c < p.Confidence {
		p.Confidence = *c
	}
	if p.Action != AutoActionEscalateL2 && p.Confidence < p.MinConfidence {
		p.Action, p.Verdict, p.ProposedCreditRappen = AutoActionEscalateL2, VerdictEscalateL2, 0
		p.Reasons = append(p.Reasons, fmt.Sprintf("LLM confidence %d%% below the %d%% threshold of the tier", p.Confidence, p.MinConfidence))
		p.ProposedReply = autoReply(t, p) // the model's reply was written for another action
		return p
	}
	if r := strings.TrimSpace(a.Reply); r != "" && utf8.RuneCountInString(r) <= maxLLMReplyLen {
		p.ProposedReply = r
	}
	return p
}

// AutoResolver makes previews: always the deterministic policy, and a live
// model on top when a key is mounted and the FinOps gate allows the spend.
type AutoResolver struct {
	Store  *AutoResolveStore
	FinOps *FinOpsStore
	// Key returns the Gemini API key, read fresh for every preview so a
	// rotated secret takes effect without a restart. Nil or "": simulated.
	Key      func() string
	Model    string
	Endpoint string
	HTTP     *http.Client
}

// Preview analyzes a ticket and files the preview.
func (r AutoResolver) Preview(ctx context.Context, t Ticket, now time.Time) AutoResolvePreview {
	p := AssessAutoResolve(t, now)
	p.Mode, p.GateReason, p.GateMessage = ModeSimulated, GateLLMNoKey, "No Gemini key is mounted: zero-cost deterministic analyzer."
	key := ""
	if r.Key != nil {
		key = strings.TrimSpace(r.Key())
	}
	if key != "" && r.FinOps != nil {
		gate := r.FinOps.AuthorizeLLM(r.Model, geminiEstimateIn, geminiEstimateOut)
		p.Model, p.GateReason, p.GateMessage = gate.Model, gate.Reason, gate.Message
		if gate.Allowed {
			g := GeminiClient{Endpoint: r.Endpoint, Model: gate.Model, APIKey: key, HTTP: r.HTTP}
			a, err := g.Assess(ctx, t, p)
			if err != nil {
				r.FinOps.SettleLLM(gate.Reservation, 0, 0)
				p.GateReason, p.GateMessage = GateLLMError, "The Gemini request failed; the deterministic analyzer answered at zero cost."
			} else {
				p.CostMicroCHF = r.FinOps.SettleLLM(gate.Reservation, a.InputTokens, a.OutputTokens)
				p.Mode = ModeLiveLLM
				p = mergeLLM(t, p, a)
			}
		} else {
			p.GateMessage += " The deterministic analyzer answered at zero cost."
		}
	}
	return r.Store.Put(p)
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenConfig struct {
	ResponseMIMEType string  `json:"responseMimeType"`
	Temperature      float64 `json:"temperature"`
	MaxOutputTokens  int     `json:"maxOutputTokens"`
}

type geminiRequest struct {
	SystemInstruction geminiContent   `json:"systemInstruction"`
	Contents          []geminiContent `json:"contents"`
	GenerationConfig  geminiGenConfig `json:"generationConfig"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	Usage struct {
		PromptTokenCount     int64 `json:"promptTokenCount"`
		CandidatesTokenCount int64 `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}
