package acd

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
)

func baseTime() time.Time {
	return time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
}

func runSeededScenario(seed uint64) ([]api.DeltaBatch, api.Snapshot) {
	t0 := baseTime()
	bus := opsbus.New(opsbus.WithClock(func() time.Time { return t0 }))
	sub, _ := bus.Subscribe(context.Background(), 0, nil)
	defer sub.Close()

	e := New(Options{
		Seed:          seed,
		StartTime:     t0,
		Bus:           bus,
		AlertDelay:    2 * time.Second,
		DefaultACWSec: 5,
		DefaultAHTSec: 60,
	})
	e.RegisterQueue(QueueSpec{
		QueueConfig: api.QueueConfig{
			ID:            "VQ_FIBER",
			Name:          "Fiber Tech",
			Method:        api.MethodRingRouting,
			SLTargetPct:   80,
			SLTargetSec:   20,
			ACWSec:        5,
			AgingEverySec: 30,
			AgingStep:     1,
			AgingMax:      5,
		},
		RequiredSkills: []string{"fiber"},
		AHTSec:         60,
	})
	e.RegisterAgent(api.Agent{
		ID:         "a-1",
		Name:       "Alice",
		Kind:       api.AgentKindHuman,
		Presence:   api.PresenceOnQueue,
		Queues:     []string{"VQ_FIBER"},
		Skills:     map[string]int{"fiber": 5},
		LastACDEnd: t0.Add(-120 * time.Second),
	})
	e.RegisterAgent(api.Agent{
		ID:         "a-2",
		Name:       "Bob",
		Kind:       api.AgentKindHuman,
		Presence:   api.PresenceOnQueue,
		Queues:     []string{"VQ_FIBER"},
		Skills:     map[string]int{"fiber": 3},
		LastACDEnd: t0.Add(-60 * time.Second),
	})

	for i := 0; i < 6; i++ {
		e.Enqueue(EnqueueRequest{
			Channel:      api.ChannelVoice,
			CustomerID:   "C-1",
			Language:     "de",
			VQID:         "VQ_FIBER",
			BasePriority: i % 3,
		})
		e.AdvanceBy(15 * time.Second)
	}
	e.AdvanceBy(5 * time.Minute)

	var batches []api.DeltaBatch
	for {
		select {
		case b := <-sub.Events():
			batches = append(batches, b)
		default:
			return batches, e.Snapshot()
		}
	}
}

func TestSameSeedSameStream(t *testing.T) {
	b1, s1 := runSeededScenario(42)
	b2, s2 := runSeededScenario(42)

	if len(b1) == 0 {
		t.Fatal("expected emitted delta batches")
	}
	if len(b1) != len(b2) {
		t.Fatalf("batch count mismatch: got %d vs %d", len(b1), len(b2))
	}
	for i := range b1 {
		if b1[i].Seq != b2[i].Seq || len(b1[i].Events) != len(b2[i].Events) {
			t.Fatalf("batch %d diverged: %+v vs %+v", i, b1[i], b2[i])
		}
		for j := range b1[i].Events {
			ev1, ev2 := b1[i].Events[j], b2[i].Events[j]
			if ev1.Kind != ev2.Kind || ev1.ID != ev2.ID || ev1.AgentID != ev2.AgentID || ev1.Ring != ev2.Ring || ev1.Why != ev2.Why {
				t.Fatalf("event [%d][%d] diverged: %+v vs %+v", i, j, ev1, ev2)
			}
		}
	}
	if len(s1.Interactions) != len(s2.Interactions) {
		t.Fatalf("interaction count mismatch: %d vs %d", len(s1.Interactions), len(s2.Interactions))
	}
	for i := range s1.Interactions {
		if s1.Interactions[i].State != s2.Interactions[i].State || s1.Interactions[i].AgentID != s2.Interactions[i].AgentID {
			t.Fatalf("interaction %d diverged: %+v vs %+v", i, s1.Interactions[i], s2.Interactions[i])
		}
	}
}

