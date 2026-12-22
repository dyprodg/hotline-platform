package wfm

import (
	"errors"
	"fmt"
	"slices"
)

// Identifiers of the seeded model.
const (
	PGTechVoice         = "PG_TECH_VOICE"
	PGCommercialOmni    = "PG_COMMERCIAL_OMNI"
	PGRetentionVIP      = "PG_RETENTION_VIP"
	PGWrittenBackoffice = "PG_WRITTEN_BACKOFFICE"

	VQFiberTechDE     = "VQ_FIBER_TECH_DE"
	VQMobileBillingDE = "VQ_MOBILE_BILLING_DE"
	VQFrOmni          = "VQ_FR_OMNI"
	VQItOmni          = "VQ_IT_OMNI"
	VQRetention       = "VQ_RETENTION"
	VQBusinessVIP     = "VQ_BUSINESS_VIP"
	VQL2Escalation    = "VQ_L2_ESCALATION"
	VQWrittenInbox    = "VQ_WRITTEN_INBOX"

	WPFulltimeRotation3W = "WP_FULLTIME_ROTATION_3W"
	WPParttime60         = "WP_PARTTIME_60"
	WPExpertDay          = "WP_EXPERT_DAY"
	WPOmniRotation2W     = "WP_OMNI_ROTATION_2W"

	IncidentFiberOutageLugano = "fiber_outage_lugano"
	IncidentDoubleBilling     = "double_billing_wave"
	IncidentFluWave           = "flu_wave_sick"
	IncidentBlackFriday       = "black_friday_promo"
	IncidentVIPOutage         = "vip_enterprise_outage"
)

// Model is the whole configuration of the workforce: the four layers plus
// teams, agents and incident presets.
type Model struct {
	Skills         []Skill          `json:"skills"`
	VirtualQueues  []VirtualQueue   `json:"virtual_queues"`
	PlanningGroups []PlanningGroup  `json:"planning_groups"`
	WorkPlans      []WorkPlan       `json:"work_plans"`
	Teams          []Team           `json:"teams"`
	Agents         []WFMAgent       `json:"agents"`
	Incidents      []IncidentPreset `json:"incidents"`
}

// DefaultModel returns the seeded model of HelvetiaTel AG: 14 skills, 8
// virtual queues, 4 planning groups, 4 work plans, 5 teams with 56 agents
// and 5 incident presets. Every call returns a fresh copy.
func DefaultModel() Model {
	return Model{
		Skills:         defaultSkills(),
		VirtualQueues:  defaultVirtualQueues(),
		PlanningGroups: defaultPlanningGroups(),
		WorkPlans:      defaultWorkPlans(),
		Teams:          defaultTeams(),
		Agents:         defaultAgents(),
		Incidents:      defaultIncidents(),
	}
}

// Clone returns a deep copy of the model.
func (m *Model) Clone() Model {
	out := Model{
		Skills:         slices.Clone(m.Skills),
		PlanningGroups: make([]PlanningGroup, len(m.PlanningGroups)),
		VirtualQueues:  make([]VirtualQueue, len(m.VirtualQueues)),
		WorkPlans:      make([]WorkPlan, len(m.WorkPlans)),
		Teams:          slices.Clone(m.Teams),
		Agents:         make([]WFMAgent, len(m.Agents)),
		Incidents:      make([]IncidentPreset, len(m.Incidents)),
	}
	for i := range m.VirtualQueues {
		out.VirtualQueues[i] = cloneVQ(&m.VirtualQueues[i])
	}
	for i := range m.PlanningGroups {
		out.PlanningGroups[i] = clonePG(&m.PlanningGroups[i])
	}
	for i := range m.WorkPlans {
		wp := m.WorkPlans[i]
		wp.Rotation = slices.Clone(wp.Rotation)
		wp.Days = slices.Clone(wp.Days)
		if wp.Saturday != nil {
			sat := *wp.Saturday
			wp.Saturday = &sat
		}
		out.WorkPlans[i] = wp
	}
	for i := range m.Agents {
		out.Agents[i] = cloneAgent(&m.Agents[i])
	}
	for i := range m.Incidents {
		out.Incidents[i] = cloneIncident(&m.Incidents[i])
	}
	return out
}

