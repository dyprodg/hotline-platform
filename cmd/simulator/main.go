// Command simulator publishes simulated contact-center events to NATS.
package main

import (
	"context"
	"os"

	_ "time/tzdata" // the distroless image has no zoneinfo

	"github.com/dyprodg/hotline-platform/internal/app/simulator"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("simulator", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := simulator.FromEnv(d.Config)
		nc, js, err := bus.Connect(bus.OptionsFromEnv(d.Config, "simulator", d.Log))
		if err != nil {
			return nil, err
		}
		svc := simulator.New(cfg, d.Log, js, d.Registry, d.Ready)
		return func(ctx context.Context) error {
			defer nc.Drain() //nolint:errcheck // best effort on shutdown
			return svc.Run(ctx)
		}, nil
	}))
}
