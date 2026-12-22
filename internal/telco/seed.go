package telco

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// The seed is the deterministic starting state: 20 synthetic customers of
// HelvetiaTel AG (a brand that does not exist), five agent profiles and
// three cases already waiting for level 2. IBANs carry the check digits 00
// and are never valid; phone numbers are +41 00 000 00 xx; addresses are
// @example.com. Customer, contract and device ids match the fixtures of
// internal/telco/api, so the front end sees the same ids live.

type seedCustomer struct {
	id, name, segment, lang, city, postal, birth, since, status string
	products                                                    []string
	faults                                                      map[string]string // device kind -> fault code
	invoiceStatus                                               map[string]string // period -> status
	extra                                                       map[string]int64  // period -> extra charges
	offline                                                     string            // device kind that is offline
	domain                                                      string            // business e-mail domain label
}

// seedPeriods are the invoice months of the seed, oldest first.
var seedPeriods = []string{"2026-09", "2026-10", "2026-11", "2026-12"}

var seedCustomers = []seedCustomer{
	{id: "C-1001", name: "Anna Muster", segment: "private", lang: "de", city: "Bern", postal: "3011", birth: "1984-03-12", since: "2019-04-01",
		products:      []string{ProductFiber1G, ProductMobilePlus5G},
		invoiceStatus: map[string]string{"2026-11": "disputed"}, extra: map[string]int64{"2026-11": 2350}},
	{id: "C-1002", name: "Jonas Keller", segment: "private", lang: "de", city: "Zürich", postal: "8004", birth: "1991-07-02", since: "2021-09-15",
		products: []string{ProductFiber10G, ProductTVPlus4K, ProductMobileEurope5G, ProductMobileStart},
		faults:   map[string]string{"router": FaultWiFiChannelCongestion}},
	{id: "C-1003", name: "Sophie Favre", segment: "private", lang: "fr", city: "Genève", postal: "1205", birth: "1979-11-23", since: "2018-01-10",
		products: []string{Product5GHome, ProductMobilePlus5G},
		faults:   map[string]string{"sim": FaultSIMRoamingBarred}},
	{id: "C-1004", name: "Lukas Meier", segment: "private", lang: "de", city: "Basel", postal: "4051", birth: "1988-05-30", since: "2020-06-01",
		products: []string{ProductFiber1G, ProductTVBasic},
		faults:   map[string]string{"tv_box": FaultTVBoxStreamStall}},
	{id: "C-1005", name: "Mia Schneider", segment: "private", lang: "de", city: "Zürich", postal: "8037", birth: "1996-02-14", since: "2023-02-01",
		products:      []string{ProductMobileWorldPro},
		invoiceStatus: map[string]string{"2026-10": "overdue", "2026-11": "overdue"}},
	{id: "C-1006", domain: "huber-treuhand", name: "Huber Treuhand AG", segment: "business", lang: "de", city: "Zug", postal: "6300", birth: "1972-09-08", since: "2015-03-01",
		products: []string{ProductFiber10G, ProductLandline, ProductMobileWorldPro, ProductMobileWorldPro},
		faults:   map[string]string{"router": FaultProvisioningMismatch}},
	{id: "C-1007", name: "Luca Beispiel", segment: "private", lang: "it", city: "Lugano", postal: "6900", birth: "1985-10-04", since: "2022-11-15",
		products: []string{ProductFiber1G, ProductTVBasic, ProductMobilePlus5G},
		faults:   map[string]string{"router": FaultOpticalLowRX}},
	{id: "C-1008", name: "Nora Steiner", segment: "private", lang: "de", city: "Luzern", postal: "6003", birth: "1990-12-19", since: "2021-04-01",
		products: []string{ProductFiber1G, ProductMobileStart}},
	{id: "C-1009", name: "David Weber", segment: "private", lang: "de", city: "Winterthur", postal: "8400", birth: "1982-08-27", since: "2024-01-15",
		products: []string{Product5GHome}},
	{id: "C-1010", name: "Laura Brunner", segment: "private", lang: "de", city: "Bern", postal: "3007", birth: "1993-04-11", since: "2019-11-01",
		products: []string{ProductFiber10G, ProductTVPlus4K, ProductTVCinemaSports, ProductMobilePlus5G}},
	{id: "C-1011", name: "Thomas Frei", segment: "private", lang: "de", city: "Basel", postal: "4055", birth: "1976-01-29", since: "2017-07-01",
		products:      []string{ProductMobilePlus5G, ProductMobileStart},
		invoiceStatus: map[string]string{"2026-11": "disputed"}, extra: map[string]int64{"2026-11": 6500}},
	{id: "C-1012", domain: "schreinerei", name: "Muster Schreinerei GmbH", segment: "business", lang: "fr", city: "Fribourg", postal: "1700", birth: "1968-06-15", since: "2016-02-29",
		products:      []string{ProductFiber1G, ProductLandline, ProductMobilePlus5G},
		invoiceStatus: map[string]string{"2026-10": "overdue", "2026-11": "disputed"}, extra: map[string]int64{"2026-11": 18000}},
	{id: "C-1013", name: "Céline Baumann", segment: "private", lang: "de", city: "Zug", postal: "6302", birth: "1987-03-03", since: "2022-05-01",
		products: []string{ProductFiber1G, ProductTVPlus4K},
		faults:   map[string]string{"router": FaultWiFiChannelCongestion}},
	{id: "C-1014", name: "Simon Gerber", segment: "private", lang: "en", city: "Zürich", postal: "8005", birth: "1994-10-21", since: "2025-03-01",
		products: []string{ProductFiber10G, ProductMobileEurope5G}},
	{id: "C-1015", name: "Amélie Dubois", segment: "private", lang: "fr", city: "Genève", postal: "1203", birth: "1981-07-17", since: "2020-09-01",
		products: []string{ProductFiber1G, ProductTVBasic, ProductMobilePlus5G},
		faults:   map[string]string{"tv_box": FaultTVBoxStreamStall}},
	{id: "C-1016", name: "Reto Zimmermann", segment: "private", lang: "de", city: "Bern", postal: "3013", birth: "1951-02-06", since: "2009-05-01",
		products: []string{ProductLandline}},
	{id: "C-1017", name: "Sara Wyss", segment: "private", lang: "de", city: "Luzern", postal: "6005", birth: "1998-09-09", since: "2023-08-15",
		products: []string{ProductMobilePlus5G, ProductMultiSIM}, offline: "sim"},
	{id: "C-1018", domain: "baeckerei-moser", name: "Bäckerei Moser AG", segment: "business", lang: "de", city: "Zürich", postal: "8048", birth: "1970-11-30", since: "2014-10-01",
		products: []string{ProductFiber10G, ProductLandline, ProductTVBasic}},
	{id: "C-1019", name: "Fabian Kunz", segment: "private", lang: "de", city: "Basel", postal: "4057", birth: "1989-12-02", since: "2021-01-15", status: "suspended",
		products:      []string{ProductFiber1G},
		invoiceStatus: map[string]string{"2026-09": "overdue", "2026-10": "overdue", "2026-11": "overdue"}, offline: "router"},
	{id: "C-1020", name: "Lea Fischer", segment: "private", lang: "de", city: "Luzern", postal: "6004", birth: "1992-06-24", since: "2022-02-01",
		products: []string{Product5GHome, ProductTVBasic, ProductMobileStart}},
}

