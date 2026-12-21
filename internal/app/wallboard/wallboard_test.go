package wallboard

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
)

func newTestService(maxClients int) *Service {
	s, err := New(Config{AllowedOrigins: []string{"https://allowed.test"}, MaxClients: maxClients},
		slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		panic(err)
	}
	return s
}

func TestSnapshotBeforeDataIsUnavailable(t *testing.T) {
	s := newTestService(1)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
	if s.ready.Err() == nil {
		t.Fatal("ready without data")
	}
	s.publish([]byte(`{"events":"1"}`))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"events":"1"}` {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestCORSAndSecurityHeaders(t *testing.T) {
	s := newTestService(1)
	s.publish([]byte(`{}`))
	for origin, want := range map[string]string{"https://allowed.test": "https://allowed.test", "https://evil.test": ""} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("origin %s: allow-origin = %q, want %q", origin, got, want)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("security headers missing: %v", rec.Header())
		}
	}
}

func TestStreamClientLimit(t *testing.T) {
	s := newTestService(0)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when the limit is reached", rec.Code)
	}
}

func TestUnknownPathAndMethod(t *testing.T) {
	s := newTestService(1)
	for _, tc := range []struct{ method, path string }{{http.MethodPost, "/api/v1/snapshot"}, {http.MethodGet, "/admin"}} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code < 400 {
			t.Errorf("%s %s = %d", tc.method, tc.path, rec.Code)
		}
	}
}
