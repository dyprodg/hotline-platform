// Package platform holds what every service needs and nothing else: a JSON
// logger, configuration from the environment, and the operations endpoint
// with health, readiness and metrics.
package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Version is set at build time with -ldflags.
var Version = "dev"

// NewLogger returns a JSON logger tagged with the service name. LOG_LEVEL
// selects debug, info (default), warn or error.
func NewLogger(service string) *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(Env("LOG_LEVEL", "info"))); err != nil {
		level = slog.LevelInfo
	}
	h := slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	return slog.New(h).With("service", service, "version", Version)
}

// Env returns the variable or def when it is unset or empty.
func Env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// Config reads typed values from the environment and collects every
// problem, so a misconfigured service reports all of them at once.
type Config struct {
	errs []error
}

// String returns the variable or def.
func (c *Config) String(key, def string) string { return Env(key, def) }

// Required returns the variable and records an error when it is missing.
func (c *Config) Required(key string) string {
	v := Env(key, "")
	if v == "" {
		c.errs = append(c.errs, fmt.Errorf("%s is required", key))
	}
	return v
}

// Duration parses a Go duration such as "30s".
func (c *Config) Duration(key string, def time.Duration) time.Duration {
	v := Env(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return d
}

// Float parses a decimal number.
func (c *Config) Float(key string, def float64) float64 {
	v := Env(key, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return f
}

// Int parses a whole number.
func (c *Config) Int(key string, def int) int {
	v := Env(key, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return n
}

// Fail records a problem found while reading the configuration.
func (c *Config) Fail(err error) { c.errs = append(c.errs, err) }

// Bool parses true or false.
func (c *Config) Bool(key string, def bool) bool {
	v := Env(key, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return b
}

// Err returns all problems found, or nil.
func (c *Config) Err() error { return errors.Join(c.errs...) }

// Ready tracks whether a service can take traffic.
type Ready struct {
	reason atomic.Pointer[string]
}

// NewReady starts as not ready with the given reason.
func NewReady(reason string) *Ready {
	r := &Ready{}
	r.NotReady(reason)
	return r
}

// Set marks the service ready.
func (r *Ready) Set() { r.reason.Store(nil) }

// NotReady marks the service not ready.
func (r *Ready) NotReady(reason string) { r.reason.Store(&reason) }

// Err returns nil when ready.
func (r *Ready) Err() error {
	if p := r.reason.Load(); p != nil {
		return errors.New(*p)
	}
	return nil
}

// NewRegistry returns a metrics registry with Go runtime and process
// collectors.
func NewRegistry() *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return reg
}

// OpsHandler serves /healthz (process alive), /readyz (ready for traffic)
// and /metrics.
func OpsHandler(reg *prometheus.Registry, ready *Ready) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := ready.Err(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
	return mux
}

// NewHTTPServer returns a server with conservative timeouts.
func NewHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// ServeHTTP runs srv until ctx ends, then shuts it down gracefully.
func ServeHTTP(ctx context.Context, log *slog.Logger, srv *http.Server) error {
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Deps are what Main hands to a service.
type Deps struct {
	Log      *slog.Logger
	Config   *Config
	Registry *prometheus.Registry
	Ready    *Ready
}

// Main runs a service: it sets up logging, the operations endpoint on
// OPS_ADDR (default :8081) and signal handling, then calls start. start
// reads its configuration and returns the function that runs the service
// until the context ends. Main returns the process exit code.
func Main(service string, start func(d Deps) (func(context.Context) error, error)) int {
	log := NewLogger(service)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d := Deps{Log: log, Config: &Config{}, Registry: NewRegistry(), Ready: NewReady("starting")}
	opsAddr := d.Config.String("OPS_ADDR", ":8081")
	run, err := start(d)
	if err == nil {
		err = d.Config.Err()
	}
	if err != nil {
		log.Error("cannot start", "err", err)
		return 2
	}

	ops := NewHTTPServer(opsAddr, OpsHandler(d.Registry, d.Ready))
	opsErr := make(chan error, 1)
	go func() { opsErr <- ServeHTTP(ctx, log, ops) }()

	log.Info("started")
	if err := run(ctx); err != nil {
		log.Error("stopped with error", "err", err)
		return 1
	}
	stop()
	if err := <-opsErr; err != nil {
		log.Error("ops server", "err", err)
		return 1
	}
	log.Info("stopped")
	return 0
}