func cloneVQ(q *VirtualQueue) VirtualQueue {
	out := *q
	out.Channels = slices.Clone(q.Channels)
	out.RequiredSkills = slices.Clone(q.RequiredSkills)
	out.OptionalSkills = slices.Clone(q.OptionalSkills)
	out.Rings = cloneRings(q.Rings)
	return out
}

func cloneRings(rings []BullseyeRing) []BullseyeRing {
	out := make([]BullseyeRing, len(rings))
	for i, r := range rings {
		r.RequiredSkills = slices.Clone(r.RequiredSkills)
		out[i] = r
	}
	return out
}

func clonePG(g *PlanningGroup) PlanningGroup {
	out := *g
	out.VirtualQueues = slices.Clone(g.VirtualQueues)
	return out
}

func cloneAgent(a *WFMAgent) WFMAgent {
	out := *a
	out.Skills = make(map[string]int, len(a.Skills))
	for k, v := range a.Skills {
		out.Skills[k] = v
	}
	return out
}

func cloneIncident(in *IncidentPreset) IncidentPreset {
	out := *in
	out.Days = slices.Clone(in.Days)
	out.Impacts = slices.Clone(in.Impacts)
	out.SickAgents = slices.Clone(in.SickAgents)
	return out
}

func (m *Model) skillIndex(id string) int {
	return slices.IndexFunc(m.Skills, func(s Skill) bool { return s.ID == id })
}

func (m *Model) vqIndex(id string) int {
	return slices.IndexFunc(m.VirtualQueues, func(q VirtualQueue) bool { return q.ID == id })
}

func (m *Model) pgIndex(id string) int {
	return slices.IndexFunc(m.PlanningGroups, func(g PlanningGroup) bool { return g.ID == id })
}

func (m *Model) planIndex(id string) int {
	return slices.IndexFunc(m.WorkPlans, func(p WorkPlan) bool { return p.ID == id })
}

func (m *Model) agentIndex(id string) int {
	return slices.IndexFunc(m.Agents, func(a WFMAgent) bool { return a.ID == id })
}

func (m *Model) incidentIndex(id string) int {
	return slices.IndexFunc(m.Incidents, func(in IncidentPreset) bool { return in.ID == id })
}

// writtenPG returns the index of the planning group that holds nothing but
// written queues, or -1. Agents in a written block work for that group.
func (m *Model) writtenPG() int {
	return slices.IndexFunc(m.PlanningGroups, func(g PlanningGroup) bool {
		if len(g.VirtualQueues) == 0 {
			return false
		}
		for _, id := range g.VirtualQueues {
			if i := m.vqIndex(id); i < 0 || !m.VirtualQueues[i].WrittenOnly() {
				return false
			}
		}
		return true
	})
}

// ActiveIncidents returns the ids of the incidents that are switched on.
func (m *Model) ActiveIncidents() []string {
	out := []string{}
	for _, in := range m.Incidents {
		if in.Active {
			out = append(out, in.ID)
		}
	}
	return out
}

