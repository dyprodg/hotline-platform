package wallboard

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
)

const testDeploySecret = "deploy-webhook-test-secret-0123456789abcdef"

// deployService returns a service with the deploy webhook secret set (or
// not) and the staff login switched on, so the tests also prove that the
// board's routes need no session.
func deployService(t *testing.T, withSecret bool) *Service {
	t.Helper()
	dir := t.TempDir()
	auth := AuthConfig{
		UsersFile:      filepath.Join(dir, "users"),
		SessionKeyFile: filepath.Join(dir, "session-key"),
		SessionTTL:     time.Hour,
		LoginBurst:     5,
		LoginEvery:     12 * time.Second,
	}
	writeFile(t, auth.UsersFile, usersFile(t, testPassword))
	writeFile(t, auth.SessionKeyFile, keyA+"\n")
	cfg := Config{MaxClients: 1, WebDir: webDir(t), Auth: auth}
	if withSecret {
		file := filepath.Join(dir, "deploy-secret")
		if err := os.WriteFile(file, []byte(testDeploySecret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg.DeployWebhookSecretFile = file
	}
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func signDeploy(body string) string {
	m := hmac.New(sha256.New, []byte(testDeploySecret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func postDeploy(h http.Handler, body, sig string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/deploy/webhook", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if sig != "" {
		req.Header.Set(deploySigHeader, sig)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func deployStatusOf(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/deploy/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeployWebhookRejectsWithoutSecret(t *testing.T) {
	s := deployService(t, false)
	h := s.Handler()
	body := `{"phase":"building","short_sha":"abc1234"}`
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no secret: %d, want 503", rec.Code)
	}
	if got := deployStatusOf(t, h)["phase"]; got != "idle" {
		t.Fatalf("phase = %v, want idle", got)
	}
	// An empty or too short secret file counts as unset.
	file := filepath.Join(t.TempDir(), "short")
	if err := os.WriteFile(file, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.cfg.DeployWebhookSecretFile = file
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("short secret: %d, want 503", rec.Code)
	}
}

func TestDeployWebhookHMACVerify(t *testing.T) {
	s := deployService(t, true)
	h := s.Handler()
	body := `{"phase":"building","short_sha":"abc1234","title":"feat: board"}`
	other := hmac.New(sha256.New, []byte("another-secret-of-at-least-32-bytes!!"))
	other.Write([]byte(body))
	for name, sig := range map[string]string{
		"missing":       "",
		"wrong prefix":  strings.Replace(signDeploy(body), "sha256=", "sha1=", 1),
		"not hex":       "sha256=zz",
		"truncated":     signDeploy(body)[:20],
		"other key":     "sha256=" + hex.EncodeToString(other.Sum(nil)),
		"other payload": signDeploy(body + " "),
	} {
		if rec := postDeploy(h, body, sig); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, rec.Code)
		}
	}
	if got := deployStatusOf(t, h)["phase"]; got != "idle" {
		t.Fatalf("an unsigned report changed the board: %v", got)
	}
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusNoContent {
		t.Fatalf("valid signature: %d %s", rec.Code, rec.Body)
	}
	st := deployStatusOf(t, h)
	if st["phase"] != "building" || st["short_sha"] != "abc1234" {
		t.Fatalf("status = %v", st)
	}
	// A rotated secret file takes effect without a restart.
	if err := os.WriteFile(s.cfg.DeployWebhookSecretFile, []byte("rotated-secret-0123456789abcdefghijkl"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old secret after rotation: %d, want 401", rec.Code)
	}
	// Too large: refused before anything is parsed.
	big := `{"phase":"building","title":"` + strings.Repeat("a", deployMaxBody) + `"}`
	if rec := postDeploy(h, big, signDeploy(big)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d, want 413", rec.Code)
	}
}

func TestDeployWebhookStrictAllowlist(t *testing.T) {
	h := deployService(t, true).Handler()
	for _, body := range []string{
		`{"phase":"building","short_sha":"abc1234","pod":"wallboard-api-7d9f"}`,
		`{"phase":"building","log":"panic: runtime error"}`,
		`{"phase":"deploying"}`,
		`{"phase":""}`,
		`{"short_sha":"abc1234"}`,
		`{"phase":"building","short_sha":"ABC1234"}`,
		`{"phase":"building","short_sha":"abc12"}`,
		`{"phase":"building","short_sha":"abc1234567890"}`,
		`{"phase":"building","short_sha":"10.0.0.1"}`,
		`{"phase":"rolling_out","services":{"postgres":"ready"}}`,
		`{"phase":"rolling_out","services":{"simulator":"crashloop"}}`,
		`{"phase":"rolling_out","services":{"simulator":{"node":"orion"}}}`,
		`{"phase":"building","title":42}`,
		`{"phase":"building"}{"phase":"live"}`,
		`not json`,
	} {
		if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	if got := deployStatusOf(t, h)["phase"]; got != "idle" {
		t.Fatalf("a refused report changed the board: %v", got)
	}
	for _, p := range []string{"building", "signing", "syncing", "rolling_out", "live", "failed", "idle"} {
		body := `{"phase":"` + p + `","short_sha":"0123abcd","services":{"kpi-service":"updating"}}`
		if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusNoContent {
			t.Errorf("phase %s: %d %s", p, rec.Code, rec.Body)
		}
	}
}

func TestDeployPublicStatusSanitized(t *testing.T) {
	s := deployService(t, true)
	start := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	now := start
	s.deploy.now = func() time.Time { return now }
	h := s.Handler()

	title := "feat: board\x00\x1b[31m\r\n\u202etxt" + strings.Repeat("x", 200)
	raw, _ := json.Marshal(map[string]any{"phase": "building", "short_sha": "abc1234def", "title": title})
	if rec := postDeploy(h, string(raw), signDeploy(string(raw))); rec.Code != http.StatusNoContent {
		t.Fatalf("building: %d %s", rec.Code, rec.Body)
	}
	now = start.Add(42 * time.Second)
	body := `{"phase":"rolling_out","services":{"simulator":"ready","wallboard-api":"updating"}}`
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusNoContent {
		t.Fatalf("rolling_out: %d", rec.Code)
	}

	allowed := []string{"phase", "short_sha", "title", "services", "started_at", "updated_at", "duration_s", "history"}
	st := deployStatusOf(t, h)
	for k := range st {
		if !slices.Contains(allowed, k) {
			t.Errorf("field %q is not on the allowlist", k)
		}
	}
	got, _ := st["title"].(string)
	if strings.ContainsAny(got, "\x00\x1b\r\n\u202e") || len([]rune(got)) > deployMaxTitle || !strings.HasPrefix(got, "feat: board[31m") {
		t.Errorf("title not sanitized: %q", got)
	}
	if st["duration_s"] != float64(42) || st["started_at"] != "2026-12-23T10:00:00Z" {
		t.Errorf("timing = %v / %v", st["duration_s"], st["started_at"])
	}
	svc, _ := st["services"].(map[string]any)
	if len(svc) != len(deployServices) || svc["simulator"] != "ready" || svc["wallboard-api"] != "updating" || svc["crm-service"] != "pending" {
		t.Errorf("services = %v", svc)
	}

	// Twelve finished rollouts: the history keeps the newest ten.
	for i := range 12 {
		now = now.Add(time.Minute)
		sha := fmt.Sprintf("abc12%02x", i)
		b := `{"phase":"building","short_sha":"` + sha + `"}`
		postDeploy(h, b, signDeploy(b))
		now = now.Add(90 * time.Second)
		b = `{"phase":"live","short_sha":"` + sha + `"}`
		if rec := postDeploy(h, b, signDeploy(b)); rec.Code != http.StatusNoContent {
			t.Fatalf("live: %d", rec.Code)
		}
	}
	st = deployStatusOf(t, h)
	hist, _ := st["history"].([]any)
	if len(hist) != deployHistory {
		t.Fatalf("history has %d entries, want %d", len(hist), deployHistory)
	}
	first, _ := hist[0].(map[string]any)
	if first["short_sha"] != "abc120b" || first["phase"] != "live" || first["duration_s"] != float64(90) {
		t.Errorf("newest history entry = %v", first)
	}
	for _, e := range hist {
		for k := range e.(map[string]any) {
			if k == "history" || !slices.Contains(allowed, k) {
				t.Errorf("history field %q is not on the allowlist", k)
			}
		}
	}

	// Public: no session, no cookie, and nothing of the request in the answer.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/deploy/status", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "203.0.113.9") || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("public status: %d %v", rec.Code, rec.Header())
	}
	// The page itself is public too, under the strict storefront policy.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/deploy", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Security-Policy") != storefrontCSP {
		t.Errorf("/deploy: %d csp=%q", rec.Code, rec.Header().Get("Content-Security-Policy"))
	}
	// The staff API right next to it still needs the login.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("staff API without session: %d, want 401", rec.Code)
	}
}

func TestDeploySSEBroadcast(t *testing.T) {
	s := deployService(t, true)
	s.deploy.heartbeat = 20 * time.Millisecond
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	open := func() *http.Response {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/deploy/stream", nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		return resp
	}
	// next returns the data of the next deploy event; heartbeats are counted.
	next := func(r *bufio.Reader, beats *int) map[string]any {
		t.Helper()
		event := ""
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case line == ": keep-alive":
				*beats++
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "deploy":
				var out map[string]any
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
		}
	}

	respA := open()
	defer func() { _ = respA.Body.Close() }()
	respB := open()
	defer func() { _ = respB.Body.Close() }()
	a, b := bufio.NewReader(respA.Body), bufio.NewReader(respB.Body)
	var beatsA, beatsB int
	if first := next(a, &beatsA); first["phase"] != "idle" {
		t.Fatalf("initial event = %v", first)
	}
	if first := next(b, &beatsB); first["phase"] != "idle" {
		t.Fatalf("initial event = %v", first)
	}
	waitClients := func(n int) {
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			s.deploy.mu.Lock()
			got := len(s.deploy.clients)
			s.deploy.mu.Unlock()
			if got == n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("clients = %d, want %d", got, n)
			}
		}
	}
	waitClients(2)

	body := `{"phase":"signing","short_sha":"feedbee","title":"Deploy board"}`
	if rec := postDeploy(s.Handler(), body, signDeploy(body)); rec.Code != http.StatusNoContent {
		t.Fatalf("webhook: %d", rec.Code)
	}
	for _, r := range []struct {
		rd    *bufio.Reader
		beats *int
	}{{a, &beatsA}, {b, &beatsB}} {
		ev := next(r.rd, r.beats)
		if ev["phase"] != "signing" || ev["short_sha"] != "feedbee" || ev["title"] != "Deploy board" {
			t.Fatalf("broadcast = %v", ev)
		}
	}
	// Heartbeats keep the stream open between rollouts.
	for beatsA == 0 {
		line, err := a.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, ": keep-alive") {
			beatsA++
		}
	}

	// A client that never reads is dropped instead of slowing the others.
	slow := &deployClient{ch: make(chan []byte, deployClientQueue), gone: make(chan struct{})}
	s.deploy.mu.Lock()
	s.deploy.clients[slow] = struct{}{}
	s.deploy.mu.Unlock()
	for range deployClientQueue + 1 {
		body := `{"phase":"rolling_out","services":{"simulator":"updating"}}`
		postDeploy(s.Handler(), body, signDeploy(body))
	}
	select {
	case <-slow.gone:
	default:
		t.Fatal("slow client was not dropped")
	}
	s.deploy.mu.Lock()
	_, still := s.deploy.clients[slow]
	s.deploy.mu.Unlock()
	if still {
		t.Fatal("slow client still registered")
	}
	if ev := next(b, &beatsB); ev["phase"] != "rolling_out" {
		t.Fatalf("reading client lost the broadcast: %v", ev)
	}
}

func TestDeployStaleRolloutExpires(t *testing.T) {
	s := deployService(t, true)
	s.deploy.stale = 20 * time.Millisecond
	h := s.Handler()
	body := `{"phase":"syncing","short_sha":"abc1234"}`
	if rec := postDeploy(h, body, signDeploy(body)); rec.Code != http.StatusNoContent {
		t.Fatalf("webhook: %d", rec.Code)
	}
	for deadline := time.Now().Add(2 * time.Second); deployStatusOf(t, h)["phase"] != "idle"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a silent rollout never expired")
		}
	}
	if hist, _ := deployStatusOf(t, h)["history"].([]any); len(hist) != 0 {
		t.Fatalf("an expired rollout entered the history: %v", hist)
	}
}
