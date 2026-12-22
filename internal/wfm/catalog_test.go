package wfm

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDefaultModelIsConsistent(t *testing.T) {
	m := DefaultModel()
	if err := m.Validate(); err != nil {
		t.Fatalf("seeded model is invalid:\n%v", err)
	}
}

func TestSkillsCatalog(t *testing.T) {
	m := DefaultModel()
	byCategory := map[SkillCategory][]string{}
	for _, s := range m.Skills {
		byCategory[s.Category] = append(byCategory[s.Category], s.ID)
		if s.Name == "" || s.Description == "" {
			t.Errorf("skill %s lacks a name or description", s.ID)
		}
	}
	want := map[SkillCategory][]string{
		CategoryLanguage:   {"lang:de", "lang:fr", "lang:it", "lang:en"},
		CategoryProduct:    {"tech_fiber", "tech_tv", "mobile_ops", "billing", "dunning", "retention", "business_vip", "onboarding"},
		CategoryGovernance: {"written_mail", "l2_approval"},
	}
	if !reflect.DeepEqual(byCategory, want) {
		t.Errorf("skills by category = %v, want %v", byCategory, want)
	}
	if len(m.Skills) != 14 {
		t.Errorf("%d skills, want 14", len(m.Skills))
	}
}

func TestVirtualQueuesAndRings(t *testing.T) {
	m := DefaultModel()
	want := []struct {
		id       string
		channels []Channel
		slPct    float64
		slSec    int
		priority int
		aht      int
	}{
		{VQFiberTechDE, []Channel{ChannelVoice}, 80, 20, 3, 390},
		{VQMobileBillingDE, []Channel{ChannelVoice}, 80, 20, 2, 300},
		{VQFrOmni, []Channel{ChannelVoice, ChannelChat}, 80, 25, 2, 330},
		{VQItOmni, []Channel{ChannelVoice, ChannelChat}, 80, 25, 2, 330},
		{VQRetention, []Channel{ChannelVoice}, 85, 20, 4, 480},
		{VQBusinessVIP, []Channel{ChannelVoice}, 90, 15, 5, 420},
		{VQL2Escalation, []Channel{ChannelVoice, ChannelCase}, 85, 30, 4, 540},
		{VQWrittenInbox, []Channel{ChannelWritten}, 95, 14400, 1, 420},
	}
	if len(m.VirtualQueues) != len(want) {
		t.Fatalf("%d virtual queues, want %d", len(m.VirtualQueues), len(want))
	}
	for i, w := range want {
		q := m.VirtualQueues[i]
		if q.ID != w.id || !slices.Equal(q.Channels, w.channels) || q.ServiceLevelPct != w.slPct ||
			q.ServiceLevelSec != w.slSec || q.Priority != w.priority || q.AHTSec != w.aht {
			t.Errorf("virtual queue %d = %+v, want %+v", i, q, w)
		}
		if len(q.Rings) != 3 {
			t.Fatalf("%s has %d rings, want 3", q.ID, len(q.Rings))
		}
		r1, r2, r3 := q.Rings[0], q.Rings[1], q.Rings[2]
		if r1.FromSec != 0 || r1.ToSec != 20 || r1.MinProficiency != 4 ||
			r2.FromSec != 20 || r2.ToSec != 60 || r2.MinProficiency != 2 ||
			r3.FromSec != 60 || r3.ToSec != 0 || r3.MinProficiency != 1 {
			t.Errorf("%s: rings %+v do not follow 0-20 s at 4, 20-60 s at 2, 60 s+ at 1", q.ID, q.Rings)
		}
		// Ring 1 asks for the optional skills too, ring 2 drops them.
		if !slices.Equal(r1.RequiredSkills, append(slices.Clone(q.RequiredSkills), q.OptionalSkills...)) ||
			!slices.Equal(r2.RequiredSkills, q.RequiredSkills) || len(q.OptionalSkills) == 0 {
			t.Errorf("%s: ring skills %v / %v do not relax from required+optional to required", q.ID, r1.RequiredSkills, r2.RequiredSkills)
		}
		if r1.OverflowVQ != "" || r2.OverflowVQ != "" {
			t.Errorf("%s: only the last ring may overflow", q.ID)
		}
		// Every ring has to find somebody in the roster, ring 1 at least two experts.
		for _, r := range q.Rings {
			var n int
			for _, a := range m.Agents {
				if !slices.ContainsFunc(r.RequiredSkills, func(id string) bool { return a.Skills[id] < r.MinProficiency }) {
					n++
				}
			}
			if n < 2 {
				t.Errorf("%s ring %d matches only %d agents of the roster", q.ID, r.Ring, n)
			}
		}
	}
	if m.VirtualQueues[7].Rings[2].OverflowVQ != "" {
		t.Error("the written inbox has no overflow queue")
	}
	for _, q := range m.VirtualQueues[:7] {
		if q.Rings[2].OverflowVQ == "" {
			t.Errorf("%s: the last ring should overflow to a backup queue", q.ID)
		}
	}
}