// Validate checks that the layers of the model refer to each other
// correctly and that every figure is in range. It reports every problem.
func (m *Model) Validate() error {
	var errs []error
	add := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...))
	}
	seen := map[string]bool{}
	unique := func(kind, id string) {
		if id == "" || seen[kind+"/"+id] {
			add("%s %q: id is empty or used twice", kind, id)
		}
		seen[kind+"/"+id] = true
	}
	skills := func(owner string, ids []string) {
		for _, id := range ids {
			if m.skillIndex(id) < 0 {
				add("%s: unknown skill %q", owner, id)
			}
		}
	}
	for _, s := range m.Skills {
		unique("skill", s.ID)
	}
	for _, g := range m.PlanningGroups {
		unique("planning group", g.ID)
		if g.ShrinkagePct < 0 || g.ShrinkagePct > 90 {
			add("planning group %s: shrinkage must be between 0 and 90 percent", g.ID)
		}
		if g.ServiceLevelPct <= 0 || g.ServiceLevelPct > 100 || g.ServiceLevelSec <= 0 {
			add("planning group %s: service level needs a target in (0,100] and a positive threshold", g.ID)
		}
		if g.MaxOccupancyPct <= 0 || g.MaxOccupancyPct > 100 {
			add("planning group %s: max occupancy must be in (0,100]", g.ID)
		}
		for _, id := range g.VirtualQueues {
			if i := m.vqIndex(id); i < 0 || m.VirtualQueues[i].PlanningGroupID != g.ID {
				add("planning group %s: virtual queue %q is unknown or belongs elsewhere", g.ID, id)
			}
		}
	}
	for i := range m.VirtualQueues {
		q := &m.VirtualQueues[i]
		unique("virtual queue", q.ID)
		g := m.pgIndex(q.PlanningGroupID)
		if g < 0 || !slices.Contains(m.PlanningGroups[g].VirtualQueues, q.ID) {
			add("virtual queue %s: not listed in planning group %q", q.ID, q.PlanningGroupID)
		}
		if q.ServiceLevelPct <= 0 || q.ServiceLevelPct > 100 || q.ServiceLevelSec <= 0 {
			add("virtual queue %s: service level needs a target in (0,100] and a positive threshold", q.ID)
		}
		if q.AHTSec <= 0 || q.AHTSec > 4*3600 {
			add("virtual queue %s: handle time must be between 1 second and 4 hours", q.ID)
		}
		if q.DailyVolume < 0 || q.DailyVolume > 1e6 || q.SaturdayFactor < 0 || q.SaturdayFactor > 1 {
			add("virtual queue %s: daily volume must be 0 to 1,000,000 and the Saturday factor 0 to 1", q.ID)
		}
		if q.Priority < 1 || q.Priority > 10 || len(q.Channels) == 0 {
			add("virtual queue %s: needs a priority from 1 to 10 and a channel", q.ID)
		}
		skills("virtual queue "+q.ID, q.RequiredSkills)
		skills("virtual queue "+q.ID, q.OptionalSkills)
		m.validateRings(q, add)
	}
	for _, p := range m.WorkPlans {
		unique("work plan", p.ID)
		if len(p.Rotation) == 0 || p.WeeklyHours <= 0 || p.WeeklyHours > 42 {
			add("work plan %s: needs a rotation and weekly hours up to 42", p.ID)
		}
		for _, sh := range p.Rotation {
			if sh.StartMin < gridStart || sh.EndMin > gridEnd || sh.EndMin <= sh.StartMin ||
				sh.StartMin%IntervalMin != 0 || sh.EndMin%IntervalMin != 0 {
				add("work plan %s: shift %s must lie on the 15-minute grid between 07:00 and 19:00", p.ID, sh.Label)
			}
		}
		for _, d := range p.Days {
			if dayIndex(d) < 0 {
				add("work plan %s: unknown day %q", p.ID, d)
			}
		}
	}
	teams := map[string]bool{}
	for _, t := range m.Teams {
		unique("team", t.ID)
		teams[t.ID] = true
	}
	for _, a := range m.Agents {
		unique("agent", a.ID)
		if !teams[a.TeamID] || m.pgIndex(a.PlanningGroupID) < 0 || m.planIndex(a.WorkPlanID) < 0 {
			add("agent %s: unknown team, planning group or work plan", a.ID)
		}
		for sk, lvl := range a.Skills {
			if m.skillIndex(sk) < 0 || lvl < MinProficiency || lvl > MaxProficiency {
				add("agent %s: skill %q with proficiency %d is unknown or out of range", a.ID, sk, lvl)
			}
		}
	}
	for _, in := range m.Incidents {
		unique("incident", in.ID)
		for _, d := range in.Days {
			if dayIndex(d) < 0 {
				add("incident %s: unknown day %q", in.ID, d)
			}
		}
		for _, imp := range in.Impacts {
			known := imp.TargetType == TargetPlanningGroup && m.pgIndex(imp.TargetID) >= 0 ||
				imp.TargetType == TargetVirtualQueue && m.vqIndex(imp.TargetID) >= 0
			if !known || imp.VolumePct < -100 {
				add("incident %s: impact on %s %q is unknown or below -100 percent", in.ID, imp.TargetType, imp.TargetID)
			}
		}
		for _, id := range in.SickAgents {
			if m.agentIndex(id) < 0 {
				add("incident %s: unknown agent %q", in.ID, id)
			}
		}
	}
	return errors.Join(errs...)
}

