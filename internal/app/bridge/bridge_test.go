package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// fakeBus records entries. It fails the whole first call and, after that,
// every entry whose detail-type is listed in failOnce, once.
type fakeBus struct {
	mu        sync.Mutex
	calls     int
	maxBatch  int
	sent      map[string]types.PutEventsRequestEntry
	failOnce  map[string]bool
	failFirst bool
}

func (f *fakeBus) PutEvents(_ context.Context, in *eventbridge.PutEventsInput, _ ...func(*eventbridge.Options)) (*eventbridge.PutEventsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.maxBatch = max(f.maxBatch, len(in.Entries))
	if f.failFirst && f.calls == 1 {
		return nil, errors.New("throttled")
	}
	out := &eventbridge.PutEventsOutput{}
	for _, e := range in.Entries {
		dt := aws.ToString(e.DetailType)
		if f.failOnce[dt] {
			delete(f.failOnce, dt)
			out.Entries = append(out.Entries, types.PutEventsResultEntry{ErrorCode: aws.String("InternalFailure"), ErrorMessage: aws.String("try again")})
			out.FailedEntryCount++
			continue
		}
		f.sent[dt] = e
		out.Entries = append(out.Entries, types.PutEventsResultEntry{EventId: aws.String("id")})
	}
	return out, nil
}

func (f *fakeBus) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func TestForwardsEveryEventDespiteFailures(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	js := startNATS(t)
	if err := bus.EnsureStreams(ctx, js, time.Hour); err != nil {
		t.Fatal(err)
	}
	const n = 25
	for i := range n {
		env := genesys.Envelope{
			Version: "0", ID: fmt.Sprintf("id-%d", i), DetailType: fmt.Sprintf("v2.users.u%d.activity", i),
			Time: "2026-01-05T08:00:00Z", Resources: []string{},
			Detail: genesys.Detail{TopicName: "t", Version: "2", EventBody: map[string]any{"i": i}},
		}
		data, _ := json.Marshal(env)
		if _, err := js.PublishMsg(ctx, &nats.Msg{Subject: bus.ValidatedPrefix + "users.activity", Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	// Junk that EventBridge would never accept is dropped, not retried forever.
	if _, err := js.Publish(ctx, bus.ValidatedPrefix+"users.activity", []byte("not json")); err != nil {
		t.Fatal(err)
	}

	fake := &fakeBus{sent: map[string]types.PutEventsRequestEntry{}, failFirst: true,
		failOnce: map[string]bool{"v2.users.u3.activity": true, "v2.users.u17.activity": true}}
	cfg := Config{EventBus: "hotline-test", Source: "hotline.simulator", Retention: time.Hour, RetryDelay: 50 * time.Millisecond}
	svc := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), js, fake, prometheus.NewRegistry(), platform.NewReady("test"))
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- svc.Run(runCtx) }()

	for fake.count() < n {
		select {
		case <-ctx.Done():
			t.Fatalf("only %d of %d events forwarded", fake.count(), n)
		case <-time.After(20 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fake.maxBatch > MaxBatch {
		t.Errorf("batch of %d exceeds the PutEvents limit", fake.maxBatch)
	}
	e := fake.sent["v2.users.u3.activity"]
	if aws.ToString(e.Source) != "hotline.simulator" || aws.ToString(e.EventBusName) != "hotline-test" {
		t.Errorf("entry = %+v", e)
	}
	var detail genesys.Detail
	if err := json.Unmarshal([]byte(aws.ToString(e.Detail)), &detail); err != nil || detail.TopicName != "t" {
		t.Errorf("detail not passed through: %v %+v", err, detail)
	}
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
