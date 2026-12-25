package wallboard

import (
	"bufio"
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
	path, query, host string
	header            http.Header
	body              int
}

func TestCRMProxyForwardsAndScrubs(t *testing.T) {
	got := make(chan seen, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Clone(), len(b)}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[]}`)
	}))
	defer upstream.Close()
	h := crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler()

	for _, tc := range []struct{ persona, want string }{{"marco-l2", "marco-l2"}, {"Marco\r\nX: 1", ""}, {"", ""}, {"../sara-sup", ""}} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/crm/customers?q=muster&limit=5", nil)
		req.Host = "hotline.example.com"
		req.Header.Set("Cookie", "__Host-hotline_session=x")
		req.Header.Set("Authorization", "Bearer x")
		req.Header.Set("Proxy-Authorization", "Basic x")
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
		if s.host != "hotline.example.com" {
			t.Errorf("host %q: the cross-origin check in crm-service needs the browser's host", s.host)
		}
		if s.header.Get("Cookie") != "" || s.header.Get("Authorization") != "" || s.header.Get("Proxy-Authorization") != "" || s.header.Get("X-Hotline-Other") != "" {
			t.Errorf("credentials or foreign headers forwarded: %v", s.header)
		}
		if s.header.Get(userHeader) != "anonymous" || s.header.Get(personaHeader) != tc.want {
			t.Errorf("user %q persona %q, want anonymous and %q", s.header.Get(userHeader), s.header.Get(personaHeader), tc.want)
		}
	}

	// Bodies are capped at 64 KiB, with and without a Content-Length.
	big := strings.Repeat("x", crmMaxBody+1)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/crm/changes", strings.NewReader(big))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("large body with length: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/crm/changes", io.NopCloser(strings.NewReader(big)))
	req.ContentLength = -1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	select {
	case s := <-got:
		if s.body > crmMaxBody {
			t.Errorf("upstream received %d bytes", s.body)
		}
	default:
	}
	if rec.Code == http.StatusOK {
		t.Errorf("chunked large body passed: %d", rec.Code)
	}
}

// Only whole training packs may be larger than 64 KiB, up to the limit of
// the edu suite.
func TestCRMProxyPackBodyLimit(t *testing.T) {
	received := make(chan int, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- len(b)
	}))
	defer upstream.Close()
	h := crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler()
	post := func(size int) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/crm/edu/packs/import", strings.NewReader(strings.Repeat("x", size))))
		return rec.Code
	}
	if code := post(crmMaxBody + 1); code != http.StatusOK {
		t.Fatalf("pack above the normal limit = %d", code)
	}
	if n := <-received; n != crmMaxBody+1 {
		t.Errorf("upstream received %d of %d bytes", n, crmMaxBody+1)
	}
	if code := post(eduMaxBody + 1); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized pack = %d", code)
	}
}

func TestCRMProxyRefusesOddPaths(t *testing.T) {
	h := crmService(t, "127.0.0.1:1").crmProxy()
	for _, raw := range []string{"/api/v1/crm/", "/api/v1/crm/a/../audit", "/api/v1/crm//customers", "/api/v1/crm/customers/",
		"/api/v1/crm/./customers", `/api/v1/crm/customers\C-1001`, "/api/v1/crmx/customers", "/api/v1/crm/customers/..",
		"/api/v1/crm/customers/C%1001"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = raw
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", raw, rec.Code)
		}
	}
	for _, u := range []*url.URL{
		{Path: "/api/v1/crm/customers/a/b", RawPath: "/api/v1/crm/customers/a%2Fb"},
		{Path: "/api/v1/crm/customers/a/b", RawPath: "/api/v1/crm/customers/a%2fb"},
		{Path: `/api/v1/crm/customers/a\b`, RawPath: "/api/v1/crm/customers/a%5Cb"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL = u
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", u.RawPath, rec.Code)
		}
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

// The real crm-service behind the real proxy: reads work anonymously,
// shared writes are refused without a session, Call Lab works, and its
// events arrive through the proxy unbuffered.
func TestCRMProxyAgainstTheService(t *testing.T) {
	svc, err := crm.New(crm.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(svc.APIHandler())
	defer upstream.Close()
	front := httptest.NewServer(crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler())
	defer front.Close()

	post := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, front.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", front.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := front.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post("/api/v1/crm/changes", `{"customer_id":"C-1001","kind":"credit","amount_rappen":100,"reason":"x"}`)
	var e api.Error
	_ = json.NewDecoder(resp.Body).Decode(&e)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || e.Code != api.ErrReadOnly {
		t.Fatalf("anonymous write = %d %+v", resp.StatusCode, e)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, front.URL+"/api/v1/crm/events", nil)
	stream, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	if stream.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events content type %q", stream.Header.Get("Content-Type"))
	}
	lines := bufio.NewScanner(stream.Body)
	for lines.Scan() && lines.Text() != ": connected" {
	}

	resp = post("/api/v1/crm/calllab/runs", `{"scenario":"router_fault"}`)
	var run api.CallLabRunResult
	err = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || run.Outcome != api.OutcomeApproved {
		t.Fatalf("call lab = %d %+v %v", resp.StatusCode, run, err)
	}
	for lines.Scan() {
		if line := lines.Text(); strings.HasPrefix(line, "data: ") {
			var ev api.CRMEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil || ev.Edge == "" {
				t.Fatalf("event %q: %v", line, err)
			}
			return
		}
	}
	t.Fatal("no event through the proxy")
}
