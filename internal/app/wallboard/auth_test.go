package wallboard

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/dyprodg/hotline-platform/internal/platform"
)

const (
	testUser     = "dispo"
	testPassword = "test-only-password-1"
	keyA         = "session-key-A-0123456789abcdef0123456789abcdef"
	keyB         = "session-key-B-0123456789abcdef0123456789abcdef"
)

// Hashing costs real time, so the hashes are made once.
var hashes = sync.OnceValues(func() (map[string]string, error) {
	out := map[string]string{}
	for _, pw := range []string{testPassword, "changed-password-2"} {
		h, err := HashPassword(pw)
		if err != nil {
			return nil, err
		}
		out[pw] = h
	}
	return out, nil
})

type authEnv struct {
	t     *testing.T
	dir   string
	cfg   AuthConfig
	svc   *Service
	h     http.Handler
	clock time.Time
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func usersFile(t *testing.T, password string) string {
	t.Helper()
	h, err := hashes()
	if err != nil {
		t.Fatal(err)
	}
	return "# test users\n" + testUser + ":" + h[password] + "\n"
}

func newAuthEnv(t *testing.T, mutate ...func(*AuthConfig)) *authEnv {
	t.Helper()
	dir := t.TempDir()
	e := &authEnv{t: t, dir: dir, clock: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)}
	e.cfg = AuthConfig{
		UsersFile:              filepath.Join(dir, "users"),
		SessionKeyFile:         filepath.Join(dir, "session-key"),
		PreviousSessionKeyFile: filepath.Join(dir, "previous-session-key"),
		SessionTTL:             time.Hour,
		SecureCookie:           true,
		LoginBurst:             5,
		LoginEvery:             12 * time.Second,
	}
	for _, m := range mutate {
		m(&e.cfg)
	}
	writeFile(t, e.cfg.UsersFile, usersFile(t, testPassword))
	writeFile(t, e.cfg.SessionKeyFile, keyA+"\n")
	svc, err := New(Config{MaxClients: 2, WebDir: webDir(t), Auth: e.cfg},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	svc.auth.now = func() time.Time { return e.clock }
	svc.publish([]byte(`{"events":"1"}`))
	e.svc, e.h = svc, svc.Handler()
	return e
}

func webDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"index.html": "<html>", "favicon.svg": "<svg/>", "robots.txt": "", "assets/app.js": "js"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		writeFile(t, p, body)
	}
	return dir
}

type req struct {
	method, path, body string
	header             map[string]string
	cookie             *http.Cookie
	remote             string
}

func (e *authEnv) do(r req) *httptest.ResponseRecorder {
	e.t.Helper()
	if r.method == "" {
		r.method = http.MethodGet
	}
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, hr)
	return rec
}

// login posts JSON the way a script or the browser's fetch does.
func (e *authEnv) login(user, password string, extra ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"username": user, "password": password})
	h := map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"}
	r := req{method: http.MethodPost, path: "/api/v1/login", body: string(b), header: h}
	if len(extra) == 1 {
		r.remote = extra[0]
	}
	return e.do(r)
}

func (e *authEnv) sessionCookie() *http.Cookie {
	e.t.Helper()
	rec := e.login(testUser, testPassword)
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	return sessionOf(e.t, rec)
}

func sessionOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if strings.HasSuffix(c.Name, "hotline_session") {
			return c
		}
	}
	t.Fatalf("no session cookie in %v", rec.Header())
	return nil
}

func TestUnauthenticatedAccess(t *testing.T) {
	e := newAuthEnv(t)
	for _, path := range []string{"/api/v1/snapshot", "/api/v1/stream", "/api/v1/session"} {
		rec := e.do(req{path: path})
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s = %d %q, want 401 JSON", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), "authentication required") {
			t.Errorf("%s body = %s", path, rec.Body)
		}
	}
	for _, path := range []string{"/", "/report", "/wallboard"} {
		rec := e.do(req{path: path})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(path) {
			t.Errorf("%s = %d to %q, want a redirect to the login", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Built code is public since v5: the storefront (/helvetiatel) loads it
	// without a staff session. It holds no data; every data API stays closed.
	for _, path := range []string{"/login", "/login.css", "/favicon.svg", "/robots.txt", "/assets/app.js"} {
		if rec := e.do(req{path: path}); rec.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200 without a session", path, rec.Code)
		}
	}
	// Health, readiness and metrics are on the ops port, which has no login.
	ops := platform.OpsHandler(prometheus.NewRegistry(), platform.NewReady("x"))
	for _, path := range []string{"/healthz", "/metrics"} {
		rec := httptest.NewRecorder()
		ops.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("ops %s = %d", path, rec.Code)
		}
	}
}

