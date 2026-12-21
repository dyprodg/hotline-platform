// Integration test for the service chain: simulator, event gateway, KPI
// service and wallboard API against a real NATS JetStream server running
// in-process.
package app_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/app/gateway"
	"github.com/dyprodg/hotline-platform/internal/app/kpiservice"
	"github.com/dyprodg/hotline-platform/internal/app/simulator"
	"github.com/dyprodg/hotline-platform/internal/app/wallboard"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

const brokenEvent = `{"version":"0","id":"00000000-0000-4000-8000-000000000001","detail-type":"v2.detail.events.conversation.x.acd.end"}`

func TestServiceChain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	scenarioPath := shortScenario(t)
	js := startNATS(t)

	// 1. The simulator publishes one morning of events.
	simCfg := simulator.Config{
		Scenario: scenarioPath, Retention: time.Hour, ExitWhenDone: true,
		Account: "000000000000", Region: "eu-central-2", Division: "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20",
	}
	runSimulator := func() {
		t.Helper()
		svc := simulator.New(simCfg, log, js, prometheus.NewRegistry(), platform.NewReady("test"))
		if err := svc.Run(ctx); err != nil {
			t.Fatalf("simulator: %v", err)
		}
	}
	runSimulator()
	published := streamMsgs(ctx, t, js, bus.StreamGenesys)
	want := reference(t, scenarioPath)
	if published != want.Events {
		t.Fatalf("stream has %d events, simulation produced %d", published, want.Events)
	}

	// 2. A restart resumes instead of publishing the run again.
	runSimulator()
	if again := streamMsgs(ctx, t, js, bus.StreamGenesys); again != published {
		t.Fatalf("restart duplicated events: %d before, %d after", published, again)
	}

	// 3. A producer that breaks the contract.
	msg := &nats.Msg{Subject: bus.GenesysPrefix + "conversation.acd.end", Data: []byte(brokenEvent)}
	if _, err := js.PublishMsg(ctx, msg, jetstream.WithMsgID("broken-1")); err != nil {
		t.Fatal(err)
	}

	// 4. Gateway, KPI service and wallboard API.
	gwReg := prometheus.NewRegistry()
	gw, err := gateway.New(gateway.Config{Retention: time.Hour, MaxAckPending: 1000}, log, js, gwReg, platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	kpiReady := platform.NewReady("test")
	ks, err := kpiservice.New(kpiservice.Config{Scenario: scenarioPath, GRPCAddr: "127.0.0.1:0", Retention: time.Hour}, log, js, prometheus.NewRegistry(), kpiReady)
	if err != nil {
		t.Fatal(err)
	}
	wb, err := wallboard.New(wallboard.Config{KPIAddr: ks.Addr(), MaxClients: 2, PushInterval: 250 * time.Millisecond, AllowedOrigins: []string{"https://example.test"}},
		log, prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	svcCtx, stopServices := context.WithCancel(ctx)
	done := make(chan error, 3)
	go func() { done <- gw.Run(svcCtx) }()
	go func() { done <- ks.Run(svcCtx) }()
	go func() { done <- wb.Run(svcCtx) }()
	t.Cleanup(func() {
		stopServices()
		for range 3 {
			if err := <-done; err != nil {
				t.Errorf("service stopped with error: %v", err)
			}
		}
	})

	// 5. Every valid event reaches the KPI service; the broken one does not.
	waitFor(ctx, t, "validated stream complete", func() bool {
		return streamMsgs(ctx, t, js, bus.StreamPlatform) == published+1
	})
	if got := gatewayCounter(t, gwReg, "invalid"); got != 1 {
		t.Errorf("gateway counted %v invalid events, want 1", got)
	}
	dead := deadLetters(ctx, t, js)
	if len(dead) != 1 || !strings.Contains(dead[0].Headers().Get(gateway.HeaderError), "missing properties") {
		t.Fatalf("dead letters = %d, error header %q", len(dead), headerOf(dead))
	}

	conn, err := grpc.NewClient(ks.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := kpiv1.NewKPIServiceClient(conn)
	var snap *kpiv1.Snapshot
	waitFor(ctx, t, "KPI service caught up", func() bool {
		resp, err := client.GetSnapshot(ctx, &kpiv1.GetSnapshotRequest{})
		if err != nil {
			return false
		}
		snap = resp.GetSnapshot()
		return snap.GetEvents() == int64(published)
	})

	// 6. The figures equal those computed directly from the simulation.
	today := snap.GetToday().GetAllQueues()
	if int(today.GetOffered()) != want.Today.Offered || int(today.GetAnswered()) != want.Today.Answered ||
		int(today.GetAbandoned()) != want.Today.Abandoned || today.GetServiceLevel() != want.Today.ServiceLevel() {
		t.Errorf("service figures %+v\ndirect figures   %+v", today, want.Today)
	}
	if int(snap.GetToday().GetContactsClosed()) != want.Outcomes.Contacts {
		t.Errorf("contacts closed %d, want %d", snap.GetToday().GetContactsClosed(), want.Outcomes.Contacts)
	}
	if want.Today.Offered < 300 {
		t.Fatalf("test scenario too small: %d contacts offered", want.Today.Offered)
	}

	// 7. The wallboard API serves the same snapshot as JSON and as a stream.
	api := httptest.NewServer(wb.Handler())
	defer api.Close()
	waitFor(ctx, t, "wallboard has data", func() bool {
		resp, err := http.Get(api.URL + "/api/v1/snapshot")
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Events string `json:"events"` // protojson encodes int64 as a string
		}
		return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&body) == nil &&
			body.Events == strconv.FormatInt(snap.GetEvents(), 10)
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api.URL+"/api/v1/stream", nil)
	req.Header.Set("Origin", "https://example.test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://example.test" {
		t.Errorf("CORS origin = %q", got)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "event: snapshot\n" {
		t.Fatalf("first stream line = %q, %v", line, err)
	}

}

// shortScenario writes a scenario covering one Monday morning next to a copy
// of the base scenario, so the test runs in seconds.
func shortScenario(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	base, err := os.ReadFile(filepath.Join("..", "..", "scenarios", "normal-week.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "normal-week.yaml"), base, 0o600); err != nil {
		t.Fatal(err)
	}
	short := "extends: normal-week.yaml\nname: test-morning\nduration: 10h\n"
	path := filepath.Join(dir, "morning.yaml")
	if err := os.WriteFile(path, []byte(short), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type expected struct {
	Events   int
	Today    kpi.QueueStats
	Outcomes kpi.OutcomeSummary
}

// reference runs the same simulation in memory, without any service.
func reference(t *testing.T, path string) expected {
	t.Helper()
	sc, err := scenario.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	live := kpi.NewLive(sc.Location(), kpi.ThresholdsFor(sc))
	ids := sim.NewRandom(sc.Seed ^ 0x5eed)
	m := genesys.Mapper{OrgID: sc.OrgID, Integration: "hotline-sim", Account: "", Region: "", DivisionID: "", NewID: ids.UUID}
	n := 0
	_, err = sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(env)
		var back genesys.Envelope
		if err := json.Unmarshal(raw, &back); err != nil {
			return err
		}
		live.Add(back)
		n++
		return nil
	})).Run()
	if err != nil {
		t.Fatal(err)
	}
	s := live.Snapshot()
	return expected{Events: n, Today: s.Today, Outcomes: s.Outcomes}
}

func startNATS(t *testing.T) jetstream.JetStream {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(srv.Shutdown)
	nc, js, err := bus.Connect(bus.Options{URL: srv.ClientURL(), Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return js
}

func streamMsgs(ctx context.Context, t *testing.T, js jetstream.JetStream, name string) int {
	t.Helper()
	st, err := js.Stream(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	info, err := st.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.State.Msgs)
}

func deadLetters(ctx context.Context, t *testing.T, js jetstream.JetStream) []jetstream.Msg {
	t.Helper()
	cons, err := js.OrderedConsumer(ctx, bus.StreamPlatform, jetstream.OrderedConsumerConfig{FilterSubjects: []string{bus.DeadLetter}})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := cons.FetchNoWait(10)
	if err != nil {
		t.Fatal(err)
	}
	var out []jetstream.Msg
	for m := range batch.Messages() {
		out = append(out, m)
	}
	return out
}

func headerOf(msgs []jetstream.Msg) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[0].Headers().Get(gateway.HeaderError)
}

func gatewayCounter(t *testing.T, reg *prometheus.Registry, result string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != "hotline_gateway_events_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "result" && l.GetValue() == result {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	t.Fatalf("no gateway counter for %q", result)
	return 0
}

func waitFor(ctx context.Context, t *testing.T, what string, ok func() bool) {
	t.Helper()
	for !ok() {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for: %s", what)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
