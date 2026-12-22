package wallboard

import (
	"encoding/json"
	"net/http"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// monitoringStatus serves the reduced Prometheus summary. Without a
// Prometheus it reports configured: false, so the front end can hide the
// panel without an error.
func (s *Service) monitoringStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(api.MonitoringStatus{Alerts: []api.MonitoringAlert{}})
}