func TestPlanningGroups(t *testing.T) {
	m := DefaultModel()
	want := []PlanningGroup{
		{ID: PGTechVoice, VirtualQueues: []string{VQFiberTechDE, VQL2Escalation}, ShrinkagePct: 28, ServiceLevelPct: 80, ServiceLevelSec: 20},
		{ID: PGCommercialOmni, VirtualQueues: []string{VQMobileBillingDE, VQFrOmni, VQItOmni}, ShrinkagePct: 26, ServiceLevelPct: 80, ServiceLevelSec: 20},
		{ID: PGRetentionVIP, VirtualQueues: []string{VQRetention, VQBusinessVIP}, ShrinkagePct: 25, ServiceLevelPct: 88, ServiceLevelSec: 15},
		{ID: PGWrittenBackoffice, VirtualQueues: []string{VQWrittenInbox}, ShrinkagePct: 22, ServiceLevelPct: 95, ServiceLevelSec: 4 * 3600},
	}
	if len(m.PlanningGroups) != len(want) {
		t.Fatalf("%d planning groups, want %d", len(m.PlanningGroups), len(want))
	}
	for i, w := range want {
		g := m.PlanningGroups[i]
		if g.ID != w.ID || !slices.Equal(g.VirtualQueues, w.VirtualQueues) || g.ShrinkagePct != w.ShrinkagePct ||
			g.ServiceLevelPct != w.ServiceLevelPct || g.ServiceLevelSec != w.ServiceLevelSec {
			t.Errorf("planning group %d = %+v, want %+v", i, g, w)
		}
	}
	if m.writtenPG() != 3 {
		t.Errorf("written planning group index = %d, want 3", m.writtenPG())
	}
}

func TestWorkPlans(t *testing.T) {
	m := DefaultModel()
	type shift struct{ label, start, end string }
	want := []struct {
		id     string
		hours  float64
		fte    int
		shifts []shift
	}{
		{WPFulltimeRotation3W, 42, 100, []shift{{"early", "07:00", "16:00"}, {"mid", "08:30", "17:30"}, {"late", "10:00", "19:00"}}},
		{WPParttime60, 25.2, 60, []shift{{"morning", "08:00", "13:00"}}},
		{WPExpertDay, 42, 100, []shift{{"day", "08:00", "17:00"}}},
		{WPOmniRotation2W, 42, 100, []shift{{"early", "07:30", "16:30"}, {"late", "09:30", "18:30"}}},
	}
	if len(m.WorkPlans) != len(want) {
		t.Fatalf("%d work plans, want %d", len(m.WorkPlans), len(want))
	}
	for i, w := range want {
		p := m.WorkPlans[i]
		if p.ID != w.id || p.WeeklyHours != w.hours || p.FTEPct != w.fte || len(p.Rotation) != len(w.shifts) {
			t.Errorf("work plan %d = %+v, want %+v", i, p, w)
			continue
		}
		for j, s := range w.shifts {
			r := p.Rotation[j]
			if r.Week != j || r.Label != s.label || r.Start != s.start || r.End != s.end ||
				clock(r.StartMin) != s.start || clock(r.EndMin) != s.end {
				t.Errorf("%s rotation week %d = %+v, want %+v", p.ID, j, r, s)
			}
		}
		if !slices.Equal(p.Days, Days[:5]) {
			t.Errorf("%s works on %v, want Monday to Friday", p.ID, p.Days)
		}
	}
	rot, part, omni := m.WorkPlans[0], m.WorkPlans[1], m.WorkPlans[3]
	if rot.LunchMin != 45 || rot.PaidBreaks != 2 || rot.PaidBreakMin != 15 || rot.Saturday == nil ||
		rot.Saturday.EveryNWeeks != 3 || rot.Saturday.Start != "08:00" || rot.Saturday.End != "13:00" {
		t.Errorf("three-week rotation has wrong breaks or Saturday rule: %+v %+v", rot, rot.Saturday)
	}
	if part.LunchMin != 0 || part.PaidBreaks != 1 || part.Saturday != nil {
		t.Errorf("part-time plan has wrong breaks: %+v", part)
	}
	if omni.WrittenBlockMin != 90 || omni.LunchMin != 45 || omni.Saturday != nil {
		t.Errorf("omni plan has wrong blocks: %+v", omni)
	}
}

