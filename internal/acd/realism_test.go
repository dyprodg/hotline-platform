package acd

import (
	"context"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/opsbus"
)

// realEngine builds an engine with the Swiss realism defaults, one fiber
// queue and the given agents placed at sites.
func realEngine(t *testing.T, cfg RealismConfig, agents map[string]string) (*Engine, *opsbus.Subscription) {
	t.Helper()
	t0 := baseTime()
	bus := opsbus.New(opsbus.WithClock(func() time.Time { return t0 }), opsbus.WithSubscriberBuffer(4096))
	sub, _ := bus.Subscribe(context.Background(), 0, nil)
	t.Cleanup(sub.Close)
	e := New(Options{Seed: 7, StartTime: t0, Bus: bus, DefaultACWSec: 30, DefaultAHTSec: 120, Realism: &cfg})
	e.RegisterQueue(QueueSpec{
		QueueConfig: api.QueueConfig{ID: "VQ_FIBER_TECH_DE", Method: api.MethodRingRouting, SLTargetSec: 20, ACWSec: 30},
		AHTSec:      120,
	})
	for id, site := range agents {
		e.RegisterAgent(api.Agent{ID: id, Name: id, Presence: api.PresenceOnQueue, Queues: []string{"VQ_FIBER_TECH_DE"},
			Skills: map[string]int{"fiber": 4, "de": 5}})
		e.SetAgentSite(id, site)
	}
	return e, sub
}

func drain(sub *opsbus.Subscription) []api.OpsEvent {
	var out []api.OpsEvent
	for {
		select {
		case b, ok := <-sub.Events():
			if !ok {
				return out
			}
			out = append(out, b.Events...)
		default:
			return out
		}
	}
}

func TestAbandonEmitsEventWithSIP487(t *testing.T) {
	e, sub := realEngine(t, DefaultRealism(), nil) // nobody to answer
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0001", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	patience, err := strconv.Atoi(ix.Attributes["patience_sec"])
	if err != nil || patience <= 0 {
		t.Fatalf("patience not drawn: %v", ix.Attributes)
	}
	e.AdvanceBy(time.Duration(patience+1) * time.Second)

	got, _ := e.Interaction(ix.ID)
	if got.State != api.StateAbandoned {
		t.Fatalf("state = %s, want abandoned", got.State)
	}
	if got.Attributes["sip.final"] != "487" || got.Attributes["sip.q850"] != "16" || got.Attributes["sip.released_by"] != "caller" {
		t.Fatalf("abandon signalling wrong: %v", got.Attributes)
	}
	var seen bool
	for _, ev := range drain(sub) {
		if ev.Kind == api.EventInteractionAbandoned && ev.ID == ix.ID {
			seen = ev.WaitedMs >= int64(patience)*1000
		}
	}
	if !seen {
		t.Fatal("no interaction.abandoned event with the waited time")
	}
	k := e.QueueKPIs()
	if len(k) != 1 || k[0].Abandoned != 1 || k[0].AbandonRatePct != 100 {
		t.Fatalf("kpis = %+v", k)
	}
}

func TestAbandonCancelledOnAssign(t *testing.T) {
	e, _ := realEngine(t, DefaultRealism(), map[string]string{"a-1": "site_zh"})
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0002", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	e.AdvanceBy(30 * time.Minute)
	got, ok := e.Interaction(ix.ID)
	if !ok || got.State != api.StateEnded {
		t.Fatalf("state = %v, want ended", got.State)
	}
	if got.Attributes["sip.final"] != "200" {
		t.Fatalf("answered call must end with 200: %v", got.Attributes)
	}
	if k := e.QueueKPIs(); k[0].Abandoned != 0 || k[0].Answered != 1 {
		t.Fatalf("kpis = %+v", k)
	}
}

func TestAbandonRateRisesWithWait(t *testing.T) {
	m := DefaultRealism().Patience
	r := rand.New(rand.NewPCG(1, 2))
	gone := func(after time.Duration) int {
		n := 0
		for i := 0; i < 2000; i++ {
			if m.Draw(r, "consumer", api.ChannelVoice) <= after {
				n++
			}
		}
		return n
	}
	a, b, c := gone(30*time.Second), gone(90*time.Second), gone(240*time.Second)
	if a >= b || b >= c {
		t.Fatalf("abandonment must rise with wait: 30s=%d 90s=%d 240s=%d", a, b, c)
	}
	if b < 800 || b > 1200 {
		t.Fatalf("median patience should be ~90 s, %d of 2000 gone by then", b)
	}
	if m.Draw(r, "consumer", api.ChannelMail) != 0 {
		t.Fatal("mail never abandons")
	}
}

