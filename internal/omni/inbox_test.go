//nolint:misspell // expected reply fragments in French and Italian
package omni

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func newInbox() (*InboxStore, *ManualClock) {
	clock := NewManualClock(SeedTime)
	return NewInboxStore(clock), clock
}

func allTemplates() []ticketTemplate {
	var all []ticketTemplate
	for _, s := range seedTickets {
		all = append(all, s.ticketTemplate)
	}
	return append(all, batchTemplates...)
}

func triageOf(tpl ticketTemplate) AITriage {
	req := tpl.request()
	return AnalyzeTicket(TriageInput{
		Subject: req.Subject, Body: req.Body, Segment: req.Segment, Channel: req.Channel,
		CustomerID: req.CustomerID, CustomerName: req.CustomerName, LanguageHint: req.Language,
	})
}

func TestTriageFindsLanguageAndCategoryOfEveryTemplate(t *testing.T) {
	for _, tpl := range allTemplates() {
		// Without the profile language as a hint: the text alone must do.
		req := tpl.request()
		tr := AnalyzeTicket(TriageInput{Subject: req.Subject, Body: req.Body, Segment: req.Segment, Channel: req.Channel})
		if tr.DetectedLanguage != tpl.lang || tr.Category != tpl.category {
			t.Errorf("%q: got %s/%s, want %s/%s", tpl.subject, tr.DetectedLanguage, tr.Category, tpl.lang, tpl.category)
		}
		if tr.Confidence < 35 || tr.Confidence > 97 {
			t.Errorf("%q: confidence %d out of range", tpl.subject, tr.Confidence)
		}
		if tr.SuggestedReply == "" || tr.Summary == "" || tr.SuggestedAction.Label == "" {
			t.Errorf("%q: triage is incomplete: %+v", tpl.subject, tr)
		}
	}
}

func seedBySubject(t *testing.T, part string) ticketTemplate {
	t.Helper()
	for _, tpl := range allTemplates() {
		if strings.Contains(tpl.subject, part) {
			return tpl
		}
	}
	t.Fatalf("no template with subject %q", part)
	return ticketTemplate{}
}

