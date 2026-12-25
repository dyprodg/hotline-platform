// Package crm is crm-service: the telco CRM of the fictional HelvetiaTel AG
// and its MCP server (docs/adr/0008-telco-crm-mcp.md). It has three ports:
//
//	:8080  internal REST and server-sent events (/v1/*), reached only through
//	       wallboard-api's proxy at /api/v1/crm/*; /v1/internal/* is for
//	       wallboard-api itself (login checks) and is never proxied
//	:8090  public MCP endpoint (POST /mcp, Streamable HTTP, bearer tokens)
//	:8081  operations (health, readiness, metrics)
//
// The domain lives in internal/telco; this package is transport: identity
// headers, write guards, JSON, the MCP wire protocol and Call Lab.
package crm

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// maxBody caps every request body.
const maxBody = 64 << 10

// Intervals of the background work in Run.
const (
	tokenReload    = 30 * time.Second
	chainCheck     = 5 * time.Minute
	journalName    = "journal.jsonl"
	tokensFileName = "mcp-tokens"
)

// Config controls the service.
type Config struct {
	// DataDir holds the journal. Empty: in memory only.
	DataDir string
	// PublicWrites allows writes to the shared state without a signed-in
	// dashboard user. Off on the demo server while its login is off.
	PublicWrites bool
	// MCPTokensFile lists the accepted MCP bearer tokens as lines
	// "agent-id:sha256-hex". Empty: DataDir/mcp-tokens when DataDir is set.
	// Missing: every MCP request is refused.
	MCPTokensFile string
	// MCPAllowedOrigins are the browser origins allowed on the MCP port.
	// Requests without an Origin header (server to server) always pass.
	MCPAllowedOrigins []string
	// Clock and Tokens replace the wall clock and crypto/rand (tests and
	// the browser test harness). Nil: the real ones.
	Clock  telco.Clock
	Tokens telco.Tokens
	// GeminiAPIKeyFile holds the optional Gemini API key of the L1
	// auto-resolve preview. It is read for every preview, so a rotated
	// secret takes effect without a restart. Empty or missing: the
	// zero-cost deterministic analyzer answers (mode "simulated").
	GeminiAPIKeyFile string
	// GeminiModel is the model of a live preview; it must have a price in
	// the FinOps price list. Empty: the price list's default model.
	GeminiModel string
	// GeminiEndpoint replaces the Generative Language API base URL (tests).
	GeminiEndpoint string
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	var origins []string
	for o := range strings.SplitSeq(c.String("MCP_ALLOWED_ORIGINS", ""), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	return Config{
		DataDir:           c.String("CRM_DATA_DIR", ""),
		PublicWrites:      c.Bool("CRM_PUBLIC_WRITES", false),
		MCPTokensFile:     c.String("MCP_TOKENS_FILE", ""),
		MCPAllowedOrigins: origins,
		GeminiAPIKeyFile:  c.String("GEMINI_API_KEY_FILE", ""),
		GeminiModel:       c.String("GEMINI_MODEL", ""),
	}
}

// Service serves the CRM.
type Service struct {
	cfg       Config
	log       *slog.Logger
	ready     *platform.Ready
	metrics   *api.Metrics
	eng       *telco.Engine
	journal   *telco.Journal
	inbox     *omni.InboxStore
	labBase   *telco.Engine
	wfm       *wfm.Store
	mcp       *mcpServer
	tokens    *tokenStore
	authFails *ipLimiter
	writes    *bucket
	labSlots  chan struct{}
	hashSlots chan struct{}
	roleplay  *omni.RoleplayStore
	finops    *omni.FinOpsStore
	voice     *voiceSessionStore
	v4        *v4
	shop      *storefront
	warroom   *warroomModule
	autoRes   *omni.AutoResolveStore
	edu       *eduModule
}

// observer turns engine updates into metrics.
type observer struct{ m *api.Metrics }

func (o observer) Appended() { o.m.AuditEntries.Inc() }
func (o observer) Change(k api.ChangeKind, out api.Outcome) {
	o.m.Changes.WithLabelValues(string(k), string(out)).Inc()
}
func (o observer) CasesPending(n int) { o.m.CasesPending.Set(float64(n)) }
func (o observer) ChainValid(ok bool) {
	v := 0.0
	if ok {
		v = 1
	}
	o.m.AuditChainValid.Set(v)
}

// New opens the journal, folds it onto the seed and registers the metrics.
func New(cfg Config, log *slog.Logger, reg prometheus.Registerer, ready *platform.Ready) (*Service, error) {
	m, err := api.RegisterMetrics(reg)
	if err != nil {
		return nil, err
	}
	j := telco.NewMemoryJournal(telco.DefaultMaxEntries)
	if cfg.DataDir != "" {
		var rec telco.Recovery
		j, rec, err = telco.OpenJournal(filepath.Join(cfg.DataDir, journalName), telco.DefaultMaxEntries)
		if err != nil {
			return nil, err
		}
		if rec.TornBytes > 0 {
			log.Warn("journal: cut a torn last line", "bytes", rec.TornBytes)
		}
		if !rec.Verify.OK {
			log.Error("journal: hash chain broken; writes refused until a demo reset",
				"failed_at_seq", rec.Verify.FailedAtSeq, "reason", rec.Verify.Error)
		}
		if cfg.MCPTokensFile == "" {
			cfg.MCPTokensFile = filepath.Join(cfg.DataDir, tokensFileName)
		}
	}
	eng, err := telco.New(telco.Options{Clock: cfg.Clock, Tokens: cfg.Tokens, Journal: j, Observer: observer{m}})
	if err != nil {
		return nil, err
	}
	labBase, err := telco.New(telco.Options{})
	if err != nil {
		return nil, err
	}
	var omniClock omni.Clock
	if cfg.Clock != nil {
		omniClock = cfg.Clock
	}
	s := &Service{
		cfg: cfg, log: log, ready: ready, metrics: m, eng: eng, journal: j,
		inbox:     omni.NewInboxStore(cfg.Clock),
		labBase:   labBase,
		wfm:       wfm.NewStore(),
		mcp:       newMCPServer(eng, m),
		tokens:    newTokenStore(cfg.MCPTokensFile, log),
		authFails: newIPLimiter(10, time.Minute),
		writes:    newBucket(60, 20),
		labSlots:  make(chan struct{}, 4),
		hashSlots: make(chan struct{}, 2),
		roleplay:  omni.NewRoleplayStore(omniClock),
		finops:    omni.NewFinOpsStore(omniClock),
		voice:     newVoiceSessionStore(),
		shop:      newStorefront(),
		warroom:   newWarroomModule(),
		autoRes:   omni.NewAutoResolveStore(omniClock),
		edu:       newEduModule(cfg.Clock),
	}
	if err := s.initV4(); err != nil {
		return nil, err
	}
	s.tokens.reload(eng)
	seq, head := eng.Head()
	log.Info("crm state folded", "journal_seq", seq, "head", head, "mcp_tokens", s.tokens.count())
	return s, nil
}

// Run marks the service ready, reloads the MCP tokens every 30 s, checks
// the audit chain every 5 min and closes the journal when ctx ends.
func (s *Service) Run(ctx context.Context) error {
	s.ready.Set()
	s.log.Info("crm ready", "public_writes", s.cfg.PublicWrites)
	reload := time.NewTicker(tokenReload)
	defer reload.Stop()
	check := time.NewTicker(chainCheck)
	defer check.Stop()
	defer func() { _ = s.journal.Close() }()
	go s.runV4(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-reload.C:
			s.tokens.reload(s.eng)
		case <-check.C:
			if res := s.eng.VerifyAudit(); !res.OK {
				s.log.Error("audit chain broken", "failed_at_seq", res.FailedAtSeq, "reason", res.Error)
			}
		}
	}
}

// count records the status class of every response.
func (s *Service) count(listener string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			code := sw.code
			if code == 0 {
				code = http.StatusOK
			}
			s.metrics.HTTPResponses.WithLabelValues(listener, strconv.Itoa(code/100)+"xx").Inc()
		}()
		next.ServeHTTP(sw, r)
	})
}

// statusWriter remembers the status code; Unwrap keeps Flush working.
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

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		if r.URL.Path == "/v1/internal/voice/webhook" || r.URL.Path == "/v1/finops/webhook/simulate" {
			limit = 1 << 20
		}
		if eduPackRequest(r.URL.Path) {
			limit = edu.MaxPackBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		code, b = http.StatusInternalServerError, []byte(`{"error":"internal error","code":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(append(b, '\n'))
}

func writeError(w http.ResponseWriter, code int, c api.ErrorCode, msg string) {
	writeJSON(w, code, api.Error{Error: msg, Code: c})
}
