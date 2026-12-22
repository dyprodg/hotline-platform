package routingcfg

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	seed := HelvetiaTelSeed()
	if len(seed.Queues) != 8 {
		t.Fatalf("expected 8 seed queues, got %d", len(seed.Queues))
	}
	if len(seed.Skills) != 14 {
		t.Fatalf("expected 14 seed skills, got %d", len(seed.Skills))
	}
	if len(seed.ScheduleGroups) != 4 {
		t.Fatalf("expected 4 seed schedule groups, got %d", len(seed.ScheduleGroups))
	}
	if len(seed.EmergencyGroups) != 2 {
		t.Fatalf("expected 2 seed emergency groups, got %d", len(seed.EmergencyGroups))
	}
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	s, err := NewStore(seed, fixedClock(now))
	if err != nil {
		t.Fatalf("NewStore(HelvetiaTelSeed()) failed: %v", err)
	}
	return s
}

func TestPublishIsAtomic(t *testing.T) {
	s := newTestStore(t)

	initial := s.Active()
	if initial.Version != 1 {
		t.Fatalf("expected initial version 1, got %d", initial.Version)
	}

	// Verify draft mutations do not leak into the published snapshot.
	draft := s.Draft()
	draft.Queues[0].SLTargetPct = 92
	draft.Queues[0].ACWSec = 30
	s.SetDraft(draft)

	qBefore, ok := s.Queue("VQ_FIBER_TECH_DE")
	if !ok {
		t.Fatal("expected VQ_FIBER_TECH_DE to exist")
	}
	if qBefore.SLTargetPct != 80 {
		t.Fatalf("draft leaked into active config: got SLTargetPct=%.1f, want 80", qBefore.SLTargetPct)
	}

	// Concurrent readers while publishing must never observe torn state.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	readerErrs := make(chan string, 16)

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					q, ok := s.Queue("VQ_FIBER_TECH_DE")
					if !ok {
						readerErrs <- "missing VQ_FIBER_TECH_DE"
						return
					}
					// Either old pair (80, 45) or new pair (92, 30) — never mixed.
					if !((q.SLTargetPct == 80 && q.ACWSec == 45) || (q.SLTargetPct == 92 && q.ACWSec == 30)) {
						readerErrs <- "observed torn state during atomic publish"
						return
					}
				}
			}
		}()
	}

	published, err := s.Publish("supervisor-1", "tighten fiber SLA and ACW")
	close(stop)
	wg.Wait()
	close(readerErrs)

	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	for msg := range readerErrs {
		t.Fatal(msg)
	}
	if published.Version != 2 {
		t.Fatalf("expected version 2, got %d", published.Version)
	}
	if published.SHA256 == "" || published.SHA256 == initial.SHA256 {
		t.Fatalf("expected new SHA-256 hash on publish")
	}

	// Failed publish leaves active snapshot untouched.
	bad := s.Draft()
	bad.Queues[0].SLTargetPct = 99
	bad.Queues[0].OverflowVQ = "VQ_DOES_NOT_EXIST"
	s.SetDraft(bad)

	if _, err := s.Publish("supervisor-1", "broken config"); err == nil {
		t.Fatal("expected publish to reject invalid draft")
	}
	qAfterFail, _ := s.Queue("VQ_FIBER_TECH_DE")
	if qAfterFail.SLTargetPct != 92 || qAfterFail.ACWSec != 30 {
		t.Fatalf("failed publish mutated active config: %+v", qAfterFail)
	}
	if s.Active().Version != 2 {
		t.Fatalf("failed publish incremented version to %d", s.Active().Version)
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(cfg *Config)
	}{
		{
			name: "unknown skill reference on queue",
			mutate: func(cfg *Config) {
				cfg.Queues[0].RequiredSkills = append(cfg.Queues[0].RequiredSkills, "quantum_routing")
			},
		},
		{
			name: "unknown language reference on queue",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Languages = append(cfg.Queues[0].Languages, "rm")
			},
		},
		{
			name: "unknown wrap-up code reference on queue",
			mutate: func(cfg *Config) {
				cfg.Queues[0].WrapUpCodes = append(cfg.Queues[0].WrapUpCodes, "WU_UNKNOWN")
			},
		},
		{
			name: "unknown overflow queue",
			mutate: func(cfg *Config) {
				cfg.Queues[0].OverflowVQ = "VQ_MISSING"
			},
		},
		{
			name: "self overflow queue",
			mutate: func(cfg *Config) {
				cfg.Queues[0].OverflowVQ = cfg.Queues[0].ID
			},
		},
		{
			name: "unknown schedule group",
			mutate: func(cfg *Config) {
				cfg.Queues[0].ScheduleGroup = "sg_missing"
			},
		},
		{
			name: "unknown emergency group",
			mutate: func(cfg *Config) {
				cfg.Queues[0].EmergencyGroup = "eg_missing"
			},
		},
		{
			name: "non-increasing ring threshold",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Rings[1].WaitThresholdSec = 0
			},
		},
		{
			name: "ring 1 non-zero threshold",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Rings[0].WaitThresholdSec = 10
			},
		},
		{
			name: "ring proficiency out of range",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Rings[0].MinProficiency = 6
			},
		},
		{
			name: "ring_routing with no rings",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Rings = nil
			},
		},
		{
			name: "overlapping schedule windows",
			mutate: func(cfg *Config) {
				cfg.ScheduleGroups[0].BusinessHours = append(cfg.ScheduleGroups[0].BusinessHours, BusinessHoursWindow{
					Weekday: time.Monday,
					Start:   "12:00",
					End:     "15:00",
				})
			},
		},
		{
			name: "invalid Swiss canton",
			mutate: func(cfg *Config) {
				cfg.ScheduleGroups[0].Cantons = []string{"ZZ"}
			},
		},
		{
			name: "negative SLA target seconds",
			mutate: func(cfg *Config) {
				cfg.Queues[0].SLTargetSec = -5
			},
		},
		{
			name: "SLA percentage above 100",
			mutate: func(cfg *Config) {
				cfg.Queues[0].SLTargetPct = 105
			},
		},
		{
			name: "negative ACW timeout",
			mutate: func(cfg *Config) {
				cfg.Queues[0].ACWSec = -1
			},
		},
		{
			name: "negative priority aging",
			mutate: func(cfg *Config) {
				cfg.Queues[0].Aging.Step = -2
			},
		},
		{
			name: "zero voice capacity",
			mutate: func(cfg *Config) {
				cfg.Capacity.Voice.MaxConcurrent = 0
			},
		},
		{
			name: "interruptible_by when not interruptible",
			mutate: func(cfg *Config) {
				cfg.Capacity.Voice.Interruptible = false
				cfg.Capacity.Voice.InterruptibleBy = []string{"chat"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := HelvetiaTelSeed()
			tc.mutate(&cfg)
			err := Validate(cfg)
			if err == nil {
				t.Fatalf("expected validation error for %q, got nil", tc.name)
			}
			var verrs ValidationErrors
			if !errors.As(err, &verrs) || len(verrs) == 0 {
				t.Fatalf("expected ValidationErrors for %q, got %T: %v", tc.name, err, err)
			}
		})
	}
}

