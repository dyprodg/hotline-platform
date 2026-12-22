// Command crm-service is the telco CRM and its MCP server
// (docs/adr/0008-telco-crm-mcp.md): internal REST on HTTP_ADDR (:8080),
// public MCP on MCP_ADDR (:8090), operations on OPS_ADDR (:8081).
package main

import (
	"context"
	"os"

	"golang.org/x/sync/errgroup"

	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

func main() {
	os.Exit(platform.Main("crm-service", func(d platform.Deps) (func(context.Context) error, error) {
		cfg := crm.FromEnv(d.Config)
		apiAddr := d.Config.String("HTTP_ADDR", ":8080")
		mcpAddr := d.Config.String("MCP_ADDR", ":8090")
		svc, err := crm.New(cfg, d.Log, d.Registry, d.Ready)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			g, ctx := errgroup.WithContext(ctx)
			g.Go(func() error { return svc.Run(ctx) })
			g.Go(func() error {
				srv := platform.NewHTTPServer(apiAddr, svc.APIHandler())
				return platform.ServeHTTP(ctx, d.Log.With("listener", "api"), srv)
			})
			g.Go(func() error {
				srv := platform.NewHTTPServer(mcpAddr, svc.MCPHandler())
				return platform.ServeHTTP(ctx, d.Log.With("listener", "mcp"), srv)
			})
			return g.Wait()
		}, nil
	}))
}
