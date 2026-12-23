// Package wallboard is the public read-only API for browsers. It keeps one
// gRPC watch open to the KPI service and fans the latest snapshot out to any
// number of clients, as JSON or as a server-sent event stream. Browsers
// never reach the KPI service directly. It also serves the built front end,
// so that needs no pod of its own.
package wallboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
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
	// Auth switches on the login. Off when Auth.UsersFile is empty.
	Auth AuthConfig
	// CRMAddr is crm-service's internal REST address (host:port), proxied
	// at /api/v1/crm/. Empty: those routes answer 503.
	CRMAddr string
	// PrometheusURL is the base URL of the in-cluster Prometheus behind
	// /api/v1/monitoring/status. Empty: not configured.
	PrometheusURL string
	// Optional ElevenLabs live voice bridge (empty = zero-cost simulator).
	ElevenLabsAPIKeyFile        string
	ElevenLabsAgentL1ID         string
	ElevenLabsAgentL2ID         string
	ElevenLabsCallerAgentID     string
	ElevenLabsWebhookSecretFile string
	// CustomerSessionKeyFile signs customer sessions of the storefront realm
	// (customer_auth.go); CustomerPreviousSessionKeyFile still verifies the
	// sessions of the key before a rotation. Empty: a random key per process.
	CustomerSessionKeyFile         string
	CustomerPreviousSessionKeyFile string
	// DeployWebhookSecretFile holds the HMAC key of the deploy webhook
	// (deploy.go). Empty: the webhook answers 503, the board stays idle.
	DeployWebhookSecretFile string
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
		KPIAddr:                        c.String("KPI_ADDR", "kpi-service:9090"),
		AllowedOrigins:                 origins,
		MaxClients:                     500,
		PushInterval:                   c.Duration("PUSH_INTERVAL", time.Second),
		WebDir:                         c.String("WEB_DIR", "/web"),
		Auth:                           authFromEnv(c),
		CRMAddr:                        c.String("CRM_ADDR", ""),
		PrometheusURL:                  c.String("PROMETHEUS_URL", ""),
		ElevenLabsAPIKeyFile:           c.String("ELEVENLABS_API_KEY_FILE", ""),
		ElevenLabsAgentL1ID:            c.String("ELEVENLABS_AGENT_L1_ID", defaultElevenLabsAgentL1ID),
		ElevenLabsAgentL2ID:            c.String("ELEVENLABS_AGENT_L2_ID", defaultElevenLabsAgentL2ID),
		ElevenLabsCallerAgentID:        c.String("ELEVENLABS_AGENT_CALLER_ID", defaultElevenLabsCallerAgentID),
		ElevenLabsWebhookSecretFile:    c.String("ELEVENLABS_WEBHOOK_SECRET_FILE", ""),
		CustomerSessionKeyFile:         c.String("CUSTOMER_SESSION_KEY_FILE", ""),
		CustomerPreviousSessionKeyFile: c.String("CUSTOMER_PREVIOUS_SESSION_KEY_FILE", ""),
		DeployWebhookSecretFile:        c.String("DEPLOY_WEBHOOK_SECRET_FILE", ""),
	}
}

// Service serves the API.
type Service struct {
	cfg          Config
	log          *slog.Logger
	ready        *platform.Ready
	web          static
	auth         *Auth // nil: no login
	customer     *customerRealm
	deploy       *deployBoard
	mon          *promMonitor // nil: no Prometheus configured
	voiceClient  *http.Client
	voiceBaseURL string
	voiceNow     func() time.Time

	mu      sync.Mutex
	latest  []byte
	clients map[chan []byte]struct{}

	clientsGauge prometheus.Gauge
	pushes       prometheus.Counter
	lastPush     prometheus.Gauge
	responses    *prometheus.CounterVec
}

