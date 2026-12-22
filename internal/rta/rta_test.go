package rta

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestAdherenceFormula(t *testing.T) {
	tests := []struct {
		name         string
		scheduled    int64
		outOfAdh     int64
		excused      int64
		schedProd    int64
		actProd      int64
		wantAdhPct   float64
		wantConfPct  float64
	}{
		{
			name:        "perfect day",
			scheduled:   28800,
			outOfAdh:    0,
			excused:     0,
			schedProd:   25200,
			actProd:     25200,
			wantAdhPct:  100.0,
			wantConfPct: 100.0,
		},
		{
			name:        "10% out of adherence without excuses",
			scheduled:   1000,
			outOfAdh:    100,
			excused:     0,
			schedProd:   800,
			actProd:     700,
			wantAdhPct:  90.0,
			wantConfPct: 87.5,
		},
		{
			name:        "with excused time removed from numerator and denominator",
			scheduled:   1000,
			outOfAdh:    100,
			excused:     200,
			schedProd:   800,
			actProd:     600,
			wantAdhPct:  87.5, // (1000 - 100 - 200) / (1000 - 200) = 700 / 800
			wantConfPct: 75.0,
		},
		{
			name:        "fully excused day",
			scheduled:   3600,
			outOfAdh:    0,
			excused:     3600,
			schedProd:   3600,
			actProd:     0,
			wantAdhPct:  100.0,
			wantConfPct: 0.0,
		},
		{
			name:        "zero scheduled time",
			scheduled:   0,
			outOfAdh:    0,
			excused:     0,
			schedProd:   0,
			actProd:     0,
			wantAdhPct:  100.0,
			wantConfPct: 0.0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CalculateMetrics(tc.scheduled, tc.outOfAdh, tc.excused, tc.schedProd, tc.actProd)
			if !approxEqual(got.AdherencePct, tc.wantAdhPct, 0.001) {
				t.Fatalf("AdherencePct = %.4f, want %.4f", got.AdherencePct, tc.wantAdhPct)
			}
			if !approxEqual(got.ConformancePct, tc.wantConfPct, 0.001) {
				t.Fatalf("ConformancePct = %.4f, want %.4f", got.ConformancePct, tc.wantConfPct)
			}
		})
	}
}

