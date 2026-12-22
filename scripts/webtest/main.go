// Command webtest serves the front end for the browser tests. It runs the real
// wallboard service (HTTP, server-sent events, static files, security
// headers) behind a KPI service whose clock the tests control:
//
//	POST /test/reset              start of the test: Monday 10:30, API reachable
//	POST /test/advance?minutes=15 play the scenario further
//	POST /test/play?step=5        play to the end of the day, one snapshot per step
//	POST /test/offline            cut every API connection and refuse new ones
//	POST /test/online             accept connections again
//
// With -auth the login is on: user "demo", the password in
// WEBTEST_PASSWORD (default "webtest-only-password"), cookies without Secure
// because the tests use plain HTTP. The secret files live in a temporary
// directory for the life of the process. "demo" comes from the users file
// and so is a bootstrap administrator: it may open /admin/users, create
// accounts in crm-service, and view the dashboard as another role with the
// X-Hotline-View-As header. Accounts created there sign in through the same
// login. Without -auth every visitor acts as an administrator.
//
// The real crm-service handler runs on a second loopback listener behind
// /api/v1/crm/*, so no page meets a 404 or 502 there. It starts from the
// seed (30 customers, lifecycle date 2026-12-21) with public writes on and
// keeps its journal in memory.
//
// It listens on the loopback interface only and is never part of an image.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/app/wallboard"
	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

const startOffset = 10*time.Hour + 30*time.Minute

func main() {
	port := flag.Int("port", 4173, "port on the loopback interface")
	web := flag.String("web", "web/dist", "built front end")
	path := flag.String("scenario", "scenarios/outage.yaml", "scenario to play")
	withAuth := flag.Bool("auth", false, "require a login")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(*port, *web, *path, *withAuth, log); err != nil {
		log.Error("failed", "err", err)
		os.Exit(1)
	}
}

func run(port int, web, path string, withAuth bool, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	p, err := newPlayer(path)
	if err != nil {
		return err
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	kpiSrv := grpc.NewServer()
	kpiv1.RegisterKPIServiceServer(kpiSrv, p)
	go func() { _ = kpiSrv.Serve(lis) }()
	defer kpiSrv.Stop()

	crmSvc, err := crm.New(crm.Config{PublicWrites: true}, log, prometheus.NewRegistry(), platform.NewReady("starting"))
	if err != nil {
		return err
	}
	crmLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	crmSrv := platform.NewHTTPServer(crmLis.Addr().String(), crmSvc.APIHandler())
	go func() { _ = crmSrv.Serve(crmLis) }()
	defer func() { _ = crmSrv.Close() }()
	go func() { _ = crmSvc.Run(ctx) }()

	cfg := wallboard.Config{
		KPIAddr: lis.Addr().String(), MaxClients: 50, PushInterval: time.Second, WebDir: web,
		CRMAddr: crmLis.Addr().String(),
	}
	if withAuth {
		dir, err := os.MkdirTemp("", "webtest-auth-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if cfg.Auth, err = testAuth(dir); err != nil {
			return err
		}
	}
	svc, err := wallboard.New(cfg, log, prometheus.NewRegistry(), platform.NewReady("starting"))
	if err != nil {
		return err
	}
	go func() { _ = svc.Run(ctx) }()

	line := &phoneLine{}
	mux := http.NewServeMux()
	mux.Handle("/", line.wrap(svc.Handler()))
	post := func(path string, f func(*http.Request) error) {
		mux.HandleFunc("POST /test/"+path, func(w http.ResponseWriter, r *http.Request) {
			if err := f(r); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	minutes := func(r *http.Request, key string, def int) (time.Duration, error) {
		v := r.URL.Query().Get(key)
		if v == "" {
			return time.Duration(def) * time.Minute, nil
		}
		n, err := strconv.Atoi(v)
		if err == nil && n <= 0 {
			err = errors.New(key + " must be positive")
		}
		return time.Duration(n) * time.Minute, err
	}
	post("reset", func(*http.Request) error { line.set(false); p.reset(); return nil })
	post("offline", func(*http.Request) error { line.set(true); return nil })
	post("online", func(*http.Request) error { line.set(false); return nil })
	post("advance", func(r *http.Request) error {
		d, err := minutes(r, "minutes", 15)
		if err == nil {
			p.advance(d)
		}
		return err
	})
	post("play", func(r *http.Request) error {
		step, err := minutes(r, "step", 5)
		if err != nil {
			return err
		}
		for p.advance(step) {
			time.Sleep(10 * time.Millisecond)
		}
		return nil
	})
	return platform.ServeHTTP(ctx, log, platform.NewHTTPServer(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), mux))
}

// player stands in for the KPI service and feeds a recorded run into the real
// live figures.
type player struct {
	kpiv1.UnimplementedKPIServiceServer
	sc     *scenario.Scenario
	events []genesys.Envelope
	times  []time.Time

	mu      sync.Mutex
	live    *kpi.Live
	next    int
	clock   time.Time
	changed chan struct{} // closed on every change
}

func newPlayer(path string) (*player, error) {
	sc, err := scenario.Load(path)
	if err != nil {
		return nil, err
	}
	p := &player{sc: sc, changed: make(chan struct{})}
	ids := sim.NewRandom(sc.Seed)
	m := genesys.Mapper{NewID: ids.UUID}
	if _, err := sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		p.events, p.times = append(p.events, env), append(p.times, e.Time)
		return err
	})).Run(); err != nil {
		return nil, err
	}
	p.reset()
	return p, nil
}

