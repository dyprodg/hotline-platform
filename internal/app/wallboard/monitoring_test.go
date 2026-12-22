package wallboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitoringStatusWithoutPrometheus(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestService(1).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/status", nil))
	want := `{"configured":false,"targets":{"up":0,"down":0},"alerts":[]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
}