func TestTriageOfTheKeyTickets(t *testing.T) {
	tests := []struct {
		subject   string
		intent    string
		sentiment Sentiment
		action    ActionKind
		params    map[string]string
		refs      []string
		reply     []string
	}{
		{
			subject: "CHF 180.00 facturés à double", intent: IntentDuplicateCharge, sentiment: SentimentAngry,
			action: ActionEscalateL2,
			params: map[string]string{"reason": "credit_above_l1_limit", "amount_rappen": "18000", "invoice_id": "R-2026-11-1012", "customer_id": "C-1012"},
			refs:   []string{"R-2026-11-1012", "1700"},
			reply:  []string{"Madame, Monsieur", "facture R-2026-11-1012", "2e niveau", "Service clientèle"},
		},
		{
			subject: "Kündigung Festnetzanschluss", intent: IntentCancelContract, sentiment: SentimentNeutral,
			action: ActionScheduleCancellation, params: map[string]string{"notice_channel": "registered_letter"},
			refs: []string{"C-1016", "3013"}, reply: []string{"Guten Tag Reto Zimmermann", "Kündigung", "Freundliche Grüsse"},
		},
		{
			subject: "Kündigung TV Basic", intent: IntentCancelContract, sentiment: SentimentNeutral,
			action: ActionApplyRetention, params: map[string]string{"discount_percent": "20"},
			refs: []string{}, reply: []string{"Treueangebot mit 20% Rabatt"},
		},
		{
			subject: "Fibra e TV", intent: IntentInternetOutage, sentiment: SentimentFrustrated,
			action: ActionRunDiagnostics, params: map[string]string{"device": "router"},
			refs: []string{"K-2001", "6900"}, reply: []string{"Buongiorno Luca Beispiel", "diagnosi a distanza", "Cordiali saluti"},
		},
		{
			subject: "Roaming bloqué", intent: IntentRoamingIssue, sentiment: SentimentNeutral,
			action: ActionRunDiagnostics, params: map[string]string{"device": "sim"},
			refs: []string{}, reply: []string{"Bonjour Sophie Favre"},
		},
		{
			subject: "Question about my December invoice", intent: IntentInvoiceQuestion, sentiment: SentimentNeutral,
			action: ActionNone, params: map[string]string{"invoice_id": "R-2026-12-1014"},
			refs: []string{"R-2026-12-1014"}, reply: []string{"Dear Simon Gerber", "invoice R-2026-12-1014", "Kind regards"},
		},
		{
			subject: "Umzug nach Chur", intent: IntentAddressMove, sentiment: SentimentNeutral,
			action: ActionAddressMove, params: map[string]string{"new_postal_code": "7000"},
			refs: []string{"6003", "7000"}, reply: []string{"(PLZ 7000)"},
		},
		{
			subject: "Mahnung unberechtigt", intent: IntentDunningDispute, sentiment: SentimentAngry,
			action: ActionEscalateL2, params: map[string]string{"reason": "dunning_dispute"},
			refs: []string{"C-1019", "4057"}, reply: []string{"Fachabteilung (2nd Level)"},
		},
		{
			subject: "Unbekannte Gebühr", intent: IntentDisputedCharge, sentiment: SentimentNeutral,
			action: ActionCreditDraft, params: map[string]string{"amount_rappen": "2350", "invoice_id": "R-2026-11-1001"},
			refs: []string{"R-2026-11-1001"}, reply: []string{"Gutschrift über CHF 23.50", "Rechnung R-2026-11-1001"},
		},
		{
			subject: "Décodeur TV", intent: IntentTVIssue, sentiment: SentimentNeutral,
			action: ActionRunDiagnostics, params: map[string]string{"device": "tv_box"}, refs: []string{},
		},
		{
			subject: "Beschwerde über Roaming-Gebühren", intent: IntentServiceComplaint, sentiment: SentimentAngry,
			action: ActionEscalateL2, params: map[string]string{"reason": "formal_complaint"},
			refs: []string{"R-2026-11-1011", "4055"},
		},
		{
			subject: "Herzlichen Dank", intent: IntentGeneralInquiry, sentiment: SentimentPositive,
			action: ActionNone, params: map[string]string{}, refs: []string{},
		},
		{
			subject: "Handy gestohlen", intent: IntentSIMLostStolen, sentiment: SentimentNeutral,
			action: ActionEscalateL2, params: map[string]string{"reason": "sim_swap_four_eyes"}, refs: []string{},
		},
		{
			subject: "Panne de la ligne fixe", intent: IntentLandlineIssue, sentiment: SentimentNeutral,
			action: ActionRunDiagnostics, params: map[string]string{"device": "landline"}, refs: []string{},
			reply: []string{"Madame, Monsieur"},
		},
		{
			subject: "Moving to Zug", intent: IntentAddressMove, sentiment: SentimentNeutral,
			action: ActionAddressMove, params: map[string]string{"new_postal_code": "6300"}, refs: []string{"6300"},
			reply: []string{"(postcode 6300)"},
		},
		{
			subject: "addebito doppio", intent: IntentDuplicateCharge, sentiment: SentimentNeutral,
			action: ActionCreditDraft, params: map[string]string{"amount_rappen": "1500"}, refs: []string{"R-2026-12-1007"},
			reply: []string{"accredito di CHF 15.00"},
		},
		{
			subject: "Warteschleife", intent: IntentServiceComplaint, sentiment: SentimentFrustrated,
			action: ActionNone, params: map[string]string{}, refs: []string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.subject, func(t *testing.T) {
			tr := triageOf(seedBySubject(t, tc.subject))
			if tr.DetectedIntent != tc.intent || tr.Sentiment != tc.sentiment || tr.SuggestedAction.Kind != tc.action {
				t.Errorf("got %s/%s/%s, want %s/%s/%s", tr.DetectedIntent, tr.Sentiment, tr.SuggestedAction.Kind,
					tc.intent, tc.sentiment, tc.action)
			}
			for k, v := range tc.params {
				if tr.SuggestedAction.Params[k] != v {
					t.Errorf("param %s = %q, want %q", k, tr.SuggestedAction.Params[k], v)
				}
			}
			if !slices.Equal(tr.ExtractedRefs, tc.refs) {
				t.Errorf("refs %v, want %v", tr.ExtractedRefs, tc.refs)
			}
			for _, part := range tc.reply {
				if !strings.Contains(tr.SuggestedReply, part) {
					t.Errorf("reply lacks %q:\n%s", part, tr.SuggestedReply)
				}
			}
		})
	}
}

