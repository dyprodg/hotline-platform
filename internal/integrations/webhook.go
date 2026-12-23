package integrations

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Webhook delivery defaults from the v4 spec.
const (
	MaxWebhookAttempts = 8
	WebhookMinBackoff  = 1 * time.Second
	WebhookMaxBackoff  = 1 * time.Hour
)

// DeliveryState tracks the lifecycle state of a webhook delivery.
type DeliveryState string

// Supported webhook delivery states.
const (
	DeliveryPending   DeliveryState = "pending"
	DeliveryDelivered DeliveryState = "delivered"
	DeliveryRetrying  DeliveryState = "retrying"
	DeliveryDLQ       DeliveryState = "dlq"
)

// WebhookSubscription describes a mock-only event webhook subscriber.
// Secrets are write-only; only SecretFingerprint is serialized.
type WebhookSubscription struct {
	ID                string    `json:"id"`
	URL               string    `json:"url"`
	Events            []string  `json:"events"`
	Active            bool      `json:"active"`
	Sequence          uint64    `json:"sequence"`
	SecretFingerprint string    `json:"secret_fingerprint"`
	PreviousExpiresAt time.Time `json:"previous_expires_at,omitempty"`
}

type webhookSubEntry struct {
	sub            WebhookSubscription
	secret         string
	previousSecret string
}

// WebhookDelivery records one outbound webhook event and its retry/DLQ state.
type WebhookDelivery struct {
	ID              string        `json:"id"`
	SubscriptionID  string        `json:"subscription_id"`
	Event           string        `json:"event"`
	Sequence        uint64        `json:"sequence"`
	Timestamp       int64         `json:"timestamp"`
	Payload         []byte        `json:"payload"`
	SignatureHeader string        `json:"signature_header"`
	Attempts        int           `json:"attempts"`
	LastStatus      int           `json:"last_status,omitempty"`
	LastError       string        `json:"last_error,omitempty"`
	State           DeliveryState `json:"state"`
	NextRetryAt     time.Time     `json:"next_retry_at,omitempty"`
	DeliveredAt     time.Time     `json:"delivered_at,omitempty"`
}

// SignWebhookPayload computes a single v1 HMAC-SHA256 signature header value:
//
//	v1=<hex(hmac_sha256(secret, "<timestamp>.<body>"))>
func SignWebhookPayload(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// BuildSignatureHeader joins signatures for all active secrets (dual signatures
// during secret rotation, e.g. "v1=new,v1=old").
func BuildSignatureHeader(secrets []string, timestamp int64, body []byte) string {
	parts := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		parts = append(parts, SignWebhookPayload(s, timestamp, body))
	}
	return strings.Join(parts, ",")
}

// VerifyWebhookSignature verifies that header contains a valid v1 signature
// matching secret using constant-time comparison.
func VerifyWebhookSignature(header, secret string, timestamp int64, body []byte) bool {
	if header == "" || secret == "" {
		return false
	}
	expected := SignWebhookPayload(secret, timestamp, body)
	for _, part := range strings.Split(header, ",") {
		cand := strings.TrimSpace(part)
		if hmac.Equal([]byte(cand), []byte(expected)) {
			return true
		}
	}
	return false
}

// BackoffDelay computes the exponential retry delay for a failed attempt
// (1-indexed: attempt 1 -> 1s base, doubling up to WebhookMaxBackoff = 1h),
// with optional jitter added in [0, jitterMax].
func BackoffDelay(attempt int, jitterFn func(max time.Duration) time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 12 {
		shift = 12
	}
	base := WebhookMinBackoff << shift
	if base > WebhookMaxBackoff || base <= 0 {
		base = WebhookMaxBackoff
	}
	if jitterFn != nil && base < WebhookMaxBackoff {
		j := jitterFn(base / 4)
		if j > 0 {
			base += j
			if base > WebhookMaxBackoff {
				base = WebhookMaxBackoff
			}
		}
	}
	return base
}

// WebhookHub manages webhook subscriptions, HMAC signing (with dual-signature
// secret rotation), exponential retries up to MaxWebhookAttempts, DLQ storage,
// and single/batch replay over a mock-only http.RoundTripper.
type WebhookHub struct {
	mu         sync.Mutex
	subs       map[string]*webhookSubEntry
	deliveries map[string]*WebhookDelivery
	order      []string
	rt         http.RoundTripper
	now        func() time.Time
	jitter     func(time.Duration) time.Duration
}

// WebhookOption customizes a WebhookHub.
type WebhookOption func(*WebhookHub)

// WithWebhookClock overrides the clock used for timestamps and retry scheduling.
func WithWebhookClock(now func() time.Time) WebhookOption {
	return func(h *WebhookHub) {
		if now != nil {
			h.now = now
		}
	}
}

