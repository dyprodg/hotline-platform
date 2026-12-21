// Package kpiservice computes live contact-center figures from the validated
// event stream and serves them over gRPC and as Prometheus metrics.
//
// It keeps no state of its own: on start it replays the PLATFORM stream from
// the beginning with an ordered consumer and reports ready once it has
// caught up. Any number of replicas can run side by side.
package kpiservice

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	kpiv1 "github.com/dyprodg/hotline-platform/gen/hotline/kpi/v1"
	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/scenario"
)

// Config controls the service.
type Config struct {
	// Scenario supplies the time zone and the service-level thresholds.
	Scenario  string
	GRPCAddr  string
	Retention time.Duration
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	return Config{
		Scenario:  c.String("SCENARIO", "/scenarios/normal-week.yaml"),
		GRPCAddr:  c.String("GRPC_ADDR", ":9090"),
		Retention: c.Duration("STREAM_RETENTION", 8*24*time.Hour),
	}
}

// Service tracks figures and serves them.
type Service struct {
	kpiv1.UnimplementedKPIServiceServer

	cfg    Config
	log    *slog.Logger
	js     jetstream.JetStream
	ready  *platform.Ready
	live   *kpi.Live
	health *health.Server
	lis    net.Listener
	// pending counts events in the stream not consumed yet.
	pending prometheus.Gauge
}

// New prepares a service and opens its gRPC listener, so callers can learn
// the address before Run.
func New(cfg Config, log *slog.Logger, js jetstream.JetStream, reg prometheus.Registerer, ready *platform.Ready) (*Service, error) {
	sc, err := scenario.Load(cfg.Scenario)
	if err != nil {
		return nil, err
	}
	lis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return nil, err
	}
	s := &Service{
		cfg: cfg, log: log, js: js, ready: ready,
		live:   kpi.NewLive(sc.Location(), kpi.ThresholdsFor(sc)),
		health: health.NewServer(),
		lis:    lis,
		pending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "hotline_kpi_pending_events", Help: "Events in the PLATFORM stream not consumed yet.",
		}),
	}
	reg.MustRegister(NewCollector(s.live), s.pending)
	return s, nil
}

// Addr is the gRPC listen address.
func (s *Service) Addr() string { return s.lis.Addr().String() }

// Run consumes and serves until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	srv := grpc.NewServer(
		grpc.MaxRecvMsgSize(64<<10),
		grpc.MaxConcurrentStreams(256),
	)
	kpiv1.RegisterKPIServiceServer(srv, s)
	healthpb.RegisterHealthServer(srv, s.health)
	s.health.SetServingStatus(kpiv1.KPIService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_NOT_SERVING)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(s.lis) }()
	s.log.Info("grpc listening", "addr", s.Addr())

	consumeErr := s.consume(ctx)
	srv.GracefulStop()
	if consumeErr != nil {
		return consumeErr
	}
	return <-errc
}

func (s *Service) consume(ctx context.Context) error {
	if err := bus.EnsureStreams(ctx, s.js, s.cfg.Retention); err != nil {
		return err
	}
	st, err := s.js.Stream(ctx, bus.StreamPlatform)
	if err != nil {
		return err
	}
	info, err := st.Info(ctx)
	if err != nil {
		return err
	}
	cons, err := s.js.OrderedConsumer(ctx, bus.StreamPlatform, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{bus.ValidatedPrefix + ">"},
		DeliverPolicy:  jetstream.DeliverAllPolicy,
	})
	if err != nil {
		return err
	}
	markReady := func() {
		if s.ready.Err() != nil {
			s.ready.Set()
			s.health.SetServingStatus(kpiv1.KPIService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
			s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
			s.log.Info("caught up", "events", s.live.Snapshot().Events)
		}
	}
	if info.State.Msgs == 0 {
		markReady()
	}
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		var env genesys.Envelope
		if err := json.Unmarshal(msg.Data(), &env); err != nil {
			s.log.Warn("undecodable event", "subject", msg.Subject(), "err", err)
			return
		}
		s.live.Add(env)
		if md, err := msg.Metadata(); err == nil {
			s.pending.Set(float64(md.NumPending))
			if md.NumPending == 0 {
				markReady()
			}
		}
	})
	if err != nil {
		return err
	}
	defer cc.Stop()
	<-ctx.Done()
	s.health.Shutdown()
	return nil
}

