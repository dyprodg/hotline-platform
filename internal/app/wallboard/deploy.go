package wallboard

// The public live deployment board (/deploy). The release workflow reports
// the phases of a rollout through a signed webhook; browsers read a
// snapshot or a server-sent event stream. Everything public is built from a
// fixed allowlist of fields with validated values, so nothing the webhook
// sends beyond that (logs, addresses, pod names, environment) can ever
// reach a browser: unknown fields are refused, free text is cut and
// stripped of control characters.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	deployMaxBody     = 8 << 10
	deployHistory     = 10
	deployMaxTitle    = 80
	deployMaxClients  = 200
	deployClientQueue = 4
	deploySigHeader   = "X-Deploy-Signature"
	deploySigPrefix   = "sha256="
	// deployStale ends an active rollout that has not reported for this
	// long, so a lost "live" never leaves the storefront toast up for good.
	deployStale = 30 * time.Minute
)

var deployPhases = map[string]bool{
	"idle": true, "building": true, "signing": true, "syncing": true, "rolling_out": true, "live": true, "failed": true,
}

// deployServices are the only service names the board knows, in display order.
var deployServices = []string{"simulator", "event-gateway", "kpi-service", "wallboard-api", "crm-service"}

var deployServiceStates = map[string]bool{"pending": true, "updating": true, "ready": true, "failed": true}

var shortSHA = regexp.MustCompile(`^[0-9a-f]{7,12}$`)

func deployActive(phase string) bool {
	return phase == "building" || phase == "signing" || phase == "syncing" || phase == "rolling_out"
}

// deployPublicRequest reports the routes of the board, which need no session.
func deployPublicRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost:
		return r.URL.Path == "/api/v1/deploy/webhook"
	case http.MethodGet, http.MethodHead:
		p := r.URL.Path
		return p == "/deploy" || p == "/api/v1/deploy/status" || p == "/api/v1/deploy/stream"
	}
	return false
}

// deployReport is the webhook body. Every field is checked before use.
type deployReport struct {
	Phase    string            `json:"phase"`
	ShortSHA string            `json:"short_sha,omitempty"`
	Title    string            `json:"title,omitempty"`
	Services map[string]string `json:"services,omitempty"`
}

// DeployRun is the public view of one rollout. It is the whole allowlist.
type DeployRun struct {
	Phase     string            `json:"phase"`
	ShortSHA  string            `json:"short_sha,omitempty"`
	Title     string            `json:"title,omitempty"`
	Services  map[string]string `json:"services,omitempty"`
	StartedAt string            `json:"started_at,omitempty"`
	UpdatedAt string            `json:"updated_at,omitempty"`
	DurationS int64             `json:"duration_s"`
}

// DeployStatus is the public snapshot: the current rollout and the last ten.
type DeployStatus struct {
	DeployRun
	History []DeployRun `json:"history"`
}

type deployClient struct {
	ch   chan []byte
	gone chan struct{}
}

// deployBoard keeps the state and fans every change out to the streams.
type deployBoard struct {
	now func() time.Time

	mu        sync.Mutex
	phase     string
	sha       string
	title     string
	services  map[string]string
	started   time.Time
	updated   time.Time
	finished  time.Time
	history   []DeployRun // newest first
	clients   map[*deployClient]struct{}
	heartbeat time.Duration
	stale     time.Duration
	expiry    *time.Timer
}

func newDeployBoard() *deployBoard {
	return &deployBoard{
		now: time.Now, phase: "idle", clients: map[*deployClient]struct{}{},
		heartbeat: 15 * time.Second, stale: deployStale,
	}
}

var errDeployInvalid = errors.New("invalid report")

