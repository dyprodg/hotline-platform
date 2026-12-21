package kpi

import "github.com/dyprodg/hotline-platform/internal/scenario"

// ThresholdsFor returns the service-level threshold of every queue.
func ThresholdsFor(sc *scenario.Scenario) Thresholds {
	th := Thresholds{}
	for _, q := range sc.Queues {
		th[q.ID] = q.ServiceLevel.Threshold.D()
	}
	return th
}