// seedAgents are the five profiles of internal/telco/api/fixtures/agents.json.
func seedAgents() []*api.AgentProfile {
	all := []api.ChangeKind{api.ChangeCredit, api.ChangePlan, api.ChangeAddOption, api.ChangeSIMSwap, api.ChangeCancellation, api.ChangeOpticalDispatch}
	return []*api.AgentProfile{
		{ID: "ai-voice-l1", Name: "Voice AI level 1", Role: api.RoleAIVoiceL1, Kind: api.AgentKindAI, Policy: api.AgentPolicy{
			MaxCreditRappen: 3000, AllowedChanges: []api.ChangeKind{api.ChangeCredit, api.ChangeAddOption},
			Tools: slices.Clone(api.L1Tools)}},
		{ID: "ai-voice-l2", Name: "Voice AI level 2", Role: api.RoleAIVoiceL2, Kind: api.AgentKindAI, Policy: api.AgentPolicy{
			MaxCreditRappen: 10000, MaxDiscountPercent: 10, AllowedChanges: []api.ChangeKind{api.ChangeCredit, api.ChangePlan, api.ChangeAddOption},
			CanDecideCases: true, Tools: slices.Clone(api.L2Tools)}},
		{ID: "lea-l1", Name: "Lea Muster", Role: api.RoleL1Agent, Kind: api.AgentKindHuman, Policy: api.AgentPolicy{
			MaxCreditRappen: 5000, MaxDiscountPercent: 5, AllowedChanges: []api.ChangeKind{api.ChangeCredit, api.ChangePlan, api.ChangeAddOption},
			Tools: []string{}}},
		{ID: "marco-l2", Name: "Marco Beispiel", Role: api.RoleL2Specialist, Kind: api.AgentKindHuman, Policy: api.AgentPolicy{
			MaxCreditRappen: 50000, MaxDiscountPercent: 20, AllowedChanges: slices.Clone(all), CanDecideCases: true, Tools: []string{}}},
		{ID: "sara-sup", Name: "Sara Exempel", Role: api.RoleSupervisor, Kind: api.AgentKindHuman, Policy: api.AgentPolicy{
			MaxCreditRappen: 200000, MaxDiscountPercent: 30, AllowedChanges: slices.Clone(all), CanDecideCases: true, Tools: []string{}}},
	}
}