func (p *player) reset() {
	p.mu.Lock()
	p.live, p.next, p.clock = kpi.NewLive(p.sc.Location(), kpi.ThresholdsFor(p.sc)), 0, p.sc.StartTime()
	p.mu.Unlock()
	p.advance(startOffset)
}

// advance plays events up to the new time and reports whether any are left.
func (p *player) advance(d time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clock = p.clock.Add(d)
	for p.next < len(p.events) && !p.times[p.next].After(p.clock) {
		p.live.Add(p.events[p.next])
		p.next++
	}
	close(p.changed)
	p.changed = make(chan struct{})
	return p.next < len(p.events)
}

// WatchSnapshots implements KPIService without a minimum interval.
func (p *player) WatchSnapshots(_ *kpiv1.WatchSnapshotsRequest, stream grpc.ServerStreamingServer[kpiv1.WatchSnapshotsResponse]) error {
	for {
		p.mu.Lock()
		snap, changed := p.live.Snapshot(), p.changed
		p.mu.Unlock()
		if err := stream.Send(&kpiv1.WatchSnapshotsResponse{Snapshot: kpiservice.ToProto(snap)}); err != nil {
			return err
		}
		select {
		case <-changed:
		case <-stream.Context().Done():
			return nil
		}
	}
}

// phoneLine cuts API connections on demand.
type phoneLine struct {
	mu     sync.Mutex
	down   bool
	cancel []context.CancelFunc
}

func (l *phoneLine) set(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = down
	if down {
		for _, c := range l.cancel {
			c()
		}
		l.cancel = nil
	}
}

func (l *phoneLine) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		l.mu.Lock()
		down := l.down
		if !down {
			l.cancel = append(l.cancel, cancel)
		}
		l.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler) // closes the connection without an answer
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// testAuth writes a users file and a session key for the browser tests.
func testAuth(dir string) (wallboard.AuthConfig, error) {
	password := platform.Env("WEBTEST_PASSWORD", "webtest-only-password")
	hash, err := wallboard.HashPassword(password)
	if err != nil {
		return wallboard.AuthConfig{}, err
	}
	key := make([]byte, 48)
	if _, err := rand.Read(key); err != nil {
		return wallboard.AuthConfig{}, err
	}
	cfg := wallboard.AuthConfig{
		UsersFile:      filepath.Join(dir, "users"),
		SessionKeyFile: filepath.Join(dir, "session-key"),
		SessionTTL:     time.Hour,
		// Generous: several browser tests sign in from the same address. The
		// limit itself is covered by the Go tests.
		LoginBurst: 50,
		LoginEvery: time.Second,
	}
	if err := os.WriteFile(cfg.UsersFile, []byte("demo:"+hash+"\n"), 0o600); err != nil {
		return cfg, err
	}
	return cfg, os.WriteFile(cfg.SessionKeyFile, []byte(base64.StdEncoding.EncodeToString(key)), 0o600)
}
