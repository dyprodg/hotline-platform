package wallboard

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/platform"
)

func webService(t *testing.T, files map[string]string) http.Handler {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "web")
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(Config{MaxClients: 1, WebDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func get(h http.Handler, path string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var site = map[string]string{
	"index.html":          "<html>",
	"assets/app-1a2b.js":  "original",
	"assets/engine.wasm":  "wasm",
	"assets/old.js":       "old",
	"assets/old.js.gz":    "old gzip",
	"data/report.parquet": "PAR1",

	"assets/app-1a2b.js.br": "brotli",
	"assets/app-1a2b.js.gz": "gzip",
}

func TestStaticPagesAndHeaders(t *testing.T) {
	h := webService(t, site)
	for _, path := range []string{"/", "/wallboard", "/flow", "/crm", "/inbox", "/portal", "/queues", "/agents", "/call-lab", "/wfm", "/report"} {
		rec := get(h, path)
		if rec.Code != http.StatusOK || rec.Body.String() != "<html>" {
			t.Fatalf("%s = %d %q", path, rec.Code, rec.Body)
		}
		for key, want := range map[string]string{
			"Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-cache",
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Content-Security-Policy": webCSP,
		} {
			if got := rec.Header().Get(key); got != want {
				t.Errorf("%s: %s = %q, want %q", path, key, got, want)
			}
		}
	}
	if strings.Contains(webCSP, "unsafe-inline") || strings.Contains(webCSP, "'unsafe-eval'") || strings.Contains(webCSP, "http") {
		t.Errorf("the policy allows inline code, eval or another origin: %s", webCSP)
	}
	if got := get(h, "/assets/engine.wasm").Header().Get("Content-Type"); got != "application/wasm" {
		t.Errorf("wasm type = %q", got)
	}
}

func TestStaticServesOnlyTheIndexedFiles(t *testing.T) {
	h := webService(t, site)
	for _, path := range []string{
		"/admin", "/assets/", "/assets", "/data", "/index.html", "/assets/app-1a2b.js.br",
		"/../secret.txt", "/assets/../../secret.txt", "/%2e%2e/secret.txt", "/assets/..%2f..%2fsecret.txt", "/api/v1/unknown",
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = strings.NewReplacer("%2e", ".", "%2f", "/").Replace(path)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "outside") {
			t.Errorf("%s = %d %q", path, rec.Code, rec.Body)
		}
	}
}

func TestStaticCompressionAndCaching(t *testing.T) {
	h := webService(t, site)
	for _, tc := range []struct{ path, accept, encoding, body string }{
		{"/assets/app-1a2b.js", "gzip, deflate, br", "br", "brotli"},
		{"/assets/app-1a2b.js", "gzip", "gzip", "gzip"},
		{"/assets/app-1a2b.js", "br;q=0, gzip;q=0.5", "gzip", "gzip"},
		{"/assets/app-1a2b.js", "", "", "original"},
		{"/assets/old.js", "br", "", "old"},
	} {
		rec := get(h, tc.path, "Accept-Encoding", tc.accept)
		if rec.Header().Get("Content-Encoding") != tc.encoding || rec.Body.String() != tc.body {
			t.Errorf("%s with %q: encoding %q body %q", tc.path, tc.accept, rec.Header().Get("Content-Encoding"), rec.Body)
		}
		if rec.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: headers %v", tc.path, rec.Header())
		}
	}
	rec := get(h, "/assets/app-1a2b.js", "Accept-Encoding", "br", "Range", "bytes=0-3")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "orig" || rec.Header().Get("Content-Encoding") != "" {
		t.Errorf("range = %d %q %v", rec.Code, rec.Body, rec.Header())
	}

	tag := get(h, "/data/report.parquet").Header().Get("ETag")
	if tag == "" {
		t.Fatal("no ETag on a file that may change")
	}
	if rec := get(h, "/data/report.parquet", "If-None-Match", tag); rec.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d", rec.Code)
	}
}

func TestSlowClientEndsUpWithTheNewestSnapshot(t *testing.T) {
	s := newTestService(1)
	c := make(chan []byte, 1)
	s.clients[c] = struct{}{}
	for _, b := range []string{"1", "2", "3"} {
		s.publish([]byte(b))
	}
	if got := string(<-c); got != "3" {
		t.Fatalf("client got snapshot %s, want the newest", got)
	}
}