func TestEmergencyOverridesSchedule(t *testing.T) {
	s := newTestStore(t)

	// Tuesday 2026-12-22 10:00 CET (09:00 UTC) is within normal business hours for all desks.
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatalf("load Europe/Zurich: %v", err)
	}
	openTime := time.Date(2026, 12, 22, 10, 0, 0, 0, loc)

	if st := s.Status("sg_ch_de_main", openTime); !st.Open {
		t.Fatalf("expected sg_ch_de_main open before emergency, got %+v", st)
	}
	if st := s.Status("sg_ch_fr_main", openTime); !st.Open {
		t.Fatalf("expected sg_ch_fr_main open before emergency, got %+v", st)
	}

	// Activate queue-scoped fiber outage emergency — should close sg_ch_de_main only.
	if _, err := s.SetEmergency("eg_fiber_outage", true, "Zurich fiber cut", "admin-1"); err != nil {
		t.Fatalf("SetEmergency(eg_fiber_outage) failed: %v", err)
	}
	if !s.EmergencyActive("eg_fiber_outage") {
		t.Fatal("expected eg_fiber_outage active")
	}
	if st := s.Status("sg_ch_de_main", openTime); st.Open {
		t.Fatalf("expected sg_ch_de_main closed during linked emergency, got %+v", st)
	}
	if st := s.Status("sg_ch_fr_main", openTime); !st.Open {
		t.Fatalf("expected sg_ch_fr_main still open during DE fiber emergency, got %+v", st)
	}

	// Activate global emergency — must override even 24x7 business SLA schedule.
	if _, err := s.SetEmergency("eg_global_outage", true, "Platform maintenance", "admin-1"); err != nil {
		t.Fatalf("SetEmergency(eg_global_outage) failed: %v", err)
	}
	if !s.EmergencyActive("") {
		t.Fatal("expected global emergency active")
	}
	for _, groupID := range []string{"sg_ch_de_main", "sg_ch_fr_main", "sg_ch_it_main", "sg_business_24x7"} {
		st := s.Status(groupID, openTime)
		if st.Open {
			t.Fatalf("expected %s closed under global emergency, got %+v", groupID, st)
		}
	}

	// Verify banner metadata persisted on active emergency group.
	found := false
	for _, eg := range s.Active().Config.EmergencyGroups {
		if eg.ID == "eg_global_outage" {
			found = true
			if !eg.Active || eg.Reason != "Platform maintenance" || eg.Author != "admin-1" || eg.UpdatedAt.IsZero() {
				t.Fatalf("unexpected emergency metadata: %+v", eg)
			}
		}
	}
	if !found {
		t.Fatal("eg_global_outage missing from active config")
	}

	// Clearing both emergencies restores open schedules.
	if _, err := s.SetEmergency("eg_global_outage", false, "resolved", "admin-1"); err != nil {
		t.Fatalf("clear global emergency: %v", err)
	}
	if _, err := s.SetEmergency("eg_fiber_outage", false, "resolved", "admin-1"); err != nil {
		t.Fatalf("clear fiber emergency: %v", err)
	}
	if st := s.Status("sg_business_24x7", openTime); !st.Open {
		t.Fatalf("expected sg_business_24x7 open after clearing emergency, got %+v", st)
	}
}