func (m *Model) validateRings(q *VirtualQueue, add func(string, ...any)) {
	if len(q.Rings) == 0 {
		add("virtual queue %s: at least one ring is required", q.ID)
	}
	for i, r := range q.Rings {
		last := i == len(q.Rings)-1
		if r.Ring != i+1 {
			add("virtual queue %s: rings must be numbered from 1 without gaps", q.ID)
		}
		if r.MinProficiency < MinProficiency || r.MinProficiency > MaxProficiency || len(r.RequiredSkills) == 0 {
			add("virtual queue %s ring %d: needs a skill and a proficiency from 1 to 5", q.ID, r.Ring)
		}
		for _, id := range r.RequiredSkills {
			if m.skillIndex(id) < 0 {
				add("virtual queue %s ring %d: unknown skill %q", q.ID, r.Ring, id)
			}
		}
		if i == 0 && r.FromSec != 0 || i > 0 && r.FromSec != q.Rings[i-1].ToSec {
			add("virtual queue %s ring %d: must start where the ring before ends", q.ID, r.Ring)
		}
		if last && r.ToSec != 0 || !last && r.ToSec <= r.FromSec {
			add("virtual queue %s ring %d: only the last ring is open-ended", q.ID, r.Ring)
		}
		if r.OverflowVQ != "" && (!last || r.OverflowVQ == q.ID || m.vqIndex(r.OverflowVQ) < 0) {
			add("virtual queue %s ring %d: overflow needs another known queue and the last ring", q.ID, r.Ring)
		}
	}
}

func defaultSkills() []Skill {
	return []Skill{
		{"lang:de", "German", CategoryLanguage, "Conversations in German and Swiss German"},
		{"lang:fr", "French", CategoryLanguage, "Conversations in French"},
		{"lang:it", "Italian", CategoryLanguage, "Conversations in Italian"},
		{"lang:en", "English", CategoryLanguage, "Conversations in English"},
		{"tech_fiber", "Fiber and internet", CategoryProduct, "Fiber line, router and Wi-Fi faults"},
		{"tech_tv", "TV and streaming", CategoryProduct, "TV box, replay and streaming faults"},
		{"mobile_ops", "Mobile operations", CategoryProduct, "SIM, eSIM, roaming and number porting"},
		{"billing", "Billing", CategoryProduct, "Invoices, credits and payment plans"},
		{"dunning", "Dunning", CategoryProduct, "Reminders, blocks and debt collection"},
		{"retention", "Retention", CategoryProduct, "Cancellations, win-back and contract renewal"},
		{"business_vip", "Business and VIP", CategoryProduct, "Business customers and key accounts"},
		{"onboarding", "Onboarding", CategoryProduct, "New connections, moves and activation"},
		{"written_mail", "Written cases", CategoryGovernance, "E-mail, letters and contact forms"},
		{"l2_approval", "Second-level approval", CategoryGovernance, "Four-eyes approvals and escalations"},
	}
}

// rings builds the three bullseye rings of a queue: experts in every skill
// first, then anyone solid in the required skills, then anyone who has them
// at all plus the backup queue.
func rings(required, optional []string, overflow string) []BullseyeRing {
	all := append(slices.Clone(required), optional...)
	return []BullseyeRing{
		{Ring: 1, FromSec: 0, ToSec: 20, MinProficiency: 4, RequiredSkills: all},
		{Ring: 2, FromSec: 20, ToSec: 60, MinProficiency: 2, RequiredSkills: slices.Clone(required)},
		{Ring: 3, FromSec: 60, ToSec: 0, MinProficiency: 1, RequiredSkills: slices.Clone(required), OverflowVQ: overflow},
	}
}

