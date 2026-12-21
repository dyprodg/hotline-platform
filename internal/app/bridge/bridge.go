// Package bridge forwards validated events from the PLATFORM stream to an
// Amazon EventBridge bus, in batches of up to ten (the PutEvents limit).
// Rules on that bus route them on to SQS and the data lake.
//
// The bridge cannot publish under the Genesys partner source: sources that
// start with "aws." are reserved for AWS and its partners. It keeps the
// original detail-type and detail and uses its own source, so the same rules
// match whether events come from Genesys or from the simulator.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// Consumer is the durable consumer name.
const Consumer = "eventbridge-bridge"

// MaxBatch is the PutEvents entry limit.
const MaxBatch = 10

// Publisher is the part of the EventBridge client the bridge uses.
type Publisher interface {
	PutEvents(ctx context.Context, in *eventbridge.PutEventsInput, opts ...func(*eventbridge.Options)) (*eventbridge.PutEventsOutput, error)
}

// Config controls the service.
type Config struct {
	EventBus  string
	Source    string
	Retention time.Duration
	// RetryDelay is the wait before a failed event is delivered again.
	RetryDelay time.Duration
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	return Config{
		EventBus:   c.Required("EVENT_BUS_NAME"),
		Source:     c.String("EVENT_SOURCE", "hotline.simulator"),
		Retention:  c.Duration("STREAM_RETENTION", 8*24*time.Hour),
		RetryDelay: 5 * time.Second,
	}
}

type metrics struct {
	entries *prometheus.CounterVec
	batch   prometheus.Histogram
}

// Service forwards events.
type Service struct {
	cfg   Config
	log   *slog.Logger
	js    jetstream.JetStream
	pub   Publisher
	ready *platform.Ready
	m     metrics
}

// New returns a service.
func New(cfg Config, log *slog.Logger, js jetstream.JetStream, pub Publisher, reg prometheus.Registerer, ready *platform.Ready) *Service {
	m := metrics{
		entries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hotline_bridge_entries_total", Help: "Events sent to EventBridge, by result.",
		}, []string{"result"}),
		batch: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "hotline_bridge_put_seconds", Help: "Duration of one PutEvents call.",
			Buckets: prometheus.ExponentialBuckets(0.005, 2, 10),
		}),
	}
	for _, r := range []string{"sent", "failed", "rejected"} {
		m.entries.WithLabelValues(r)
	}
	reg.MustRegister(m.entries, m.batch)
	return &Service{cfg: cfg, log: log, js: js, pub: pub, ready: ready, m: m}
}

// Run forwards until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	if err := bus.EnsureStreams(ctx, s.js, s.cfg.Retention); err != nil {
		return err
	}
	cons, err := s.js.CreateOrUpdateConsumer(ctx, bus.StreamPlatform, jetstream.ConsumerConfig{
		Durable:       Consumer,
		Description:   "Forwards validated events to Amazon EventBridge",
		FilterSubject: bus.ValidatedPrefix + ">",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       time.Minute,
		MaxAckPending: 1000,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	if err != nil {
		return err
	}
	s.ready.Set()
	s.log.Info("forwarding", "bus", s.cfg.EventBus, "source", s.cfg.Source)
	for ctx.Err() == nil {
		batch, err := cons.Fetch(MaxBatch, jetstream.FetchMaxWait(time.Second))
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("fetch", "err", err)
				time.Sleep(time.Second)
			}
			continue
		}
		var msgs []jetstream.Msg
		for m := range batch.Messages() {
			msgs = append(msgs, m)
		}
		if len(msgs) > 0 {
			s.forward(ctx, msgs)
		}
	}
	return nil
}

// forward sends one batch and settles every message: ack on success, a
// delayed redelivery on a temporary failure, ack plus a log line for an
// event EventBridge will never accept.
func (s *Service) forward(ctx context.Context, msgs []jetstream.Msg) {
	entries := make([]types.PutEventsRequestEntry, 0, len(msgs))
	sendable := make([]jetstream.Msg, 0, len(msgs))
	for _, m := range msgs {
		e, err := s.entry(m.Data())
		if err != nil {
			s.m.entries.WithLabelValues("rejected").Inc()
			s.log.Error("cannot convert event, dropping", "subject", m.Subject(), "err", err)
			_ = m.Ack()
			continue
		}
		entries = append(entries, e)
		sendable = append(sendable, m)
	}
	if len(entries) == 0 {
		return
	}
	start := time.Now()
	out, err := s.pub.PutEvents(ctx, &eventbridge.PutEventsInput{Entries: entries})
	s.m.batch.Observe(time.Since(start).Seconds())
	if err != nil {
		s.m.entries.WithLabelValues("failed").Add(float64(len(sendable)))
		s.log.Warn("PutEvents failed, will retry", "entries", len(entries), "err", err)
		for _, m := range sendable {
			_ = m.NakWithDelay(s.cfg.RetryDelay)
		}
		return
	}
	// Results come back in request order.
	for i, m := range sendable {
		if i < len(out.Entries) && out.Entries[i].ErrorCode != nil {
			s.m.entries.WithLabelValues("failed").Inc()
			s.log.Warn("entry failed, will retry", "code", aws.ToString(out.Entries[i].ErrorCode), "msg", aws.ToString(out.Entries[i].ErrorMessage))
			_ = m.NakWithDelay(s.cfg.RetryDelay)
			continue
		}
		s.m.entries.WithLabelValues("sent").Inc()
		_ = m.Ack()
	}
}

func (s *Service) entry(raw []byte) (types.PutEventsRequestEntry, error) {
	var env genesys.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return types.PutEventsRequestEntry{}, err
	}
	if env.DetailType == "" {
		return types.PutEventsRequestEntry{}, errors.New("no detail-type")
	}
	detail, err := json.Marshal(env.Detail)
	if err != nil {
		return types.PutEventsRequestEntry{}, err
	}
	t, err := time.Parse(time.RFC3339, env.Time)
	if err != nil {
		return types.PutEventsRequestEntry{}, fmt.Errorf("time: %w", err)
	}
	return types.PutEventsRequestEntry{
		EventBusName: aws.String(s.cfg.EventBus),
		Source:       aws.String(s.cfg.Source),
		DetailType:   aws.String(env.DetailType),
		Detail:       aws.String(string(detail)),
		Time:         aws.Time(t),
		Resources:    env.Resources,
	}, nil
}