func TestAgentNeverExceedsCapacity(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 7, StartTime: t0})
	e.RegisterQueue(QueueSpec{
		QueueConfig: api.QueueConfig{ID: "Q1", Method: api.MethodAllSkillsMatching},
		AHTSec:      300,
	})
	e.RegisterAgent(api.Agent{
		ID:       "a-human",
		Kind:     api.AgentKindHuman,
		Presence: api.PresenceOnQueue,
		Queues:   []string{"Q1"},
	})
	e.RegisterAgent(api.Agent{
		ID:       "a-ai",
		Kind:     api.AgentKindAI,
		Presence: api.PresenceOnQueue,
		Queues:   []string{"Q1"},
		Capacity: map[string]int{"voice": 2, "chat": 6, "mail": 10},
	})

	// Enqueue 5 voice calls; total voice capacity is 1 (human) + 2 (AI) = 3.
	for i := 0; i < 5; i++ {
		e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, VQID: "Q1"})
	}
	h, _ := e.Agent("a-human")
	ai, _ := e.Agent("a-ai")
	if len(h.Interactions) > 1 {
		t.Fatalf("human exceeded voice capacity: %d", len(h.Interactions))
	}
	if len(ai.Interactions) > 2 {
		t.Fatalf("ai exceeded voice capacity: %d", len(ai.Interactions))
	}

	// Enqueue 10 chats on a fresh human-only engine; limit must be 3.
	e2 := New(Options{Seed: 9, StartTime: t0})
	e2.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q2", Method: api.MethodAllSkillsMatching}, AHTSec: 300})
	e2.RegisterAgent(api.Agent{ID: "h1", Kind: api.AgentKindHuman, Presence: api.PresenceOnQueue, Queues: []string{"Q2"}})
	for i := 0; i < 10; i++ {
		e2.Enqueue(EnqueueRequest{Channel: api.ChannelChat, VQID: "Q2"})
	}
	h1, _ := e2.Agent("h1")
	if len(h1.Interactions) != 3 {
		t.Fatalf("expected human chat capacity 3, got %d", len(h1.Interactions))
	}

	// Enqueue 10 mails on a fresh human-only engine; limit must be 5.
	e3 := New(Options{Seed: 11, StartTime: t0})
	e3.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q3", Method: api.MethodAllSkillsMatching}, AHTSec: 300})
	e3.RegisterAgent(api.Agent{ID: "h1", Kind: api.AgentKindHuman, Presence: api.PresenceOnQueue, Queues: []string{"Q3"}})
	for i := 0; i < 10; i++ {
		e3.Enqueue(EnqueueRequest{Channel: api.ChannelMail, VQID: "Q3"})
	}
	h1m, _ := e3.Agent("h1")
	if len(h1m.Interactions) != 5 {
		t.Fatalf("expected human mail capacity 5, got %d", len(h1m.Interactions))
	}
}

func TestScoreOrdering(t *testing.T) {
	aging := AgingConfig{EverySec: 30, Step: 2, Max: 6}

	// wait=0 -> eff=5, score=5.0
	if got := EffectivePriority(5, 0, aging); got != 5 {
		t.Fatalf("want 5, got %d", got)
	}
	if got := InteractionScore(5, 0, aging); math.Abs(got-5.0) > 1e-9 {
		t.Fatalf("want 5.0, got %f", got)
	}
	// wait=60 -> floor(60/30)*2 = 4 -> eff=9, score=1 + 9 = 10.0
	if got := EffectivePriority(5, 60, aging); got != 9 {
		t.Fatalf("want 9, got %d", got)
	}
	if got := InteractionScore(5, 60, aging); math.Abs(got-10.0) > 1e-9 {
		t.Fatalf("want 10.0, got %f", got)
	}
	// wait=300 -> capped at max=6 -> eff=11, score=5 + 11 = 16.0
	if got := EffectivePriority(5, 300, aging); got != 11 {
		t.Fatalf("want 11, got %d", got)
	}
	if got := InteractionScore(5, 300, aging); math.Abs(got-16.0) > 1e-9 {
		t.Fatalf("want 16.0, got %f", got)
	}

	// Verify agent tie-break: longest idle wins, then deterministic Agent ID.
	t0 := baseTime()
	e := New(Options{Seed: 1, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q1", Method: api.MethodAllSkillsMatching}})
	// Same LastACDEnd -> "a-01" must beat "a-02" deterministically.
	e.RegisterAgent(api.Agent{ID: "a-02", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}, LastACDEnd: t0.Add(-60 * time.Second)})
	e.RegisterAgent(api.Agent{ID: "a-01", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}, LastACDEnd: t0.Add(-60 * time.Second)})
	e.RegisterAgent(api.Agent{ID: "a-03", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}, LastACDEnd: t0.Add(-120 * time.Second)})

	ix1 := e.Enqueue(EnqueueRequest{ID: "ix-1", Channel: api.ChannelVoice, VQID: "Q1"})
	if ix1.AgentID != "a-03" {
		t.Fatalf("expected longest idle agent a-03, got %s", ix1.AgentID)
	}
	ix2 := e.Enqueue(EnqueueRequest{ID: "ix-2", Channel: api.ChannelVoice, VQID: "Q1"})
	if ix2.AgentID != "a-01" {
		t.Fatalf("expected deterministic tie-break agent a-01, got %s", ix2.AgentID)
	}
}

