// Command wallboard-api serves live figures to browsers as JSON and
// server-sent events.
package main

import (
	"context"
	"os"

	"golang.org/x/sync/errgroup"

	"github.com/dyprodg/hotline-platform/internal/app/wallboard"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("wallboard-api", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := wallboard.FromEnv(d.Config)
		addr := d.Config.String("HTTP_ADDR", ":8080")
		svc, err := wallboard.New(cfg, d.Log, d.Registry, d.Ready)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			g, ctx := errgroup.WithContext(ctx)
			g.Go(func() error { return svc.Run(ctx) })
			g.Go(func() error {
				srv := platform.NewHTTPServer(addr, svc.Handler())
				return platform.ServeHTTP(ctx, d.Log.With("listener", "api"), srv)
			})
			return g.Wait()
		}, nil
	}))
}