// Agent ids of the seed.
const (
	AgentAIL1       = "ai-voice-l1"
	AgentAIL2       = "ai-voice-l2"
	AgentL1         = "lea-l1"
	AgentL2         = "marco-l2"
	AgentSupervisor = "sara-sup"
)

func hardwareModel(code string) string {
	p, _ := ProductByCode(code)
	return p.Name
}

func lastDay(period string) string {
	t, err := time.ParseInLocation("2006-01", period, Zurich)
	if err != nil {
		return period + "-28"
	}
	return t.AddDate(0, 1, -1).Format(time.DateOnly)
}

func mbit(code string) int {
	switch code {
	case ProductFiber10G:
		return 10000
	case ProductFiber1G, Product5GHome:
		return 1000
	}
	return 0
}

// Seed builds the starting state. It is a pure function: every call returns
// an equal state.
func Seed() *State {
	s := &State{
		Agents:        seedAgents(),
		Changes:       map[string]*Change{},
		Verifications: map[string]*Verification{},
		Counters:      map[string]int64{counterContract: 2000, counterDevice: 3000},
	}
	// C-1007 first: its ids are the fixtures' K-2001 and D-3001.
	order := slices.Clone(seedCustomers)
	slices.SortStableFunc(order, func(a, b seedCustomer) int {
		if a.id == "C-1007" {
			return -1
		}
		if b.id == "C-1007" {
			return 1
		}
		return 0
	})
	byID := map[string]*Customer{}
	for _, sc := range order {
		byID[sc.id] = buildCustomer(s, sc)
	}
	for _, sc := range seedCustomers {
		s.Customers = append(s.Customers, byID[sc.id])
	}
	seedCases(s)
	return s
}

