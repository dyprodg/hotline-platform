package crm

// v4 live operations: the modules of docs/adr/0009-0011 wired into
// crm-service. Each module lives in its own mod_<name>.go; this file holds
// the container, the background tick that drives them and the ops SSE
// stream (GET /v1/ops/stream).
//
// Everything is in memory and synthetic. Integrations answer only the
// in-process host mock.hotline.internal; nothing leaves the process.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/acd"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Tick intervals of the live modules.
const (
	opsTick        = 250 * time.Millisecond
	opsStatsEvery  = 4 // queue.stats every 4 ticks (1 s)
	opsHeartbeat   = 15 * time.Second
	opsSeed        = 20261222
	maxOpsStreams  = 100
	opsStreamRetry = "retry: 3000\n"
)

// rolesSupervision may steer the live operation: supervisor commands,
// routing and flow publishing, integration settings, excuses.
var rolesSupervision = []api.PlatformRole{api.PlatformRoleSupervisor, api.PlatformRoleAdmin}

// v4 holds the live-operations modules.
type v4 struct {
	bus     *opsbus.Bus
	acd     *acdModule
	routing *routingModule
	flows   *flowsModule
	integ   *integrationsModule
	rta     *rtaModule
	ticks   uint64
	breach  map[string]bool
}

// initV4 builds the modules. Order matters: routing feeds the ACD, the
// integrations feed the flows, the ACD feeds adherence.
func (s *Service) initV4() error {
	start := s.now().UTC().Truncate(time.Second)
	v := &v4{
		bus:    opsbus.New(opsbus.WithClock(s.now)),
		breach: map[string]bool{},
	}
	var err error
	if v.routing, err = newRoutingModule(s.now); err != nil {
		return err
	}
	v.acd = newACDModule(v.bus, start, v.routing)
	v.integ = newIntegrationsModule(s.now, v.bus)
	if v.flows, err = newFlowsModule(s.now, v.routing, v.integ); err != nil {
		return err
	}
	v.rta = newRTAModule(s.now, v.acd, start)
	s.v4 = v
	return nil
}

// routesV4 registers the REST and SSE routes of every v4 module.
func (s *Service) routesV4(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/ops/stream", s.opsStream)
	s.routesACD(mux)
	s.routesRouting(mux)
	s.routesFlows(mux)
	s.routesIntegrations(mux)
	s.routesRTA(mux)
}

// runV4 drives the live modules until ctx ends.
func (s *Service) runV4(ctx context.Context) {
	t := time.NewTicker(opsTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tickV4(s.now())
		}
	}
}

// tickV4 advances the live world to now: schedules, arrivals, timers,
// queue statistics, webhook retries and adherence.
func (s *Service) tickV4(now time.Time) {
	v := s.v4
	v.rta.applySchedule(now)
	v.acd.tick(now)
	v.rta.observe(now)
	v.integ.tick(context.Background())
	v.ticks++
	if v.ticks%opsStatsEvery == 0 {
		v.publishQueueStats()
	}
}

// publishQueueStats sends one queue.stats event per queue and an
// edge-triggered queue.sla_breach when a queue falls below its target.
func (v *v4) publishQueueStats() {
	snap := v.acd.eng.Snapshot()
	events := make([]opsapi.OpsEvent, 0, len(snap.Queues))
	for _, q := range snap.Queues {
		waiting, longest, sl, heat := q.Waiting, q.LongestWaitMs, q.SLPct, q.Heat
		events = append(events, opsapi.OpsEvent{Kind: opsapi.EventQueueStats, VQID: q.VQID,
			Waiting: &waiting, LongestWaitMs: &longest, SLPct: &sl, Heat: &heat})
		target := 80.0
		if cfg, ok := v.routing.store.Queue(q.VQID); ok && cfg.SLTargetPct > 0 {
			target = cfg.SLTargetPct
		}
		below := sl < target && waiting > 0
		if below && !v.breach[q.VQID] {
			events = append(events, opsapi.OpsEvent{Kind: opsapi.EventQueueSLABreach, VQID: q.VQID, SLPct: &sl,
				Why: "service level " + strconv.FormatFloat(sl, 'f', 1, 64) + "% below target " + strconv.FormatFloat(target, 'f', 0, 64) + "%"})
		}
		v.breach[q.VQID] = below
	}
	if len(events) > 0 {
		v.bus.Publish(events...)
	}
}

