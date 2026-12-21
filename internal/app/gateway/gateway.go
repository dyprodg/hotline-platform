// Package gateway guards the platform's event boundary. It reads raw events
// from the GENESYS stream, checks each against the JSON Schema contract and
// passes valid events on to platform.events.<definition>. Events that break
// the contract go to the dead-letter subject with the reason attached, so a
// bad producer never reaches the KPI service or the data lake.
package gateway

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// Consumer is the durable consumer name. Its position survives restarts.
const Consumer = "event-gateway"

// Header names set on forwarded messages.
const (
	HeaderError  = "Hotline-Contract-Error"
	HeaderSource = "Hotline-Source-Subject"
)

// Config controls the service.
type Config struct {
	Retention time.Duration
	// MaxAckPending bounds the messages in flight.
	MaxAckPending int
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	return Config{
		Retention:     c.Duration("STREAM_RETENTION", 8*24*time.Hour),
		MaxAckPending: 1000,
	}
}

type metrics struct {
	events  *prometheus.CounterVec
	latency prometheus.Histogram
	pending prometheus.Gauge
}

func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hotline_gateway_events_total", Help: "Events processed, by result: valid, invalid (dead-lettered), retry.",
		}, []string{"result"}),
		pending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "hotline_gateway_pending_events", Help: "Raw events in the GENESYS stream not processed yet.",
		}),
		latency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "hotline_gateway_process_seconds", Help: "Time to validate and forward one event.",
			Buckets: prometheus.ExponentialBuckets(0.0001, 4, 8),
		}),
	}
	for _, r := range []string{"valid", "invalid", "retry"} {
		m.events.WithLabelValues(r)
	}
	reg.MustRegister(m.events, m.latency, m.pending)
	return m
}

// Service validates and forwards events.
type Service struct {
	cfg       Config
	log       *slog.Logger
	js        jetstream.JetStream
	ready     *platform.Ready
	m         *metrics
	validator *genesys.Validator
}

// New returns a service.
func New(cfg Config, log *slog.Logger, js jetstream.JetStream, reg prometheus.Registerer, ready *platform.Ready) (*Service, error) {
	v, err := genesys.NewValidator()
	if err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, log: log, js: js, ready: ready, m: newMetrics(reg), validator: v}, nil
}

// Run consumes until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	if err := bus.EnsureStreams(ctx, s.js, s.cfg.Retention); err != nil {
		return err
	}
	cons, err := s.js.CreateOrUpdateConsumer(ctx, bus.StreamGenesys, jetstream.ConsumerConfig{
		Durable:       Consumer,
		Description:   "Validates raw events and forwards them to the platform",
		FilterSubject: bus.GenesysPrefix + ">",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: s.cfg.MaxAckPending,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	if err != nil {
		return err
	}
	cc, err := cons.Consume(func(msg jetstream.Msg) { s.handle(ctx, msg) },
		jetstream.ConsumeErrHandler(func(_ jetstream.ConsumeContext, err error) {
			if !errors.Is(err, context.Canceled) {
				s.log.Warn("consume", "err", err)
			}
		}))
	if err != nil {
		return err
	}
	defer cc.Drain()
	s.ready.Set()
	s.log.Info("consuming", "stream", bus.StreamGenesys, "consumer", Consumer)
	<-ctx.Done()
	return nil
}

func (s *Service) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { s.m.latency.Observe(time.Since(start).Seconds()) }()

	id := msg.Headers().Get(jetstream.MsgIDHeader)
	out := &nats.Msg{Header: nats.Header{}, Data: msg.Data()}
	out.Header.Set(HeaderSource, msg.Subject())
	result := "valid"
	if err := s.validator.Validate(msg.Data()); err != nil {
		result = "invalid"
		out.Subject = bus.DeadLetter
		out.Header.Set(HeaderError, err.Error())
		s.log.Warn("contract violation", "subject", msg.Subject(), "id", id, "err", err)
	} else {
		out.Subject = bus.ValidatedPrefix + bus.DefinitionOfSubject(msg.Subject())
	}

	var opts []jetstream.PublishOpt
	if id != "" {
		opts = append(opts, jetstream.WithMsgID(id))
	}
	if _, err := s.js.PublishMsg(ctx, out, opts...); err != nil {
		s.m.events.WithLabelValues("retry").Inc()
		s.log.Warn("forward failed, will retry", "subject", out.Subject, "err", err)
		_ = msg.NakWithDelay(time.Second)
		return
	}
	if err := msg.Ack(); err != nil {
		// The message comes again and is dropped as a duplicate downstream.
		s.log.Warn("ack failed", "err", err)
	}
	s.m.events.WithLabelValues(result).Inc()
	if md, err := msg.Metadata(); err == nil {
		s.m.pending.Set(float64(md.NumPending))
	}
}
