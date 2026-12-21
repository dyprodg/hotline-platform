package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAllShippedScenariosLoad(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "scenarios", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no scenarios found: %v", err)
	}
	for _, f := range files {
		if _, err := Load(f); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
}

func TestExtendsOverridesAndMerges(t *testing.T) {
	sc, err := Load(filepath.Join("..", "..", "scenarios", "outage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Name != "outage-monday" || sc.Duration.D().Hours() != 24 {
		t.Fatalf("override not applied: %s %v", sc.Name, sc.Duration.D())
	}
	if len(sc.Teams) == 0 || len(sc.Intents) == 0 {
		t.Fatal("base scenario not inherited")
	}
	if len(sc.Incidents) != 1 || sc.IncidentStart(0).Hour() != 10 {
		t.Fatalf("incident not parsed: %+v", sc.Incidents)
	}
}

func TestValidationReportsEveryProblem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	bad := `
name: bad
org_id: x
timezone: Mars/Olympus
start: "yesterday"
duration: 1h
hours: {funday: {open: "09:00", close: "08:00"}}
demand: {daily_volume: 0, channel_mix: {fax: 1}}
customers: {population: 0, languages: {de: 0.5}}
ivr: {flow_id: "", duration: 0s}
intents: [{id: a, share: 0.5, queue: nowhere, talk_time: 1m}]
queues: []
teams: []
`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("invalid scenario accepted")
	}
	for _, want := range []string{"timezone", "start", "funday", "daily_volume", "fax", "population", "languages", "ivr", "nowhere", "shares sum", "wrap-up"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func TestUnknownFieldsAreRejected(t *testing.T) {
	dir := t.TempDir()
	base, _ := os.ReadFile(filepath.Join("..", "..", "scenarios", "normal-week.yaml"))
	path := filepath.Join(dir, "typo.yaml")
	if err := os.WriteFile(path, append(base, []byte("\nabsent_agnets: 3\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "absent_agnets") {
		t.Fatalf("typo in field name not caught: %v", err)
	}
}

func TestShiftSizesAddUp(t *testing.T) {
	team := Team{Shifts: []Shift{{Share: 0.45}, {Share: 0.25}, {}, {}}}
	for n := 1; n < 40; n++ {
		sum := 0
		for _, s := range team.ShiftSizes(n) {
			sum += s
		}
		if sum != n {
			t.Fatalf("sizes for %d agents add up to %d", n, sum)
		}
	}
}

func TestShiftToKeepsIncidentOffset(t *testing.T) {
	sc, err := Load("../../scenarios/outage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	offset := sc.IncidentStart(0).Sub(sc.StartTime())
	to := time.Date(2027, 3, 1, 0, 0, 0, 0, sc.Location())
	sc.ShiftTo(to)
	if !sc.StartTime().Equal(to) {
		t.Fatalf("start = %v, want %v", sc.StartTime(), to)
	}
	if got := sc.IncidentStart(0).Sub(sc.StartTime()); got != offset {
		t.Fatalf("incident offset = %v, want %v", got, offset)
	}
	if sc.Start != "2027-03-01T00:00" {
		t.Fatalf("Start = %q", sc.Start)
	}
}

func TestWeekStart(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Zurich")
	cases := map[string]string{
		"2026-12-21T09:30": "2026-12-21T00:00", // Monday
		"2026-12-27T23:59": "2026-12-21T00:00", // Sunday
		"2026-12-28T00:00": "2026-12-28T00:00",
	}
	for in, want := range cases {
		ti, _ := time.ParseInLocation("2006-01-02T15:04", in, loc)
		if got := WeekStart(ti, loc).Format("2006-01-02T15:04"); got != want {
			t.Errorf("WeekStart(%s) = %s, want %s", in, got, want)
		}
	}
}
