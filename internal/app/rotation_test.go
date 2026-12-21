package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/app/gateway"
	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/app/simulator"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// The file the Helm chart mounts into the real server.
const permissionsFile = "../../deploy/helm/hotline-platform/files/nats-permissions.conf"

var permissionBlocks = map[string]string{
	"simulator": "SIMULATOR", "event-gateway": "EVENT_GATEWAY", "kpi-service": "KPI_SERVICE",
}

// credential is a user key pair generated for one test run.
type credential struct{ seedFile, public string }

func newCredential(t *testing.T) credential {
	t.Helper()
	kp, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := kp.Seed()
	if err != nil {
		t.Fatal(err)
	}
	public, err := kp.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "seed")
	if err := os.WriteFile(file, append(seed, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return credential{file, public}
}

// authServer is a NATS server that accepts a changeable list of keys per
// service, configured the way the chart does it.
type authServer struct {
	*server.Server
	dir  string
	port int
}

func startAuthServer(t *testing.T, users map[string][]credential) *authServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &authServer{dir: t.TempDir(), port: l.Addr().(*net.TCPAddr).Port}
	_ = l.Close()
	permissions, err := os.ReadFile(permissionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "permissions.conf"), permissions, 0o600); err != nil {
		t.Fatal(err)
	}
	s.configure(t, users)
	opts, err := server.ProcessConfigFile(filepath.Join(s.dir, "nats.conf"))
	if err != nil {
		t.Fatal(err)
	}
	opts.NoLog, opts.NoSigs = true, true
	if s.Server, err = server.NewServer(opts); err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(s.Shutdown)
	return s
}

func (s *authServer) configure(t *testing.T, users map[string][]credential) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "host: 127.0.0.1\nport: %d\njetstream { store_dir: %q }\ninclude permissions.conf\nauthorization {\n  users: [\n", s.port, s.dir)
	for name, creds := range users {
		for _, c := range creds {
			fmt.Fprintf(&b, "    { nkey: %s, permissions: $%s }\n", c.public, permissionBlocks[name])
		}
	}
	b.WriteString("  ]\n}\n")
	if err := os.WriteFile(filepath.Join(s.dir, "nats.conf"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s *authServer) reload(t *testing.T, users map[string][]credential) {
	t.Helper()
	s.configure(t, users)
	if err := s.Reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
}

func (s *authServer) connect(t *testing.T, name string, c credential) (*nats.Conn, jetstream.JetStream) {
	t.Helper()
	nc, js, err := bus.Connect(bus.Options{URL: s.ClientURL(), Name: name, NkeySeedFile: c.seedFile, NkeyPublic: c.public})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc, js
}

// tryConnect attempts exactly one connection, without the endless retries of
// bus.Connect.
func (s *authServer) tryConnect(t *testing.T, opts ...nats.Option) error {
	t.Helper()
	nc, err := nats.Connect(s.ClientURL(), opts...)
	if err == nil {
		nc.Close()
	}
	return err
}

func (s *authServer) tryCredential(t *testing.T, c credential) error {
	t.Helper()
	opt, err := nats.NkeyOptionFromSeed(c.seedFile)
	if err != nil {
		t.Fatal(err)
	}
	return s.tryConnect(t, opt)
}

// running is a service that can be stopped like a pod in a rolling update.
type running struct {
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
}

func start(ctx context.Context, t *testing.T, run func(context.Context) error) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	r := &running{cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- run(ctx) }()
	t.Cleanup(func() { r.stop(t) })
	return r
}

func (r *running) stop(t *testing.T) {
	t.Helper()
	r.once.Do(func() {
		r.cancel()
		if err := <-r.done; err != nil {
			t.Errorf("service stopped with error: %v", err)
		}
	})
}

