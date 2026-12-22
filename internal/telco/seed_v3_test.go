package telco

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// The customers of v2 keep every id, and the engine hands out the same next
// ids as v2 did, so a journal written by v2 replays onto the same state.
func TestSeedKeepsTheIDsOfV2(t *testing.T) {
	s := Seed()
	if s.Counters[counterContract] != 2047 || s.Counters[counterDevice] != 3041 || s.Counters[counterCustomer] != 1030 {
		t.Errorf("counters %v", s.Counters)
	}
	lea := s.customer("C-1020")
	if got := lea.Contracts[len(lea.Contracts)-1].ID; got >= "K-2100" {
		t.Errorf("C-1020 ends at %s", got)
	}
	gian := s.customer("C-1021")
	if gian.Contracts[0].ID != "K-2101" || gian.Devices[0].ID != "D-3101" || gian.Devices[0].ContractID != "K-2101" {
		t.Errorf("C-1021 ids: %+v %+v", gian.Contracts[0].Contract, gian.Devices[0].Device)
	}
	seen := map[string]bool{}
	for _, c := range s.Customers {
		for _, k := range c.Contracts {
			if seen[k.ID] || k.Code == "" || k.NoticeDays != DefaultNoticeDays {
				t.Errorf("contract %s: duplicate id, no code or no notice period", k.ID)
			}
			seen[k.ID] = true
		}
		for _, d := range c.Devices {
			if seen[d.ID] || c.contract(d.ContractID) == nil {
				t.Errorf("device %s: duplicate id or no contract", d.ID)
			}
			seen[d.ID] = true
		}
	}
	// The next ids are those of v2: K-2048 and D-3042.
	e := testEngine(t, nil)
	d, err := e.RequestChange(desk, api.ChangeRequest{CustomerID: "C-1008", Kind: api.ChangeAddOption, Target: ProductTVBasic}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Confirm(desk, d.ID); err != nil {
		t.Fatal(err)
	}
	ov, _ := e.Overview(desk, "C-1008", "")
	k, dev := ov.Contracts[len(ov.Contracts)-1], ov.Devices[len(ov.Devices)-1]
	if k.ID != "K-2048" || dev.ID != "D-3042" || dev.ContractID != "K-2048" || k.MinTermEnd != "2027-12-20" {
		t.Errorf("new contract %+v device %+v", k, dev)
	}
}

func TestSeedInvoicesAreItemised(t *testing.T) {
	refs := map[string]bool{}
	digits := regexp.MustCompile(`^\d{27}$`)
	for _, c := range Seed().Customers {
		for _, inv := range c.Invoices {
			var sum int64
			for _, it := range inv.LineItems {
				sum += it.TotalRappen
				if it.TotalRappen != it.Quantity*it.UnitRappen || it.Description == "" {
					t.Errorf("%s: line %+v", inv.ID, it)
				}
			}
			if len(inv.LineItems) == 0 || sum != inv.AmountRappen || inv.SubtotalRappen+inv.VATRappen != inv.AmountRappen {
				t.Errorf("%s: items sum to %d, amount %d, subtotal %d, VAT %d", inv.ID, sum, inv.AmountRappen, inv.SubtotalRappen, inv.VATRappen)
			}
			if taxed := inv.AmountRappen - inv.DunningFeeRappen; inv.VATRappen != includedVAT(taxed, api.VATRateBps) {
				t.Errorf("%s: VAT %d of %d", inv.ID, inv.VATRappen, taxed)
			}
			if !digits.MatchString(inv.QRReference) || refs[inv.QRReference] || inv.CreditorIBAN != api.CreditorIBAN {
				t.Errorf("%s: reference %q IBAN %q", inv.ID, inv.QRReference, inv.CreditorIBAN)
			}
			refs[inv.QRReference] = true
			if (inv.Status == api.InvoicePaid) != (inv.PaidAt != "" && inv.PaymentMethod != "") {
				t.Errorf("%s: status %s paid at %q", inv.ID, inv.Status, inv.PaidAt)
			}
		}
	}
	// 8.1 % contained in CHF 108.10 is CHF 8.10; a refund has negative VAT.
	for total, want := range map[int64]int64{10810: 810, 11650: 873, 0: 0, -10810: -810, 1: 0} {
		if got := includedVAT(total, api.VATRateBps); got != want {
			t.Errorf("VAT in %d = %d, want %d", total, got, want)
		}
	}
	if includedVAT(5000, 0) != 0 {
		t.Error("reminder fees carry no VAT")
	}
}

func TestSeedOfV3(t *testing.T) {
	s := Seed()
	if s.LifecycleDate != "2026-12-21" || s.FamilyDiscountPercent != 20 {
		t.Errorf("lifecycle date %q, family discount %d", s.LifecycleDate, s.FamilyDiscountPercent)
	}
	if len(s.CatalogProducts) != 20 || len(s.CatalogBundles) != 3 || len(s.RetentionOffers) != 4 {
		t.Fatalf("catalog: %d products, %d bundles, %d offers", len(s.CatalogProducts), len(s.CatalogBundles), len(s.RetentionOffers))
	}
	for _, p := range s.CatalogProducts {
		if !p.Active || (p.Kind != KindHardware && (p.NoticeDays != 60 || (p.MinTermMonths != 12 && p.MinTermMonths != 24))) {
			t.Errorf("product %+v", p)
		}
	}
	for _, code := range []string{Retention20For12, Retention15For6, RetentionMeshPod, RetentionLoyalty} {
		if o := s.retentionOffer(code); o == nil || !o.Active || o.Name == "" {
			t.Errorf("retention offer %s: %+v", code, o)
		}
	}
	// Five directory accounts, one per role below the administrator, none
	// of which can sign in: the demo has no default password.
	roles := map[api.PlatformRole]bool{}
	for _, u := range s.Users {
		roles[u.Role] = true
		if u.PasswordHash != "" || u.HasPassword || !u.Active || u.Source != api.UserSourceCRM || !strings.HasSuffix(u.Email, "@example.com") {
			t.Errorf("seed account %+v", u)
		}
		if u.AgentID != "" && s.agent(u.AgentID) == nil {
			t.Errorf("%s links the unknown agent %s", u.Username, u.AgentID)
		}
	}
	if len(s.Users) != 5 || len(roles) != 5 || roles[api.PlatformRoleAdmin] {
		t.Errorf("seed accounts: %d, roles %v", len(s.Users), roles)
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), "argon2") {
		t.Error("the seed holds a password hash")
	}

	// The showcases of v3.
	petra := s.customer("C-1023")
	if k := petra.Contracts[0]; k.Status != api.ContractStatusPendingCancellation || k.EffectiveDate != "2026-12-31" ||
		k.CancelledBy != api.CancelledByCustomer || k.Code != ProductFiber1G {
		t.Errorf("C-1023 contract under notice: %+v", k.Contract)
	}
	if inv := s.customer("C-1024").invoice("R-2026-10-1024"); inv.Status != api.InvoiceReminder2 || inv.DunningLevel != 2 ||
		inv.DunningFeeRappen != 5500 || inv.AmountRappen != 11300+5500 {
		t.Errorf("C-1024 second reminder: %+v", inv)
	}
	if k := s.customer("C-1030").Contracts[1]; k.RetentionOfferCode != Retention15For6 || k.MonthlyRappen != 4165 || k.RetentionDiscountPercent != 15 {
		t.Errorf("C-1030 retained contract: %+v", k.Contract)
	}
	want := map[string][2]string{"C-1021": {"Chur", "7000"}, "C-1022": {"Lausanne", "1003"}, "C-1025": {"Bellinzona", "6500"}, "C-1026": {"Zug", "6300"}}
	for id, w := range want {
		if c := s.customer(id); c.City != w[0] || c.PostalCode != w[1] {
			t.Errorf("%s lives in %s %s", id, c.PostalCode, c.City)
		}
	}
	if s.customer("C-1022").Segment != "business" || s.customer("C-1026").Language != "en" || s.customer("C-1025").Language != "it" {
		t.Error("segments and languages of the v3 customers")
	}
	// Nobody has an internet product their address cannot get.
	for _, c := range s.Customers {
		cov, err := CheckCoverage(c.PostalCode)
		if err != nil || c.Street == "" {
			t.Fatalf("%s: postcode %q street %q: %v", c.ID, c.PostalCode, c.Street, err)
		}
		for _, k := range c.Contracts {
			if !covers(cov, k.Code) {
				t.Errorf("%s has %s, which %s does not get", c.ID, k.Code, c.PostalCode)
			}
		}
	}
}