func defaultVirtualQueues() []VirtualQueue {
	type row struct {
		id, name, pg string
		channels     []Channel
		slPct        float64
		slSec        int
		priority     int
		aht          int
		volume       float64
		saturday     float64
		required     []string
		optional     []string
		overflow     string
	}
	voice := []Channel{ChannelVoice}
	omni := []Channel{ChannelVoice, ChannelChat}
	rows := []row{
		{VQFiberTechDE, "Fiber and TV support (German)", PGTechVoice, voice, 80, 20, 3, 390, 530, 0.10,
			[]string{"lang:de", "tech_fiber"}, []string{"tech_tv"}, VQL2Escalation},
		{VQMobileBillingDE, "Mobile and billing (German)", PGCommercialOmni, voice, 80, 20, 2, 300, 530, 0.09,
			[]string{"lang:de", "billing"}, []string{"mobile_ops"}, VQRetention},
		{VQFrOmni, "Romandie service (French)", PGCommercialOmni, omni, 80, 25, 2, 330, 305, 0.09,
			[]string{"lang:fr"}, []string{"billing"}, VQMobileBillingDE},
		{VQItOmni, "Ticino service (Italian)", PGCommercialOmni, omni, 80, 25, 2, 330, 155, 0.09,
			[]string{"lang:it"}, []string{"billing"}, VQFrOmni},
		{VQRetention, "Cancellation and retention", PGRetentionVIP, voice, 85, 20, 4, 480, 115, 0.09,
			[]string{"retention"}, []string{"billing"}, VQMobileBillingDE},
		{VQBusinessVIP, "Business and VIP desk", PGRetentionVIP, voice, 90, 15, 5, 420, 95, 0,
			[]string{"business_vip"}, []string{"lang:en"}, VQL2Escalation},
		{VQL2Escalation, "Second-level escalation", PGTechVoice, []Channel{ChannelVoice, ChannelCase}, 85, 30, 4, 540, 85, 0,
			[]string{"l2_approval"}, []string{"tech_fiber"}, VQBusinessVIP},
		{VQWrittenInbox, "Written inbox", PGWrittenBackoffice, []Channel{ChannelWritten}, 95, 4 * 3600, 1, 420, 230, 0,
			[]string{"written_mail"}, []string{"billing"}, ""},
	}
	out := make([]VirtualQueue, len(rows))
	for i, r := range rows {
		out[i] = VirtualQueue{
			ID: r.id, Name: r.name, PlanningGroupID: r.pg, Channels: r.channels,
			ServiceLevelPct: r.slPct, ServiceLevelSec: r.slSec, Priority: r.priority, AHTSec: r.aht,
			DailyVolume: r.volume, SaturdayFactor: r.saturday,
			RequiredSkills: r.required, OptionalSkills: r.optional,
			Rings: rings(r.required, r.optional, r.overflow),
		}
	}
	return out
}

func defaultPlanningGroups() []PlanningGroup {
	return []PlanningGroup{
		{PGTechVoice, "Technical voice", []string{VQFiberTechDE, VQL2Escalation}, 28, 80, 20, 88},
		{PGCommercialOmni, "Commercial omnichannel", []string{VQMobileBillingDE, VQFrOmni, VQItOmni}, 26, 80, 20, 88},
		{PGRetentionVIP, "Retention and VIP", []string{VQRetention, VQBusinessVIP}, 25, 88, 15, 85},
		{PGWrittenBackoffice, "Written back office", []string{VQWrittenInbox}, 22, 95, 4 * 3600, 90},
	}
}

func pattern(week int, label, start, end string) ShiftPattern {
	return ShiftPattern{Week: week, Label: label, Start: start, End: end, StartMin: mustClock(start), EndMin: mustClock(end)}
}

func defaultWorkPlans() []WorkPlan {
	weekdays := func() []string { return slices.Clone(Days[:saturday]) }
	return []WorkPlan{
		{
			ID: WPFulltimeRotation3W, Name: "Full time, three-week rotation",
			Description: "Early, mid and late week in turn. One Saturday in three weeks, " +
				"made up for by a half day so the week stays within 42 hours.",
			WeeklyHours: 42, FTEPct: 100,
			Rotation: []ShiftPattern{
				pattern(0, "early", "07:00", "16:00"),
				pattern(1, "mid", "08:30", "17:30"),
				pattern(2, "late", "10:00", "19:00"),
			},
			Days: weekdays(), LunchMin: 45, PaidBreaks: 2, PaidBreakMin: 15,
			Saturday: &SaturdayRule{
				EveryNWeeks: 3, RotationWeek: 0, Start: "08:00", End: "13:00",
				StartMin: mustClock("08:00"), EndMin: mustClock("13:00"), CompensationMin: 240,
			},
		},
		{
			ID: WPParttime60, Name: "Part time 60 %",
			Description: "Mornings from Monday to Friday, covering the first peak of the day.",
			WeeklyHours: 25.2, FTEPct: 60,
			Rotation: []ShiftPattern{pattern(0, "morning", "08:00", "13:00")},
			Days:     weekdays(), PaidBreaks: 1, PaidBreakMin: 15,
		},
		{
			ID: WPExpertDay, Name: "Expert day shift",
			Description: "Fixed day shift for second-level and VIP specialists.",
			WeeklyHours: 42, FTEPct: 100,
			Rotation: []ShiftPattern{pattern(0, "day", "08:00", "17:00")},
			Days:     weekdays(), LunchMin: 45, PaidBreaks: 2, PaidBreakMin: 15,
		},
		{
			ID: WPOmniRotation2W, Name: "Omnichannel, two-week rotation",
			Description: "Early and late week in turn, with 90 minutes of written back-office work every day.",
			WeeklyHours: 42, FTEPct: 100,
			Rotation: []ShiftPattern{
				pattern(0, "early", "07:30", "16:30"),
				pattern(1, "late", "09:30", "18:30"),
			},
			Days: weekdays(), LunchMin: 45, PaidBreaks: 2, PaidBreakMin: 15, WrittenBlockMin: 90,
		},
	}
}