// GetSnapshot implements KPIService.
func (s *Service) GetSnapshot(context.Context, *kpiv1.GetSnapshotRequest) (*kpiv1.GetSnapshotResponse, error) {
	if err := s.ready.Err(); err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	return &kpiv1.GetSnapshotResponse{Snapshot: ToProto(s.live.Snapshot())}, nil
}

// WatchSnapshots implements KPIService.
func (s *Service) WatchSnapshots(req *kpiv1.WatchSnapshotsRequest, stream grpc.ServerStreamingServer[kpiv1.WatchSnapshotsResponse]) error {
	every := max(time.Duration(req.GetMinIntervalMs())*time.Millisecond, 250*time.Millisecond)
	t := time.NewTicker(every)
	defer t.Stop()
	var sent uint64
	first := true
	for {
		if s.ready.Err() == nil {
			if v := s.live.Version(); first || v != sent {
				if err := stream.Send(&kpiv1.WatchSnapshotsResponse{Snapshot: ToProto(s.live.Snapshot())}); err != nil {
					return err
				}
				sent, first = v, false
			}
		}
		select {
		case <-stream.Context().Done():
			return nil
		case <-t.C:
		}
	}
}

// ToProto converts live figures to the gRPC message.
func ToProto(s kpi.LiveSnapshot) *kpiv1.Snapshot {
	out := &kpiv1.Snapshot{
		Events: s.Events,
		Agents: &kpiv1.AgentSummary{
			LoggedIn:       int32(s.Agents.LoggedIn),    //nolint:gosec // bounded by roster size
			Idle:           int32(s.Agents.Idle),        //nolint:gosec // bounded by roster size
			Interacting:    int32(s.Agents.Interacting), //nolint:gosec // bounded by roster size
			OffQueue:       int32(s.Agents.OffQueue),    //nolint:gosec // bounded by roster size
			OnBreak:        int32(s.Agents.Break),       //nolint:gosec // bounded by roster size
			Meal:           int32(s.Agents.Meal),        //nolint:gosec // bounded by roster size
			OccupancyToday: s.Agents.OccupancyToday,
		},
		Today: &kpiv1.DayTotals{
			AllQueues:              totals(s.Today),
			ContactsClosed:         int32(s.Outcomes.Contacts), //nolint:gosec // bounded by daily volume
			FirstContactResolution: s.Outcomes.FCR,
			CsatAverage:            s.Outcomes.CSAT,
		},
	}
	if !s.AsOf.IsZero() {
		out.AsOf = timestamppb.New(s.AsOf)
	}
	for _, q := range s.Queues {
		out.Queues = append(out.Queues, &kpiv1.QueueSnapshot{
			QueueId:       q.ID,
			Waiting:       int32(q.Waiting), //nolint:gosec // bounded by daily volume
			LongestWaitMs: q.LongestWait.Milliseconds(),
			Today:         totals(q.Today),
			Interval:      totals(q.Interval),
		})
	}
	return out
}

//nolint:gosec // counters are bounded by the daily contact volume
func totals(q kpi.QueueStats) *kpiv1.QueueTotals {
	return &kpiv1.QueueTotals{
		Offered:      int32(q.Offered),
		Answered:     int32(q.Answered),
		Abandoned:    int32(q.Abandoned),
		Handled:      int32(q.Handled),
		Transfers:    int32(q.Transfers),
		ServiceLevel: q.ServiceLevel(),
		AbandonRate:  q.AbandonRate(),
		AsaMs:        q.ASA().Milliseconds(),
		AhtMs:        q.AHT().Milliseconds(),
	}
}