func TestLoginSetsAHardenedCookie(t *testing.T) {
	e := newAuthEnv(t)
	rec := e.login(testUser, testPassword)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	c := sessionOf(t, rec)
	if c.Name != "__Host-hotline_session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode ||
		c.Path != "/" || c.Domain != "" || c.MaxAge != 3600 {
		t.Errorf("cookie = %+v", c)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("login answer may be cached")
	}
	for _, path := range []string{"/api/v1/snapshot", "/", "/report"} {
		if got := e.do(req{path: path, cookie: c}); got.Code != http.StatusOK {
			t.Errorf("%s with session = %d", path, got.Code)
		}
	}
	got := e.do(req{path: "/api/v1/session", cookie: c})
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"user":"dispo"`) {
		t.Errorf("session = %d %s", got.Code, got.Body)
	}
	if v := testutil.ToFloat64(e.svc.auth.logins.WithLabelValues("success")); v != 1 {
		t.Errorf("successful logins = %v", v)
	}
}

func TestInsecureCookieForLocalHTTP(t *testing.T) {
	e := newAuthEnv(t, func(c *AuthConfig) { c.SecureCookie = false })
	c := sessionOf(t, e.login(testUser, testPassword))
	if c.Name != "hotline_session" || c.Secure || !c.HttpOnly {
		t.Errorf("cookie = %+v", c)
	}
}

func TestFormLoginRedirectsToNext(t *testing.T) {
	e := newAuthEnv(t)
	form := url.Values{"username": {testUser}, "password": {testPassword}, "next": {"/report?day=2"}}
	rec := e.do(req{method: http.MethodPost, path: "/api/v1/login", body: form.Encode(),
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "http://example.com"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/report?day=2" {
		t.Fatalf("form login = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	// Once signed in, the login page sends the browser on.
	if got := e.do(req{path: "/login?next=/report", cookie: sessionOf(t, rec)}); got.Code != http.StatusSeeOther || got.Header().Get("Location") != "/report" {
		t.Errorf("login page with session = %d to %q", got.Code, got.Header().Get("Location"))
	}
}

func TestWrongPassword(t *testing.T) {
	e := newAuthEnv(t)
	for _, tc := range []struct{ user, password string }{{testUser, "wrong"}, {"nobody", testPassword}, {testUser, ""}} {
		rec := e.login(tc.user, tc.password)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusBadRequest {
			t.Errorf("%s/%q = %d", tc.user, tc.password, rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s/%q set a cookie", tc.user, tc.password)
		}
	}
	// The form shows the error next to the fields and keeps the name.
	form := url.Values{"username": {testUser}, "password": {"wrong"}}
	rec := e.do(req{method: http.MethodPost, path: "/api/v1/login", body: form.Encode(),
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnauthorized || !strings.Contains(body, `role="alert"`) ||
		!strings.Contains(body, `aria-invalid="true"`) || !strings.Contains(body, `value="dispo"`) || strings.Contains(body, "wrong") {
		t.Errorf("form error = %d\n%s", rec.Code, body)
	}
	if v := testutil.ToFloat64(e.svc.auth.logins.WithLabelValues("failure")); v != 3 {
		t.Errorf("failed logins = %v, want 3", v)
	}
}

func TestSessionExpires(t *testing.T) {
	e := newAuthEnv(t)
	c := e.sessionCookie()
	e.clock = e.clock.Add(59 * time.Minute)
	if rec := e.do(req{path: "/api/v1/snapshot", cookie: c}); rec.Code != http.StatusOK {
		t.Fatalf("before expiry = %d", rec.Code)
	}
	e.clock = e.clock.Add(time.Minute)
	if rec := e.do(req{path: "/api/v1/snapshot", cookie: c}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after expiry = %d, want 401", rec.Code)
	}
}

func TestTamperedCookiesAreRejected(t *testing.T) {
	e := newAuthEnv(t)
	c := e.sessionCookie()
	payload, mac, _ := strings.Cut(c.Value, ".")
	forged := strings.Replace(payload, "a", "b", 1) + "." + mac
	for _, v := range []string{forged, payload, payload + ".", "", "x.y.z", c.Value + "x"} {
		bad := *c
		bad.Value = v
		if rec := e.do(req{path: "/api/v1/snapshot", cookie: &bad}); rec.Code != http.StatusUnauthorized {
			t.Errorf("cookie %q = %d", v, rec.Code)
		}
	}
	// A cookie signed with a key the service never had.
	other := *c
	other.Value = payload + "." + sign([]byte(keyB), payload)
	if rec := e.do(req{path: "/api/v1/snapshot", cookie: &other}); rec.Code != http.StatusUnauthorized {
		t.Errorf("foreign key = %d", rec.Code)
	}
}

func TestSessionKeyRotation(t *testing.T) {
	e := newAuthEnv(t)
	old := e.sessionCookie()
	ok := func(c *http.Cookie) bool { return e.do(req{path: "/api/v1/snapshot", cookie: c}).Code == http.StatusOK }

	// Step 1: the new key signs, the old one still verifies.
	writeFile(t, e.cfg.SessionKeyFile, keyB)
	writeFile(t, e.cfg.PreviousSessionKeyFile, keyA)
	if err := e.svc.auth.Reload(); err != nil {
		t.Fatal(err)
	}
	if !ok(old) {
		t.Fatal("a session from before the rotation was rejected while the previous key is still listed")
	}
	fresh := e.sessionCookie()
	payload, mac, _ := strings.Cut(fresh.Value, ".")
	if mac != sign([]byte(keyB), payload) {
		t.Fatal("new sessions are not signed with the new key")
	}

	// Step 2: the previous key is dropped.
	writeFile(t, e.cfg.PreviousSessionKeyFile, "")
	if err := e.svc.auth.Reload(); err != nil {
		t.Fatal(err)
	}
	if ok(old) {
		t.Fatal("a session signed with the dropped key is still accepted")
	}
	if !ok(fresh) {
		t.Fatal("a session signed with the current key was rejected")
	}
	if n := len(e.svc.auth.creds.Load().keys); n != 1 {
		t.Fatalf("keys = %d", n)
	}
}

func TestPasswordChangeAndRemovedUserEndSessions(t *testing.T) {
	e := newAuthEnv(t)
	c := e.sessionCookie()
	writeFile(t, e.cfg.UsersFile, usersFile(t, "changed-password-2"))
	if err := e.svc.auth.Reload(); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(req{path: "/api/v1/snapshot", cookie: c}); rec.Code != http.StatusUnauthorized {
		t.Errorf("session after a password change = %d", rec.Code)
	}
	if rec := e.login(testUser, "changed-password-2"); rec.Code != http.StatusNoContent {
		t.Errorf("login with the new password = %d", rec.Code)
	}
}

func TestBrokenFilesKeepTheLastGoodCredentials(t *testing.T) {
	e := newAuthEnv(t)
	c := e.sessionCookie()
	writeFile(t, e.cfg.SessionKeyFile, "short")
	if err := e.svc.auth.Reload(); err == nil {
		t.Fatal("a short key was accepted")
	}
	writeFile(t, e.cfg.SessionKeyFile, keyA)
	writeFile(t, e.cfg.UsersFile, "dispo:plaintext\n")
	if err := e.svc.auth.Reload(); err == nil {
		t.Fatal("a plaintext password was accepted")
	}
	if rec := e.do(req{path: "/api/v1/snapshot", cookie: c}); rec.Code != http.StatusOK {
		t.Errorf("session after a failed reload = %d", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	e := newAuthEnv(t)
	c := e.sessionCookie()
	rec := e.do(req{method: http.MethodPost, path: "/api/v1/logout", cookie: c,
		header: map[string]string{"Sec-Fetch-Site": "same-origin", "Accept": "application/json"}})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	cleared := sessionOf(t, rec)
	if cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.HttpOnly || !cleared.Secure {
		t.Errorf("logout cookie = %+v", cleared)
	}
	// The form posts and lands on the login page.
	rec = e.do(req{method: http.MethodPost, path: "/api/v1/logout", cookie: c})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("form logout = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	// The browser drops the cookie; without it nothing is served.
	if rec := e.do(req{path: "/api/v1/snapshot"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("after logout = %d", rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newAuthEnv(t)
	attacker, other := "192.0.2.7:4000", "198.51.100.9:4000"
	for i := range 5 {
		if rec := e.login(testUser, "wrong", attacker); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, rec.Code)
		}
	}
	rec := e.login(testUser, testPassword, attacker)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "12" {
		t.Fatalf("6th attempt = %d, Retry-After %q; want 429 and 12", rec.Code, rec.Header().Get("Retry-After"))
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("a rate-limited login set a cookie, even with the right password")
	}
	if rec := e.login(testUser, testPassword, other); rec.Code != http.StatusNoContent {
		t.Errorf("another address = %d", rec.Code)
	}
	e.clock = e.clock.Add(12 * time.Second)
	if rec := e.login(testUser, testPassword, attacker); rec.Code != http.StatusNoContent {
		t.Errorf("after the refill = %d", rec.Code)
	}
	if rec := e.login(testUser, testPassword, attacker); rec.Code != http.StatusTooManyRequests {
		t.Errorf("one token only = %d", rec.Code)
	}
	if v := testutil.ToFloat64(e.svc.auth.logins.WithLabelValues("rate_limited")); v != 2 {
		t.Errorf("rate-limited logins = %v", v)
	}
}

func TestRateLimitBehindProxies(t *testing.T) {
	e := newAuthEnv(t, func(c *AuthConfig) { c.ProxyHops = 2; c.LoginBurst = 1 })
	post := func(xff string) int {
		r := req{method: http.MethodPost, path: "/api/v1/login", body: `{"username":"x","password":"y"}`, remote: "10.0.0.5:80",
			header: map[string]string{"Content-Type": "application/json", "X-Forwarded-For": xff}}
		return e.do(r).Code
	}
	// Client 203.0.113.1 behind the reverse proxy (10.1.1.1) and the ingress.
	if code := post("203.0.113.1, 10.1.1.1"); code != http.StatusUnauthorized {
		t.Fatalf("first = %d", code)
	}
	// Forging an address on the left does not give a fresh bucket.
	if code := post("1.2.3.4, 203.0.113.1, 10.1.1.1"); code != http.StatusTooManyRequests {
		t.Errorf("forged left entry = %d, want 429", code)
	}
	if code := post("203.0.113.2, 10.1.1.1"); code != http.StatusUnauthorized {
		t.Errorf("another client = %d", code)
	}
}

func TestCrossOriginRequestsAreRefused(t *testing.T) {
	e := newAuthEnv(t)
	body := `{"username":"dispo","password":"` + testPassword + `"}`
	for name, h := range map[string]map[string]string{
		"cross-site fetch":   {"Sec-Fetch-Site": "cross-site"},
		"same-site fetch":    {"Sec-Fetch-Site": "same-site"},
		"foreign origin":     {"Origin": "https://evil.test"},
		"foreign form login": {"Origin": "https://evil.test", "Content-Type": "application/x-www-form-urlencoded"},
	} {
		if h["Content-Type"] == "" {
			h["Content-Type"] = "application/json"
		}
		rec := e.do(req{method: http.MethodPost, path: "/api/v1/login", body: body, header: h})
		if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: login = %d", name, rec.Code)
		}
	}
	c := e.sessionCookie()
	rec := e.do(req{method: http.MethodPost, path: "/api/v1/logout", cookie: c, header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site logout = %d", rec.Code)
	}
	// Same origin by Origin and Host, as older browsers send it.
	rec = e.do(req{method: http.MethodPost, path: "/api/v1/login", body: body,
		header: map[string]string{"Content-Type": "application/json", "Origin": "http://example.com"}})
	if rec.Code != http.StatusNoContent {
		t.Errorf("same-origin login = %d", rec.Code)
	}
	if v := testutil.ToFloat64(e.svc.auth.logins.WithLabelValues("cross_origin")); v != 4 {
		t.Errorf("cross-origin logins = %v", v)
	}
}

func TestLoginPage(t *testing.T) {
	e := newAuthEnv(t)
	rec := e.do(req{path: `/login?next=/report"><script>alert(1)</script>`})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `<form method="post" action="/api/v1/login">`) ||
		!strings.Contains(body, `autocomplete="current-password"`) || strings.Contains(body, "<script") {
		t.Fatalf("login page = %d\n%s", rec.Code, body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP = %q", csp)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", rec.Header())
	}
	if css := e.do(req{path: "/login.css"}); !strings.HasPrefix(css.Header().Get("Content-Type"), "text/css") {
		t.Errorf("stylesheet type = %q", css.Header().Get("Content-Type"))
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "/",
		"/report":                 "/report",
		"/report?day=2":           "/report?day=2",
		"//evil.test":             "/",
		"/\\evil.test":            "/",
		"https://evil.test":       "/",
		"/login":                  "/",
		"/api/v1/logout":          "/",
		"/%0d%0aSet-Cookie:x=1":   "/",
		"/a\r\nSet-Cookie: x=1":   "/",
		"javascript:alert(1)":     "/",
		strings.Repeat("/a", 300): "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuthOffServesEverything(t *testing.T) {
	s := newTestService(1)
	s.publish([]byte(`{}`))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/session", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"auth":false}` {
		t.Errorf("session without login = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("login page without login = %d", rec.Code)
	}
}

func TestAuthConfigFromEnv(t *testing.T) {
	t.Setenv("AUTH_USERS_FILE", "/etc/hotline/auth/users")
	c := &platform.Config{}
	cfg := authFromEnv(c)
	if !cfg.Enabled() || c.Err() == nil {
		t.Fatal("a users file without a session key must be a configuration error")
	}
	t.Setenv("AUTH_SESSION_KEY_FILE", "/etc/hotline/auth/session-key")
	t.Setenv("AUTH_PROXY_HOPS", "2")
	c = &platform.Config{}
	if cfg = authFromEnv(c); c.Err() != nil || cfg.ProxyHops != 2 || !cfg.SecureCookie || cfg.SessionTTL != 12*time.Hour {
		t.Fatalf("cfg = %+v, err = %v", cfg, c.Err())
	}
	if _, err := NewAuth(AuthConfig{UsersFile: filepath.Join(t.TempDir(), "missing"), SessionKeyFile: "x", SessionTTL: time.Hour, LoginBurst: 1, LoginEvery: time.Second},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry()); err == nil {
		t.Fatal("missing users file accepted")
	}
}

func TestHashBounds(t *testing.T) {
	h, err := HashPassword("pw")
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseHash(h)
	if err != nil || !p.matches("pw") || p.matches("pW") {
		t.Fatalf("round trip: %v", err)
	}
	for _, bad := range []string{
		"$argon2id$v=19$m=4194304,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", // 4 GiB
		"$argon2id$v=19$m=19456,t=99,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$2y$10$abcdefghijklmnopqrstuv",
		"plaintext",
	} {
		if _, err := parseHash(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestResponsesAreCounted(t *testing.T) {
	e := newAuthEnv(t)
	e.do(req{path: "/api/v1/snapshot"})
	e.do(req{path: "/api/v1/snapshot", cookie: e.sessionCookie()})
	if v := testutil.ToFloat64(e.svc.responses.WithLabelValues("4xx")); v != 1 {
		t.Errorf("4xx = %v", v)
	}
	if v := testutil.ToFloat64(e.svc.responses.WithLabelValues("2xx")); v != 2 { // login and snapshot
		t.Errorf("2xx = %v", v)
	}
}

// The edu suite is a site of its own but stays behind the staff login.
func TestEduPagesNeedASession(t *testing.T) {
	e := newAuthEnv(t)
	paths := []string{"/edu", "/edu/workspace", "/edu/desk", "/edu/quests", "/edu/transcripts", "/edu/board", "/edu/studio",
		"/edu/wbt/wbt_billing", "/edu/wbt/pack_helvetiatel_v1/wbt_billing"}
	for _, path := range paths {
		rec := e.do(req{path: path})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(path) {
			t.Errorf("%s = %d to %q, want a redirect to the login", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, path := range []string{"/packs", "/board?pack=x", "/recordings?learner=x", "/guard/stream?session=x"} {
		if rec := e.do(req{path: "/api/v1/crm/edu" + path}); rec.Code != http.StatusUnauthorized {
			t.Errorf("edu API %s without a session = %d", path, rec.Code)
		}
	}
	c := e.sessionCookie()
	for _, path := range paths {
		rec := e.do(req{path: path, cookie: c})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "style-src 'self'") {
			t.Errorf("%s with a session = %d %q", path, rec.Code, rec.Header().Get("Content-Security-Policy"))
		}
		// Live voice on /edu/desk: the microphone and the ElevenLabs socket,
		// without inline styles or blob: and data: workers.
		csp := rec.Header().Get("Content-Security-Policy")
		for _, want := range []string{"connect-src 'self' wss://api.elevenlabs.io;", "worker-src 'self';", "style-src 'self';"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: policy %q lacks %q", path, csp, want)
			}
		}
		if got := rec.Header().Get("Permissions-Policy"); got != "camera=(), geolocation=(), microphone=(self)" {
			t.Errorf("%s: Permissions-Policy = %q", path, got)
		}
		if next := path + "?scenario=scn_1"; safeNext(next) != next {
			t.Errorf("the login does not return to %s", next)
		}
	}
	for _, path := range []string{"/edu/admin", "/edu/wbt", "/edu/wbt/", "/edu/wbt/a/b/c", "/edu/wbt/Pack-1/wbt_x", "/edu/wbt/pack_x/", "/edu/wbt/..%2f..%2fetc"} {
		if rec := e.do(req{path: path, cookie: c}); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
}