func TestRoster(t *testing.T) {
	m := DefaultModel()
	if len(m.Agents) != 56 {
		t.Fatalf("%d agents, want 56", len(m.Agents))
	}
	teams, plans, groups := map[string]int{}, map[string]int{}, map[string]int{}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, a := range m.Agents {
		teams[a.TeamID]++
		plans[a.WorkPlanID]++
		groups[a.PlanningGroupID]++
		if names[a.Name] || ids[a.ID] || !strings.HasPrefix(a.ID, a.TeamID+"-") {
			t.Errorf("agent %s (%s): name or id is not unique or does not carry the team", a.ID, a.Name)
		}
		names[a.Name], ids[a.ID] = true, true
		var languages int
		for id := range a.Skills {
			if strings.HasPrefix(id, "lang:") {
				languages++
			}
		}
		if languages == 0 || len(a.Skills) < 3 {
			t.Errorf("agent %s needs a language and at least three skills, has %v", a.ID, a.Skills)
		}
		if list := a.SkillList(); len(list) != len(a.Skills) || !slices.IsSortedFunc(list, func(x, y AgentSkill) int {
			return strings.Compare(x.SkillID, y.SkillID)
		}) {
			t.Errorf("agent %s: SkillList %v is not the sorted skill map", a.ID, list)
		}
		if a.SaturdayTurnus && a.WorkPlanID != WPFulltimeRotation3W {
			t.Errorf("agent %s is in the Saturday rotation without the rotation plan", a.ID)
		}
	}
	wantTeams := map[string]int{"zh-tech": 14, "bs-mobile": 14, "ls-romandie": 10, "lu-ticino": 8, "ch-vip-l2": 10}
	if !reflect.DeepEqual(teams, wantTeams) || len(m.Teams) != 5 {
		t.Errorf("team sizes = %v, want %v", teams, wantTeams)
	}
	if len(plans) != 4 || len(groups) != 4 {
		t.Errorf("agents use %d work plans and %d planning groups, want 4 each", len(plans), len(groups))
	}
	// Specialists of the VIP and second-level team work the expert day shift.
	if plans[WPExpertDay] < 7 || plans[WPOmniRotation2W] < 8 || plans[WPParttime60] < 6 {
		t.Errorf("work plans are spread oddly: %v", plans)
	}
}