func TestAnalyzeTicketIsDeterministicAndFallsBack(t *testing.T) {
	in := TriageInput{Subject: "???", Body: "12345", Channel: ChannelEmail, LanguageHint: "it"}
	a, b := AnalyzeTicket(in), AnalyzeTicket(in)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatal("triage differs between calls")
	}
	if a.DetectedLanguage != "it" || a.Category != CategoryGeneral || a.SuggestedAction.Kind != ActionNone {
		t.Errorf("fallback: %+v", a)
	}
	if got := AnalyzeTicket(TriageInput{Subject: "x", Body: "y"}).DetectedLanguage; got != "de" {
		t.Errorf("language without any clue = %s, want de", got)
	}
	// One weak keyword in passing files nothing.
	weak := AnalyzeTicket(TriageInput{Subject: "Frage", Body: "Mein Internet läuft gut, ich habe nur eine Frage zum Kundenportal."})
	if weak.Category != CategoryGeneral {
		t.Errorf("weak evidence filed as %s", weak.Category)
	}
}

func TestExtractRefs(t *testing.T) {
	text := "Kunde C-1001, Vertrag K-2001 und K-2001, Rechnung R-2026-11-1001 über CHF 1200 vom 21.12.2026. " +
		"Wohnhaft in 8004 Zürich, seit 2019 Kunde, 1000 Mbit bestellt, PLZ 2000 für das Ferienhaus, um 18:30 Uhr, +41 00 000 00 12, 0800 Nummer."
	want := []string{"C-1001", "K-2001", "R-2026-11-1001", "8004", "2000"}
	if got := extractRefs(text); !slices.Equal(got, want) {
		t.Errorf("refs %v, want %v", got, want)
	}
	if got := extractRefs("nichts dabei"); got == nil || len(got) != 0 {
		t.Errorf("empty refs = %#v, want an empty slice", got)
	}
}

