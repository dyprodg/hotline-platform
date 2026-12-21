// Package simulator is the contact-center stand-in: it runs a scenario and
// publishes every event, in the Genesys EventBridge format, to the GENESYS
// stream.
//
// In follow-clock mode the scenario is moved to the current week and runs in
// step with the wall clock, week after week. A restart resumes where the
// last run stopped: the simulation is deterministic, so the service replays
// silently up to the newest event already in the stream and publishes only
// what comes after it.
package simulator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/bus"
	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

// Config controls the service.
type Config struct {
	Scenario string
	// Speed is the real-time factor; 0 runs as fast as possible.
	Speed float64
	// FollowClock moves the scenario to the current week and plays it at
	// real time. It overrides Speed.
	FollowClock bool
	// Loop starts the next run when one ends. Without it the service stays
	// up and idle after one run, so an orchestrator does not restart it.
	Loop bool
	// ExitWhenDone makes Run return after one run instead of idling. For
	// tests and batch jobs.
	ExitWhenDone bool
	Account      string
	Region       string
	Division     string
	Retention    time.Duration
}

// FromEnv reads the configuration.
func FromEnv(c *platform.Config) Config {
	return Config{
		Scenario:     c.String("SCENARIO", "/scenarios/normal-week.yaml"),
		Speed:        c.Float("SPEED", 1),
		FollowClock:  c.Bool("FOLLOW_CLOCK", true),
		Loop:         c.Bool("LOOP", true),
		ExitWhenDone: c.Bool("EXIT_WHEN_DONE", false),
		Account:      c.String("AWS_ACCOUNT_ID", "000000000000"),
		Region:       c.String("AWS_REGION", "eu-central-2"),
		Division:     c.String("GENESYS_DIVISION_ID", "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20"),
		Retention:    c.Duration("STREAM_RETENTION", 8*24*time.Hour),
	}
}

type metrics struct {
	published prometheus.Counter
	skipped   prometheus.Counter
	retries   prometheus.Counter
	simTime   prometheus.Gauge
	runs      prometheus.Counter
}

func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		published: prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_sim_events_published_total", Help: "Events published to the GENESYS stream."}),
		skipped:   prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_sim_events_skipped_total", Help: "Events replayed silently because the stream already had them."}),
		retries:   prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_sim_publish_retries_total", Help: "Publish attempts that were retried."}),
		simTime:   prometheus.NewGauge(prometheus.GaugeOpts{Name: "hotline_sim_time_seconds", Help: "Simulated time of the newest event, Unix seconds."}),
		runs:      prometheus.NewCounter(prometheus.CounterOpts{Name: "hotline_sim_runs_total", Help: "Scenario runs started."}),
	}
	reg.MustRegister(m.published, m.skipped, m.retries, m.simTime, m.runs)
	return m
}

// Service publishes simulated events.
type Service struct {
	cfg   Config
	log   *slog.Logger
	js    jetstream.JetStream
	ready *platform.Ready
	m     *metrics
}

// New returns a service. It does not connect or publish until Run.
func New(cfg Config, log *slog.Logger, js jetstream.JetStream, reg prometheus.Registerer, ready *platform.Ready) *Service {
	return &Service{cfg: cfg, log: log, js: js, ready: ready, m: newMetrics(reg)}
}

// Run publishes until ctx ends, or until the scenario ends when Loop is off.
func (s *Service) Run(ctx context.Context) error {
	if err := bus.EnsureStreams(ctx, s.js, s.cfg.Retention); err != nil {
		return err
	}
	s.ready.Set()
	wallAnchor := time.Now()
	for run := 0; ; run++ {
		sc, err := scenario.Load(s.cfg.Scenario)
		if err != nil {
			return err
		}
		speed, simAnchor := s.cfg.Speed, sc.StartTime()
		switch {
		case s.cfg.FollowClock:
			week := scenario.WeekStart(time.Now(), sc.Location())
			sc.ShiftTo(week)
			sc.Seed ^= uint64(week.Unix()) //nolint:gosec // seed derivation, sign is irrelevant
			speed, simAnchor, wallAnchor = 1, time.Now(), time.Now()
		case run > 0:
			// Continue seamlessly after the previous run.
			sc.ShiftTo(sc.StartTime().Add(time.Duration(run) * sc.Duration.D()))
			sc.Seed += uint64(run)
		}
		if err := s.runOnce(ctx, sc, speed, simAnchor, wallAnchor); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if !s.cfg.Loop {
			if s.cfg.ExitWhenDone {
				return nil
			}
			s.log.Info("run complete, idling until stopped")
			<-ctx.Done()
			return nil
		}
	}
}