func defaultTeams() []Team {
	return []Team{
		{"zh-tech", "Zurich Tech", "Zurich", "de"},
		{"bs-mobile", "Basel Mobile", "Basel", "de"},
		{"ls-romandie", "Lausanne Romandie", "Lausanne", "fr"},
		{"lu-ticino", "Lugano Ticino", "Lugano", "it"},
		{"ch-vip-l2", "VIP and Second Level", "Bern", "de"},
	}
}

func defaultIncidents() []IncidentPreset {
	pg := func(id string, pct float64) IncidentImpact {
		return IncidentImpact{TargetType: TargetPlanningGroup, TargetID: id, VolumePct: pct}
	}
	vq := func(id string, pct float64) IncidentImpact {
		return IncidentImpact{TargetType: TargetVirtualQueue, TargetID: id, VolumePct: pct}
	}
	return []IncidentPreset{
		{
			ID: IncidentFiberOutageLugano, Name: "Fiber Outage Ticino/Lugano",
			Description: "A cut backbone fiber near Lugano takes internet and TV down in the Sottoceneri for the whole Tuesday.",
			Days:        []string{"tuesday"},
			Impacts:     []IncidentImpact{pg(PGTechVoice, 350), vq(VQItOmni, 180)},
			SickAgents:  []string{},
		},
		{
			ID: IncidentDoubleBilling, Name: "Double Billing Run Error",
			Description: "The monthly billing run charged a part of the customers twice; calls and e-mails pour in from Monday to Wednesday.",
			Days:        []string{"monday", "tuesday", "wednesday"},
			Impacts:     []IncidentImpact{pg(PGCommercialOmni, 240), pg(PGWrittenBackoffice, 150)},
			SickAgents:  []string{},
		},
		{
			ID: IncidentFluWave, Name: "Winter Flu Wave (6 Agents Sick)",
			Description: "Six agents across all five teams call in sick for the week.",
			Days:        []string{},
			Impacts:     []IncidentImpact{},
			SickAgents: []string{
				"zh-tech-03", "zh-tech-09", "bs-mobile-04", "ls-romandie-02", "lu-ticino-05", "ch-vip-l2-07",
			},
		},
		{
			ID: IncidentBlackFriday, Name: "Kombi Quattro Promo Campaign",
			Description: "A heavily advertised bundle promotion drives orders, plan changes and counter-offers from Thursday to Saturday.",
			Days:        []string{"thursday", "friday", "saturday"},
			Impacts:     []IncidentImpact{pg(PGCommercialOmni, 160), pg(PGRetentionVIP, 140)},
			SickAgents:  []string{},
		},
		{
			ID: IncidentVIPOutage, Name: "Enterprise MPLS/SIP Incident",
			Description: "A core router fault cuts MPLS and SIP trunks of business customers on Wednesday from 08:00 to 14:00.",
			Days:        []string{"wednesday"},
			StartMin:    8 * 60, EndMin: 14 * 60,
			Impacts:    []IncidentImpact{pg(PGRetentionVIP, 300), pg(PGTechVoice, 200)},
			SickAgents: []string{},
		},
	}
}
