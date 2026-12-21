package sim

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/scenario"
)

func load(t *testing.T, name string) *scenario.Scenario {
	t.Helper()
	sc, err := scenario.Load(filepath.Join("..", "..", "scenarios", name))
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func run(t *testing.T, sc *scenario.Scenario) ([]domain.Event, Summary) {
	t.Helper()
	var events []domain.Event
	sum, err := New(sc, domain.SinkFunc(func(e domain.Event) error {
		events = append(events, e)
		return nil
	})).Run()
	if err != nil {
		t.Fatal(err)
	}
	return events, sum
}

func TestSameSeedGivesIdenticalEvents(t *testing.T) {
	sc := load(t, "outage.yaml")
	hash := func() string {
		h := sha256.New()
		events, _ := run(t, sc)
		for _, e := range events {
			_, _ = fmt.Fprintf(h, "%+v\n", e)
		}
		return fmt.Sprintf("%x", h.Sum(nil))
	}
	if a, b := hash(), hash(); a != b {
		t.Fatalf("two runs with the same seed differ: %s vs %s", a, b)
	}
}

func TestEventsAreInTimeOrder(t *testing.T) {
	events, _ := run(t, load(t, "outage.yaml"))
	for i := 1; i < len(events); i++ {
		if events[i].Time.Before(events[i-1].Time) {
			t.Fatalf("event %d (%s) at %v is before event %d at %v", i, events[i].Kind, events[i].Time, i-1, events[i-1].Time)
		}
	}
}

// TestConversationLifecycle checks that every conversation is well formed:
// it starts once, ends once, every queue visit ends, every agent leg ends
// and gets after-call work, and attributes follow the customer end.
func TestConversationLifecycle(t *testing.T) {
	events, sum := run(t, load(t, "normal-week.yaml"))
	type conv struct {
		start, end, attrs int
		openACD           int
		openUser          map[string]bool
		userEnds, acws    int
	}
	convs := map[string]*conv{}
	get := func(id string) *conv {
		c, ok := convs[id]
		if !ok {
			c = &conv{openUser: map[string]bool{}}
			convs[id] = c
		}
		return c
	}
	for _, e := range events {
		if e.ConversationID == "" {
			continue
		}
		c := get(e.ConversationID)
		switch e.Kind {
		case domain.CustomerStart:
			c.start++
		case domain.CustomerEnd:
			c.end++
		case domain.Attributes:
			if c.end == 0 {
				t.Fatalf("attributes before customer end in %s", e.ConversationID)
			}
			c.attrs++
		case domain.ACDStart:
			if c.openACD != 0 {
				t.Fatalf("conversation %s is in two queues at once", e.ConversationID)
			}
			c.openACD++
		case domain.ACDEnd:
			c.openACD--
		case domain.UserStart:
			c.openUser[e.ParticipantID] = true
		case domain.UserEnd:
			delete(c.openUser, e.ParticipantID)
			c.userEnds++
		case domain.AfterCallWork:
			c.acws++
		}
	}
	if len(convs) != sum.Contacts {
		t.Fatalf("saw %d conversations, summary says %d", len(convs), sum.Contacts)
	}
	for id, c := range convs {
		if c.start != 1 || c.end != 1 || c.attrs != 1 {
			t.Fatalf("conversation %s: start=%d end=%d attributes=%d, want 1 each", id, c.start, c.end, c.attrs)
		}
		if c.openACD != 0 || len(c.openUser) != 0 {
			t.Fatalf("conversation %s has open queue or agent legs", id)
		}
		if c.userEnds != c.acws {
			t.Fatalf("conversation %s: %d agent legs but %d wrap-ups", id, c.userEnds, c.acws)
		}
	}
}

// TestAgentNeverHandlesTwoContacts replays routing states per agent.
func TestAgentNeverHandlesTwoContacts(t *testing.T) {
	events, _ := run(t, load(t, "normal-week.yaml"))
	active := map[string]string{} // agent -> conversation
	for _, e := range events {
		switch e.Kind {
		case domain.UserStart:
			if other, busy := active[e.UserID]; busy {
				t.Fatalf("agent %s got %s while still on %s", e.UserID, e.ConversationID, other)
			}
			active[e.UserID] = e.ConversationID
		case domain.AfterCallWork:
			delete(active, e.UserID)
		}
	}
}

func TestOutageRaisesOutageVolume(t *testing.T) {
	sc := load(t, "outage.yaml")
	events, _ := run(t, sc)
	from := sc.IncidentStart(0)
	to := from.Add(sc.Incidents[0].Duration.D())
	inside, before := 0, 0
	for _, e := range events {
		if e.Kind != domain.Attributes || e.Attributes["intent"] != "outage" {
			continue
		}
		// Attributes are written when the contact ends; outage calls are short,
		// so the end time is a good proxy for the arrival time.
		switch {
		case !e.Time.Before(from) && e.Time.Before(to):
			inside++
		case !e.Time.Before(from.Add(-2*time.Hour)) && e.Time.Before(from):
			before++
		}
	}
	if inside < 3*before {
		t.Fatalf("outage window has %d outage contacts vs %d in the two hours before; want a clear spike", inside, before)
	}
}

func TestAbsentAgentsShrinkRoster(t *testing.T) {
	normal := New(load(t, "normal-week.yaml"), domain.SinkFunc(func(domain.Event) error { return nil }))
	short := New(load(t, "understaffed.yaml"), domain.SinkFunc(func(domain.Event) error { return nil }))
	if got, want := len(short.Roster()), len(normal.Roster())-3; got != want {
		t.Fatalf("understaffed roster has %d agents, want %d", got, want)
	}
}

func TestSinkErrorStopsRun(t *testing.T) {
	n := 0
	_, err := New(load(t, "outage.yaml"), domain.SinkFunc(func(domain.Event) error {
		n++
		if n == 10 {
			return fmt.Errorf("broken pipe")
		}
		return nil
	})).Run()
	if err == nil || n != 10 {
		t.Fatalf("want the run to stop at the first sink error, got err=%v after %d events", err, n)
	}
}
