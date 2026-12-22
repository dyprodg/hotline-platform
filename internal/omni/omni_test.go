package omni

import (
	"encoding/json"
	"testing"
	"time"
)

func TestKnownCustomers(t *testing.T) {
	if len(knownCustomers) != 20 {
		t.Fatalf("%d customers, want 20", len(knownCustomers))
	}
	seen := map[string]bool{}
	business := 0
	for _, c := range knownCustomers {
		got, ok := LookupCustomer(c.ID)
		if !ok || got != c || seen[c.ID] || !customerIDRE.MatchString(c.ID) || !validLanguage(c.Language) || len(c.PostalCode) != 4 {
			t.Errorf("customer %+v", c)
		}
		seen[c.ID] = true
		if c.Segment == SegmentBusiness {
			business++
		}
	}
	if business != 3 {
		t.Errorf("%d business customers, want 3", business)
	}
	if _, ok := LookupCustomer("C-9999"); ok {
		t.Error("found a customer that does not exist")
	}
}

func TestEnumsKnowTheirValues(t *testing.T) {
	if !ChannelEmail.Valid() || Channel("fax").Valid() || !CategoryMove.Valid() || Category("").Valid() ||
		!StatusEscalatedL2.Valid() || TicketStatus("closed").Valid() || !PriorityVIP.Valid() || !PriorityHigh.Valid() ||
		!PriorityNormal.Valid() || Priority("urgent").Valid() {
		t.Error("Valid disagrees with the constants")
	}
	if len(Channels) != 4 || len(Categories) != 6 || len(TicketStatuses) != 5 {
		t.Errorf("%d channels, %d categories, %d statuses", len(Channels), len(Categories), len(TicketStatuses))
	}
}

func TestClocks(t *testing.T) {
	before := time.Now()
	now := SystemClock{}.Now()
	if now.Before(before.Add(-time.Second)) || now.Location() != Zurich {
		t.Errorf("system clock reads %s", now)
	}
	c := NewManualClock(SeedTime)
	c.Advance(90 * time.Minute)
	if !c.Now().Equal(SeedTime.Add(90 * time.Minute)) {
		t.Errorf("after Advance: %s", c.Now())
	}
	c.Set(SeedTime)
	if !c.Now().Equal(SeedTime) || SeedTime.Location() != Zurich || SeedTime.Hour() != 10 {
		t.Errorf("after Set: %s", c.Now())
	}
	// A nil clock is the wall clock: the stores work out of the box.
	if n := len(NewInboxStore(nil).List(TicketFilter{})); n != 15 {
		t.Errorf("inbox with the wall clock: %d tickets", n)
	}
	if !NewFinOpsStore(nil).CheckVoiceAllowed().Allowed {
		t.Error("FinOps with the wall clock: gate closed")
	}
	if _, err := NewRoleplayStore(nil).StartSession(StartRoleplayRequest{ScenarioID: ScenarioKMUDoubleBill}); err != nil {
		t.Errorf("arena with the wall clock: %v", err)
	}
}

func TestReplyTextsAreComplete(t *testing.T) {
	actions := []ActionKind{ActionScheduleCancellation, ActionApplyRetention, ActionCreditDraft, ActionRunDiagnostics,
		ActionAddressMove, ActionEscalateL2, ActionNone}
	for _, lang := range languageOrder {
		rt, ok := replyTexts[lang]
		if !ok || rt.salutation == "" || rt.businessSalutation == "" || rt.signOff == "" || rt.invoice == "" || rt.amount == "" || rt.postal == "" {
			t.Errorf("%s: reply texts are incomplete", lang)
		}
		for _, c := range Categories {
			if rt.intro[c] == "" {
				t.Errorf("%s: no opening for %s", lang, c)
			}
		}
		for _, a := range actions {
			if rt.sentence(a) == "" {
				t.Errorf("%s: no sentence for %s", lang, a)
			}
		}
		if len(rt.action) != len(actions) || rt.sentence("teleport") != "" {
			t.Errorf("%s: %d action sentences", lang, len(rt.action))
		}
		if len(stopwords[lang]) < 30 {
			t.Errorf("%s: only %d stopwords", lang, len(stopwords[lang]))
		}
	}
	// An unknown language falls back to German instead of an empty reply.
	in := TriageInput{CustomerName: "Anna Muster"}
	if got := draftReply("rm", CategoryGeneral, in, SuggestedAction{Kind: ActionNone}, ""); got != draftReply("de", CategoryGeneral, in, SuggestedAction{Kind: ActionNone}, "") {
		t.Errorf("fallback reply: %q", got)
	}
}

func TestSmallHelpers(t *testing.T) {
	if truncate("Grüezi", 3) != "Grü" || truncate("Grüezi", 6) != "Grüezi" || truncate("", 0) != "" {
		t.Error("truncate cuts in the wrong place")
	}
	if titleCase("billing") != "Billing" || titleCase("") != "" {
		t.Error("titleCase")
	}
	l := lines{"fr": "Bonjour", "it": "Buongiorno"}
	if l.in("it") != "Buongiorno" || l.in("de") != "Bonjour" || (lines{}).in("de") != "" {
		t.Error("lines.in does not fall back in language order")
	}
	for in, want := range map[string]int64{
		"0.004215": 4215, "4.215e-3": 4215, "1": 1_000_000, "0": 0, "0.0000005": 1, "0.0000004": 0, "12.5E0": 12_500_000,
	} {
		if got, ok := decimalToMicro(json.Number(in)); !ok || got != want {
			t.Errorf("decimalToMicro(%s) = %d, %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "-1", "abc", "1e999999999", "1e-999999999", "1e31", "9999999999999999", "1e", "0x10",
		"0.00000000000000000000000000000000000000001"} {
		if got, ok := decimalToMicro(json.Number(in)); ok {
			t.Errorf("decimalToMicro(%s) = %d, want a refusal", in, got)
		}
	}
	if got, ok := wholeNumber(json.Number("60.5")); !ok || got != 61 {
		t.Errorf("wholeNumber(60.5) = %d, %v", got, ok)
	}
}