func TestRingRoutingExpansion(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 3, StartTime: t0})
	e.RegisterQueue(QueueSpec{
		QueueConfig: api.QueueConfig{
			ID:     "VQ_RING",
			Method: api.MethodRingRouting,
		},
		RequiredSkills: []string{"fiber"},
		RingRules: []RingRule{
			{Ring: 1, AfterWaitSec: 0, MinSkill: 5},
			{Ring: 2, AfterWaitSec: 20, MinSkill: 3},
			{Ring: 3, AfterWaitSec: 45, MinSkill: 1},
		},
		AHTSec: 120,
	})
	// Only a skill=3 agent is available; R1 (minSkill=5) must wait until R2 at 20s.
	e.RegisterAgent(api.Agent{
		ID:       "a-mid",
		Presence: api.PresenceOnQueue,
		Queues:   []string{"VQ_RING"},
		Skills:   map[string]int{"fiber": 3},
	})

	ix := e.Enqueue(EnqueueRequest{ID: "ix-ring", Channel: api.ChannelVoice, VQID: "VQ_RING"})
	if ix.State != api.StateQueued {
		t.Fatalf("expected queued in R1, got %s", ix.State)
	}

	e.AdvanceBy(10 * time.Second)
	ix, _ = e.Interaction("ix-ring")
	if ix.State != api.StateQueued {
		t.Fatalf("expected still queued at 10s, got %s", ix.State)
	}

	e.AdvanceBy(15 * time.Second) // now t=25s, R2 active
	ix, _ = e.Interaction("ix-ring")
	if ix.State != api.StateConnected || ix.AgentID != "a-mid" || ix.Ring != 2 {
		t.Fatalf("expected connected to a-mid in R2, got state=%s agent=%s ring=%d", ix.State, ix.AgentID, ix.Ring)
	}

	trace, _ := e.Trace("ix-ring")
	if len(trace) < 2 {
		t.Fatalf("expected multi-step decision trace, got %d", len(trace))
	}
	for _, d := range trace {
		if strings.Contains(strings.ToLower(d.Reason), "bullseye") {
			t.Fatalf("decision reason must use neutral terminology, got %q", d.Reason)
		}
	}
}

func TestCommandIdempotency(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 5, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q1"}})
	e.RegisterAgent(api.Agent{ID: "a-1", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}})

	cmd := api.Command{
		Type:           api.CmdAgentSetPresence,
		AgentIDs:       []string{"a-1"},
		Args:           map[string]any{"presence": string(api.PresenceBreak)},
		IdempotencyKey: "idem-break-1",
	}

	r1 := e.Apply(cmd)
	seqAfterFirst := e.Bus().Seq()
	r2 := e.Apply(cmd)
	seqAfterSecond := e.Bus().Seq()

	if r1.ID != r2.ID || r1.AuditSeq != r2.AuditSeq {
		t.Fatalf("expected identical idempotent result, got %+v vs %+v", r1, r2)
	}
	if seqAfterFirst != seqAfterSecond {
		t.Fatalf("expected no duplicate bus events on idempotent retry: %d vs %d", seqAfterFirst, seqAfterSecond)
	}
}

