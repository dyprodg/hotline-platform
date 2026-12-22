package wfm

import "fmt"

// sk is a short name for the skill map of an agent in the table below.
type sk = map[string]int

// agentRow is one line of the roster. The id is derived from the team and
// the position in it.
type agentRow struct {
	name   string
	pg     string
	plan   string
	offset int
	// saturday marks agents in the Saturday rotation of their work plan.
	saturday bool
	skills   sk
}

// defaultAgents returns the 56 synthetic agents of HelvetiaTel AG: Zurich
// Tech 14, Basel Mobile 14, Lausanne Romandie 10, Lugano Ticino 8 and the
// VIP and second-level team 10.
func defaultAgents() []WFMAgent {
	const (
		rot  = WPFulltimeRotation3W
		part = WPParttime60
		day  = WPExpertDay
		omni = WPOmniRotation2W
	)
	teams := []struct {
		id, site string
		rows     []agentRow
	}{
		{"zh-tech", "Zurich", []agentRow{
			{"Reto Brunner", PGTechVoice, rot, 0, true, sk{"lang:de": 5, "lang:en": 3, "tech_fiber": 5, "tech_tv": 4, "onboarding": 3}},
			{"Selina Keller", PGTechVoice, rot, 1, true, sk{"lang:de": 5, "lang:fr": 2, "tech_fiber": 4, "tech_tv": 5, "mobile_ops": 2}},
			{"Lukas Widmer", PGTechVoice, rot, 2, true, sk{"lang:de": 5, "tech_fiber": 4, "tech_tv": 4, "billing": 2}},
			{"Nadja Steiner", PGTechVoice, rot, 0, true, sk{"lang:de": 5, "lang:en": 4, "tech_fiber": 5, "tech_tv": 3, "l2_approval": 2}},
			{"Fabian Gerber", PGTechVoice, rot, 1, true, sk{"lang:de": 5, "tech_fiber": 3, "tech_tv": 4, "onboarding": 4}},
			{"Corinne Bachmann", PGTechVoice, rot, 2, true, sk{"lang:de": 5, "lang:it": 2, "tech_fiber": 4, "tech_tv": 4, "written_mail": 2}},
			{"Pascal Wyss", PGTechVoice, rot, 0, true, sk{"lang:de": 5, "tech_fiber": 3, "tech_tv": 3, "mobile_ops": 3}},
			{"Livia Zimmermann", PGTechVoice, rot, 1, true, sk{"lang:de": 4, "lang:en": 3, "tech_fiber": 4, "tech_tv": 2, "billing": 2}},
			{"Jonas Marti", PGTechVoice, rot, 2, true, sk{"lang:de": 5, "tech_fiber": 2, "tech_tv": 3, "onboarding": 3}},
			{"Sandra Frei", PGTechVoice, rot, 0, true, sk{"lang:de": 5, "lang:fr": 3, "tech_fiber": 5, "tech_tv": 5, "l2_approval": 3}},
			{"Urs Baumann", PGTechVoice, part, 0, false, sk{"lang:de": 5, "tech_fiber": 3, "tech_tv": 4}},
			{"Martina Suter", PGTechVoice, part, 0, false, sk{"lang:de": 5, "tech_fiber": 4, "tech_tv": 3, "onboarding": 2}},
			{"Beat Kunz", PGTechVoice, day, 0, false, sk{"lang:de": 5, "lang:en": 4, "tech_fiber": 5, "tech_tv": 5, "l2_approval": 4, "business_vip": 2}},
			{"Daniela Roth", PGTechVoice, day, 0, false, sk{"lang:de": 5, "lang:fr": 3, "tech_fiber": 5, "tech_tv": 4, "l2_approval": 4, "written_mail": 3}},
		}},
		{"bs-mobile", "Basel", []agentRow{
			{"Tobias Meier", PGCommercialOmni, rot, 0, true, sk{"lang:de": 5, "lang:en": 3, "billing": 5, "mobile_ops": 5, "dunning": 3}},
			{"Melanie Huber", PGCommercialOmni, rot, 1, true, sk{"lang:de": 5, "lang:fr": 2, "billing": 4, "mobile_ops": 4, "onboarding": 3}},
			{"Dominik Schmid", PGCommercialOmni, rot, 2, true, sk{"lang:de": 5, "billing": 4, "mobile_ops": 5, "retention": 2}},
			{"Carla Fischer", PGCommercialOmni, rot, 0, true, sk{"lang:de": 5, "lang:it": 3, "billing": 5, "mobile_ops": 3, "dunning": 4}},
			{"Simon Graf", PGCommercialOmni, rot, 1, true, sk{"lang:de": 5, "billing": 3, "mobile_ops": 4, "onboarding": 4}},
			{"Petra Moser", PGCommercialOmni, omni, 0, false, sk{"lang:de": 5, "lang:fr": 3, "billing": 4, "mobile_ops": 4, "written_mail": 4}},
			{"Yannick Bieri", PGCommercialOmni, omni, 1, false, sk{"lang:de": 5, "lang:en": 3, "billing": 4, "mobile_ops": 3, "written_mail": 4, "dunning": 3}},
			{"Ramona Lehmann", PGCommercialOmni, part, 0, false, sk{"lang:de": 5, "billing": 3, "mobile_ops": 3}},
			{"Marcel Hofer", PGCommercialOmni, part, 0, false, sk{"lang:de": 5, "billing": 4, "mobile_ops": 2, "dunning": 2}},
			{"Stefanie Aebi", PGRetentionVIP, rot, 0, true, sk{"lang:de": 5, "lang:fr": 3, "retention": 5, "billing": 4, "dunning": 3}},
			{"Adrian Kaufmann", PGRetentionVIP, rot, 1, true, sk{"lang:de": 5, "retention": 4, "billing": 4, "mobile_ops": 3}},
			{"Rahel Tanner", PGRetentionVIP, rot, 2, true, sk{"lang:de": 5, "lang:en": 3, "retention": 5, "billing": 3, "dunning": 4}},
			{"Monika Egli", PGWrittenBackoffice, rot, 0, false, sk{"lang:de": 5, "lang:fr": 2, "written_mail": 5, "billing": 4, "dunning": 4}},
			{"Heinz Schaerer", PGWrittenBackoffice, part, 0, false, sk{"lang:de": 5, "written_mail": 4, "billing": 3}},
		}},
		{"ls-romandie", "Lausanne", []agentRow{
			{"Camille Favre", PGCommercialOmni, omni, 0, false, sk{"lang:fr": 5, "lang:de": 3, "billing": 5, "mobile_ops": 4, "written_mail": 4}},
			{"Julien Rochat", PGCommercialOmni, omni, 1, false, sk{"lang:fr": 5, "lang:en": 3, "billing": 4, "mobile_ops": 4, "written_mail": 3}},
			{"Elodie Pittet", PGCommercialOmni, omni, 0, false, sk{"lang:fr": 5, "lang:de": 2, "billing": 4, "tech_fiber": 3, "written_mail": 4}},
			{"Mathieu Bovet", PGCommercialOmni, omni, 1, false, sk{"lang:fr": 5, "lang:it": 2, "billing": 3, "mobile_ops": 5, "written_mail": 3}},
			{"Aurelie Chappuis", PGCommercialOmni, omni, 0, false, sk{"lang:fr": 5, "lang:de": 3, "billing": 5, "retention": 3, "written_mail": 5}},
			{"Sebastien Monnier", PGCommercialOmni, rot, 0, true, sk{"lang:fr": 5, "lang:de": 2, "billing": 4, "tech_fiber": 4, "tech_tv": 3}},
			{"Laetitia Jaquier", PGCommercialOmni, rot, 1, true, sk{"lang:fr": 5, "lang:en": 2, "billing": 4, "mobile_ops": 3, "retention": 3}},
			{"Olivier Cuendet", PGCommercialOmni, rot, 2, true, sk{"lang:fr": 5, "lang:de": 4, "billing": 3, "tech_fiber": 3, "onboarding": 3}},
			{"Nathalie Dubuis", PGCommercialOmni, part, 0, false, sk{"lang:fr": 5, "billing": 3, "mobile_ops": 3}},
			{"Pauline Reymond", PGWrittenBackoffice, part, 0, false, sk{"lang:fr": 5, "lang:de": 2, "written_mail": 5, "billing": 3}},
		}},
		{"lu-ticino", "Lugano", []agentRow{
			{"Giulia Bernasconi", PGCommercialOmni, omni, 1, false, sk{"lang:it": 5, "lang:de": 3, "billing": 5, "mobile_ops": 4, "written_mail": 4}},
			{"Matteo Bianchi", PGCommercialOmni, omni, 0, false, sk{"lang:it": 5, "lang:fr": 3, "billing": 4, "tech_fiber": 3, "written_mail": 3}},
			{"Chiara Rossi", PGCommercialOmni, omni, 1, false, sk{"lang:it": 5, "lang:de": 2, "billing": 4, "mobile_ops": 4, "written_mail": 4}},
			{"Davide Ferrari", PGCommercialOmni, rot, 0, true, sk{"lang:it": 5, "lang:fr": 2, "billing": 4, "tech_fiber": 4, "tech_tv": 3}},
			{"Elisa Lombardi", PGCommercialOmni, rot, 1, true, sk{"lang:it": 5, "lang:de": 3, "billing": 3, "mobile_ops": 4, "retention": 2}},
			{"Luca Pedrazzini", PGCommercialOmni, rot, 2, true, sk{"lang:it": 5, "lang:en": 3, "billing": 4, "tech_fiber": 3, "onboarding": 3}},
			{"Sara Cattaneo", PGCommercialOmni, part, 0, false, sk{"lang:it": 5, "billing": 3, "mobile_ops": 3}},
			{"Alessio Galli", PGWrittenBackoffice, rot, 2, false, sk{"lang:it": 5, "lang:de": 3, "lang:fr": 3, "written_mail": 5, "billing": 4}},
		}},
		{"ch-vip-l2", "Bern", []agentRow{
			{"Markus Lehner", PGTechVoice, day, 0, false, sk{"lang:de": 5, "lang:en": 4, "l2_approval": 5, "tech_fiber": 5, "tech_tv": 4, "billing": 3}},
			{"Regula Stucki", PGTechVoice, day, 0, false, sk{"lang:de": 5, "lang:fr": 4, "l2_approval": 5, "tech_fiber": 4, "billing": 4, "dunning": 3}},
			{"Thierry Aubert", PGTechVoice, day, 0, false, sk{"lang:fr": 5, "lang:de": 4, "l2_approval": 4, "tech_fiber": 4, "tech_tv": 4}},
			{"Franca Soldati", PGTechVoice, day, 0, false, sk{"lang:it": 5, "lang:de": 4, "l2_approval": 4, "tech_fiber": 4, "mobile_ops": 4}},
			{"Christoph Vogel", PGRetentionVIP, day, 0, false, sk{"lang:de": 5, "lang:en": 5, "business_vip": 5, "l2_approval": 3, "retention": 3}},
			{"Isabelle Perret", PGRetentionVIP, day, 0, false, sk{"lang:fr": 5, "lang:de": 4, "lang:en": 4, "business_vip": 5, "billing": 4}},
			{"Andreas Wenger", PGRetentionVIP, day, 0, false, sk{"lang:de": 5, "lang:en": 4, "business_vip": 4, "tech_fiber": 3, "l2_approval": 2}},
			{"Simone Arnold", PGRetentionVIP, rot, 0, true, sk{"lang:de": 5, "lang:en": 4, "business_vip": 4, "retention": 4, "billing": 3}},
			{"Patrick Loosli", PGRetentionVIP, rot, 1, true, sk{"lang:de": 5, "lang:fr": 3, "lang:en": 3, "business_vip": 4, "retention": 4, "billing": 4}},
			{"Vanessa Imhof", PGRetentionVIP, rot, 2, true, sk{"lang:de": 5, "lang:en": 3, "business_vip": 5, "retention": 3, "billing": 3}},
		}},
	}
	var out []WFMAgent
	for _, t := range teams {
		for i, r := range t.rows {
			out = append(out, WFMAgent{
				ID: fmt.Sprintf("%s-%02d", t.id, i+1), Name: r.name, TeamID: t.id, Site: t.site,
				PlanningGroupID: r.pg, WorkPlanID: r.plan, RotationOffset: r.offset,
				SaturdayTurnus: r.saturday, Skills: r.skills,
			})
		}
	}
	return out
}
