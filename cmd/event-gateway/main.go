// Command event-gateway validates raw events against the contract and
// forwards them to the platform.
package main

import (
	"context"
	"os"

	"github.com/dyprodg/hotline-platform/internal/app/gateway"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("event-gateway", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := gateway.FromEnv(d.Config)
		nc, js, err := bus.Connect(bus.OptionsFromEnv(d.Config, "event-gateway", d.Log))
		if err != nil {
			return nil, err
		}
		svc, err := gateway.New(cfg, d.Log, js, d.Registry, d.Ready)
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