func TestRollbackRestoresPreviousVersion(t *testing.T) {
	s := newTestStore(t)

	v1 := s.Active()
	if v1.Version != 1 {
		t.Fatalf("expected v1, got %d", v1.Version)
	}

	// Publish v2 with modified SLA and ACW.
	d2 := s.Draft()
	d2.Queues[0].SLTargetPct = 95
	d2.Queues[0].ACWSec = 15
	s.SetDraft(d2)
	v2, err := s.Publish("admin-1", "experiment")
	if err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	if v2.Version != 2 {
		t.Fatalf("expected v2, got %d", v2.Version)
	}

	// Publish v3 with another modification.
	d3 := s.Draft()
	d3.Queues[0].Name = "Fiber Expert Line"
	s.SetDraft(d3)
	v3, err := s.Publish("admin-1", "rename")
	if err != nil {
		t.Fatalf("publish v3: %v", err)
	}
	if v3.Version != 3 {
		t.Fatalf("expected v3, got %d", v3.Version)
	}

	// Roll back to v1; history appends v4 matching v1's content hash.
	v4, err := s.Rollback(1, "admin-2", "")
	if err != nil {
		t.Fatalf("rollback to v1 failed: %v", err)
	}
	if v4.Version != 4 {
		t.Fatalf("expected rollback to append v4, got %d", v4.Version)
	}
	if v4.SHA256 != v1.SHA256 {
		t.Fatalf("expected restored SHA256 %s, got %s", v1.SHA256, v4.SHA256)
	}

	q, ok := s.Queue("VQ_FIBER_TECH_DE")
	if !ok {
		t.Fatal("missing VQ_FIBER_TECH_DE after rollback")
	}
	if q.SLTargetPct != 80 || q.ACWSec != 45 || q.Name != "Fiber Technical Support (DE)" {
		t.Fatalf("rollback did not restore queue config: %+v", q)
	}

	// Unknown version returns ErrVersionNotFound.
	if _, err := s.Rollback(999, "admin-2", "bad"); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("expected ErrVersionNotFound, got %v", err)
	}
	if len(s.Versions()) != 4 {
		t.Fatalf("expected 4 immutable versions in history, got %d", len(s.Versions()))
	}
}

