package genesys

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

func testMapper() Mapper {
	r := sim.NewRandom(99)
	return Mapper{
		OrgID:       "6c5e2a1b-0f7d-4b2e-9a51-3d8c4e7f9a10",
		Integration: "hotline-sim",
		Account:     "000000000000",
		Region:      "eu-central-2",
		DivisionID:  "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20",
		NewID:       r.UUID,
	}
}

// TestEveryEmittedEventMatchesTheContract runs a full scenario and checks
// every single event against its JSON Schema. This is the contract test
// that keeps the producer and all consumers in sync.
func TestEveryEmittedEventMatchesTheContract(t *testing.T) {
	v, err := NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	sc, err := scenario.Load(filepath.Join("..", "..", "scenarios", "outage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := testMapper()
	seen := map[string]int{}
	_, err = sim.New(sc, domain.SinkFunc(func(e domain.Event) error {
		env, err := m.Map(e)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if err := v.Validate(raw); err != nil {
			t.Fatalf("event %s violates the contract: %v\n%s", e.Kind, err, raw)
		}
		p, _ := PatternOf(env.DetailType)
		seen[p]++
		return nil
	})).Run()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range Topics() {
		if seen[p] == 0 {
			t.Errorf("scenario never produced topic %s; the contract test does not cover it", p)
		}
	}
}

func TestValidatorRejectsDrift(t *testing.T) {
	v, err := NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	m := testMapper()
	env, err := m.Map(domain.Event{
		Kind: domain.ACDEnd, Time: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC), ConversationID: "8d2f8c3e-1a2b-4c3d-8e4f-5a6b7c8d9e0f",
		ParticipantID: "8d2f8c3e-1a2b-4c3d-8e4f-5a6b7c8d9e01", SessionID: "8d2f8c3e-1a2b-4c3d-8e4f-5a6b7c8d9e02",
		Channel: domain.Voice, ANI: "tel:+41791234567", DNIS: "tel:+41585550100",
		QueueID: "q-billing", ACDOutcome: domain.OutcomeAnswered,
	})
	if err != nil {
		t.Fatal(err)
	}
	good, _ := json.Marshal(env)
	if err := v.Validate(good); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
	cases := map[string]func(Envelope){
		"unknown field":   func(e Envelope) { e.Detail.EventBody["surprise"] = 1 },
		"missing field":   func(e Envelope) { delete(e.Detail.EventBody, "queueId") },
		"bad enum":        func(e Envelope) { e.Detail.EventBody["acdOutcome"] = "MAYBE" },
		"negative length": func(e Envelope) { e.Detail.EventBody["connectedDurationMs"] = -5 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			var e Envelope
			_ = json.Unmarshal(good, &e)
			mutate(e)
			raw, _ := json.Marshal(e)
			if err := v.Validate(raw); err == nil {
				t.Fatal("drifted event was accepted")
			}
		})
	}
}

func TestPatternOf(t *testing.T) {
	p, ok := PatternOf("v2.detail.events.conversation.8d2f8c3e-1a2b-4c3d-8e4f-5a6b7c8d9e0f.acd.end")
	if !ok || p != TopicACDEnd {
		t.Fatalf("got %q, %v", p, ok)
	}
	if _, ok := PatternOf("v2.detail.events.conversation.x.unknown"); ok {
		t.Fatal("unknown topic matched")
	}
	if !strings.HasPrefix(DefName(TopicRoutingStatus), "users.") {
		t.Fatalf("def name %q", DefName(TopicRoutingStatus))
	}
}