func (s *Service) runOnce(ctx context.Context, sc *scenario.Scenario, speed float64, simAnchor, wallAnchor time.Time) error {
	resumeAfter, err := s.newestInStream(ctx)
	if err != nil {
		return err
	}
	s.m.runs.Inc()
	ids := sim.NewRandom(sc.Seed ^ 0x5eed)
	mapper := genesys.Mapper{
		OrgID: sc.OrgID, Integration: "hotline-sim", Account: s.cfg.Account,
		Region: s.cfg.Region, DivisionID: s.cfg.Division, NewID: ids.UUID,
	}
	var publishErr error
	sink := domain.SinkFunc(func(e domain.Event) error {
		env, err := mapper.Map(e) // always map, so the id sequence stays the same
		if err != nil {
			return err
		}
		// Events at exactly the resume time are published again: losing one
		// is worse than a duplicate, and the stream drops most duplicates.
		if e.Time.Before(resumeAfter) {
			s.m.skipped.Inc()
			return nil
		}
		if err := s.publish(ctx, env); err != nil {
			publishErr = err
			return err
		}
		s.m.published.Inc()
		s.m.simTime.Set(float64(e.Time.Unix()))
		return nil
	})
	simulator := sim.New(sc, sink)
	sim.Pace(ctx, simulator.Engine(), simAnchor, wallAnchor, speed)
	stop := context.AfterFunc(ctx, simulator.Engine().Stop)
	defer stop()

	s.log.Info("scenario started", "scenario", sc.Name, "start", sc.StartTime(), "speed", speed, "resume_after", resumeAfter)
	sum, err := simulator.Run()
	if ctx.Err() != nil {
		return nil // shutting down
	}
	if publishErr != nil {
		return publishErr
	}
	if err != nil {
		return err
	}
	s.log.Info("scenario finished", "scenario", sc.Name, "events", sum.Events, "contacts", sum.Contacts)
	return nil
}

// newestInStream returns the event time of the last message in the GENESYS
// stream, or the zero time when it is empty.
func (s *Service) newestInStream(ctx context.Context) (time.Time, error) {
	st, err := s.js.Stream(ctx, bus.StreamGenesys)
	if err != nil {
		return time.Time{}, err
	}
	msg, err := st.GetLastMsgForSubject(ctx, bus.GenesysPrefix+">")
	if errors.Is(err, jetstream.ErrMsgNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var env genesys.Envelope
	if err := json.Unmarshal(msg.Data, &env); err != nil {
		return time.Time{}, fmt.Errorf("last message in stream: %w", err)
	}
	return time.Parse(time.RFC3339Nano, env.Detail.Timestamp)
}

// publish sends one envelope, retrying for up to a minute. Retries are safe
// because the stream drops duplicates by message id.
func (s *Service) publish(ctx context.Context, env genesys.Envelope) error {
	def, err := bus.Definition(env)
	if err != nil {
		return err
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	msg := &nats.Msg{Subject: bus.GenesysPrefix + def, Data: data}
	deadline := time.Now().Add(time.Minute)
	for wait := 100 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
		_, err = s.js.PublishMsg(ctx, msg, jetstream.WithMsgID(env.ID))
		if err == nil || ctx.Err() != nil || time.Now().After(deadline) {
			return err
		}
		s.m.retries.Inc()
		s.log.Warn("publish failed, retrying", "err", err, "wait", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