func TestForceLogoffRequeues(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 12, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q1", Method: api.MethodAllSkillsMatching}, AHTSec: 300})
	e.RegisterAgent(api.Agent{ID: "a-1", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}})

	ix := e.Enqueue(EnqueueRequest{ID: "ix-active", Channel: api.ChannelVoice, VQID: "Q1"})
	if ix.AgentID != "a-1" || ix.State != api.StateConnected {
		t.Fatalf("expected connected to a-1, got state=%s agent=%s", ix.State, ix.AgentID)
	}

	res := e.Apply(api.Command{
		Type:     api.CmdAgentForceLogoff,
		AgentIDs: []string{"a-1"},
		Reason:   "shift end",
	})
	if len(res.Applied) != 1 || res.Applied[0] != "a-1" {
		t.Fatalf("expected a-1 applied, got %+v", res)
	}

	a1, _ := e.Agent("a-1")
	if a1.Presence != api.PresenceOffline || a1.Routing != api.RoutingOffQueue || len(a1.Interactions) != 0 {
		t.Fatalf("expected a-1 offline with no interactions, got %+v", a1)
	}

	ixAfter, _ := e.Interaction("ix-active")
	if ixAfter.State != api.StateQueued || ixAfter.AgentID != "" {
		t.Fatalf("expected interaction requeued, got state=%s agent=%s", ixAfter.State, ixAfter.AgentID)
	}

	// Bring another agent online; the requeued interaction should be assigned immediately.
	e.RegisterAgent(api.Agent{ID: "a-2", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}})
	e.AdvanceBy(0)
	ixReassigned, _ := e.Interaction("ix-active")
	if ixReassigned.AgentID != "a-2" || ixReassigned.State != api.StateConnected {
		t.Fatalf("expected reassigned to a-2, got state=%s agent=%s", ixReassigned.State, ixReassigned.AgentID)
	}
}

func TestDryRunImpactPreview(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 21, StartTime: t0})
	e.RegisterQueue(QueueSpec{
		QueueConfig:    api.QueueConfig{ID: "Q_FROM", SLTargetSec: 20},
		AHTSec:         180,
		OfferedPerHour: 100,
	})
	e.RegisterQueue(QueueSpec{
		QueueConfig:    api.QueueConfig{ID: "Q_TO", SLTargetSec: 20},
		AHTSec:         180,
		OfferedPerHour: 100,
	})
	for i := 1; i <= 8; i++ {
		e.RegisterAgent(api.Agent{
			ID:       "a-" + string(rune('0'+i)),
			Presence: api.PresenceOnQueue,
			Queues:   []string{"Q_FROM"},
		})
	}
	for i := 1; i <= 6; i++ {
		e.RegisterAgent(api.Agent{
			ID:       "b-" + string(rune('0'+i)),
			Presence: api.PresenceOnQueue,
			Queues:   []string{"Q_TO"},
		})
	}

	res := e.Apply(api.Command{
		Type:     api.CmdAgentQueueAssign,
		AgentIDs: []string{"a-1", "a-2"},
		Args:     map[string]any{"vq_id": "Q_TO", "from_vq_id": "Q_FROM"},
		DryRun:   true,
	})
	if res.Impact == nil || len(res.Impact.Queues) != 2 {
		t.Fatalf("expected 2 queue impact previews, got %+v", res.Impact)
	}

	// Ensure dry run did NOT mutate agent memberships.
	a1, _ := e.Agent("a-1")
	if len(a1.Queues) != 1 || a1.Queues[0] != "Q_FROM" {
		t.Fatalf("dry run mutated agent queues: %+v", a1.Queues)
	}

	var fromImpact, toImpact api.QueueImpact
	for _, q := range res.Impact.Queues {
		switch q.VQID {
		case "Q_FROM":
			fromImpact = q
		case "Q_TO":
			toImpact = q
		}
	}
	if fromImpact.AfterSLPct >= fromImpact.BeforeSLPct {
		t.Fatalf("expected Q_FROM SL to decrease when removing agents: %+v", fromImpact)
	}
	if toImpact.AfterSLPct <= toImpact.BeforeSLPct {
		t.Fatalf("expected Q_TO SL to increase when adding agents: %+v", toImpact)
	}
}