// collector exposes the live figures as Prometheus metrics, computed on
// scrape so they are never stale.
type collector struct{ live *kpi.Live }

// NewCollector exposes live figures as metrics. The alert tests in
// internal/monitoring feed it a simulated week.
func NewCollector(live *kpi.Live) prometheus.Collector { return &collector{live: live} }

var (
	descWaiting  = prometheus.NewDesc("hotline_queue_waiting", "Contacts waiting in the queue.", []string{"queue"}, nil)
	descLongest  = prometheus.NewDesc("hotline_queue_longest_wait_seconds", "Wait of the longest waiting contact.", []string{"queue"}, nil)
	descSL       = prometheus.NewDesc("hotline_queue_service_level_today", "Service level today, 0 to 1.", []string{"queue"}, nil)
	descAbandon  = prometheus.NewDesc("hotline_queue_abandon_rate_today", "Abandon rate today, 0 to 1.", []string{"queue"}, nil)
	descOffered  = prometheus.NewDesc("hotline_queue_offered_today", "Contacts offered today.", []string{"queue"}, nil)
	descAgents   = prometheus.NewDesc("hotline_agents", "Agents by state.", []string{"state"}, nil)
	descOccupied = prometheus.NewDesc("hotline_agent_occupancy_today", "Share of on-queue time spent interacting today.", nil, nil)
	descEvents   = prometheus.NewDesc("hotline_kpi_events_consumed", "Events consumed since start.", nil, nil)
	descAsOf     = prometheus.NewDesc("hotline_kpi_as_of_seconds", "Simulated time of the newest event, Unix seconds.", nil, nil)
	descLoggedIn = prometheus.NewDesc("hotline_agents_logged_in", "Agents logged in, in any state.", nil, nil)
	// Counters, so PromQL can take rates over any window. They start again at
	// midnight in the scenario's time zone, which counts as a counter reset.
	descContacts = prometheus.NewDesc("hotline_queue_contacts_total",
		"Contacts today by outcome: offered, answered, answered_in_sl (within the service-level threshold), abandoned, short_abandoned (excluded from the service level).",
		[]string{"queue", "outcome"}, nil)
)

func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{descWaiting, descLongest, descSL, descAbandon, descOffered, descAgents, descOccupied, descEvents, descAsOf, descLoggedIn, descContacts} {
		ch <- d
	}
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	s := c.live.Snapshot()
	g := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	for _, q := range s.Queues {
		g(descWaiting, float64(q.Waiting), q.ID)
		g(descLongest, q.LongestWait.Seconds(), q.ID)
		g(descSL, q.Today.ServiceLevel(), q.ID)
		g(descAbandon, q.Today.AbandonRate(), q.ID)
		g(descOffered, float64(q.Today.Offered), q.ID)
		for outcome, n := range map[string]int{
			"offered": q.Today.Offered, "answered": q.Today.Answered, "answered_in_sl": q.Today.AnsweredInSL,
			"abandoned": q.Today.Abandoned, "short_abandoned": q.Today.ShortAbandoned,
		} {
			ch <- prometheus.MustNewConstMetric(descContacts, prometheus.CounterValue, float64(n), q.ID, outcome)
		}
	}
	a := s.Agents
	g(descLoggedIn, float64(a.LoggedIn))
	for state, n := range map[string]int{"idle": a.Idle, "interacting": a.Interacting, "off_queue": a.OffQueue, "break": a.Break, "meal": a.Meal} {
		g(descAgents, float64(n), state)
	}
	g(descOccupied, a.OccupancyToday)
	g(descEvents, float64(s.Events))
	if !s.AsOf.IsZero() {
		g(descAsOf, float64(s.AsOf.Unix()))
	}
}