func buildCustomer(s *State, sc seedCustomer) *Customer {
	num := strings.TrimPrefix(sc.id, "C-")
	first := strings.ToLower(strings.Fields(sc.name)[0])
	email := first + "." + strings.ToLower(strings.Fields(sc.name)[len(strings.Fields(sc.name))-1]) + "@example.com"
	if sc.segment == "business" {
		email = "info@" + sc.domain + ".example.com"
	}
	email = strings.NewReplacer("ü", "ue", "ö", "oe", "ä", "ae", "é", "e", "è", "e").Replace(email)
	status := sc.status
	if status == "" {
		status = "active"
	}
	c := &Customer{
		Customer: api.Customer{
			ID: sc.id, Name: sc.name, Segment: sc.segment, Language: sc.lang, City: sc.city,
			Phone: "+41 00 000 00 " + num[len(num)-2:], Email: email,
			IBAN:   "CH00 0000 0000 0000 " + num + " X",
			Status: status, CustomerSince: sc.since,
		},
		PostalCode: sc.postal, BirthDate: sc.birth,
	}
	since, _ := time.ParseInLocation(time.DateOnly, sc.since, Zurich)
	lastSeen := ts(SeedTime.Add(-2 * time.Minute))
	for i, code := range sc.products {
		p, _ := ProductByCode(code)
		start := since.AddDate(0, i/2*3, 0) // later products came later
		s.Counters[counterContract]++
		c.Contracts = append(c.Contracts, &Contract{Code: code, Contract: api.Contract{
			ID: fmt.Sprintf("K-%d", s.Counters[counterContract]), CustomerID: sc.id, Product: p.Name, Kind: string(p.ContractKind),
			Status: "active", StartDate: start.Format(time.DateOnly), MinTermEnd: start.AddDate(2, 0, -1).Format(time.DateOnly),
			MonthlyRappen: p.MonthlyRappen,
		}})
		var dev *Device
		switch p.Kind {
		case KindInternet:
			dev = &Device{Device: api.Device{Kind: "router", Model: hardwareModel(p.Includes)}, Telemetry: Telemetry{
				WiFiChannel: 36, WiFiNeighbours: 4, ProvisionedMbit: mbit(code), ContractMbit: mbit(code)}}
			switch p.Includes {
			case HWFiberBoxPro:
				dev.Firmware, dev.Telemetry.LatestFirmware, dev.Telemetry.RxDBmTenths = "7.1.0", "7.1.0", -188
			case HWFiberBox6:
				dev.Firmware, dev.Telemetry.LatestFirmware, dev.Telemetry.RxDBmTenths = "6.4.1", "6.4.2", -194
			default:
				dev.Firmware, dev.Telemetry.LatestFirmware = "3.2.5", "3.2.5"
			}
		case KindTV:
			dev = &Device{Device: api.Device{Kind: "tv_box", Model: hardwareModel(p.Includes), Firmware: "4.0.9"},
				Telemetry: Telemetry{LatestFirmware: "4.0.9"}}
		case KindMobile:
			dev = &Device{Device: api.Device{Kind: "sim", Model: "Nano SIM 5G", Firmware: "ICCID …" + num + fmt.Sprint(i)},
				Telemetry: Telemetry{Network: "5G"}}
			if code == ProductMobileStart {
				dev.Telemetry.Network = "4G"
			}
		case KindLandline, KindAddOn, KindHardware:
		}
		if dev == nil {
			continue
		}
		s.Counters[counterDevice]++
		dev.ID = fmt.Sprintf("D-%d", s.Counters[counterDevice])
		dev.CustomerID, dev.Status, dev.LastSeen, dev.Faults = sc.id, "online", lastSeen, []string{}
		c.Devices = append(c.Devices, dev)
	}
	for kind, code := range sc.faults {
		for _, d := range c.Devices {
			if d.Kind != kind {
				continue
			}
			d.Faults, d.Status = append(d.Faults, code), "degraded"
			switch code {
			case FaultOpticalLowRX:
				d.Telemetry.RxDBmTenths = -286
			case FaultWiFiChannelCongestion:
				d.Telemetry.WiFiChannel, d.Telemetry.WiFiNeighbours = 6, 17
			case FaultTVBoxStreamStall:
				d.Telemetry.StallsLastHour = 12
			case FaultProvisioningMismatch:
				d.Telemetry.ProvisionedMbit = 1000
			}
			break
		}
	}
	for _, d := range c.Devices {
		if d.Kind == sc.offline {
			d.Status, d.LastSeen = "offline", ts(SeedTime.Add(-38*time.Hour))
			break
		}
	}
	priced, _ := Price(c.activeCodes())
	for _, period := range seedPeriods {
		st := "paid"
		if period == seedPeriods[len(seedPeriods)-1] {
			st = "open"
		}
		if o, ok := sc.invoiceStatus[period]; ok {
			st = o
		}
		c.Invoices = append(c.Invoices, &api.Invoice{
			ID: "R-" + period + "-" + num, CustomerID: sc.id, Period: period,
			AmountRappen: priced.MonthlyRappen + sc.extra[period], Status: st, DueDate: lastDay(period),
		})
	}
	slices.Reverse(c.Invoices) // newest first, as the API lists them
	return c
}