// opsSnapshot is the full live state: the contract snapshot plus the
// realism view (sites and queue KPIs).
type opsSnapshot struct {
	opsapi.Snapshot
	Sites      []acd.Site        `json:"sites"`
	QueueKPIs  []acd.QueueKPI    `json:"queue_kpis"`
	AgentSites map[string]string `json:"agent_sites"`
}

func (v *v4) snapshot() opsSnapshot {
	return opsSnapshot{Snapshot: v.acd.eng.Snapshot(), Sites: v.acd.eng.Sites(), QueueKPIs: v.acd.eng.QueueKPIs(),
		AgentSites: v.acd.eng.AgentSites()}
}

// opsStream serves the ops SSE stream: hello, then a snapshot when the
// client is new or missed more than the ring buffer holds, then deltas
// with id = sequence. Last-Event-ID resumes; slow clients are dropped and
// reconnect.
func (s *Service) opsStream(w http.ResponseWriter, r *http.Request) {
	v := s.v4
	if v.bus.SubscriberCount() >= maxOpsStreams {
		writeError(w, http.StatusServiceUnavailable, api.ErrUnavailable, "too many ops streams")
		return
	}
	var topics []string
	if t := r.URL.Query().Get("topics"); t != "" {
		for name := range strings.SplitSeq(t, ",") {
			name = strings.TrimSpace(name)
			if !slices.Contains(opsapi.AllTopics, name) {
				writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown topic")
				return
			}
			topics = append(topics, name)
		}
	}
	lastID := r.Header.Get("Last-Event-ID")
	if lastID == "" {
		lastID = r.URL.Query().Get("last_event_id")
	}
	last, _ := strconv.ParseUint(lastID, 10, 64)

	sub, needSnapshot := v.bus.Subscribe(r.Context(), last, topics)
	defer sub.Close()

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	now := s.now()
	hello := opsapi.StreamHello{Schema: opsapi.SchemaVersion, Seq: v.bus.Seq(), ServerTime: now, SimTime: v.acd.eng.Now(), Speed: 1}
	if !sseWrite(w, "hello", "", hello, opsStreamRetry) {
		return
	}
	var floor uint64
	if needSnapshot {
		snap := v.snapshot()
		floor = snap.Seq
		if !sseWrite(w, "snapshot", strconv.FormatUint(snap.Seq, 10), snap, "") {
			return
		}
	}
	_ = rc.Flush()

	hb := time.NewTicker(opsHeartbeat)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hb.C:
			if _, err := io.WriteString(w, ": hb\n\n"); err != nil {
				return
			}
		case batch, ok := <-sub.Events():
			if !ok {
				return // dropped as a slow client; the browser reconnects
			}
			if batch.Seq <= floor {
				continue
			}
			if !sseWrite(w, "delta", strconv.FormatUint(batch.Seq, 10), batch, "") {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

func sseWrite(w io.Writer, event, id string, v any, prefix string) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	var sb strings.Builder
	sb.WriteString(prefix)
	if id != "" {
		sb.WriteString("id: " + id + "\n")
	}
	sb.WriteString("event: " + event + "\ndata: ")
	sb.Write(b)
	sb.WriteString("\n\n")
	_, err = io.WriteString(w, sb.String())
	return err == nil
}

// actorName is who a v4 write is journaled for.
func actorName(r *http.Request) string {
	return logSafe(user(r))
}