func TestIncidentPresets(t *testing.T) {
	m := DefaultModel()
	impact := func(in IncidentPreset, target string) float64 {
		for _, imp := range in.Impacts {
			if imp.TargetID == target {
				return imp.VolumePct
			}
		}
		return 0
	}
	want := []struct {
		id, name string
		impacts  map[string]float64
		sick     int
	}{
		{IncidentFiberOutageLugano, "Fiber Outage Ticino/Lugano", map[string]float64{PGTechVoice: 350, VQItOmni: 180}, 0},
		{IncidentDoubleBilling, "Double Billing Run Error", map[string]float64{PGCommercialOmni: 240, PGWrittenBackoffice: 150}, 0},
		{IncidentFluWave, "Winter Flu Wave (6 Agents Sick)", nil, 6},
		{IncidentBlackFriday, "Kombi Quattro Promo Campaign", map[string]float64{PGCommercialOmni: 160, PGRetentionVIP: 140}, 0},
		{IncidentVIPOutage, "Enterprise MPLS/SIP Incident", map[string]float64{PGRetentionVIP: 300, PGTechVoice: 200}, 0},
	}
	if len(m.Incidents) != len(want) {
		t.Fatalf("%d incidents, want %d", len(m.Incidents), len(want))
	}
	for i, w := range want {
		in := m.Incidents[i]
		if in.ID != w.id || in.Name != w.name || in.Active || len(in.Impacts) != len(w.impacts) || len(in.SickAgents) != w.sick {
			t.Errorf("incident %d = %+v, want %+v", i, in, w)
		}
		for target, pct := range w.impacts {
			if impact(in, target) != pct {
				t.Errorf("incident %s: impact on %s = %v, want %v", in.ID, target, impact(in, target), pct)
			}
		}
	}
	if !slices.Equal(m.Incidents[0].Days, []string{"tuesday"}) {
		t.Errorf("the Lugano outage is a Tuesday incident, got %v", m.Incidents[0].Days)
	}
	sickTeams := map[string]bool{}
	for _, id := range m.Incidents[2].SickAgents {
		sickTeams[m.Agents[m.agentIndex(id)].TeamID] = true
	}
	if len(sickTeams) != 5 {
		t.Errorf("the flu wave hits %d teams, want all 5", len(sickTeams))
	}
}

func TestCloneIsDeep(t *testing.T) {
	m := DefaultModel()
	c := m.Clone()
	if !reflect.DeepEqual(m, c) {
		t.Fatal("clone differs from the original")
	}
	c.Agents[0].Skills["lang:de"] = 1
	c.VirtualQueues[0].Rings[0].RequiredSkills[0] = "x"
	c.VirtualQueues[0].Channels[0] = ChannelChat
	c.PlanningGroups[0].VirtualQueues[0] = "x"
	c.WorkPlans[0].Saturday.EveryNWeeks = 9
	c.WorkPlans[0].Rotation[0].Label = "x"
	c.Incidents[2].SickAgents[0] = "x"
	c.Incidents[0].Impacts[0].VolumePct = 1
	if !reflect.DeepEqual(m, DefaultModel()) {
		t.Fatal("changing the clone changed the original")
	}
}

func TestValidateReportsBrokenReferences(t *testing.T) {
	m := DefaultModel()
	m.VirtualQueues[0].Rings[0].RequiredSkills = []string{"lang:xx"}
	m.VirtualQueues[1].Rings[2].OverflowVQ = VQMobileBillingDE
	m.VirtualQueues[2].AHTSec = 0
	m.PlanningGroups[0].ShrinkagePct = 120
	m.Agents[0].Skills["billing"] = 9
	m.Agents[1].WorkPlanID = "WP_NONE"
	m.Incidents[0].Impacts[0].TargetID = "PG_NONE"
	err := m.Validate()
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Validate = %v, want ErrInvalid", err)
	}
	for _, want := range []string{"lang:xx", "overflow", "handle time", "shrinkage", "proficiency 9", "zh-tech-02", "PG_NONE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func TestModelRoundTripsThroughJSON(t *testing.T) {
	m := DefaultModel()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back Model
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m, back) {
		t.Fatal("model changed in a JSON round trip")
	}
	for _, key := range []string{`"virtual_queues"`, `"planning_group_id"`, `"min_proficiency"`, `"overflow_vq"`, `"saturday_turnus"`, `"volume_pct"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("JSON lacks the key %s", key)
		}
	}
}