func TestExtractAmount(t *testing.T) {
	for text, want := range map[string]int64{
		"R-2026-11-1012 CHF 23.50 zu viel":     2350,
		"Es geht um 180 Franken":               18000,
		"CHF 180":                              18000,
		"Fr. 12,50 Gebühr":                     1250,
		"zuerst 15.00 CHF, später CHF 99.00":   1500,
		"keine Zahl":                           0,
		"Rechnung R-2026-11-1012 ohne Betrag.": 0,
	} {
		if got := extractAmountRappen(text); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
}

func TestDestinationPostalCode(t *testing.T) {
	for text, want := range map[string]string{
		"Ich ziehe von 6003 Luzern nach 7000 Chur.":                   "7000",
		"Neue Adresse: Bahnhofstrasse 12, 7000 Chur (bisher 6003).":   "7000",
		"I am moving from 6003 Luzern to 8400 Winterthur.":            "8400",
		"Ich ziehe um, die Postleitzahl weiss ich noch nicht.":        "",
		"Je déménage à 1003 Lausanne, actuellement j'habite au 6003.": "1003",
	} {
		if got := destinationPostalCode(text, "C-1008"); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// textsOfInbox collects every customer-facing text of the inbox.
func textsOfInbox() []string {
	var out []string
	for _, tpl := range allTemplates() {
		out = append(out, tpl.subject, tpl.body, triageOf(tpl).SuggestedReply)
	}
	for _, s := range seedTickets {
		for _, m := range s.thread {
			out = append(out, m.body)
		}
	}
	return out
}

func TestSwissSpellingHasNoSharpS(t *testing.T) {
	texts := textsOfInbox()
	for _, sc := range scripts {
		for _, l := range sc.allLines() {
			for _, text := range l {
				texts = append(texts, text)
			}
		}
	}
	for _, text := range texts {
		if strings.ContainsRune(text, 'ß') {
			t.Errorf("sharp s in %q", text)
		}
	}
}

func TestSeedIsRichAndDeterministic(t *testing.T) {
	a, _ := newInbox()
	b, _ := newInbox()
	ja, _ := json.Marshal(a.List(TicketFilter{}))
	jb, _ := json.Marshal(b.List(TicketFilter{}))
	if string(ja) != string(jb) {
		t.Fatal("seed differs between stores")
	}
	tickets := a.List(TicketFilter{})
	if len(tickets) != 15 {
		t.Fatalf("%d seed tickets, want 15", len(tickets))
	}
	channels, languages, statuses, ids := map[Channel]int{}, map[string]int{}, map[TicketStatus]int{}, map[string]bool{}
	for i, tk := range tickets {
		channels[tk.Channel]++
		languages[tk.Language]++
		statuses[tk.Status]++
		ids[tk.ID] = true
		c, known := LookupCustomer(tk.CustomerID)
		switch {
		case !known || c.Name != tk.CustomerName || c.Segment != tk.Segment:
			t.Errorf("%s: customer %s/%s does not match the seed", tk.ID, tk.CustomerID, tk.CustomerName)
		case tk.VQ != WrittenInboxVQ:
			t.Errorf("%s: vq %s", tk.ID, tk.VQ)
		case len(tk.Messages) == 0 || tk.Messages[0].Sender != SenderCustomer || tk.Messages[0].ID != tk.ID+"-M1":
			t.Errorf("%s: thread does not start with the customer", tk.ID)
		case tk.Category != tk.Triage.Category || tk.Language != tk.Triage.DetectedLanguage:
			t.Errorf("%s: ticket and triage disagree", tk.ID)
		case !tk.SLADueAt.Equal(tk.CreatedAt.Add(time.Duration(tk.SLATargetHours) * time.Hour)):
			t.Errorf("%s: SLA due %s", tk.ID, tk.SLADueAt)
		case (tk.Segment == SegmentBusiness) != (tk.Priority == PriorityVIP), (tk.Priority == PriorityVIP) != (tk.SLATargetHours == SLAVIPHours):
			t.Errorf("%s: segment %s, priority %s, SLA %d h", tk.ID, tk.Segment, tk.Priority, tk.SLATargetHours)
		case tk.UpdatedAt.Before(tk.CreatedAt) || tk.CreatedAt.After(SeedTime):
			t.Errorf("%s: timestamps %s / %s", tk.ID, tk.CreatedAt, tk.UpdatedAt)
		}
		if i > 0 && tk.CreatedAt.After(tickets[i-1].CreatedAt) {
			t.Errorf("%s is listed after an older ticket", tk.ID)
		}
	}
	for n := 4001; n <= 4015; n++ {
		if !ids[fmt.Sprintf("TKT-%d", n)] {
			t.Errorf("TKT-%d is missing", n)
		}
	}
	for _, c := range Channels {
		if channels[c] == 0 {
			t.Errorf("no seed ticket on channel %s", c)
		}
	}
	for _, l := range languageOrder {
		if languages[l] == 0 {
			t.Errorf("no seed ticket in %s", l)
		}
	}
	for _, st := range TicketStatuses {
		if statuses[st] == 0 {
			t.Errorf("no seed ticket with status %s", st)
		}
	}
	letter, err := a.Get("TKT-4012")
	if err != nil || letter.Channel != ChannelRegisteredLetter || letter.LinkedCaseID != "L2-0001" || letter.Status != StatusEscalatedL2 {
		t.Errorf("TKT-4012 = %+v, %v", letter, err)
	}
}

func TestStats(t *testing.T) {
	s, clock := newInbox()
	st := s.Stats()
	if st.Total != 15 || st.Open != 13 || st.UnassignedBacklog != 7 || st.SLABreached != 2 || st.SLAAtRisk != 3 {
		t.Errorf("stats: %+v", st)
	}
	wantStatus := map[TicketStatus]int{StatusNew: 7, StatusAssigned: 3, StatusWaitingCustomer: 2, StatusEscalatedL2: 1, StatusResolved: 2}
	for status, want := range wantStatus {
		if st.ByStatus[status] != want {
			t.Errorf("%s: %d, want %d", status, st.ByStatus[status], want)
		}
	}
	wantChannel := map[Channel]int{ChannelEmail: 5, ChannelAppChat: 3, ChannelWebForm: 5, ChannelRegisteredLetter: 2}
	for channel, want := range wantChannel {
		if st.ByChannel[channel] != want {
			t.Errorf("%s: %d, want %d", channel, st.ByChannel[channel], want)
		}
	}
	if st.ByPriority[PriorityVIP] != 2 || st.ByLanguage["de"] != 10 || st.ByCategory[CategoryTechnical] != 6 {
		t.Errorf("breakdowns: %+v", st)
	}
	if st.AvgConfidence < 70 || st.AvgConfidence > 97 || !st.GeneratedAt.Equal(SeedTime) {
		t.Errorf("avg confidence %d at %s", st.AvgConfidence, st.GeneratedAt)
	}
	// Two days later everything HelvetiaTel still owes an answer to is late;
	// tickets that wait for the customer are not.
	clock.Advance(48 * time.Hour)
	st = s.Stats()
	if st.SLABreached != 11 || st.SLAAtRisk != 0 {
		t.Errorf("after two days: breached %d, at risk %d", st.SLABreached, st.SLAAtRisk)
	}
}

func TestCreate(t *testing.T) {
	s, clock := newInbox()
	clock.Advance(time.Minute)
	got, err := s.Create(CreateTicketRequest{
		CustomerID: "C-1006", Channel: ChannelEmail, Subject: "  Rechnung doppelt belastet  ",
		Body: "Guten Tag, die Rechnung R-2026-12-1006 wurde doppelt belastet: CHF 40.00 zu viel. Bitte um Gutschrift.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "TKT-4016" || got.CustomerName != "Huber Treuhand AG" || got.Segment != SegmentBusiness ||
		got.Priority != PriorityVIP || got.SLATargetHours != 4 || !got.SLADueAt.Equal(clock.Now().Add(4*time.Hour)) ||
		got.Status != StatusNew || got.Subject != "Rechnung doppelt belastet" || got.Category != CategoryBilling ||
		got.Triage.SuggestedAction.Kind != ActionCreditDraft || got.Triage.SuggestedAction.Params["amount_rappen"] != "4000" {
		t.Errorf("created: %+v", got)
	}
	std, err := s.Create(CreateTicketRequest{
		CustomerName: "Erika Neu", Channel: ChannelWebForm, Subject: "Frage zum Angebot", Body: "Guten Tag, was kostet Fiber 1G?",
	})
	if err != nil || std.Priority != PriorityNormal || std.SLATargetHours != 24 || std.Segment != SegmentPrivate || std.ID != "TKT-4017" {
		t.Errorf("standard ticket: %+v, %v", std, err)
	}

	// A returned ticket is a copy.
	got.Messages[0].Body = "changed"
	got.Triage.SuggestedAction.Params["amount_rappen"] = "1"
	got.Triage.ExtractedRefs[0] = "changed"
	again, _ := s.Get("TKT-4016")
	if again.Messages[0].Body == "changed" || again.Triage.SuggestedAction.Params["amount_rappen"] != "4000" ||
		again.Triage.ExtractedRefs[0] == "changed" {
		t.Error("the store handed out its own state")
	}

	long := strings.Repeat("x", maxBodyLen+1)
	for name, req := range map[string]CreateTicketRequest{
		"no channel":    {Subject: "a", Body: "b"},
		"bad channel":   {Channel: "fax", Subject: "a", Body: "b"},
		"no subject":    {Channel: ChannelEmail, Subject: "  ", Body: "b"},
		"long subject":  {Channel: ChannelEmail, Subject: long[:maxSubjectLen+1], Body: "b"},
		"no body":       {Channel: ChannelEmail, Subject: "a"},
		"long body":     {Channel: ChannelEmail, Subject: "a", Body: long},
		"bad customer":  {Channel: ChannelEmail, Subject: "a", Body: "b", CustomerID: "1001"},
		"bad segment":   {Channel: ChannelEmail, Subject: "a", Body: "b", Segment: "vip"},
		"bad language":  {Channel: ChannelEmail, Subject: "a", Body: "b", Language: "rm"},
		"long customer": {Channel: ChannelEmail, Subject: "a", Body: "b", CustomerName: long[:maxNameLen+1]},
	} {
		if _, err := s.Create(req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if n := len(s.List(TicketFilter{})); n != 17 {
		t.Errorf("%d tickets after rejected requests, want 17", n)
	}
}

func TestReplyAssignAndStatus(t *testing.T) {
	s, clock := newInbox()
	clock.Advance(10 * time.Minute)

	// An answer takes a new ticket and leaves it waiting for the customer.
	tk, err := s.Reply("TKT-4003", ReplyRequest{AgentID: "lea-l1", AuthorName: "Lea Muster", Body: "Buongiorno, avviamo subito una diagnosi."})
	if err != nil {
		t.Fatal(err)
	}
	last := tk.Messages[len(tk.Messages)-1]
	if tk.Status != StatusWaitingCustomer || tk.AssignedAgent != "lea-l1" || last.Sender != SenderAgent ||
		last.AuthorName != "Lea Muster" || last.ID != "TKT-4003-M2" || !tk.UpdatedAt.Equal(clock.Now()) {
		t.Errorf("after reply: %+v", tk)
	}
	// A note changes no status and keeps the agent.
	tk, err = s.Reply("TKT-4003", ReplyRequest{AgentID: "marco-l2", Body: "Optical level looks low.", InternalNote: true})
	last = tk.Messages[len(tk.Messages)-1]
	if err != nil || tk.Status != StatusWaitingCustomer || tk.AssignedAgent != "lea-l1" || last.Sender != SenderInternalNote || last.AuthorName != "marco-l2" {
		t.Errorf("after note: %+v, %v", tk, err)
	}
	// An answer can resolve.
	if tk, err = s.Reply("TKT-4003", ReplyRequest{AgentID: "lea-l1", Body: "Erledigt.", Status: StatusResolved}); err != nil || tk.Status != StatusResolved {
		t.Errorf("resolve by reply: %v, %v", tk.Status, err)
	}
	if _, err = s.Reply("TKT-4003", ReplyRequest{AgentID: "lea-l1", Body: "Noch etwas."}); !errors.Is(err, ErrConflict) {
		t.Errorf("reply to a resolved ticket: %v", err)
	}
	if _, err = s.Reply("TKT-4003", ReplyRequest{AgentID: "lea-l1", Body: "Late note.", InternalNote: true}); err != nil {
		t.Errorf("note on a resolved ticket: %v", err)
	}
	for name, req := range map[string]ReplyRequest{
		"no agent":   {Body: "x"},
		"bad agent":  {AgentID: "Lea L1", Body: "x"},
		"no body":    {AgentID: "lea-l1", Body: " "},
		"bad status": {AgentID: "lea-l1", Body: "x", Status: "closed"},
	} {
		if _, err := s.Reply("TKT-4005", req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if _, err = s.Reply("TKT-4005", ReplyRequest{AgentID: "lea-l1", Body: "x", Status: StatusNew}); !errors.Is(err, ErrConflict) {
		t.Errorf("answered but new: %v", err)
	}
	if _, err = s.Reply("TKT-9999", ReplyRequest{AgentID: "lea-l1", Body: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ticket: %v", err)
	}

	// Assign.
	tk, err = s.Assign("TKT-4002", "marco-l2")
	if err != nil || tk.Status != StatusAssigned || tk.AssignedAgent != "marco-l2" || tk.Messages[len(tk.Messages)-1].Sender != SenderSystem {
		t.Errorf("assign: %+v, %v", tk, err)
	}
	n := len(tk.Messages)
	if tk, _ = s.Assign("TKT-4002", "marco-l2"); len(tk.Messages) != n {
		t.Error("assigning the same agent twice wrote a message")
	}
	if tk, _ = s.Assign("TKT-4004", "marco-l2"); tk.Status != StatusWaitingCustomer || tk.AssignedAgent != "marco-l2" {
		t.Errorf("reassign keeps the status: %+v", tk)
	}
	if _, err = s.Assign("TKT-4002", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("assign nobody: %v", err)
	}
	if _, err = s.Assign("nope", "lea-l1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("assign unknown ticket: %v", err)
	}

	// Status.
	tk, err = s.UpdateStatus("TKT-4002", StatusEscalatedL2, "L2-0004")
	if err != nil || tk.Status != StatusEscalatedL2 || tk.LinkedCaseID != "L2-0004" ||
		!strings.Contains(tk.Messages[len(tk.Messages)-1].Body, "L2-0004") {
		t.Errorf("escalate: %+v, %v", tk, err)
	}
	if tk, err = s.UpdateStatus("TKT-4002", StatusResolved, ""); err != nil || tk.Status != StatusResolved || tk.LinkedCaseID != "L2-0004" {
		t.Errorf("resolve keeps the case: %+v, %v", tk, err)
	}
	if _, err = s.UpdateStatus("TKT-4005", StatusAssigned, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("assigned without an agent: %v", err)
	}
	if _, err = s.UpdateStatus("TKT-4002", StatusNew, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("new with an agent: %v", err)
	}
	if _, err = s.UpdateStatus("TKT-4005", "done", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown status: %v", err)
	}
	if _, err = s.UpdateStatus("TKT-4005", StatusEscalatedL2, "case 4"); !errors.Is(err, ErrInvalid) {
		t.Errorf("malformed case id: %v", err)
	}
	if _, err = s.UpdateStatus("TKT-0", StatusResolved, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ticket: %v", err)
	}
}

func TestListFilters(t *testing.T) {
	s, _ := newInbox()
	count := func(f TicketFilter) int { return len(s.List(f)) }
	for name, tc := range map[string]struct {
		filter TicketFilter
		want   int
	}{
		"all":            {TicketFilter{}, 15},
		"status":         {TicketFilter{Status: StatusNew}, 7},
		"channel":        {TicketFilter{Channel: ChannelRegisteredLetter}, 2},
		"category":       {TicketFilter{Category: CategoryCancellation}, 2},
		"priority":       {TicketFilter{Priority: PriorityVIP}, 2},
		"customer":       {TicketFilter{CustomerID: "C-1012"}, 1},
		"agent":          {TicketFilter{AssignedAgent: "marco-l2"}, 1},
		"query subject":  {TicketFilter{Query: "  CHUR "}, 1},
		"query invoice":  {TicketFilter{Query: "r-2026-11-1012"}, 1},
		"query thread":   {TicketFilter{Query: "WLAN-Kanal"}, 1},
		"query case":     {TicketFilter{Query: "l2-0001"}, 1},
		"combined":       {TicketFilter{Status: StatusNew, Channel: ChannelEmail, Priority: PriorityVIP}, 1},
		"nothing":        {TicketFilter{Status: StatusResolved, Channel: ChannelAppChat}, 0},
		"unknown status": {TicketFilter{Status: "closed"}, 0},
	} {
		if got := count(tc.filter); got != tc.want {
			t.Errorf("%s: %d tickets, want %d", name, got, tc.want)
		}
	}
	if list := s.List(TicketFilter{Status: "closed"}); list == nil {
		t.Error("an empty result must be an empty slice, not nil")
	}
	if first := s.List(TicketFilter{})[0]; first.ID != "TKT-4003" {
		t.Errorf("newest ticket is %s, want TKT-4003", first.ID)
	}
}

func TestGenerateBatch(t *testing.T) {
	s, clock := newInbox()
	clock.Advance(time.Hour)
	if n := len(s.GenerateBatch(0)); n != 1 {
		t.Errorf("count 0 made %d tickets, want 1", n)
	}
	if n := len(s.GenerateBatch(99)); n != MaxBatch {
		t.Errorf("count 99 made %d tickets, want %d", n, MaxBatch)
	}
	all := s.List(TicketFilter{})
	if len(all) != 26 || all[0].ID != "TKT-4026" || !all[0].CreatedAt.Equal(clock.Now()) || all[0].Status != StatusNew {
		t.Errorf("after two batches: %d tickets, newest %s", len(all), all[0].ID)
	}

	// The pool is walked in order and starts over after a Reset.
	s.Reset()
	first := s.GenerateBatch(4)
	s.Reset()
	second := s.GenerateBatch(4)
	ja, _ := json.Marshal(first)
	jb, _ := json.Marshal(second)
	if string(ja) != string(jb) {
		t.Error("the same batch after a Reset differs")
	}
	for i, tk := range first {
		tpl := batchTemplates[i]
		if tk.Subject != tpl.subject || tk.CustomerID != tpl.customerID || tk.Language != tpl.lang || tk.Category != tpl.category {
			t.Errorf("batch ticket %d = %s/%s, want template %q", i, tk.Subject, tk.Language, tpl.subject)
		}
	}
	// A pool larger than one batch wraps around.
	s.Reset()
	seen := map[string]int{}
	for range 3 {
		for _, tk := range s.GenerateBatch(MaxBatch) {
			seen[tk.Subject]++
		}
	}
	if len(seen) != len(batchTemplates) {
		t.Errorf("%d distinct subjects from a pool of %d", len(seen), len(batchTemplates))
	}
	langs := map[string]bool{}
	for _, tpl := range batchTemplates {
		langs[tpl.lang] = true
		if _, err := normalizeCreate(CreateTicketRequest{CustomerID: tpl.customerID, Channel: tpl.channel, Subject: tpl.subject, Body: tpl.body}); err != nil {
			t.Errorf("template %q is not a valid request: %v", tpl.subject, err)
		}
	}
	if len(langs) != 4 {
		t.Errorf("the pool speaks %d languages, want 4", len(langs))
	}
}

func TestInboxStaysBounded(t *testing.T) {
	s, _ := newInbox()
	req := CreateTicketRequest{Channel: ChannelEmail, Subject: "Frage", Body: "Guten Tag, eine Frage."}
	for range maxTickets - s.Stats().Total {
		if _, err := s.Create(req); err != nil {
			t.Fatal(err)
		}
	}
	// Full: the two resolved seed tickets make room, then the inbox refuses.
	for i := range 2 {
		if _, err := s.Create(req); err != nil {
			t.Fatalf("create %d with a resolved ticket to drop: %v", i, err)
		}
	}
	if _, err := s.Create(req); !errors.Is(err, ErrConflict) {
		t.Errorf("create in a full inbox: %v, want ErrConflict", err)
	}
	if got := s.GenerateBatch(3); len(got) != 0 {
		t.Errorf("batch in a full inbox made %d tickets", len(got))
	}
	if n := len(s.List(TicketFilter{})); n != maxTickets {
		t.Errorf("%d tickets, want %d", n, maxTickets)
	}
}

func TestInboxConcurrency(t *testing.T) {
	s, clock := newInbox()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 20 {
				tk, err := s.Create(CreateTicketRequest{
					CustomerID: "C-1001", Channel: Channels[(i+j)%len(Channels)], Subject: "Internet Störung",
					Body: "Hallo, mein Internet fällt immer wieder aus, der Router blinkt rot.",
				})
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = s.Assign(tk.ID, "lea-l1")
				_, _ = s.Reply(tk.ID, ReplyRequest{AgentID: "lea-l1", Body: "Wir prüfen das."})
				_, _ = s.UpdateStatus(tk.ID, StatusResolved, "")
				_ = s.List(TicketFilter{Query: "router"})
				_ = s.Stats()
				_ = s.GenerateBatch(1)
				clock.Advance(time.Second)
			}
		}()
	}
	wg.Wait()
	all := s.List(TicketFilter{})
	ids := map[string]bool{}
	for _, tk := range all {
		if ids[tk.ID] {
			t.Fatalf("id %s was given out twice", tk.ID)
		}
		ids[tk.ID] = true
	}
	if want := 15 + 16*20*2; len(all) != want {
		t.Errorf("%d tickets, want %d", len(all), want)
	}
}