func TestSupervisionCommands(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 33, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q1", Method: api.MethodAllSkillsMatching}, AHTSec: 300})
	e.RegisterAgent(api.Agent{ID: "a-1", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}})
	ix := e.Enqueue(EnqueueRequest{ID: "ix-sup", Channel: api.ChannelVoice, VQID: "Q1"})

	// Monitor is silent (not visible to agent).
	e.Apply(api.Command{
		Type:          api.CmdSupervisionStart,
		InteractionID: ix.ID,
		Args:          map[string]any{"mode": "monitor", "supervisor_id": "sup-1"},
	})
	sess, ok := e.Supervision(ix.ID)
	if !ok || sess.Mode != SupervisionMonitor || sess.VisibleToAgent {
		t.Fatalf("unexpected monitor session: %+v (ok=%v)", sess, ok)
	}

	// Coach is visible to agent.
	e.Apply(api.Command{
		Type:          api.CmdSupervisionStart,
		InteractionID: ix.ID,
		Args:          map[string]any{"mode": "coach", "supervisor_id": "sup-1"},
	})
	sess, ok = e.Supervision(ix.ID)
	if !ok || sess.Mode != SupervisionCoach || !sess.VisibleToAgent {
		t.Fatalf("unexpected coach session: %+v (ok=%v)", sess, ok)
	}

	// Barge is visible to agent.
	e.Apply(api.Command{
		Type:          api.CmdSupervisionStart,
		InteractionID: ix.ID,
		Args:          map[string]any{"mode": "barge", "supervisor_id": "sup-1"},
	})
	sess, ok = e.Supervision(ix.ID)
	if !ok || sess.Mode != SupervisionBarge || !sess.VisibleToAgent {
		t.Fatalf("unexpected barge session: %+v (ok=%v)", sess, ok)
	}

	// Stop clears session.
	e.Apply(api.Command{
		Type:          api.CmdSupervisionStop,
		InteractionID: ix.ID,
	})
	if _, ok := e.Supervision(ix.ID); ok {
		t.Fatal("expected supervision session to be stopped")
	}
}

func TestPredictiveAndPreferredRouting(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 99, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q_PRED", Method: api.MethodPredictive}, AHTSec: 120})
	e.RegisterAgent(api.Agent{ID: "a-low", Presence: api.PresenceOnQueue, Queues: []string{"Q_PRED"}, LastACDEnd: t0.Add(-100 * time.Second)})
	e.RegisterAgent(api.Agent{ID: "a-high", Presence: api.PresenceOnQueue, Queues: []string{"Q_PRED"}, LastACDEnd: t0.Add(-100 * time.Second)})
	e.SetAgentMetrics("a-low", AgentMetrics{FCR: 0.4, AHTNorm: 0.8, CSAT: 0.5})
	e.SetAgentMetrics("a-high", AgentMetrics{FCR: 0.95, AHTNorm: 0.2, CSAT: 0.96})

	ix := e.Enqueue(EnqueueRequest{ID: "ix-pred", Channel: api.ChannelVoice, VQID: "Q_PRED"})
	if ix.AgentID != "a-high" {
		t.Fatalf("expected predictive winner a-high, got %s", ix.AgentID)
	}
	if len(ix.Trace) == 0 || !strings.Contains(ix.Trace[len(ix.Trace)-1].Reason, "simulated") {
		t.Fatalf("expected predictive reason labeled simulated, got %+v", ix.Trace)
	}

	// Preferred agent hit + fallback.
	e.RegisterQueue(QueueSpec{
		QueueConfig:      api.QueueConfig{ID: "Q_PREF", Method: api.MethodPreferredAgent},
		FallbackMethod:   api.MethodBestAvailable,
		PreferredWindow:  24 * time.Hour,
		PreferredWaitSec: 15,
		AHTSec:           120,
	})
	e.RegisterAgent(api.Agent{ID: "p-1", Presence: api.PresenceOnQueue, Queues: []string{"Q_PREF"}, Skills: map[string]int{"de": 3}})
	e.RegisterAgent(api.Agent{ID: "p-2", Presence: api.PresenceOnQueue, Queues: []string{"Q_PREF"}, Skills: map[string]int{"de": 5}})
	e.SetPreferredAgent("C-PREF", "p-1", t0.Add(-2*time.Hour))

	hit := e.Enqueue(EnqueueRequest{ID: "ix-pref-hit", Channel: api.ChannelVoice, CustomerID: "C-PREF", VQID: "Q_PREF"})
	if hit.AgentID != "p-1" {
		t.Fatalf("expected preferred agent p-1, got %s", hit.AgentID)
	}

	// Second call for same customer while p-1 is busy should wait then fall back to p-2.
	fb := e.Enqueue(EnqueueRequest{ID: "ix-pref-fb", Channel: api.ChannelVoice, CustomerID: "C-PREF", VQID: "Q_PREF"})
	if fb.State != api.StateQueued {
		t.Fatalf("expected queued waiting for preferred agent, got %s", fb.State)
	}
	e.AdvanceBy(16 * time.Second)
	fbAfter, _ := e.Interaction("ix-pref-fb")
	if fbAfter.AgentID != "p-2" || fbAfter.State != api.StateConnected {
		t.Fatalf("expected fallback to p-2, got state=%s agent=%s", fbAfter.State, fbAfter.AgentID)
	}
}