func TestSwissCantonalHolidayCheck(t *testing.T) {
	s := newTestStore(t)
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatalf("load Europe/Zurich: %v", err)
	}

	// 1. National holiday: Swiss National Day (2026-08-01, Saturday).
	natDay := time.Date(2026, 8, 1, 11, 0, 0, 0, loc)
	if st := s.Status("sg_ch_de_main", natDay); st.Open {
		t.Fatalf("expected sg_ch_de_main closed on Bundesfeiertag, got %+v", st)
	}

	// 2. Cantonal holiday: Labour Day (2026-05-01, Friday) — holiday in ZH and BS, NOT in GE or TI.
	mayDay := time.Date(2026, 5, 1, 10, 0, 0, 0, loc)
	if _, ok := CheckSwissHoliday(mayDay, []string{"ZH"}); !ok {
		t.Fatal("expected May 1 to be a holiday in ZH")
	}
	if _, ok := CheckSwissHoliday(mayDay, []string{"BS"}); !ok {
		t.Fatal("expected May 1 to be a holiday in BS")
	}
	if _, ok := CheckSwissHoliday(mayDay, []string{"GE"}); ok {
		t.Fatal("expected May 1 NOT to be a statutory holiday in GE")
	}
	if st := s.Status("sg_ch_de_main", mayDay); st.Open {
		t.Fatalf("expected sg_ch_de_main closed on May 1, got %+v", st)
	}
	if st := s.Status("sg_ch_fr_main", mayDay); !st.Open {
		t.Fatalf("expected sg_ch_fr_main open on May 1, got %+v", st)
	}

	// 3. Geneva-specific holiday: Restauration de la République (2026-12-31, Thursday).
	geRestauration := time.Date(2026, 12, 31, 10, 0, 0, 0, loc)
	if st := s.Status("sg_ch_fr_main", geRestauration); st.Open {
		t.Fatalf("expected sg_ch_fr_main closed on GE Restauration, got %+v", st)
	}
	if st := s.Status("sg_ch_de_main", geRestauration); !st.Open {
		t.Fatalf("expected sg_ch_de_main open on GE Restauration, got %+v", st)
	}

	// 4. Ticino-specific holiday: Epiphany (2026-01-06, Tuesday).
	tiEpiphany := time.Date(2026, 1, 6, 10, 0, 0, 0, loc)
	if st := s.Status("sg_ch_it_main", tiEpiphany); st.Open {
		t.Fatalf("expected sg_ch_it_main closed on TI Epiphany, got %+v", st)
	}
	if st := s.Status("sg_ch_de_main", tiEpiphany); !st.Open {
		t.Fatalf("expected sg_ch_de_main open on TI Epiphany, got %+v", st)
	}

	// 5. Movable feast check: Easter 2026 is 2026-04-05; Good Friday is 2026-04-03.
	goodFriday := time.Date(2026, 4, 3, 10, 0, 0, 0, loc)
	if _, ok := CheckSwissHoliday(goodFriday, []string{"BE"}); !ok {
		t.Fatal("expected Good Friday 2026-04-03 to be a holiday in BE")
	}
	if _, ok := CheckSwissHoliday(goodFriday, []string{"TI"}); ok {
		t.Fatal("expected Good Friday NOT to be a statutory holiday in TI")
	}
}

func TestCapacityMatrixDefaults(t *testing.T) {
	m := DefaultCapacityMatrix()

	if m.Voice.MaxConcurrent != 1 {
		t.Fatalf("expected voice max_concurrent=1, got %d", m.Voice.MaxConcurrent)
	}
	if m.Voice.Interruptible {
		t.Fatal("expected voice not interruptible")
	}
	if m.Chat.MaxConcurrent != 3 {
		t.Fatalf("expected chat max_concurrent=3, got %d", m.Chat.MaxConcurrent)
	}
	if !m.Chat.Interruptible || len(m.Chat.InterruptibleBy) != 1 || m.Chat.InterruptibleBy[0] != "voice" {
		t.Fatalf("expected chat interruptible by [voice], got %+v", m.Chat)
	}
	if m.Email.MaxConcurrent != 5 {
		t.Fatalf("expected email max_concurrent=5, got %d", m.Email.MaxConcurrent)
	}
	if !m.Email.Interruptible || len(m.Email.InterruptibleBy) != 2 {
		t.Fatalf("expected email interruptible by [voice, chat], got %+v", m.Email)
	}

	// Ensure seed carries the same defaults and Queues() satisfies api.ConfigSource.
	s := newTestStore(t)
	if got := s.Active().Config.Capacity; got.Voice.MaxConcurrent != 1 || got.Chat.MaxConcurrent != 3 || got.Email.MaxConcurrent != 5 {
		t.Fatalf("seed capacity defaults mismatch: %+v", got)
	}
	if len(s.Queues()) != 8 {
		t.Fatalf("expected api.ConfigSource.Queues() to return 8 queues, got %d", len(s.Queues()))
	}
}