// cleanTitle drops control characters and cuts to deployMaxTitle runes.
func cleanTitle(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == deployMaxTitle {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func validateReport(r deployReport) error {
	if !deployPhases[r.Phase] {
		return fmt.Errorf("%w: phase", errDeployInvalid)
	}
	if r.ShortSHA != "" && !shortSHA.MatchString(r.ShortSHA) {
		return fmt.Errorf("%w: short_sha", errDeployInvalid)
	}
	for k, v := range r.Services {
		if !deployServiceStates[v] {
			return fmt.Errorf("%w: services", errDeployInvalid)
		}
		known := false
		for _, s := range deployServices {
			known = known || s == k
		}
		if !known {
			return fmt.Errorf("%w: services", errDeployInvalid)
		}
	}
	return nil
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// apply records a validated report and sends the new public snapshot to
// every stream.
func (b *deployBoard) apply(r deployReport) {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case r.Phase == "idle":
		b.phase, b.sha, b.title, b.services = "idle", "", "", nil
		b.started, b.finished = time.Time{}, time.Time{}
	case !deployActive(b.phase) || (r.ShortSHA != "" && r.ShortSHA != b.sha):
		// A new rollout: everything starts pending.
		b.sha, b.title, b.started, b.finished = r.ShortSHA, "", now, time.Time{}
		b.services = map[string]string{}
		for _, s := range deployServices {
			b.services[s] = "pending"
		}
	}
	if r.Phase != "idle" {
		b.phase = r.Phase
		if t := cleanTitle(r.Title); t != "" {
			b.title = t
		}
		for k, v := range r.Services {
			b.services[k] = v
		}
		if r.Phase == "live" {
			for k, v := range b.services {
				if v != "failed" {
					b.services[k] = "ready"
				}
			}
		}
	}
	b.updated = now
	if r.Phase == "live" || r.Phase == "failed" {
		b.finished = now
		run := b.runLocked(now)
		b.history = append([]DeployRun{run}, b.history...)
		if len(b.history) > deployHistory {
			b.history = b.history[:deployHistory]
		}
	}
	if b.expiry != nil {
		b.expiry.Stop()
		b.expiry = nil
	}
	if deployActive(b.phase) {
		b.expiry = time.AfterFunc(b.stale, b.expire)
	}
	b.broadcastLocked(now)
}

// expire returns a rollout that stopped reporting to idle.
func (b *deployBoard) expire() {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !deployActive(b.phase) || now.Sub(b.updated) < b.stale {
		return
	}
	b.phase, b.sha, b.title, b.services = "idle", "", "", nil
	b.started, b.finished, b.updated = time.Time{}, time.Time{}, now
	b.expiry = nil
	b.broadcastLocked(now)
}

func (b *deployBoard) broadcastLocked(now time.Time) {
	msg := b.marshalLocked(now)
	for c := range b.clients {
		select {
		case c.ch <- msg:
		default:
			// Too slow to keep up: dropped, the browser reconnects and
			// starts again from the snapshot.
			delete(b.clients, c)
			close(c.gone)
		}
	}
}

func (b *deployBoard) runLocked(now time.Time) DeployRun {
	run := DeployRun{Phase: b.phase, ShortSHA: b.sha, Title: b.title, StartedAt: stamp(b.started), UpdatedAt: stamp(b.updated)}
	if len(b.services) > 0 {
		run.Services = make(map[string]string, len(b.services))
		for k, v := range b.services {
			run.Services[k] = v
		}
	}
	if !b.started.IsZero() {
		end := now
		if !b.finished.IsZero() {
			end = b.finished
		}
		run.DurationS = int64(end.Sub(b.started).Seconds())
	}
	return run
}

func (b *deployBoard) marshalLocked(now time.Time) []byte {
	st := DeployStatus{DeployRun: b.runLocked(now), History: make([]DeployRun, len(b.history))}
	copy(st.History, b.history)
	out, _ := json.Marshal(st) // plain strings and maps: cannot fail
	return out
}

func (b *deployBoard) snapshot() []byte {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.marshalLocked(now)
}

func (s *Service) routesDeploy(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/deploy/webhook", s.deployWebhook)
	mux.HandleFunc("GET /api/v1/deploy/status", s.deployStatus)
	mux.HandleFunc("GET /api/v1/deploy/stream", s.deployStream)
	mux.HandleFunc("GET /deploy", s.deployPage)
}

// deploySecret reads the webhook secret on every call, so a rotated secret
// is used as soon as the file changes.
func (s *Service) deploySecret() ([]byte, bool) {
	if s.cfg.DeployWebhookSecretFile == "" {
		return nil, false
	}
	key, err := readKey(s.cfg.DeployWebhookSecretFile)
	if err != nil {
		s.log.Warn("deploy webhook secret unavailable", "err", err)
		return nil, false
	}
	return key, true
}

func validDeploySignature(key, body []byte, header string) bool {
	hexSig, ok := strings.CutPrefix(strings.TrimSpace(header), deploySigPrefix)
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	m := hmac.New(sha256.New, key)
	m.Write(body)
	return hmac.Equal(m.Sum(nil), got)
}

func (s *Service) deployWebhook(w http.ResponseWriter, r *http.Request) {
	key, ok := s.deploySecret()
	if !ok {
		jsonError(w, http.StatusServiceUnavailable, "deploy webhook not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, deployMaxBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	if !validDeploySignature(key, body, r.Header.Get(deploySigHeader)) {
		jsonError(w, http.StatusUnauthorized, "invalid signature")
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var rep deployReport
	if err := dec.Decode(&rep); err != nil || dec.More() {
		jsonError(w, http.StatusBadRequest, "invalid report")
		return
	}
	if err := validateReport(rep); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.deploy.apply(rep)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) deployStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.deploy.snapshot())
}

func (s *Service) deployStream(w http.ResponseWriter, r *http.Request) {
	b := s.deploy
	c := &deployClient{ch: make(chan []byte, deployClientQueue), gone: make(chan struct{})}
	b.mu.Lock()
	if len(b.clients) >= deployMaxClients {
		b.mu.Unlock()
		http.Error(w, "too many clients", http.StatusServiceUnavailable)
		return
	}
	b.clients[c] = struct{}{}
	c.ch <- b.marshalLocked(b.now())
	beat := b.heartbeat
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.clients, c)
		b.mu.Unlock()
	}()

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	keepAlive := time.NewTicker(beat)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.gone:
			return
		case msg := <-c.ch:
			if _, err := fmt.Fprintf(w, "event: deploy\ndata: %s\n\n", msg); err != nil {
				return
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// deployPage answers /deploy with the front end under the strict storefront
// policy: no WebAssembly, no third-party connection.
func (s *Service) deployPage(w http.ResponseWriter, r *http.Request) {
	a, ok := s.web["/"]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.web.serve(w, r, a, storefrontCSP)
}