func TestSupervisorMiscCommands(t *testing.T) {
	t0 := baseTime()
	e := New(Options{Seed: 55, StartTime: t0})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q1", Method: api.MethodBestAvailable}, AHTSec: 300})
	e.RegisterQueue(QueueSpec{QueueConfig: api.QueueConfig{ID: "Q2", Method: api.MethodBestAvailable}, AHTSec: 300})
	e.RegisterAgent(api.Agent{ID: "a-1", Presence: api.PresenceOnQueue, Queues: []string{"Q1"}, Skills: map[string]int{"fiber": 1}})
	e.RegisterAgent(api.Agent{ID: "a-2", Presence: api.PresenceOnQueue, Queues: []string{"Q2"}, Skills: map[string]int{"fiber": 4}})

	e.Apply(api.Command{
		Type:     api.CmdAgentSetProficiency,
		AgentIDs: []string{"a-1"},
		Args:     map[string]any{"skill": "fiber", "level": 5},
	})
	a1, _ := e.Agent("a-1")
	if a1.Skills["fiber"] != 5 {
		t.Fatalf("expected fiber skill 5, got %d", a1.Skills["fiber"])
	}

	e.Apply(api.Command{
		Type: api.CmdQueueSetEmergency,
		Args: map[string]any{"vq_id": "Q1", "active": true},
	})
	if !e.QueueEmergency("Q1") {
		t.Fatal("expected emergency active on Q1")
	}

	ix := e.Enqueue(EnqueueRequest{ID: "ix-misc", Channel: api.ChannelVoice, VQID: "Q1", BasePriority: 1})
	e.Apply(api.Command{
		Type:          api.CmdInteractionSetPrio,
		InteractionID: ix.ID,
		Args:          map[string]any{"priority": 9},
	})
	ix, _ = e.Interaction(ix.ID)
	if ix.BasePriority != 9 {
		t.Fatalf("expected priority 9, got %d", ix.BasePriority)
	}

	e.Apply(api.Command{
		Type:          api.CmdInteractionTransfer,
		InteractionID: ix.ID,
		Args:          map[string]any{"vq_id": "Q2"},
	})
	ix, _ = e.Interaction(ix.ID)
	if ix.VQID != "Q2" || ix.AgentID != "a-2" {
		t.Fatalf("expected transferred to Q2/a-2, got vq=%s agent=%s", ix.VQID, ix.AgentID)
	}

	e.Apply(api.Command{
		Type:          api.CmdInteractionEnd,
		InteractionID: ix.ID,
	})
	ix, _ = e.Interaction(ix.ID)
	if ix.State != api.StateEnded {
		t.Fatalf("expected ended state, got %s", ix.State)
	}
}
