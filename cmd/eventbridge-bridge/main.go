// Command eventbridge-bridge forwards validated events to Amazon
// EventBridge. Credentials and endpoint come from the standard AWS
// environment (AWS_REGION, AWS_ENDPOINT_URL, web identity or keys).
package main

import (
	"context"
	"os"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"

	"github.com/dyprodg/hotline-platform/internal/app/bridge"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("eventbridge-bridge", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := bridge.FromEnv(d.Config)
		awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
		if err != nil {
			return nil, err
		}
		nc, js, err := bus.Connect(bus.OptionsFromEnv(d.Config, "eventbridge-bridge", d.Log))
		if err != nil {
			return nil, err
		}
		svc := bridge.New(cfg, d.Log, js, eventbridge.NewFromConfig(awsCfg), d.Registry, d.Ready)
		return func(ctx context.Context) error {
			defer nc.Drain() //nolint:errcheck // best effort on shutdown
			return svc.Run(ctx)
		}, nil
	}))
}
