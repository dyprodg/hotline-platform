// Command kpi-service computes live figures from the event stream and
// serves them over gRPC.
package main

import (
	"context"
	"os"

	_ "time/tzdata" // the distroless image has no zoneinfo

	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("kpi-service", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := kpiservice.FromEnv(d.Config)
		nc, js, err := bus.Connect(bus.OptionsFromEnv(d.Config, "kpi-service", d.Log))
		if err != nil {
			return nil, err
		}
		svc, err := kpiservice.New(cfg, d.Log, js, d.Registry, d.Ready)
		if err != nil {
			nc.Close()
			return nil, err
		}
		return func(ctx context.Context) error {
			defer nc.Drain() //nolint:errcheck // best effort on shutdown
			return svc.Run(ctx)
		}, nil
	}))
}