// seedCases puts three requests into the level-2 queue, so the queue is not
// empty at the start and the next case is L2-0004, as in the fixtures.
func seedCases(s *State) {
	type pending struct {
		customer, by, reason string
		kind                 api.ChangeKind
		amount               int64
		age                  time.Duration
		evidence             []string
	}
	for _, p := range []pending{
		{customer: "C-1011", by: AgentL1, kind: api.ChangeCredit, amount: 6500, age: 5 * time.Hour,
			reason:   "Roaming charges billed although the customer was in Switzerland.",
			evidence: []string{"Invoice R-2026-11-1011 disputed", "Network log: no roaming session in November"}},
		{customer: "C-1019", by: AgentAIL1, kind: api.ChangeCancellation, age: 2 * time.Hour,
			reason:   "Customer moves abroad and asks to cancel Fiber 1G.",
			evidence: []string{"Three overdue invoices", "Router offline since 2026-12-19"}},
		{customer: "C-1005", by: AgentAIL1, kind: api.ChangeSIMSwap, age: 40 * time.Minute,
			reason:   "Phone stolen in Zürich; customer asks for a replacement eSIM.",
			evidence: []string{"Identity verified by postcode and date of birth", "Police report number given by the caller"}},
	} {
		c := s.customer(p.customer)
		at := SeedTime.Add(-p.age)
		s.Counters[counterChange] = 119 + s.Counters[counterCase] + 1
		s.Counters[counterCase]++
		changeID := fmt.Sprintf("CHG-%06d", s.Counters[counterChange])
		caseID := fmt.Sprintf("L2-%04d", s.Counters[counterCase])
		req := api.ChangeRequest{CustomerID: c.ID, Kind: p.kind, AmountRappen: p.amount, Reason: p.reason}
		d := EvaluateChange(s.agent(p.by), ChangeInput{Kind: p.kind, AmountRappen: p.amount, Verified: true,
			BilledRappen: billed(c), CustomerActive: true})
		summary := changeSummary(c, req)
		s.Changes[changeID] = &Change{Actor: p.by, Status: "escalated", Request: req, Draft: api.ChangeDraft{
			ID: changeID, CustomerID: c.ID, Kind: p.kind, Outcome: api.OutcomeEscalated, Summary: summary,
			AmountRappen: p.amount, CaseID: caseID, Trace: d.Trace,
		}}
		s.Cases = append(s.Cases, &api.SecondLevelCase{
			ID: caseID, CustomerID: c.ID, Kind: p.kind, Status: api.CaseStatusPendingL2, Summary: summary,
			AmountRappen: p.amount, RequestedBy: p.by, RequestedAt: ts(at), DueAt: ts(at.Add(caseSLA)),
			Evidence: p.evidence, Trace: d.Trace,
		})
	}
	// The demo history: the next ids are CHG-000123 and CNF-000123.
	s.Counters[counterChange] = 122
	s.Counters[counterReceipt] = 122
}

// caseSLA is how long level 2 has for a case.
const caseSLA = 4 * time.Hour

// billed sums the last three invoices: no credit may exceed it.
func billed(c *Customer) int64 {
	var sum int64
	for _, inv := range c.Invoices[:min(3, len(c.Invoices))] {
		sum += inv.AmountRappen
	}
	return sum
}