// WithWebhookJitter overrides jitter generation for deterministic retry tests.
func WithWebhookJitter(fn func(time.Duration) time.Duration) WebhookOption {
	return func(h *WebhookHub) {
		h.jitter = fn
	}
}

// NewWebhookHub creates a mock-only WebhookHub backed by responder.
func NewWebhookHub(responder http.RoundTripper, opts ...WebhookOption) *WebhookHub {
	h := &WebhookHub{
		subs:       make(map[string]*webhookSubEntry),
		deliveries: make(map[string]*WebhookDelivery),
		rt:         &MockOnlyRoundTripper{Next: responder},
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Subscribe registers a new webhook subscription. In mock-only mode the target
// URL must target api.MockHost.
func (h *WebhookHub) Subscribe(id, rawURL string, events []string, secret string) (WebhookSubscription, error) {
	if strings.TrimSpace(id) == "" {
		return WebhookSubscription{}, errors.New("integrations: subscription id required")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return WebhookSubscription{}, fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	if strings.ToLower(u.Hostname()) != api.MockHost {
		return WebhookSubscription{}, fmt.Errorf("%w: %q", ErrNonMockHost, u.Hostname())
	}

	evCopy := make([]string, len(events))
	copy(evCopy, events)
	if len(evCopy) == 0 {
		evCopy = []string{"*"}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	sub := WebhookSubscription{
		ID:                id,
		URL:               rawURL,
		Events:            evCopy,
		Active:            true,
		SecretFingerprint: Fingerprint(secret),
	}
	h.subs[id] = &webhookSubEntry{
		sub:    sub,
		secret: secret,
	}
	return sub, nil
}

// Unsubscribe removes a subscription.
func (h *WebhookHub) Unsubscribe(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, id)
}

// RotateSecret switches a subscription to newSecret while keeping the previous
// secret active for graceDuration so receivers observe dual signatures.
func (h *WebhookHub) RotateSecret(id, newSecret string, graceDuration time.Duration) (WebhookSubscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	entry, ok := h.subs[id]
	if !ok {
		return WebhookSubscription{}, errors.New("integrations: subscription not found")
	}
	entry.previousSecret = entry.secret
	entry.secret = newSecret
	entry.sub.SecretFingerprint = Fingerprint(newSecret)
	if graceDuration > 0 {
		entry.sub.PreviousExpiresAt = h.now().Add(graceDuration)
	} else {
		entry.sub.PreviousExpiresAt = time.Time{}
		entry.previousSecret = ""
	}
	return entry.sub, nil
}

// Publish creates and immediately attempts delivery for every active
// subscription matching eventKind.
func (h *WebhookHub) Publish(ctx context.Context, eventKind string, payload []byte) ([]WebhookDelivery, error) {
	ctx = ContextOrBackground(ctx)
	now := h.now()

	h.mu.Lock()
	var targets []string
	for id, entry := range h.subs {
		if entry.sub.Active && matchesEvent(entry.sub.Events, eventKind) {
			targets = append(targets, id)
		}
	}
	sort.Strings(targets)

	created := make([]*WebhookDelivery, 0, len(targets))
	for _, id := range targets {
		entry := h.subs[id]
		entry.sub.Sequence++
		ts := now.Unix()
		secrets := activeSecrets(entry, now)
		del := &WebhookDelivery{
			ID:              newDeliveryID(),
			SubscriptionID:  id,
			Event:           eventKind,
			Sequence:        entry.sub.Sequence,
			Timestamp:       ts,
			Payload:         append([]byte(nil), payload...),
			SignatureHeader: BuildSignatureHeader(secrets, ts, payload),
			State:           DeliveryPending,
		}
		h.deliveries[del.ID] = del
		h.order = append(h.order, del.ID)
		created = append(created, del)
	}
	h.mu.Unlock()

	results := make([]WebhookDelivery, 0, len(created))
	for _, del := range created {
		h.attemptDelivery(ctx, del.ID)
		h.mu.Lock()
		results = append(results, *h.deliveries[del.ID])
		h.mu.Unlock()
	}
	return results, nil
}

// ProcessRetries attempts every retrying delivery whose NextRetryAt <= now.
func (h *WebhookHub) ProcessRetries(ctx context.Context) int {
	ctx = ContextOrBackground(ctx)
	now := h.now()

	h.mu.Lock()
	var due []string
	for _, id := range h.order {
		del := h.deliveries[id]
		if del.State == DeliveryRetrying && !del.NextRetryAt.After(now) {
			due = append(due, id)
		}
	}
	h.mu.Unlock()

	for _, id := range due {
		h.attemptDelivery(ctx, id)
	}
	return len(due)
}

// Delivery returns a snapshot of one delivery by ID.
func (h *WebhookHub) Delivery(id string) (WebhookDelivery, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	del, ok := h.deliveries[id]
	if !ok {
		return WebhookDelivery{}, false
	}
	return *del, true
}

// DLQ returns all deliveries currently in the dead-letter queue.
func (h *WebhookHub) DLQ() []WebhookDelivery {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []WebhookDelivery
	for _, id := range h.order {
		del := h.deliveries[id]
		if del.State == DeliveryDLQ {
			out = append(out, *del)
		}
	}
	return out
}

// Replay re-attempts a single delivery (e.g. from the DLQ).
func (h *WebhookHub) Replay(ctx context.Context, deliveryID string) (WebhookDelivery, error) {
	ctx = ContextOrBackground(ctx)
	h.mu.Lock()
	del, ok := h.deliveries[deliveryID]
	if !ok {
		h.mu.Unlock()
		return WebhookDelivery{}, errors.New("integrations: delivery not found")
	}
	entry, subOK := h.subs[del.SubscriptionID]
	if !subOK {
		h.mu.Unlock()
		return WebhookDelivery{}, errors.New("integrations: subscription not found")
	}
	now := h.now()
	del.Timestamp = now.Unix()
	del.SignatureHeader = BuildSignatureHeader(activeSecrets(entry, now), del.Timestamp, del.Payload)
	del.State = DeliveryPending
	del.NextRetryAt = time.Time{}
	h.mu.Unlock()

	h.attemptDelivery(ctx, deliveryID)
	h.mu.Lock()
	defer h.mu.Unlock()
	return *h.deliveries[deliveryID], nil
}

// ReplayAll replays every delivery currently in the DLQ.
func (h *WebhookHub) ReplayAll(ctx context.Context) ([]WebhookDelivery, error) {
	dlq := h.DLQ()
	results := make([]WebhookDelivery, 0, len(dlq))
	for _, item := range dlq {
		res, err := h.Replay(ctx, item.ID)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

func (h *WebhookHub) attemptDelivery(ctx context.Context, deliveryID string) {
	h.mu.Lock()
	del, ok := h.deliveries[deliveryID]
	if !ok {
		h.mu.Unlock()
		return
	}
	entry, subOK := h.subs[del.SubscriptionID]
	if !subOK {
		del.State = DeliveryDLQ
		del.LastError = "subscription deleted"
		h.mu.Unlock()
		return
	}
	targetURL := entry.sub.URL
	eventKind := del.Event
	sigHeader := del.SignatureHeader
	ts := del.Timestamp
	payload := append([]byte(nil), del.Payload...)
	h.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		h.recordFailure(deliveryID, 0, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hotline-Event", eventKind)
	req.Header.Set("X-Hotline-Delivery", deliveryID)
	req.Header.Set("X-Hotline-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Hotline-Signature", sigHeader)

	client := &http.Client{
		Transport:     h.rt,
		CheckRedirect: NoRedirect,
		Timeout:       MaxRequestTimeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		h.recordFailure(deliveryID, 0, err.Error())
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBytes))
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		h.mu.Lock()
		del := h.deliveries[deliveryID]
		del.Attempts++
		del.LastStatus = resp.StatusCode
		del.LastError = ""
		del.State = DeliveryDelivered
		del.DeliveredAt = h.now()
		del.NextRetryAt = time.Time{}
		h.mu.Unlock()
		return
	}

	h.recordFailure(deliveryID, resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode))
}

func (h *WebhookHub) recordFailure(deliveryID string, status int, errMsg string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	del := h.deliveries[deliveryID]
	del.Attempts++
	del.LastStatus = status
	del.LastError = errMsg
	if del.Attempts >= MaxWebhookAttempts {
		del.State = DeliveryDLQ
		del.NextRetryAt = time.Time{}
		return
	}
	del.State = DeliveryRetrying
	del.NextRetryAt = h.now().Add(BackoffDelay(del.Attempts, h.jitter))
}

func activeSecrets(entry *webhookSubEntry, now time.Time) []string {
	secrets := []string{entry.secret}
	if entry.previousSecret != "" && !entry.sub.PreviousExpiresAt.IsZero() && now.Before(entry.sub.PreviousExpiresAt) {
		secrets = append(secrets, entry.previousSecret)
	}
	return secrets
}

func matchesEvent(filters []string, eventKind string) bool {
	for _, f := range filters {
		if f == "*" || f == eventKind {
			return true
		}
		if strings.HasSuffix(f, ".*") && strings.HasPrefix(eventKind, strings.TrimSuffix(f, "*")) {
			return true
		}
	}
	return false
}

func newDeliveryID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("del-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