func TestCoverage(t *testing.T) {
	for plz, want := range map[string]string{
		"8004": ProductFiber10G, "3011": ProductFiber10G, "4051": ProductFiber10G, "1205": ProductFiber10G, "1003": ProductFiber10G,
		"6003": ProductFiber10G, "6300": ProductFiber10G, "6900": ProductFiber10G, "9000": ProductFiber10G,
		"1700": ProductFiber1G, "2000": ProductFiber1G, "6500": ProductFiber1G, "5000": ProductFiber1G,
		"7000": Product5GHome, "7270": Product5GHome, "3920": Product5GHome, "6460": Product5GHome, "3800": Product5GHome,
	} {
		cov, err := CheckCoverage(" " + plz + " ")
		if err != nil || cov.RecommendedProduct != want || cov.PostalCode != plz || cov.City == "" || cov.Note == "" || !cov.Home5G {
			t.Errorf("%s: %+v %v", plz, cov, err)
		}
		if cov.Fiber10G != (want == ProductFiber10G) || cov.Fiber1G != (want != Product5GHome) ||
			cov.MaxDownMbit != map[string]int{ProductFiber10G: 10000, ProductFiber1G: 1000, Product5GHome: 1000}[want] {
			t.Errorf("%s: %+v", plz, cov)
		}
		if p, ok := ProductByCode(cov.RecommendedProduct); !ok || p.Kind != KindInternet {
			t.Errorf("%s recommends %q", plz, cov.RecommendedProduct)
		}
	}
	for _, bad := range []string{"", "800", "80000", "0800", "abcd", "8OO4", "8004; DROP"} {
		if _, err := CheckCoverage(bad); CodeOf(err) != api.ErrBadRequest {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	if cov, _ := CheckCoverage("7000"); cov.City != "Chur" || !slices.Contains([]bool{cov.Fiber10G, cov.Fiber1G}, false) {
		t.Errorf("Chur: %+v", cov)
	}
}

func TestPasswordHashing(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash %q: %v", h, err)
	}
	if !VerifyPassword(h, "correct horse battery") || VerifyPassword(h, "correct horse batterY") || VerifyPassword(h, "") {
		t.Error("verification is wrong")
	}
	again, _ := HashPassword("correct horse battery")
	if again == h || PasswordTag(again) == PasswordTag(h) || len(PasswordTag(h)) != 12 || PasswordTag("") != "" {
		t.Errorf("salts or tags repeat: %q %q", PasswordTag(h), PasswordTag(again))
	}
	for _, bad := range []string{"", "plaintext", "$2y$10$abcdefghijklmnopqrstuv",
		"$argon2id$v=19$m=4194304,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2id$v=19$m=19456,t=99,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA"} {
		if VerifyPassword(bad, "x") {
			t.Errorf("%q verified", bad)
		}
	}
	if _, err := HashPassword(""); err == nil {
		t.Error("empty password hashed")
	}
}
