package opsbus

import (
	"context"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

func TestOpsBusPublishSubscribe(t *testing.T) {
	fixedTime := time.Date(2026, 12, 22, 9, 14, 0, 0, time.UTC)
	bus := New(WithClock(func() time.Time { return fixedTime }))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sub, needSnap := bus.Subscribe(ctx, 0, nil)
	if !needSnap {
		t.Fatal("expected snapshotRequired=true when lastEventID=0")
	}

	published := bus.Publish(
		api.OpsEvent{Kind: api.EventInteractionCreated, ID: "i-1", VQID: "VQ_FIBER_TECH_DE"},
		api.OpsEvent{Kind: api.EventQueueStats, VQID: "VQ_FIBER_TECH_DE"},
	)
	if published.Seq != 1 {
		t.Fatalf("expected seq=1, got %d", published.Seq)
	}
	if bus.Seq() != 1 {
		t.Fatalf("expected bus.Seq()=1, got %d", bus.Seq())
	}

	select {
	case got, ok := <-sub.Events():
		if !ok {
			t.Fatal("subscription closed unexpectedly")
		}
		if got.Seq != 1 || len(got.Events) != 2 {
			t.Fatalf("unexpected batch: %+v", got)
		}
		if !got.Time.Equal(fixedTime) {
			t.Fatalf("expected timestamp %v, got %v", fixedTime, got.Time)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for published batch")
	}

	cancel()
	// After context cancellation the subscription channel should close promptly.
	select {
	case _, ok := <-sub.Events():
		if ok {
			t.Fatal("expected channel to be closed after context cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscription channel to close")
	}
}

func TestOpsBusResumeAndGap(t *testing.T) {
	bus := New(WithRingSize(2048), WithSubscriberBuffer(64))

	for i := 0; i < 10; i++ {
		bus.Publish(api.OpsEvent{Kind: api.EventQueueStats, VQID: "VQ_FIBER_TECH_DE"})
	}

	// Resume from seq 7 -> should replay 8, 9, 10 without snapshot.
	sub, needSnap := bus.Subscribe(context.Background(), 7, nil)
	defer sub.Close()
	if needSnap {
		t.Fatal("expected snapshotRequired=false when resuming within ring buffer")
	}
	for expected := uint64(8); expected <= 10; expected++ {
		select {
		case got := <-sub.Events():
			if got.Seq != expected {
				t.Fatalf("expected seq=%d, got %d", expected, got.Seq)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for replayed seq=%d", expected)
		}
	}

	// Caught up cursor -> no snapshot required and no missed deltas.
	caughtUp, needSnap := bus.Subscribe(context.Background(), 10, nil)
	defer caughtUp.Close()
	if needSnap {
		t.Fatal("expected snapshotRequired=false when caught up")
	}

	// Cursor ahead of current seq (e.g. server restart) -> snapshot required.
	ahead, needSnap := bus.Subscribe(context.Background(), 9999, nil)
	defer ahead.Close()
	if !needSnap {
		t.Fatal("expected snapshotRequired=true when lastEventID > seq")
	}

	// Evict past ring size (2048) -> seq 1 is too old and must require snapshot.
	for i := 0; i < 2050; i++ {
		bus.Publish(api.OpsEvent{Kind: api.EventQueueStats, VQID: "VQ_FIBER_TECH_DE"})
	}
	gapped, needSnap := bus.Subscribe(context.Background(), 1, nil)
	defer gapped.Close()
	if !needSnap {
		t.Fatal("expected snapshotRequired=true when lastEventID has been evicted from ring buffer")
	}
}

func TestOpsBusSlowClientIsDropped(t *testing.T) {
	bus := New(WithSubscriberBuffer(2))

	slow, _ := bus.Subscribe(context.Background(), 0, nil)
	fast, _ := bus.Subscribe(context.Background(), 0, nil)
	defer fast.Close()

	// Drain fast subscriber in lockstep so only slow falls behind deterministically.
	fastAck := make(chan struct{}, 1)
	fastDone := make(chan int, 1)
	go func() {
		count := 0
		for range fast.Events() {
			count++
			fastAck <- struct{}{}
		}
		fastDone <- count
	}()

	const total = 10
	for i := 0; i < total; i++ {
		bus.Publish(api.OpsEvent{Kind: api.EventAgentStateChanged, ID: "a-017"})
		<-fastAck
	}

	if !slow.Dropped() {
		t.Fatal("expected slow subscriber to be marked dropped")
	}
	if fast.Dropped() {
		t.Fatal("expected fast subscriber not to be dropped")
	}
	if bus.SubscriberCount() != 1 {
		t.Fatalf("expected only fast subscriber to remain, got %d", bus.SubscriberCount())
	}

	fast.Close()
	if got := <-fastDone; got == 0 {
		t.Fatal("expected fast subscriber to receive batches")
	}

	// Drain slow channel to confirm it is closed.
	drained := 0
	for range slow.Events() {
		drained++
	}
	if drained != 2 {
		t.Fatalf("expected slow subscriber to have buffered 2 batches before drop, got %d", drained)
	}
}

func TestOpsBusTopicFilter(t *testing.T) {
	bus := New()

	agentsSub, _ := bus.Subscribe(context.Background(), 0, []string{api.TopicAgents})
	defer agentsSub.Close()

	queuesSub, _ := bus.Subscribe(context.Background(), 0, []string{api.TopicQueues, api.TopicAlerts})
	defer queuesSub.Close()

	// Mixed batch: agents + queues + integrations.
	bus.Publish(
		api.OpsEvent{Kind: api.EventAgentStateChanged, ID: "a-017"},
		api.OpsEvent{Kind: api.EventQueueStats, VQID: "VQ_FIBER_TECH_DE"},
		api.OpsEvent{Kind: api.EventIntegrationActionExecuted, ID: "da_crm_customer_lookup"},
	)

	// Pure integration batch should not be delivered to either subscriber.
	bus.Publish(
		api.OpsEvent{Kind: api.EventWebhookDeliveryFailed, ID: "wh-1"},
	)

	// Alert batch should only hit queuesSub.
	bus.Publish(
		api.OpsEvent{Kind: api.EventAlertFired, ID: "al-1"},
	)

	aBatch := <-agentsSub.Events()
	if aBatch.Seq != 1 || len(aBatch.Events) != 1 || aBatch.Events[0].Kind != api.EventAgentStateChanged {
		t.Fatalf("unexpected agents batch: %+v", aBatch)
	}
	select {
	case extra := <-agentsSub.Events():
		t.Fatalf("expected no extra batch for agentsSub, got %+v", extra)
	case <-time.After(50 * time.Millisecond):
	}

	qBatch1 := <-queuesSub.Events()
	if qBatch1.Seq != 1 || len(qBatch1.Events) != 1 || qBatch1.Events[0].Kind != api.EventQueueStats {
		t.Fatalf("unexpected queues batch 1: %+v", qBatch1)
	}
	qBatch2 := <-queuesSub.Events()
	if qBatch2.Seq != 3 || len(qBatch2.Events) != 1 || qBatch2.Events[0].Kind != api.EventAlertFired {
		t.Fatalf("unexpected queues batch 2: %+v", qBatch2)
	}
}
