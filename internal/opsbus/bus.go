// Package opsbus provides an in-memory, sequence-numbered event bus with a
// bounded ring buffer for SSE delta replay and non-blocking fan-out.
package opsbus

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

const (
	// DefaultRingSize is the number of delta batches retained for resume.
	DefaultRingSize = 2048

	// DefaultSubscriberBuffer is the default per-subscriber channel capacity.
	DefaultSubscriberBuffer = 64
)

// Option configures a Bus instance.
type Option func(*Bus)

// WithRingSize sets the number of delta batches kept in the ring buffer.
func WithRingSize(size int) Option {
	return func(b *Bus) {
		if size > 0 {
			b.ringSize = size
		}
	}
}

// WithSubscriberBuffer sets the buffered channel capacity for new subscribers.
func WithSubscriberBuffer(size int) Option {
	return func(b *Bus) {
		if size > 0 {
			b.subBuffer = size
		}
	}
}

// WithClock overrides the timestamp source used when creating delta batches.
func WithClock(now func() time.Time) Option {
	return func(b *Bus) {
		if now != nil {
			b.now = now
		}
	}
}

// Bus sequences ops events into a ring buffer and fans them out to subscribers.
// Publishers never block; slow subscribers are dropped by closing their channel.
type Bus struct {
	mu        sync.RWMutex
	ringSize  int
	ringCap   uint64
	subBuffer int
	now       func() time.Time

	seq    uint64
	ring   []api.DeltaBatch
	nextID uint64
	subs   map[uint64]*Subscription
}

// New constructs a Bus with default ring size 2048 and subscriber buffer 64.
func New(opts ...Option) *Bus {
	b := &Bus{
		ringSize:  DefaultRingSize,
		subBuffer: DefaultSubscriberBuffer,
		now:       func() time.Time { return time.Now().UTC() },
		subs:      make(map[uint64]*Subscription),
	}
	for _, opt := range opts {
		opt(b)
	}
	if b.ringSize <= 0 {
		b.ringSize = DefaultRingSize
	}
	b.ringCap = uint64(b.ringSize) // #nosec G115 -- guarded positive above
	b.ring = make([]api.DeltaBatch, b.ringSize)
	return b
}

// Subscription represents a single active subscriber on the Bus.
type Subscription struct {
	id      uint64
	bus     *Bus
	topics  map[string]struct{} // nil means subscribe to all topics
	ch      chan api.DeltaBatch
	closed  bool
	dropped atomic.Bool
	stopCtx func() bool
}

// Events returns the read-only channel delivering filtered delta batches.
// The channel is closed when the subscription is canceled, closed, or dropped
// because the consumer fell behind.
func (s *Subscription) Events() <-chan api.DeltaBatch {
	return s.ch
}

// Dropped reports whether the subscription was closed for being too slow.
func (s *Subscription) Dropped() bool {
	return s.dropped.Load()
}

// Close unsubscribes and closes the subscription channel.
func (s *Subscription) Close() {
	if s.stopCtx != nil {
		s.stopCtx()
	}
	s.bus.removeSub(s.id, false)
}

// Seq returns the sequence number of the most recently published batch.
func (b *Bus) Seq() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.seq
}

// SubscriberCount returns the number of currently active subscribers.
func (b *Bus) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

// Publish assigns the next monotonic sequence number, stores the batch in the
// ring buffer, and delivers it non-blockingly to matching subscribers.
// Calling Publish with no events is a no-op and returns an empty DeltaBatch.
func (b *Bus) Publish(events ...api.OpsEvent) api.DeltaBatch {
	if len(events) == 0 {
		return api.DeltaBatch{}
	}

	evCopy := make([]api.OpsEvent, len(events))
	copy(evCopy, events)

	b.mu.Lock()
	defer b.mu.Unlock()

	b.seq++
	batch := api.DeltaBatch{
		Seq:    b.seq,
		Time:   b.now(),
		Events: evCopy,
	}
	b.ring[b.seq%b.ringCap] = batch

	for id, sub := range b.subs {
		filtered, ok := filterBatch(batch, sub.topics)
		if !ok {
			continue
		}
		select {
		case sub.ch <- filtered:
		default:
			sub.dropped.Store(true)
			sub.closed = true
			close(sub.ch)
			delete(b.subs, id)
		}
	}

	return batch
}

// Subscribe registers a subscriber and optionally replays deltas strictly after
// lastEventID. It returns snapshotRequired=true when lastEventID is 0, ahead of
// the current sequence (e.g. after a restart), evicted from the ring buffer,
// or when replaying missed deltas would overflow the subscriber's buffer.
func (b *Bus) Subscribe(ctx context.Context, lastEventID uint64, topics []string) (*Subscription, bool) {
	topicSet := buildTopicSet(topics)

	b.mu.Lock()
	b.nextID++
	sub := &Subscription{
		id:     b.nextID,
		bus:    b,
		topics: topicSet,
		ch:     make(chan api.DeltaBatch, b.subBuffer),
	}

	snapshotRequired := false
	if lastEventID == 0 || lastEventID > b.seq {
		snapshotRequired = true
	} else if oldest, ok := b.oldestSeqLocked(); ok && lastEventID < oldest-1 {
		snapshotRequired = true
	} else if lastEventID < b.seq {
		missed := make([]api.DeltaBatch, 0, b.seq-lastEventID)
		for seq := lastEventID + 1; seq <= b.seq; seq++ {
			batch := b.ring[seq%b.ringCap]
			if batch.Seq != seq {
				snapshotRequired = true
				break
			}
			if filtered, match := filterBatch(batch, topicSet); match {
				missed = append(missed, filtered)
			}
		}
		if !snapshotRequired {
			if len(missed) > cap(sub.ch) {
				snapshotRequired = true
			} else {
				for _, batch := range missed {
					sub.ch <- batch
				}
			}
		}
	}

	b.subs[sub.id] = sub
	b.mu.Unlock()

	if ctx != nil {
		if ctx.Err() != nil {
			sub.Close()
		} else {
			sub.stopCtx = context.AfterFunc(ctx, func() {
				b.removeSub(sub.id, false)
			})
		}
	}

	return sub, snapshotRequired
}

func (b *Bus) oldestSeqLocked() (uint64, bool) {
	if b.seq == 0 {
		return 0, false
	}
	if b.seq <= b.ringCap {
		return 1, true
	}
	return b.seq - b.ringCap + 1, true
}

func (b *Bus) removeSub(id uint64, dropped bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	sub, ok := b.subs[id]
	if !ok {
		return
	}
	if dropped {
		sub.dropped.Store(true)
	}
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
	delete(b.subs, id)
}

func buildTopicSet(topics []string) map[string]struct{} {
	if len(topics) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(topics))
	for _, t := range topics {
		if t != "" {
			set[t] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

func filterBatch(batch api.DeltaBatch, topics map[string]struct{}) (api.DeltaBatch, bool) {
	if topics == nil {
		return batch, len(batch.Events) > 0
	}
	var matched []api.OpsEvent
	for _, ev := range batch.Events {
		if _, ok := topics[api.EventTopic(ev.Kind)]; ok {
			matched = append(matched, ev)
		}
	}
	if len(matched) == 0 {
		return api.DeltaBatch{}, false
	}
	return api.DeltaBatch{
		Seq:    batch.Seq,
		Time:   batch.Time,
		Events: matched,
	}, true
}
