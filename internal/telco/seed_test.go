package telco

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestSeedIsDeterministicAndRich(t *testing.T) {
	a, _ := json.Marshal(Seed())
	b, _ := json.Marshal(Seed())
	if string(a) != string(b) {
		t.Fatal("Seed differs between calls")
	}
	s := Seed()
	if len(s.Customers) != 30 {
		t.Fatalf("%d customers", len(s.Customers))
	}
	for i, c := range s.Customers {
		if want := fmt.Sprintf("C-%d", 1001+i); c.ID != want {
			t.Errorf("customer %d is %s, want %s", i, c.ID, want)
		}
	}
	cities := map[string]bool{}
	faultsSeen := map[string]bool{}
	invoiceStatus := map[string]bool{}
	segments := map[string]bool{}
	for _, c := range s.Customers {
		cities[c.City] = true
		segments[c.Segment] = true
		if len(c.Contracts) == 0 || len(c.Invoices) != len(seedPeriods) {
			t.Errorf("%s: %d contracts, %d invoices", c.ID, len(c.Contracts), len(c.Invoices))
		}
		for _, d := range c.Devices {
			for _, f := range d.Faults {
				faultsSeen[f] = true
				if d.Status != "degraded" {
					t.Errorf("%s has fault %s but status %s", d.ID, f, d.Status)
				}
			}
		}
		for _, inv := range c.Invoices {
			invoiceStatus[inv.Status] = true
		}
	}
	for _, city := range []string{"Zürich", "Bern", "Basel", "Zug", "Genève", "Luzern", "Chur", "Lausanne", "Bellinzona", "Brig"} {
		if !cities[city] {
			t.Errorf("no customer in %s", city)
		}
	}
	for _, f := range []string{FaultOpticalLowRX, FaultWiFiChannelCongestion, FaultTVBoxStreamStall, FaultSIMRoamingBarred, FaultProvisioningMismatch, FaultRouterMemoryLeak} {
		if !faultsSeen[f] {
			t.Errorf("fault %s is not seeded", f)
		}
	}
	for _, st := range []string{"paid", "open", "overdue", "disputed", "reminder_1", "reminder_2"} {
		if !invoiceStatus[st] {
			t.Errorf("no %s invoice", st)
		}
	}
	if !segments["business"] || !segments["private"] {
		t.Error("both segments expected")
	}
	if s.pending() != 3 || s.Counters[counterCase] != 3 || s.Counters[counterChange] != 122 {
		t.Errorf("pending %d counters %v", s.pending(), s.Counters)
	}
}

// The live ids are the fixtures' ids, so the front end can develop against
// either.
func TestSeedMatchesTheFixtures(t *testing.T) {
	s := Seed()
	var customers api.Page[api.Customer]
	readFixture(t, "customers.json", &customers)
	for _, f := range customers.Items {
		c := s.customer(f.ID)
		if c == nil || c.Name != f.Name || c.City != f.City || c.Phone != f.Phone || c.IBAN != f.IBAN || c.Email != f.Email {
			t.Errorf("fixture customer %s: seed has %+v", f.ID, c)
		}
	}
	luca := s.customer("C-1007")
	if luca.Contracts[0].ID != "K-2001" || luca.Devices[0].ID != "D-3001" || luca.Devices[0].Kind != "router" ||
		luca.Devices[1].ID != "D-3002" || luca.Devices[1].Kind != "tv_box" {
		t.Errorf("C-1007 ids: %+v %+v", luca.Contracts[0].Contract, luca.Devices)
	}
	var agents api.Page[api.AgentProfile]
	readFixture(t, "agents.json", &agents)
	got := make([]api.AgentProfile, 0, len(s.Agents))
	for _, a := range s.Agents {
		got = append(got, *a)
	}
	if !reflect.DeepEqual(got, agents.Items) {
		t.Errorf("agents differ from the fixture:\n got %+v\nwant %+v", got, agents.Items)
	}
}

func readFixture(t *testing.T, name string, v any) {
	t.Helper()
	b, err := api.Fixtures.ReadFile("fixtures/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// Synthetic data only: no valid IBAN, no real phone number, no real domain.
func TestSeedIsSynthetic(t *testing.T) {
	b, _ := json.Marshal(Seed())
	for _, m := range regexp.MustCompile(`CH\d\d`).FindAll(b, -1) {
		if string(m) != "CH00" {
			t.Errorf("IBAN check digits %s", m)
		}
	}
	for _, m := range regexp.MustCompile(`\+41[ 0-9]*`).FindAll(b, -1) {
		if !regexp.MustCompile(`^\+41 00 000 00 \d\d$`).Match(m) {
			t.Errorf("phone %q", m)
		}
	}
	for _, m := range regexp.MustCompile(`@([a-z.-]+)`).FindAllSubmatch(b, -1) {
		if d := string(m[1]); d != "example.com" && !strings.HasSuffix(d, ".example.com") {
			t.Errorf("e-mail domain %q", d)
		}
	}
	for _, c := range Seed().Customers {
		if !slices.Contains([]string{"de", "fr", "it", "en"}, c.Language) {
			t.Errorf("%s language %s", c.ID, c.Language)
		}
	}
}