func TestWrapUpRecordedOnCallEnd(t *testing.T) {
	e, sub := realEngine(t, DefaultRealism(), map[string]string{"a-1": "site_zh"})
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0003", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	e.AdvanceBy(30 * time.Minute)
	got, _ := e.Interaction(ix.ID)
	code := got.Attributes["wrapup.code"]
	if !strings.HasPrefix(code, "WU_") {
		t.Fatalf("no wrap-up code: %v", got.Attributes)
	}
	if got.Attributes["wrapup.acw_sec"] != "30" {
		t.Fatalf("acw duration = %q, want 30", got.Attributes["wrapup.acw_sec"])
	}
	if talk, _ := strconv.Atoi(got.Attributes["talk_sec"]); talk <= 0 {
		t.Fatalf("talk_sec missing: %v", got.Attributes)
	}
	var wrap *api.OpsEvent
	for _, ev := range drain(sub) {
		if ev.Kind == api.EventCallWrapup {
			ev := ev
			wrap = &ev
		}
	}
	if wrap == nil || wrap.Data["code"] != code || wrap.Data["acw_sec"] != 30 {
		t.Fatalf("call.wrapup event = %+v", wrap)
	}
}

func TestSIPLegCausesConsistent(t *testing.T) {
	cases := []struct {
		sip, cause int
		ok         bool
	}{
		{487, 16, true}, {486, 17, true}, {480, 18, true}, {480, 19, true},
		{503, 34, true}, {503, 38, true}, {503, 41, true}, {200, 16, true},
		{487, 17, false}, {200, 38, false}, {503, 16, false},
	}
	for _, c := range cases {
		if got := ConsistentSIPCause(c.sip, c.cause); got != c.ok {
			t.Errorf("SIP %d / Q.850 %d: got %v, want %v", c.sip, c.cause, got, c.ok)
		}
	}
	e, _ := realEngine(t, DefaultRealism(), map[string]string{"a-1": "site_zh"})
	for i := 0; i < 20; i++ {
		e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-1", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	}
	e.AdvanceBy(2 * time.Hour)
	for _, ix := range e.Snapshot().Interactions {
		if ix.Channel != api.ChannelVoice || (ix.State != api.StateEnded && ix.State != api.StateAbandoned) {
			continue
		}
		sip, _ := strconv.Atoi(ix.Attributes["sip.final"])
		cause, _ := strconv.Atoi(ix.Attributes["sip.q850"])
		if !ConsistentSIPCause(sip, cause) {
			t.Errorf("%s: SIP %d with Q.850 %d", ix.ID, sip, cause)
		}
		if ix.Attributes["sip.transport"] != "TLS" || !strings.HasPrefix(ix.Attributes["sip.ani"], "+41 ") {
			t.Errorf("%s: not an All-IP leg: %v", ix.ID, ix.Attributes)
		}
		for k := range ix.Attributes {
			if strings.Contains(strings.ToLower(k), "isdn") {
				t.Errorf("ISDN is retired in Switzerland, found %s", k)
			}
		}
	}
}

func TestRomanshSpillsToGerman(t *testing.T) {
	e, _ := realEngine(t, DefaultRealism(), map[string]string{"a-1": "site_zh"})
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0004", Language: "rm", VQID: "VQ_FIBER_TECH_DE"})
	if ix.Attributes["lang.requested"] != "rm" || ix.Attributes["lang.routed"] != "de" {
		t.Fatalf("spillover metadata: %v", ix.Attributes)
	}
	if !strings.Contains(ix.Trace[0].Reason, "spillover DE") {
		t.Fatalf("trace must explain the spillover: %+v", ix.Trace)
	}
}

func TestFrenchSpillsFromGenevaToBiel(t *testing.T) {
	e, _ := realEngine(t, DefaultRealism(), map[string]string{"a-be": "site_be"})
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0005", Language: "fr", VQID: "VQ_FIBER_TECH_DE"})
	got, _ := e.Interaction(ix.ID)
	if got.Attributes["site"] != "site_be" || got.Attributes["spill.applied"] != "true" {
		t.Fatalf("fr caller answered in Bern must be a spillover: %v", got.Attributes)
	}
	if !strings.Contains(got.Trace[len(got.Trace)-1].Reason, "Biel/Bienne") {
		t.Fatalf("trace: %+v", got.Trace)
	}
}

func TestSiteDownDropsCallsAndSpills(t *testing.T) {
	cfg := DefaultRealism()
	cfg.RepeatProb = 1
	e, sub := realEngine(t, cfg, map[string]string{"a-ge": "site_ge", "a-zh": "site_zh"})
	first := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-1", Language: "fr", VQID: "VQ_FIBER_TECH_DE"})
	second := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-2", Language: "fr", VQID: "VQ_FIBER_TECH_DE"})
	var atGE string
	for _, id := range []string{first.ID, second.ID} {
		if ix, _ := e.Interaction(id); ix.Attributes["site"] == "site_ge" {
			atGE = id
		}
	}
	if atGE == "" {
		t.Fatal("no call landed in Geneva")
	}
	if err := e.SetSiteUp("site_ge", false); err != nil {
		t.Fatal(err)
	}
	dropped, _ := e.Interaction(atGE)
	if dropped.State != api.StateEnded || dropped.Attributes["sip.final"] != "503" || dropped.Attributes["sip.q850"] != "38" {
		t.Fatalf("dropped call: %s %v", dropped.State, dropped.Attributes)
	}
	if a, _ := e.Agent("a-ge"); a.Presence != api.PresenceOffline {
		t.Fatalf("agent at the dead site is %s", a.Presence)
	}
	e.AdvanceBy(25 * time.Minute)
	var repeat bool
	for _, ix := range e.Snapshot().Interactions {
		if ix.Attributes["repeat_of"] == atGE {
			repeat = ix.Attributes["site"] != "site_ge"
		}
	}
	if !repeat {
		t.Fatal("the dropped caller should call again and land at another site")
	}
	var alert bool
	for _, ev := range drain(sub) {
		alert = alert || (ev.Kind == api.EventAlertFired && ev.ID == "site_outage_site_ge")
	}
	if !alert {
		t.Fatal("site outage must raise an alert")
	}
	if err := e.SetSiteUp("site_ge", true); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.Agent("a-ge"); a.Presence != api.PresenceOnQueue {
		t.Fatalf("agent should be back on queue, is %s", a.Presence)
	}
}

func TestRepeatCallerLinksOriginal(t *testing.T) {
	cfg := DefaultRealism()
	cfg.RepeatProb = 1
	e, _ := realEngine(t, cfg, nil)
	ix := e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-0009", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	e.AdvanceBy(time.Hour)
	var found bool
	for _, other := range e.Snapshot().Interactions {
		if other.Attributes["repeat_of"] == ix.ID && other.CustomerID == "C-0009" {
			found = true
		}
	}
	if !found {
		t.Fatal("no repeat call linked to the abandoned one")
	}
}

func TestTerminalInteractionsArePruned(t *testing.T) {
	cfg := DefaultRealism()
	cfg.MaxTerminal = 5
	cfg.RepeatProb = 0
	e, _ := realEngine(t, cfg, nil)
	for i := 0; i < 30; i++ {
		e.Enqueue(EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-1", Language: "de", VQID: "VQ_FIBER_TECH_DE"})
	}
	e.AdvanceBy(2 * time.Hour)
	if n := len(e.Snapshot().Interactions); n > 5 {
		t.Fatalf("kept %d terminal interactions, want <= 5", n)
	}
	if k := e.QueueKPIs(); k[0].Abandoned != 30 {
		t.Fatalf("pruning must keep the counters: %+v", k)
	}
}

func TestRealismIsDeterministic(t *testing.T) {
	run := func() []api.Interaction {
		e, _ := realEngine(t, DefaultRealism(), map[string]string{"a-1": "site_zh", "a-2": "site_be"})
		r := rand.New(rand.NewPCG(3, 4))
		var arrivals []TimedRequest
		for _, at := range PoissonTimes(r, 120, baseTime(), baseTime().Add(30*time.Minute)) {
			arrivals = append(arrivals, TimedRequest{At: at, Req: EnqueueRequest{Channel: api.ChannelVoice, CustomerID: "C-1",
				Language: []string{"de", "fr", "rm"}[r.IntN(3)], VQID: "VQ_FIBER_TECH_DE"}})
		}
		e.Admit(baseTime().Add(45*time.Minute), arrivals)
		return e.Snapshot().Interactions
	}
	a, b := run(), run()
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("len %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].State != b[i].State || a[i].Attributes["sip.call_id"] != b[i].Attributes["sip.call_id"] {
			t.Fatalf("diverged at %d: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestRealismOffKeepsStream(t *testing.T) {
	a, _ := runSeededScenario(42)
	b, _ := runSeededScenario(42)
	if len(a) != len(b) {
		t.Fatal("baseline stream changed")
	}
	for _, batch := range a {
		for _, ev := range batch.Events {
			if ev.Kind == api.EventInteractionAbandoned || ev.Kind == api.EventCallWrapup {
				t.Fatalf("realism event %s without realism", ev.Kind)
			}
		}
	}
}
