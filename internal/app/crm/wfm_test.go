package crm

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

func TestWFMEndpointsEndToEnd(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}

	// Snapshot: default week 0, full week.
	var snap wfm.Snapshot
	sup.ok("GET", "/v1/wfm/snapshot", "", &snap)
	if snap.WeekOffset != 0 || snap.Day != "" || len(snap.Agents) != 56 || len(snap.Skills) != 14 ||
		len(snap.VirtualQueues) != 8 || len(snap.PlanningGroups) != 4 || len(snap.Incidents) != 5 || !snap.ArG.Compliant {
		t.Fatalf("unexpected default snapshot: week=%d day=%q agents=%d compliant=%v",
			snap.WeekOffset, snap.Day, len(snap.Agents), snap.ArG.Compliant)
	}

	// Snapshot filtered by week and day.
	var daySnap wfm.Snapshot
	sup.ok("GET", "/v1/wfm/snapshot?week=2&day=tuesday", "", &daySnap)
	if daySnap.WeekOffset != 2 || daySnap.Day != "tuesday" || len(daySnap.Schedule.Days) != 1 || daySnap.Schedule.Days[0] != "tuesday" {
		t.Fatalf("filtered snapshot: week=%d day=%q days=%v", daySnap.WeekOffset, daySnap.Day, daySnap.Schedule.Days)
	}

	// Generate schedule (baseline vs optimized).
	var baseSched wfm.WeekSchedule
	sup.ok("POST", "/v1/wfm/schedule/generate", `{"week_offset":1,"optimize":false}`, &baseSched)
	if baseSched.WeekOffset != 1 || baseSched.Optimized {
		t.Fatalf("baseline schedule: week=%d opt=%v", baseSched.WeekOffset, baseSched.Optimized)
	}
	var optSched wfm.WeekSchedule
	sup.ok("POST", "/v1/wfm/schedule/generate", `{"week_offset":1,"optimize":true}`, &optSched)
	if optSched.WeekOffset != 1 || !optSched.Optimized || !optSched.ArG.Compliant {
		t.Fatalf("optimized schedule: week=%d opt=%v compliant=%v", optSched.WeekOffset, optSched.Optimized, optSched.ArG.Compliant)
	}

	// Update agent skills.
	var agent wfm.WFMAgent
	sup.ok("PATCH", "/v1/wfm/agents/zh-tech-01/skills", `{"skills":{"lang:it":4,"onboarding":0}}`, &agent)
	if agent.Skills["lang:it"] != 4 {
		t.Errorf("expected lang:it=4, got %v", agent.Skills)
	}
	if _, exists := agent.Skills["onboarding"]; exists {
		t.Errorf("expected onboarding removed, got %v", agent.Skills)
	}

	// Update virtual queue.
	var vq wfm.VirtualQueue
	sup.ok("PATCH", "/v1/wfm/queues/VQ_FIBER_TECH_DE", `{"service_level_pct":85,"service_level_sec":15,"priority":5}`, &vq)
	if vq.ServiceLevelPct != 85 || vq.ServiceLevelSec != 15 || vq.Priority != 5 {
		t.Errorf("updated vq: %+v", vq)
	}

	// Update planning group.
	var pg wfm.PlanningGroup
	sup.ok("PATCH", "/v1/wfm/planning-groups/PG_TECH_VOICE", `{"shrinkage_pct":31,"service_level_pct":82}`, &pg)
	if pg.ShrinkagePct != 31 || pg.ServiceLevelPct != 82 {
		t.Errorf("updated pg: %+v", pg)
	}

	// Mark intraday absence.
	var absSched wfm.WeekSchedule
	sup.ok("POST", "/v1/wfm/intraday/absence", `{"agent_id":"zh-tech-01","day":"monday","kind":"sick","reason":"flu"}`, &absSched)
	if len(absSched.Absences) != 1 || absSched.Absences[0].AgentID != "zh-tech-01" || absSched.Absences[0].Kind != wfm.ActivitySick {
		t.Errorf("absences: %+v", absSched.Absences)
	}

	// Add intraday block on a non-absent agent.
	var blkSched wfm.WeekSchedule
	sup.ok("POST", "/v1/wfm/intraday/block", `{"agent_id":"zh-tech-02","day":"monday","start_min":600,"end_min":660,"kind":"training","note":"Fiber 25G"}`, &blkSched)
	if len(blkSched.IntradayBlocks) != 1 || blkSched.IntradayBlocks[0].Kind != wfm.ActivityTraining || blkSched.IntradayBlocks[0].Note != "Fiber 25G" {
		t.Errorf("blocks: %+v", blkSched.IntradayBlocks)
	}

	// Toggle incident ON and OFF.
	var incOn wfm.IncidentResult
	sup.ok("POST", "/v1/wfm/incidents/fiber_outage_lugano", `{"active":true}`, &incOn)
	if !incOn.Incident.Active || !slices.Contains(incOn.ActiveIncidents, wfm.IncidentFiberOutageLugano) || incOn.After.Offered <= incOn.Before.Offered {
		t.Errorf("incident on: %+v", incOn)
	}
	var incOff wfm.IncidentResult
	sup.ok("POST", "/v1/wfm/incidents/fiber_outage_lugano", `{"active":false}`, &incOff)
	if incOff.Incident.Active || len(incOff.ActiveIncidents) != 0 {
		t.Errorf("incident off: %+v", incOff)
	}

	// Simulate routing.
	var sim wfm.RoutingSimResult
	sup.ok("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_FIBER_TECH_DE","day":"monday","time":"09:30","week_offset":1,"busy_rate":0.3}`, &sim)
	if !sim.Routed || sim.SelectedAgent == nil || len(sim.Rings) == 0 {
		t.Errorf("simulate routing: %+v", sim)
	}

	// Reset via /v1/wfm/reset returns clean snapshot.
	var resetSnap wfm.Snapshot
	sup.ok("POST", "/v1/wfm/reset", `{}`, &resetSnap)
	if resetSnap.WeekOffset != 0 || len(resetSnap.Schedule.Absences) != 0 || len(resetSnap.Schedule.IntradayBlocks) != 0 {
		t.Errorf("reset snapshot: week=%d abs=%d blk=%d", resetSnap.WeekOffset, len(resetSnap.Schedule.Absences), len(resetSnap.Schedule.IntradayBlocks))
	}
	// Verify PG shrinkage was restored to default (28).
	if resetSnap.PlanningGroups[0].ShrinkagePct != 28 {
		t.Errorf("reset PG shrinkage = %v, want 28", resetSnap.PlanningGroups[0].ShrinkagePct)
	}
}

func TestWFMValidationErrorsAndWriteGuards(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	anon := rest{t: t, h: h}
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}

	// Anonymous user may read snapshot and simulate routing, but cannot mutate state.
	anon.ok("GET", "/v1/wfm/snapshot", "", &wfm.Snapshot{})
	anon.ok("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_FIBER_TECH_DE","day":"monday","time":"09:30","week_offset":0,"busy_rate":0.2}`, &wfm.RoutingSimResult{})
	anon.code("POST", "/v1/wfm/incidents/fiber_outage_lugano", `{"active":true}`, http.StatusForbidden, api.ErrReadOnly)
	anon.code("POST", "/v1/wfm/schedule/generate", `{"week_offset":0,"optimize":true}`, http.StatusForbidden, api.ErrReadOnly)
	anon.code("POST", "/v1/wfm/reset", `{}`, http.StatusForbidden, api.ErrReadOnly)

	// Invalid query parameters & request bodies return 400.
	sup.code("GET", "/v1/wfm/snapshot?week=abc", "", http.StatusBadRequest, api.ErrBadRequest)
	sup.code("GET", "/v1/wfm/snapshot?week=9", "", http.StatusBadRequest, api.ErrBadRequest)
	sup.code("GET", "/v1/wfm/snapshot?day=sunday", "", http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/schedule/generate", `{"week_offset":99,"optimize":true}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/schedule/generate", `{"unknown":1}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("PATCH", "/v1/wfm/agents/zh-tech-01/skills", `{}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("PATCH", "/v1/wfm/agents/zh-tech-01/skills", `{"skills":{"bad_skill":3}}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("PATCH", "/v1/wfm/agents/zh-tech-01/skills", `{"skills":{"lang:de":9}}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("PATCH", "/v1/wfm/agents/nobody/skills", `{"skills":{"lang:de":3}}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("PATCH", "/v1/wfm/queues/VQ_UNKNOWN", `{"priority":5}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("PATCH", "/v1/wfm/queues/VQ_FIBER_TECH_DE", `{"priority":99}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("PATCH", "/v1/wfm/planning-groups/PG_UNKNOWN", `{"shrinkage_pct":20}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("PATCH", "/v1/wfm/planning-groups/PG_TECH_VOICE", `{"shrinkage_pct":99}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/intraday/absence", `{"agent_id":"zh-tech-01","day":"sunday","kind":"sick"}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/intraday/absence", `{"agent_id":"nobody","day":"monday","kind":"sick"}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("POST", "/v1/wfm/intraday/block", `{"agent_id":"zh-tech-01","day":"monday","start_min":605,"end_min":660,"kind":"training"}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/incidents/fiber_outage_lugano", `{}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/incidents/no_such_incident", `{"active":true}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_UNKNOWN","day":"monday","time":"09:30"}`, http.StatusNotFound, api.ErrNotFound)
	sup.code("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_FIBER_TECH_DE","day":"monday","time":"bad","busy_rate":0.1}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_FIBER_TECH_DE","day":"monday","time":"09:30","busy_rate":1.5}`, http.StatusBadRequest, api.ErrBadRequest)
}

func TestWFMEventsAndDemoReset(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}

	events, cancel := s.eng.Hub().Subscribe(16)
	defer cancel()

	sup.ok("POST", "/v1/wfm/incidents/fiber_outage_lugano", `{"active":true}`, &wfm.IncidentResult{})
	ev1 := <-events
	if ev1.Kind != eventWFMIncident || ev1.Severity != api.SeverityAnomaly || ev1.Edge != api.EdgeIVRQueue || ev1.CaseID != wfm.IncidentFiberOutageLugano {
		t.Errorf("incident event = %+v", ev1)
	}

	sup.ok("POST", "/v1/wfm/schedule/generate", `{"week_offset":0,"optimize":true}`, &wfm.WeekSchedule{})
	ev2 := <-events
	if ev2.Kind != eventWFMSchedule || ev2.Severity != api.SeverityNormal || ev2.Edge != api.EdgeQueueAgent {
		t.Errorf("schedule event = %+v", ev2)
	}

	// Demo reset also resets WFM state.
	sup.ok("POST", "/v1/demo/reset", `{}`, &api.AuditEntry{})
	var snap wfm.Snapshot
	sup.ok("GET", "/v1/wfm/snapshot", "", &snap)
	if len(snap.KPI.ActiveIncidents) != 0 {
		t.Errorf("demo reset did not clear WFM incidents: %v", snap.KPI.ActiveIncidents)
	}
}

func TestWFMConcurrentRequests(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	s.writes = newBucket(1000, 1000)
	h := s.APIHandler()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			c := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}
			c.ok("GET", fmt.Sprintf("/v1/wfm/snapshot?week=%d", id%4), "", &wfm.Snapshot{})
			c.ok("POST", "/v1/wfm/simulate-routing", `{"vq_id":"VQ_FIBER_TECH_DE","day":"monday","time":"09:30","week_offset":0,"busy_rate":0.4}`, &wfm.RoutingSimResult{})
			if id%2 == 0 {
				c.ok("POST", "/v1/wfm/incidents/double_billing_wave", `{"active":true}`, &wfm.IncidentResult{})
			} else {
				c.ok("POST", "/v1/wfm/incidents/double_billing_wave", `{"active":false}`, &wfm.IncidentResult{})
			}
			c.ok("PATCH", "/v1/wfm/agents/zh-tech-01/skills", `{"skills":{"lang:en":4}}`, &wfm.WFMAgent{})
		}(i)
	}
	wg.Wait()
}