func TestConformanceAbove100(t *testing.T) {
	eng := NewEngine()
	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T10:00:00Z") // 2h window

	if err := eng.SetAgent(AgentProfile{
		ID:              "a-01",
		Name:            "Anna Keller",
		TeamID:          "team-zh",
		PlanningGroupID: "pg-tech",
	}); err != nil {
		t.Fatal(err)
	}

	// Scheduled 1h on_queue (08:00-09:00), off-shift 09:00-10:00.
	if err := eng.SetPlannedSchedule("a-01", []PlannedSlice{
		{Start: start, End: start.Add(time.Hour), Activity: wfm.ActivityOnQueue},
	}); err != nil {
		t.Fatal(err)
	}

	// Actually worked ON_QUEUE for 1h15m (4500s / 3600s = 125% conformance).
	if err := eng.SetActualTimeline("a-01", []ActualSlice{
		{Start: start, End: start.Add(75 * time.Minute), Presence: api.PresenceOnQueue, Routing: api.RoutingInteracting},
		{Start: start.Add(75 * time.Minute), End: end, Presence: api.PresenceOffline, Routing: api.RoutingOffQueue},
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := eng.Evaluate("a-01", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if !approxEqual(snap.Metrics.ConformancePct, 125.0, 0.001) {
		t.Fatalf("ConformancePct = %.2f, want 125.00 (must exceed 100%%)", snap.Metrics.ConformancePct)
	}
	if !approxEqual(snap.Metrics.AdherencePct, 100.0, 0.001) {
		t.Fatalf("AdherencePct = %.2f, want 100.00 (scheduled hour was fully adhered)", snap.Metrics.AdherencePct)
	}
	// Extra 15m outside shift should be flagged as overtime.
	if len(snap.Exceptions) != 1 || snap.Exceptions[0].Severity != SeverityOvertime {
		t.Fatalf("expected 1 overtime exception, got %+v", snap.Exceptions)
	}
}

func TestToleranceWindow(t *testing.T) {
	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T09:00:00Z")

	setup := func(lateBy time.Duration, opts ...Option) AgentSnapshot {
		t.Helper()
		eng := NewEngine(opts...)
		_ = eng.SetAgent(AgentProfile{ID: "a-01", Name: "Lukas Meyer", TeamID: "team-zh", PlanningGroupID: "pg-tech"})
		_ = eng.SetPlannedSchedule("a-01", []PlannedSlice{
			{Start: start, End: end, Activity: wfm.ActivityOnQueue},
		})
		_ = eng.SetActualTimeline("a-01", []ActualSlice{
			{Start: start, End: start.Add(lateBy), Presence: api.PresenceOffline, Routing: api.RoutingOffQueue},
			{Start: start.Add(lateBy), End: end, Presence: api.PresenceOnQueue, Routing: api.RoutingIdle},
		})
		snap, err := eng.Evaluate("a-01", start, end)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}

	// Default tolerance is 60s: 45s deviation opens no exception.
	s45 := setup(45 * time.Second)
	if len(s45.Exceptions) != 0 {
		t.Fatalf("expected 0 exceptions for 45s deviation with 60s default tolerance, got %d", len(s45.Exceptions))
	}
	if s45.Metrics.AdherencePct != 100.0 {
		t.Fatalf("expected 100%% adherence within tolerance, got %.2f%%", s45.Metrics.AdherencePct)
	}

	// Exactly 60s deviation opens a late_login exception.
	s60 := setup(60 * time.Second)
	if len(s60.Exceptions) != 1 {
		t.Fatalf("expected 1 exception for 60s deviation with 60s tolerance, got %d", len(s60.Exceptions))
	}
	if s60.Exceptions[0].Severity != SeverityLateLogin {
		t.Fatalf("expected late_login severity, got %s", s60.Exceptions[0].Severity)
	}

	// Custom tolerance of 120s suppresses a 90s deviation.
	s90 := setup(90*time.Second, WithTolerance(120*time.Second))
	if len(s90.Exceptions) != 0 {
		t.Fatalf("expected 0 exceptions for 90s deviation with 120s tolerance, got %d", len(s90.Exceptions))
	}
}

func TestExcuseChangesDenominator(t *testing.T) {
	now := mustTime("2026-12-22T12:00:00Z")
	eng := NewEngine(WithClock(func() time.Time { return now }))

	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T09:00:00Z") // 3600s scheduled

	_ = eng.SetAgent(AgentProfile{ID: "a-01", Name: "Elena Rossi", TeamID: "team-zh", PlanningGroupID: "pg-tech"})
	_ = eng.SetPlannedSchedule("a-01", []PlannedSlice{
		{Start: start, End: end, Activity: wfm.ActivityOnQueue},
	})
	// 600s (10m) technical issue (excused) + 300s (5m) unexcused break.
	_ = eng.SetActualTimeline("a-01", []ActualSlice{
		{Start: start, End: start.Add(10 * time.Minute), Presence: api.PresenceOffline, Routing: api.RoutingOffQueue},
		{Start: start.Add(10 * time.Minute), End: start.Add(40 * time.Minute), Presence: api.PresenceOnQueue, Routing: api.RoutingInteracting},
		{Start: start.Add(40 * time.Minute), End: start.Add(45 * time.Minute), Presence: api.PresenceBreak, Routing: api.RoutingOffQueue},
		{Start: start.Add(45 * time.Minute), End: end, Presence: api.PresenceOnQueue, Routing: api.RoutingIdle},
	})

	before, err := eng.Evaluate("a-01", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Exceptions) != 2 {
		t.Fatalf("expected 2 exceptions, got %d", len(before.Exceptions))
	}
	// Before excuse: (3600 - 900 - 0) / (3600 - 0) = 2700 / 3600 = 75.0%.
	if !approxEqual(before.Metrics.AdherencePct, 75.0, 0.001) {
		t.Fatalf("before excuse AdherencePct = %.4f, want 75.0000", before.Metrics.AdherencePct)
	}

	// Reject invalid reason code.
	if _, _, err := eng.ExcuseException(before.Exceptions[0].ID, ReasonCode("because"), "sup-1", "nope"); !errors.Is(err, ErrInvalidReasonCode) {
		t.Fatalf("expected ErrInvalidReasonCode, got %v", err)
	}

	// Excuse the 600s exception with technical_issue.
	exc, auditRec, err := eng.ExcuseException(before.Exceptions[0].ID, ReasonTechnicalIssue, "sup-1", "VPN outage")
	if err != nil {
		t.Fatal(err)
	}
	if !exc.Excused || exc.ReasonCode != ReasonTechnicalIssue || exc.ExcusedBy != "sup-1" {
		t.Fatalf("unexpected excused exception: %+v", exc)
	}
	if auditRec.Seq != 1 || auditRec.Action != "exception.excused" || auditRec.Hash == "" {
		t.Fatalf("unexpected audit record: %+v", auditRec)
	}

	// Double excuse must fail.
	if _, _, err := eng.ExcuseException(before.Exceptions[0].ID, ReasonMedical, "sup-1", "dup"); !errors.Is(err, ErrAlreadyExcused) {
		t.Fatalf("expected ErrAlreadyExcused, got %v", err)
	}

	after, err := eng.Evaluate("a-01", start, end)
	if err != nil {
		t.Fatal(err)
	}
	// After excuse: denominator becomes 3600 - 600 = 3000; numerator = 3600 - 300 - 600 = 2700 -> 90.0%.
	if after.Metrics.ExcusedSec != 600 {
		t.Fatalf("ExcusedSec = %d, want 600", after.Metrics.ExcusedSec)
	}
	if after.Metrics.OutOfAdherenceSec != 300 {
		t.Fatalf("OutOfAdherenceSec = %d, want 300", after.Metrics.OutOfAdherenceSec)
	}
	if !approxEqual(after.Metrics.AdherencePct, 90.0, 0.001) {
		t.Fatalf("after excuse AdherencePct = %.4f, want 90.0000", after.Metrics.AdherencePct)
	}
	if !eng.VerifyAuditChain() {
		t.Fatal("audit chain verification failed")
	}
}

func TestAgentAdjustmentWorkflow(t *testing.T) {
	now := mustTime("2026-12-22T14:00:00Z")
	eng := NewEngine(WithClock(func() time.Time { return now }))

	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T09:00:00Z")

	_ = eng.SetAgent(AgentProfile{ID: "a-01", Name: "Marco Schmid", TeamID: "team-zh", PlanningGroupID: "pg-tech"})
	_ = eng.SetPlannedSchedule("a-01", []PlannedSlice{
		{Start: start, End: end, Activity: wfm.ActivityOnQueue},
	})
	_ = eng.SetActualTimeline("a-01", []ActualSlice{
		{Start: start, End: start.Add(5 * time.Minute), Presence: api.PresenceOffline, Routing: api.RoutingOffQueue},
		{Start: start.Add(5 * time.Minute), End: start.Add(30 * time.Minute), Presence: api.PresenceOnQueue, Routing: api.RoutingIdle},
		{Start: start.Add(30 * time.Minute), End: start.Add(35 * time.Minute), Presence: api.PresenceMeeting, Routing: api.RoutingOffQueue},
		{Start: start.Add(35 * time.Minute), End: end, Presence: api.PresenceOnQueue, Routing: api.RoutingIdle},
	})

	snap, err := eng.Evaluate("a-01", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Exceptions) != 2 {
		t.Fatalf("expected 2 exceptions, got %d", len(snap.Exceptions))
	}

	// Wrong agent cannot request adjustment for another agent's exception.
	if _, _, err := eng.RequestAdjustment("a-99", snap.Exceptions[0].ID, ReasonSystemError, "not mine"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for wrong agent, got %v", err)
	}

	// Submit two adjustment requests.
	adj1, _, err := eng.RequestAdjustment("a-01", snap.Exceptions[0].ID, ReasonSystemError, "Softphone crash")
	if err != nil {
		t.Fatal(err)
	}
	if adj1.Status != AdjustmentPending {
		t.Fatalf("expected pending status, got %s", adj1.Status)
	}
	adj2, _, err := eng.RequestAdjustment("a-01", snap.Exceptions[1].ID, ReasonCoachingOverride, "Quick huddle")
	if err != nil {
		t.Fatal(err)
	}

	// Verify pending count in snapshot.
	fullSnap, err := eng.Snapshot(SnapshotRequest{WindowStart: start, WindowEnd: end})
	if err != nil {
		t.Fatal(err)
	}
	if fullSnap.PendingAdjustments != 2 {
		t.Fatalf("PendingAdjustments = %d, want 2", fullSnap.PendingAdjustments)
	}

	// Approve adj1 -> automatically excuses exception 0.
	approved, _, err := eng.ReviewAdjustment(adj1.ID, true, "sup-1", "Verified in logs")
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != AdjustmentApproved || approved.ReviewedBy != "sup-1" {
		t.Fatalf("unexpected approved adjustment: %+v", approved)
	}

	// Cannot review again.
	if _, _, err := eng.ReviewAdjustment(adj1.ID, false, "sup-2", "late"); !errors.Is(err, ErrAlreadyReviewed) {
		t.Fatalf("expected ErrAlreadyReviewed, got %v", err)
	}

	// Reject adj2 -> exception 1 stays unexcused.
	rejected, _, err := eng.ReviewAdjustment(adj2.ID, false, "sup-1", "Unscheduled huddle")
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Status != AdjustmentRejected {
		t.Fatalf("unexpected rejected adjustment: %+v", rejected)
	}

	after, err := eng.Evaluate("a-01", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Exceptions[0].Excused || after.Exceptions[0].ReasonCode != ReasonSystemError {
		t.Fatalf("expected exception 0 excused via approved adjustment, got %+v", after.Exceptions[0])
	}
	if after.Exceptions[1].Excused {
		t.Fatalf("expected exception 1 to remain unexcused after rejection")
	}
	if len(eng.Adjustments("a-01")) != 2 {
		t.Fatalf("expected 2 adjustments listed for a-01")
	}
	if !eng.VerifyAuditChain() {
		t.Fatal("audit chain verification failed")
	}
}

func TestNamedByDefaultAndPseudonymizeOption(t *testing.T) {
	eng := NewEngine()
	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T09:00:00Z")

	_ = eng.SetAgent(AgentProfile{ID: "a-001", Name: "Sofia Brunner", TeamID: "team-zh", PlanningGroupID: "pg-tech"})
	_ = eng.SetAgent(AgentProfile{ID: "a-002", Name: "Jan Weber", TeamID: "team-ge", PlanningGroupID: "pg-sales"})
	_ = eng.SetPlannedSchedule("a-001", []PlannedSlice{{Start: start, End: end, Activity: wfm.ActivityOnQueue}})
	_ = eng.SetPlannedSchedule("a-002", []PlannedSlice{{Start: start, End: end, Activity: wfm.ActivityOnQueue}})
	_ = eng.SetActualTimeline("a-001", []ActualSlice{
		{Start: start, End: start.Add(5 * time.Minute), Presence: api.PresenceOffline, Routing: api.RoutingOffQueue},
		{Start: start.Add(5 * time.Minute), End: end, Presence: api.PresenceOnQueue, Routing: api.RoutingIdle},
	})
	_ = eng.SetActualTimeline("a-002", []ActualSlice{
		{Start: start, End: end, Presence: api.PresenceOnQueue, Routing: api.RoutingACW},
	})

	// Default snapshot MUST expose real names (Pseudonymize defaults to false).
	named, err := eng.Snapshot(SnapshotRequest{WindowStart: start, WindowEnd: end})
	if err != nil {
		t.Fatal(err)
	}
	if named.Pseudonymized {
		t.Fatal("expected Pseudonymized=false by default")
	}
	if named.Agents[0].Name != "Sofia Brunner" || named.Agents[0].AgentID != "a-001" {
		t.Fatalf("expected named agent Sofia Brunner (a-001), got %q (%q)", named.Agents[0].Name, named.Agents[0].AgentID)
	}
	if named.Agents[1].Name != "Jan Weber" || named.Agents[1].AgentID != "a-002" {
		t.Fatalf("expected named agent Jan Weber (a-002), got %q (%q)", named.Agents[1].Name, named.Agents[1].AgentID)
	}
	if len(named.ByTeam) != 2 || len(named.ByPlanningGroup) != 2 {
		t.Fatalf("expected 2 team and 2 planning group rollups, got %d / %d", len(named.ByTeam), len(named.ByPlanningGroup))
	}

	// Privacy mode: Pseudonymize: true hides real names and IDs everywhere in the snapshot.
	anon, err := eng.Snapshot(SnapshotRequest{WindowStart: start, WindowEnd: end, Pseudonymize: true})
	if err != nil {
		t.Fatal(err)
	}
	if !anon.Pseudonymized {
		t.Fatal("expected Pseudonymized=true")
	}
	for _, a := range anon.Agents {
		if a.Name == "Sofia Brunner" || a.Name == "Jan Weber" {
			t.Fatalf("real name leaked in pseudonymized snapshot: %q", a.Name)
		}
		if a.AgentID == "a-001" || a.AgentID == "a-002" {
			t.Fatalf("real agent ID leaked in pseudonymized snapshot: %q", a.AgentID)
		}
		if !strings.HasPrefix(a.AgentID, "anon-") || !strings.HasPrefix(a.Name, "Agent ") {
			t.Fatalf("unexpected pseudonym format: id=%q name=%q", a.AgentID, a.Name)
		}
		for _, exc := range a.Exceptions {
			if exc.AgentID != a.AgentID {
				t.Fatalf("exception agent ID not pseudonymized: got %q want %q", exc.AgentID, a.AgentID)
			}
		}
	}
	// Rollups stay intact in privacy mode.
	if len(anon.ByTeam) != 2 || len(anon.ByPlanningGroup) != 2 {
		t.Fatalf("expected rollups to remain intact in privacy mode")
	}
}

func TestSeverityClassification(t *testing.T) {
	cases := []struct {
		name        string
		planned     wfm.ActivityKind
		prevPlanned wfm.ActivityKind
		presence    api.Presence
		routing     api.RoutingStatus
		written     bool
		shiftEnd    bool
		want        Severity
	}{
		{"on queue idle", wfm.ActivityOnQueue, "", api.PresenceOnQueue, api.RoutingIdle, false, false, SeverityInAdherence},
		{"on queue interacting", wfm.ActivityOnQueue, "", api.PresenceOnQueue, api.RoutingInteracting, false, false, SeverityInAdherence},
		{"on queue acw", wfm.ActivityOnQueue, "", api.PresenceOnQueue, api.RoutingACW, false, false, SeverityInAdherence},
		{"written on written queue", wfm.ActivityWritten, "", api.PresenceOnQueue, api.RoutingInteracting, true, false, SeverityInAdherence},
		{"written not on written queue", wfm.ActivityWritten, "", api.PresenceOnQueue, api.RoutingInteracting, false, false, SeverityUnscheduledAux},
		{"break matches meal", wfm.ActivityBreak, wfm.ActivityOnQueue, api.PresenceMeal, api.RoutingOffQueue, false, false, SeverityInAdherence},
		{"training match", wfm.ActivityTraining, wfm.ActivityOnQueue, api.PresenceTraining, api.RoutingOffQueue, false, false, SeverityInAdherence},
		{"meeting match", wfm.ActivityMeeting, wfm.ActivityOnQueue, api.PresenceMeeting, api.RoutingOffQueue, false, false, SeverityInAdherence},
		{"late login", wfm.ActivityOnQueue, "", api.PresenceOffline, api.RoutingOffQueue, false, false, SeverityLateLogin},
		{"early logout", wfm.ActivityOnQueue, wfm.ActivityOnQueue, api.PresenceOffline, api.RoutingOffQueue, false, true, SeverityEarlyLogout},
		{"offline during shift", wfm.ActivityOnQueue, wfm.ActivityOnQueue, api.PresenceOffline, api.RoutingOffQueue, false, false, SeverityOfflineDuringShift},
		{"late break return", wfm.ActivityOnQueue, wfm.ActivityBreak, api.PresenceBreak, api.RoutingOffQueue, false, false, SeverityLateBreakReturn},
		{"unscheduled aux", wfm.ActivityOnQueue, wfm.ActivityOnQueue, api.PresenceTraining, api.RoutingOffQueue, false, false, SeverityUnscheduledAux},
		{"overtime", "", wfm.ActivityOnQueue, api.PresenceOnQueue, api.RoutingIdle, false, false, SeverityOvertime},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifySeverity(tc.planned, tc.prevPlanned, tc.presence, tc.routing, tc.written, tc.shiftEnd)
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestConcurrentAccess(t *testing.T) {
	eng := NewEngine()
	start := mustTime("2026-12-22T08:00:00Z")
	end := mustTime("2026-12-22T09:00:00Z")

	_ = eng.SetAgent(AgentProfile{ID: "a-01", Name: "Concurrent Agent", TeamID: "t1", PlanningGroupID: "p1"})
	_ = eng.SetPlannedSchedule("a-01", []PlannedSlice{{Start: start, End: end, Activity: wfm.ActivityOnQueue}})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := start.Add(time.Duration(i) * 5 * time.Minute)
			_ = eng.RecordActual("a-01", ActualSlice{Start: s, End: s.Add(5 * time.Minute), Presence: api.PresenceOnQueue, Routing: api.RoutingIdle})
			_, _ = eng.Snapshot(SnapshotRequest{WindowStart: start, WindowEnd: end, Pseudonymize: i%2 == 0})
			_ = eng.VerifyAuditChain()
		}(i)
	}
	wg.Wait()
}
