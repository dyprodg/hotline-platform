// Package wallboard is the public read-only API for browsers. It keeps one
// gRPC watch open to the KPI service and fans the latest snapshot out to any
// number of clients, as JSON or as a server-sent event stream. Browsers
// never reach the KPI service directly. It also serves the built front end,
// so that needs no pod of its own.
package wallboard

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// Config controls the service.
type Config struct {
	KPIAddr string
	// AllowedOrigins lists origins allowed to read the API from a browser.
	AllowedOrigins []string
	// MaxClients caps concurrent event streams.
	MaxClients int
	// PushInterval is the minimum time between two pushed snapshots.
	PushInterval time.Duration
	// WebDir holds the built front end. Empty or missing: API only.
	WebDir string
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	var origins []string
	for o := range strings.SplitSeq(c.String("ALLOWED_ORIGINS", ""), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	return Config{
		KPIAddr:        c.String("KPI_ADDR", "kpi-service:9090"),
		AllowedOrigins: origins,
		MaxClients:     500,
		PushInterval:   c.Duration("PUSH_INTERVAL", time.Second),
		WebDir:         c.String("WEB_DIR", "/web"),
	}
}

// Service serves the API.
type Service struct {
	cfg   Config
	log   *slog.Logger
	ready *platform.Ready
	web   static

	mu      sync.Mutex
	latest  []byte
	clients map[chan []byte]struct{}

	clientsGauge prometheus.Gauge
	pushes       prometheus.Counter
}

// New returns a service.
func New(cfg Config, log *slog.Logger, reg prometheus.Registerer, ready *platform.Ready) *Service {
	s := &Service{
		cfg: cfg, log: log, ready: ready,
		clients:      map[chan []byte]struct{}{},
		clientsGauge: prometheus.NewGauge(prometheus.GaugeOpts{Name: "hotline_wallboard_stream_clients", Help: "Open event streams."}),
		pushes:       prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_wallboard_snapshots_received_total", Help: "Snapshots received from the KPI service."}),
	}
	reg.MustRegister(s.clientsGauge, s.pushes)
	web, err := loadStatic(cfg.WebDir)
	if err != nil {
		log.Error("front end unavailable, serving the API only", "err", err)
	}
	s.web = web
	log.Info("front end", "dir", cfg.WebDir, "files", len(web))
	return s
}

// Run keeps the upstream watch open until ctx ends, reconnecting with
// backoff.
func (s *Service) Run(ctx context.Context) error {
	conn, err := grpc.NewClient(s.cfg.KPIAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	client := kpiv1.NewKPIServiceClient(conn)
	for wait := time.Second; ctx.Err() == nil; wait = min(2*wait, 30*time.Second) {
		received, err := s.watch(ctx, client)
		if ctx.Err() != nil {
			return nil
		}
		if received {
			wait = time.Second
		}
		s.log.Warn("watch ended, reconnecting", "err", err, "wait", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
	}
	return nil
}

func (s *Service) watch(ctx context.Context, client kpiv1.KPIServiceClient) (bool, error) {
	stream, err := client.WatchSnapshots(ctx, &kpiv1.WatchSnapshotsRequest{MinIntervalMs: s.cfg.PushInterval.Milliseconds()}, grpc.WaitForReady(true))
	if err != nil {
		return false, err
	}
	received := false
	for {
		resp, err := stream.Recv()
		if err != nil {
			return received, err
		}
		received = true
		b, err := protojson.MarshalOptions{UseProtoNames: false, EmitUnpopulated: true}.Marshal(resp.GetSnapshot())
		if err != nil {
			return received, err
		}
		s.publish(b)
	}
}

func (s *Service) publish(b []byte) {
	s.pushes.Inc()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = b
	s.ready.Set()
	for c := range s.clients {
		// A slow client skips snapshots but always ends up with the newest.
		// Only this function sends, and it holds the lock, so there is room
		// after the outdated snapshot has been taken out.
		select {
		case <-c:
		default:
		}
		c <- b
	}
}

// Handler returns the HTTP API.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/snapshot", s.snapshot)
	mux.HandleFunc("GET /api/v1/stream", s.stream)
	mux.Handle("GET /", s.web)
	return s.secure(mux)
}

func (s *Service) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		if o := r.Header.Get("Origin"); o != "" && slices.Contains(s.cfg.AllowedOrigins, o) {
			h.Set("Access-Control-Allow-Origin", o)
			h.Add("Vary", "Origin")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) snapshot(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	b := s.latest
	s.mu.Unlock()
	if b == nil {
		http.Error(w, "no data yet", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Service) stream(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	c := make(chan []byte, 1)
	s.mu.Lock()
	if len(s.clients) >= s.cfg.MaxClients {
		s.mu.Unlock()
		http.Error(w, "too many clients", http.StatusServiceUnavailable)
		return
	}
	s.clients[c] = struct{}{}
	if s.latest != nil {
		c <- s.latest
	}
	s.mu.Unlock()
	s.clientsGauge.Inc()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
		s.clientsGauge.Dec()
	}()

	// Streams outlive the server's write timeout by design.
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-c:
			if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", b); err != nil {
				return
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
