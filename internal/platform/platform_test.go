package platform

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConfigCollectsEveryProblem(t *testing.T) {
	t.Setenv("T_DURATION", "soon")
	t.Setenv("T_FLOAT", "fast")
	t.Setenv("T_BOOL", "maybe")
	t.Setenv("T_OK", "250ms")
	var c Config
	c.Duration("T_DURATION", time.Second)
	c.Float("T_FLOAT", 1)
	c.Bool("T_BOOL", true)
	c.Required("T_MISSING")
	if got := c.Duration("T_OK", 0); got != 250*time.Millisecond {
		t.Errorf("T_OK = %v", got)
	}
	err := c.Err()
	for _, key := range []string{"T_DURATION", "T_FLOAT", "T_BOOL", "T_MISSING"} {
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("error %v does not mention %s", err, key)
		}
	}
}

func TestOpsEndpoints(t *testing.T) {
	ready := NewReady("warming up")
	h := OpsHandler(NewRegistry(), ready)
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.String()
	}
	if code, _ := get("/healthz"); code != http.StatusOK {
		t.Errorf("healthz = %d", code)
	}
	if code, body := get("/readyz"); code != http.StatusServiceUnavailable || !strings.Contains(body, "warming up") {
		t.Errorf("readyz before ready = %d %q", code, body)
	}
	ready.Set()
	if code, _ := get("/readyz"); code != http.StatusOK {
		t.Errorf("readyz after ready = %d", code)
	}
	if code, body := get("/metrics"); code != http.StatusOK || !strings.Contains(body, "go_goroutines") {
		t.Errorf("metrics = %d", code)
	}
}