// TestCredentialRotation replaces every NATS credential while events flow:
// add the new keys, swap the clients, drop the old keys. No event may be lost
// or duplicated.
func TestCredentialRotation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	scenarioPath := shortScenario(t)
	want := reference(t, scenarioPath)

	names := []string{"simulator", "event-gateway", "kpi-service"}
	oldCreds, newCreds := map[string]credential{}, map[string]credential{}
	onlyOld, both, onlyNew := map[string][]credential{}, map[string][]credential{}, map[string][]credential{}
	for _, n := range names {
		oldCreds[n], newCreds[n] = newCredential(t), newCredential(t)
		onlyOld[n] = []credential{oldCreds[n]}
		both[n] = []credential{newCreds[n], oldCreds[n]}
		onlyNew[n] = []credential{newCreds[n]}
	}
	srv := startAuthServer(t, onlyOld)

	runSimulator := func(c credential) *running {
		_, js := srv.connect(t, "simulator", c)
		// Ten simulated hours in a few seconds, so the rotation happens under traffic.
		svc := simulator.New(simulator.Config{Scenario: scenarioPath, Retention: time.Hour, Speed: 9000,
			Account: "000000000000", Region: "eu-central-2", Division: "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20"},
			log, js, prometheus.NewRegistry(), platform.NewReady("test"))
		return start(ctx, t, svc.Run)
	}
	runGateway := func(c credential) *running {
		_, js := srv.connect(t, "event-gateway", c)
		svc, err := gateway.New(gateway.Config{Retention: time.Hour, MaxAckPending: 1000}, log, js, prometheus.NewRegistry(), platform.NewReady("test"))
		if err != nil {
			t.Fatal(err)
		}
		return start(ctx, t, svc.Run)
	}
	runKPI := func(c credential) (*running, func() (int64, error)) {
		_, js := srv.connect(t, "kpi-service", c)
		svc, err := kpiservice.New(kpiservice.Config{Scenario: scenarioPath, GRPCAddr: "127.0.0.1:0", Retention: time.Hour}, log, js, prometheus.NewRegistry(), platform.NewReady("test"))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := grpc.NewClient(svc.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		client := kpiv1.NewKPIServiceClient(conn)
		return start(ctx, t, svc.Run), func() (int64, error) {
			resp, err := client.GetSnapshot(ctx, &kpiv1.GetSnapshotRequest{})
			return resp.GetSnapshot().GetEvents(), err
		}
	}
	events := func(stream string) int {
		// Asked from the server itself: no service may list streams.
		info, err := srv.Jsz(&server.JSzOptions{Accounts: true, Streams: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range info.AccountDetails {
			for _, s := range a.Streams {
				if s.Name == stream {
					return int(s.State.Msgs)
				}
			}
		}
		return 0
	}

	oldSim, oldGateway := runSimulator(oldCreds["simulator"]), runGateway(oldCreds["event-gateway"])
	oldKPI, _ := runKPI(oldCreds["kpi-service"])
	waitFor(ctx, t, "traffic with the old credentials", func() bool { return events(bus.StreamPlatform) > want.Events/10 })

	if err := srv.tryCredential(t, newCreds["simulator"]); !errors.Is(err, nats.ErrAuthorization) {
		t.Errorf("a credential the server does not know yet: %v, want an authorization error", err)
	}

	// 1. Add. Connected clients must not notice.
	srv.reload(t, both)
	for _, n := range names {
		for _, c := range both[n] {
			if err := srv.tryCredential(t, c); err != nil {
				t.Errorf("%s: both credentials must work during the rotation: %v", n, err)
			}
		}
	}

	// 2. Swap: the new instance first, then the old one goes. The simulator
	// must never run twice, so it is stopped first, like in the cluster.
	runGateway(newCreds["event-gateway"])
	oldGateway.stop(t)
	_, newEvents := runKPI(newCreds["kpi-service"])
	waitFor(ctx, t, "new KPI service serves", func() bool { _, err := newEvents(); return err == nil })
	oldKPI.stop(t)
	oldSim.stop(t)
	atSwap := events(bus.StreamGenesys)
	if atSwap >= want.Events {
		t.Fatal("the scenario ended before the swap; the test did not rotate under traffic")
	}
	runSimulator(newCreds["simulator"])

	// 3. Drop the old keys while the rest of the scenario plays.
	waitFor(ctx, t, "traffic with the new credentials", func() bool { return events(bus.StreamGenesys) > atSwap })
	srv.reload(t, onlyNew)
	if events(bus.StreamGenesys) >= want.Events {
		t.Fatal("the scenario ended before the old credentials were dropped")
	}
	for _, n := range names {
		if err := srv.tryCredential(t, oldCreds[n]); !errors.Is(err, nats.ErrAuthorization) {
			t.Errorf("%s: dropped credential: %v, want an authorization error", n, err)
		}
		if err := srv.tryCredential(t, newCreds[n]); err != nil {
			t.Errorf("%s: new credential: %v", n, err)
		}
	}
	if err := srv.tryConnect(t); !errors.Is(err, nats.ErrAuthorization) {
		t.Errorf("no credential: %v, want an authorization error", err)
	}

	// Every event made it, exactly once.
	waitFor(ctx, t, "every event at the KPI service", func() bool {
		n, err := newEvents()
		return err == nil && n >= int64(want.Events)
	})
	if n, _ := newEvents(); n != int64(want.Events) {
		t.Errorf("KPI service counted %d events, want %d", n, want.Events)
	}
	for _, s := range []string{bus.StreamGenesys, bus.StreamPlatform} {
		if n := events(s); n != want.Events {
			t.Errorf("stream %s holds %d events, want %d", s, n, want.Events)
		}
	}
}

// TestClientSurvivesLateServer covers the order that can happen in the
// cluster: a pod starts with its new credential before the server has
// reloaded. It must keep trying and must not need a restart.
func TestClientSurvivesLateServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, late := newCredential(t), newCredential(t)
	srv := startAuthServer(t, map[string][]credential{"simulator": {other}, "event-gateway": {newCredential(t)}, "kpi-service": {newCredential(t)}})
	nc, _ := srv.connect(t, "simulator", late)
	time.Sleep(3 * time.Second) // several refused attempts
	if nc.IsConnected() || nc.IsClosed() {
		t.Fatalf("status %v, want still trying", nc.Status())
	}
	srv.reload(t, map[string][]credential{"simulator": {late, other}, "event-gateway": {newCredential(t)}, "kpi-service": {newCredential(t)}})
	waitFor(ctx, t, "connection after the reload", nc.IsConnected)
}

// TestLeastPrivilege checks that a stolen credential is of limited use.
func TestLeastPrivilege(t *testing.T) {
	creds := map[string]credential{}
	users := map[string][]credential{}
	for name := range permissionBlocks {
		creds[name] = newCredential(t)
		users[name] = []credential{creds[name]}
	}
	srv := startAuthServer(t, users)

	tests := []struct {
		name, user, publish, subscribe string
		allowed                        bool
	}{
		{name: "simulator publishes raw events", user: "simulator", publish: "genesys.x", allowed: true},
		{name: "simulator forges validated events", user: "simulator", publish: "platform.events.x"},
		{name: "simulator reads validated events", user: "simulator", subscribe: "platform.>"},
		{name: "simulator reads replies to others", user: "simulator", subscribe: "_INBOX_event-gateway.>"},
		{name: "simulator deletes a stream", user: "simulator", publish: "$JS.API.STREAM.DELETE.GENESYS"},
		{name: "gateway publishes validated events", user: "event-gateway", publish: "platform.events.x", allowed: true},
		{name: "gateway forges raw events", user: "event-gateway", publish: "genesys.x"},
		{name: "gateway purges a stream", user: "event-gateway", publish: "$JS.API.STREAM.PURGE.PLATFORM"},
		{name: "KPI service publishes raw events", user: "kpi-service", publish: "genesys.x"},
		{name: "KPI service publishes validated events", user: "kpi-service", publish: "platform.events.x"},
		{name: "KPI service consumes raw events", user: "kpi-service", publish: "$JS.API.CONSUMER.CREATE.GENESYS.x.genesys.>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nc, _ := srv.connect(t, tt.user, creds[tt.user])
			denied := make(chan error, 1)
			nc.SetErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
				select {
				case denied <- err:
				default:
				}
			})
			var err error
			if tt.publish != "" {
				err = nc.Publish(tt.publish, nil)
			} else {
				_, err = nc.SubscribeSync(tt.subscribe)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := nc.FlushTimeout(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			// The refusal arrives before the reply to the flush, but its
			// handler runs on another goroutine.
			wait := 5 * time.Second
			if tt.allowed {
				wait = 200 * time.Millisecond
			}
			select {
			case err := <-denied:
				if tt.allowed || !errors.Is(err, nats.ErrPermissionViolation) {
					t.Errorf("unexpected error: %v", err)
				}
			case <-time.After(wait):
				if !tt.allowed {
					t.Error("the server allowed it")
				}
			}
		})
	}
}

func TestConnectRejectsBadCredentials(t *testing.T) {
	good, other := newCredential(t), newCredential(t)
	garbage := filepath.Join(t.TempDir(), "seed")
	if err := os.WriteFile(garbage, []byte("not a seed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		opts bus.Options
		want string
	}{
		{"missing file", bus.Options{NkeySeedFile: garbage + ".missing"}, "no such file"},
		{"garbage", bus.Options{NkeySeedFile: garbage}, "seed"},
		{"seed not rotated yet", bus.Options{NkeySeedFile: good.seedFile, NkeyPublic: other.public}, "has not arrived yet"},
		{"seed and creds file", bus.Options{NkeySeedFile: good.seedFile, CredsFile: good.seedFile}, "mutually exclusive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opts.URL, tt.opts.Name = "nats://127.0.0.1:1", "test"
			nc, _, err := bus.Connect(tt.opts)
			if err == nil {
				nc.Close()
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}
