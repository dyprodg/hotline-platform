package wallboard

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func crmService(t *testing.T, addr string) *Service {
	t.Helper()
	s, err := New(Config{MaxClients: 1, CRMAddr: addr}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type seen struct {
	path, query string
	header      http.Header
}

func TestCRMProxyForwardsAndScrubs(t *testing.T) {
	got := make(chan seen, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- seen{r.URL.Path, r.URL.RawQuery, r.Header.Clone()}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[]}`)
	}))
	defer upstream.Close()
	h := crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler()

	for _, tc := range []struct{ persona, want string }{{"marco-l2", "marco-l2"}, {"Marco\r\nX: 1", ""}, {"", ""}} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/crm/customers?q=muster&limit=5", nil)
		req.Header.Set("Cookie", "__Host-hotline_session=x")
		req.Header.Set("Authorization", "Bearer x")
		req.Header.Set("X-Hotline-User", "admin")
		req.Header.Set("X-Hotline-Other", "x")
		if tc.persona != "" {
			req.Header.Set(personaHeader, tc.persona)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		s := <-got
		if s.path != "/v1/customers" || s.query != "q=muster&limit=5" {
			t.Errorf("forwarded to %s?%s", s.path, s.query)
		}
		if s.header.Get("Cookie") != "" || s.header.Get("Authorization") != "" || s.header.Get("X-Hotline-Other") != "" {
			t.Errorf("credentials or foreign headers forwarded: %v", s.header)
		}
		if s.header.Get(userHeader) != "anonymous" || s.header.Get(personaHeader) != tc.want {
			t.Errorf("user %q persona %q, want anonymous and %q", s.header.Get(userHeader), s.header.Get(personaHeader), tc.want)
		}
	}
}

func TestCRMProxyRefusesOddPaths(t *testing.T) {
	h := crmService(t, "127.0.0.1:1").crmProxy()
	for _, raw := range []string{"/api/v1/crm/", "/api/v1/crm/a/../audit", "/api/v1/crm//customers", "/api/v1/crm/customers/"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = raw
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", raw, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL = &url.URL{Path: "/api/v1/crm/customers/a/b", RawPath: "/api/v1/crm/customers/a%2Fb"}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("encoded slash = %d", rec.Code)
	}
}

func TestCRMProxyWithoutOrUnreachableUpstream(t *testing.T) {
	for addr, want := range map[string]int{"": http.StatusServiceUnavailable, "127.0.0.1:1": http.StatusBadGateway} {
		rec := httptest.NewRecorder()
		crmService(t, addr).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/crm/customers", nil))
		var body map[string]string
		if rec.Code != want || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["error"] == "" {
			t.Errorf("CRMAddr %q: %d %s", addr, rec.Code, rec.Body)
		}
	}
}

// The real stub behind the real proxy: JSON and the event stream arrive.
func TestCRMProxyAgainstTheStub(t *testing.T) {
	svc, err := crm.New(crm.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(svc.APIHandler())
	defer upstream.Close()
	front := httptest.NewServer(crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler())
	defer front.Close()

	resp, err := front.Client().Post(front.URL+"/api/v1/crm/changes", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var draft api.ChangeDraft
	err = json.NewDecoder(resp.Body).Decode(&draft)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || draft.ID == "" {
		t.Fatalf("change = %d %+v %v", resp.StatusCode, draft, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, front.URL+"/api/v1/crm/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 64)
	n, err := resp.Body.Read(buf)
	if err != nil || resp.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(string(buf[:n]), ": connected") {
		t.Fatalf("events through the proxy: %q %v", buf[:n], err)
	}
}