// New returns a service. It fails when the login or Prometheus URL is
// configured with missing or invalid values.
func New(cfg Config, log *slog.Logger, reg prometheus.Registerer, ready *platform.Ready) (*Service, error) {
	s := &Service{
		cfg: cfg, log: log, ready: ready,
		clients:      map[chan []byte]struct{}{},
		deploy:       newDeployBoard(),
		voiceClient:  newVoiceHTTPClient(),
		voiceBaseURL: defaultElevenLabsBaseURL,
		voiceNow:     time.Now,
		clientsGauge: prometheus.NewGauge(prometheus.GaugeOpts{Name: "hotline_wallboard_stream_clients", Help: "Open event streams."}),
		pushes:       prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_wallboard_snapshots_received_total", Help: "Snapshots received from the KPI service."}),
		lastPush: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "hotline_wallboard_last_snapshot_timestamp_seconds", Help: "Wall-clock time of the newest snapshot from the KPI service, Unix seconds.",
		}),
		responses: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hotline_wallboard_http_responses_total", Help: "HTTP responses of the public port, by status class.",
		}, []string{"code"}),
	}
	for _, c := range []string{"2xx", "3xx", "4xx", "5xx"} {
		s.responses.WithLabelValues(c)
	}
	reg.MustRegister(s.clientsGauge, s.pushes, s.lastPush, s.responses)
	cfg.Auth.CRMAddr = cfg.CRMAddr
	auth, err := NewAuth(cfg.Auth, log, reg)
	if err != nil {
		return nil, err
	}
	s.auth = auth
	if s.customer, err = newCustomerRealm(cfg, log, reg); err != nil {
		return nil, err
	}
	if s.auth != nil && cfg.ElevenLabsWebhookSecretFile != "" {
		s.auth.allowVoiceWebhook = true
	}
	if cfg.PrometheusURL != "" {
		mon, err := newPromMonitor(cfg.PrometheusURL, log)
		if err != nil {
			return nil, fmt.Errorf("PROMETHEUS_URL: %w", err)
		}
		s.mon = mon
	}
	web, err := loadStatic(cfg.WebDir)
	if err != nil {
		log.Error("front end unavailable, serving the API only", "err", err)
	}
	s.web = web
	log.Info("front end", "dir", cfg.WebDir, "files", len(web))
	return s, nil
}

// Run keeps the upstream watch open until ctx ends, reconnecting with
// backoff.
func (s *Service) Run(ctx context.Context) error {
	if s.auth != nil {
		go s.auth.Run(ctx)
	}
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
	s.lastPush.SetToCurrentTime()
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
	mux.HandleFunc("GET /api/v1/session", s.session)
	// Method patterns: a method-less pattern would conflict with "GET /".
	crm := s.crmProxy()
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete} {
		mux.Handle(m+" /api/v1/crm/", crm)
	}
	mux.HandleFunc("GET /api/v1/monitoring/status", s.monitoringStatus)
	s.routesVoice(mux)
	s.routesDeploy(mux)
	mux.Handle("GET /", s.web)
	var h http.Handler = mux
	if s.auth != nil {
		h = s.auth.Wrap(h)
	}
	// The customer realm comes first and never reaches the staff realm.
	h = s.wrapCustomer(h)
	return s.count(s.secure(h))
}

// session tells the front end whether a login is in use, who is signed in,
// in which platform role, and which pages that role may open. An
// administrator who sends X-Hotline-View-As gets the pages of that role as
// effective_role. Without a session the login middleware has already
// answered 401. Without a login there is no account: the answer is
// {"auth": false}, and the role fields only appear for a view-as request.
func (s *Service) session(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	body := map[string]any{"auth": s.auth != nil}
	p := principalFrom(r.Context())
	if p.User != "" {
		body["user"], body["display_name"] = p.User, p.DisplayName
	}
	if role, effective := s.roles(r); p.User != "" || effective != role {
		body["role"], body["effective_role"] = role, effective
		body["allowed_routes"] = api.AllowedRoutesFor(effective)
	}
	_ = json.NewEncoder(w).Encode(body)
}

// count records the status class of every response.
func (s *Service) count(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			code := sw.code
			if code == 0 {
				code = http.StatusOK
			}
			s.responses.WithLabelValues(strconv.Itoa(code/100) + "xx").Inc()
		}()
		next.ServeHTTP(sw, r)
	})
}

// statusWriter remembers the status code. Unwrap keeps Flush and deadlines
// working through http.ResponseController; ReadFrom keeps sendfile.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(w.ResponseWriter, r)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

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
