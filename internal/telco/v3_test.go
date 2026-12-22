package telco

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

var (
	l2desk  = Caller{Agent: AgentL2, Via: ViaREST, User: "admin"}
	supdesk = Caller{Agent: AgentSupervisor, Via: ViaREST, User: "admin"}
)

const strongPassword = "test-only-passphrase-1"

// contractOf finds the id of a customer's contract by its catalog code.
func contractOf(t *testing.T, e *Engine, customer, code string) string {
	t.Helper()
	ov, err := e.Overview(desk, customer, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range ov.Contracts {
		if k.Code == code {
			return k.ID
		}
	}
	t.Fatalf("%s has no %s contract", customer, code)
	return ""
}

func TestAccounts(t *testing.T) {
	e := testEngine(t, nil)
	if got := e.Users(); len(got) != 5 {
		t.Fatalf("%d accounts at the start", len(got))
	}
	// A directory account without a password cannot sign in.
	if res := e.VerifyLogin("lea.muster", ""); res.OK {
		t.Fatal("an account without a password signed in")
	}
	if st := e.UserStatus("lea.muster"); !st.Exists || st.Active || st.Tag != "" {
		t.Errorf("status of an account without a password: %+v", st)
	}
	for name, req := range map[string]api.UserCreateRequest{
		"short password":  {Username: "nina", Role: api.PlatformRoleAgentL1, Password: "too-short"},
		"bad name":        {Username: "Nina Planer!", Role: api.PlatformRoleAgentL1, Password: strongPassword},
		"unknown role":    {Username: "nina", Role: "root", Password: strongPassword},
		"unknown agent":   {Username: "nina", Role: api.PlatformRoleAgentL1, Password: strongPassword, AgentID: "nobody"},
		"not an address":  {Username: "nina", Role: api.PlatformRoleAgentL1, Password: strongPassword, Email: "nina"},
		"taken":           {Username: "lea.muster", Role: api.PlatformRoleAgentL1, Password: strongPassword},
		"bootstrap admin": {Username: "Dispo", Role: api.PlatformRoleAdmin, Password: strongPassword},
	} {
		if _, err := e.CreateUser(desk, req, []string{"dispo"}); err == nil || CodeOf(err) == api.ErrInternal {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	u, err := e.CreateUser(desk, api.UserCreateRequest{Username: " Petra.PM ", DisplayName: "Petra Produkt", Email: "petra@example.com",
		Role: api.PlatformRoleProductManager, Password: strongPassword}, nil)
	if err != nil || u.Username != "petra.pm" || !u.Active || !u.HasPassword || u.Source != api.UserSourceCRM || u.CreatedAt == "" {
		t.Fatalf("create: %+v %v", u, err)
	}
	ok := e.VerifyLogin("Petra.PM", strongPassword)
	if !ok.OK || ok.Username != "petra.pm" || ok.Role != api.PlatformRoleProductManager || ok.DisplayName != "Petra Produkt" || len(ok.Tag) != 12 {
		t.Fatalf("login: %+v", ok)
	}
	for _, tc := range [][2]string{{"petra.pm", "wrong-password-1"}, {"nobody", strongPassword}, {"petra.pm", strings.Repeat("x", 500)}} {
		if res := e.VerifyLogin(tc[0], tc[1]); res != (api.AuthVerifyResult{}) {
			t.Errorf("login %s: %+v", tc[0], res)
		}
	}
	if st := e.UserStatus("petra.pm"); !st.Exists || !st.Active || st.Tag != ok.Tag || st.Role != ok.Role {
		t.Errorf("status: %+v", st)
	}

	// A new role applies; a new password changes the tag; an inactive
	// account cannot sign in.
	role := api.PlatformRoleSupervisor
	if u, err = e.UpdateUser(desk, "petra.pm", api.UserPatch{Role: &role}); err != nil || u.Role != role {
		t.Fatalf("patch: %+v %v", u, err)
	}
	if _, err := e.ResetPassword(desk, "petra.pm", "short"); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("short reset: %v", err)
	}
	if _, err := e.ResetPassword(desk, "petra.pm", "another-passphrase-2"); err != nil {
		t.Fatal(err)
	}
	if e.VerifyLogin("petra.pm", strongPassword).OK {
		t.Error("the old password still works")
	}
	next := e.VerifyLogin("petra.pm", "another-passphrase-2")
	if !next.OK || next.Tag == ok.Tag || next.Role != role {
		t.Errorf("after the reset: %+v", next)
	}
	off := false
	if _, err := e.UpdateUser(desk, "petra.pm", api.UserPatch{Active: &off}); err != nil {
		t.Fatal(err)
	}
	if e.VerifyLogin("petra.pm", "another-passphrase-2").OK || e.UserStatus("petra.pm").Active {
		t.Error("an inactive account signs in")
	}
	if _, err := e.UpdateUser(desk, "petra.pm", api.UserPatch{}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("empty patch: %v", err)
	}
	// Nobody locks themselves out.
	self := Caller{Agent: AgentL1, Via: ViaREST, User: "petra.pm"}
	if _, err := e.DeleteUser(self, "petra.pm"); CodeOf(err) != api.ErrConflict {
		t.Errorf("deleting oneself: %v", err)
	}

	// No answer and no audit page carries a hash; the journal does, so a
	// replay rebuilds the accounts.
	page, _ := json.Marshal(e.Audit(0, 100))
	users, _ := json.Marshal(e.Users())
	if strings.Contains(string(page), "argon2") || strings.Contains(string(users), "argon2") || !strings.Contains(string(page), redacted) {
		t.Errorf("a password hash leaks:\n%s", page)
	}
	if res := e.VerifyAudit(); !res.OK {
		t.Errorf("the chain does not verify: %+v", res)
	}

	// A demo reset puts the data back and keeps the accounts.
	on := true
	if _, err := e.UpdateUser(desk, "petra.pm", api.UserPatch{Active: &on}); err != nil {
		t.Fatal(err)
	}
	en, err := e.Reset(supdesk)
	if err != nil || strings.Contains(string(en.Payload), "argon2") {
		t.Fatalf("reset: %s %v", en.Payload, err)
	}
	if !e.VerifyLogin("petra.pm", "another-passphrase-2").OK || len(e.Users()) != 6 {
		t.Error("the reset dropped the accounts")
	}
	if gone, err := e.DeleteUser(desk, "petra.pm"); err != nil || gone.Active || e.UserStatus("petra.pm").Exists {
		t.Errorf("delete: %+v %v", gone, err)
	}
	if _, err := e.DeleteUser(desk, "petra.pm"); CodeOf(err) != api.ErrNotFound {
		t.Errorf("deleting twice: %v", err)
	}
}

func TestCatalogEditing(t *testing.T) {
	e := testEngine(t, nil)
	months := 6
	p, err := e.CreateProduct(desk, ProductInput{Code: "Mobile_Flex", Name: "Mobile Flex", Kind: KindMobile, MonthlyRappen: 3900,
		Description: "Flexible plan.", MinTermMonths: &months})
	if err != nil || p.Code != "mobile_flex" || !p.Active || p.ContractKind != KindMobile || p.MinTermMonths != 6 || p.NoticeDays != 60 {
		t.Fatalf("create: %+v %v", p, err)
	}
	for name, in := range map[string]ProductInput{
		"duplicate":        {Code: "mobile_flex", Name: "x", Kind: KindMobile, MonthlyRappen: 100},
		"bad code":         {Code: "Mobile Flex!", Name: "x", Kind: KindMobile, MonthlyRappen: 100},
		"bad kind":         {Code: "x_plan", Name: "x", Kind: "satellite", MonthlyRappen: 100},
		"free plan":        {Code: "x_plan", Name: "x", Kind: KindMobile},
		"add-on, no base":  {Code: "x_addon", Name: "x", Kind: KindAddOn, MonthlyRappen: 100},
		"monthly hardware": {Code: "x_box", Name: "x", Kind: KindHardware, MonthlyRappen: 100},
		"bad includes":     {Code: "x_plan", Name: "x", Kind: KindInternet, MonthlyRappen: 100, Includes: ProductTVBasic},
	} {
		if _, err := e.CreateProduct(desk, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// A new list price is for new contracts; running ones keep theirs.
	price := int64(6400)
	if p, err = e.UpdateProduct(desk, ProductFiber1G, ProductPatch{MonthlyRappen: &price}); err != nil || p.MonthlyRappen != 6400 || p.Name != "Fiber 1G" {
		t.Fatalf("patch: %+v %v", p, err)
	}
	kind := KindTV
	if _, err := e.UpdateProduct(desk, ProductFiber1G, ProductPatch{Kind: &kind}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("changing the kind: %v", err)
	}
	anna, _ := e.Overview(desk, "C-1001", "")
	if anna.Contracts[0].MonthlyRappen != 5900 || anna.Bundle.MonthlyRappen != 5900+4900-1500 {
		t.Errorf("a running contract changed price: %+v %+v", anna.Contracts[0], anna.Bundle)
	}
	q, err := e.Quote(desk, api.QuoteRequest{CustomerID: "C-1016", Bundle: BundleNone, Options: []string{ProductFiber1G}}, "")
	if err != nil || q.Lines[1].MonthlyRappen != 6400 {
		t.Errorf("a quote uses the new list price: %+v %v", q, err)
	}

	// An archived product stays on its contracts and cannot be sold.
	if p, err = e.ArchiveProduct(desk, ProductTVBasic); err != nil || p.Active {
		t.Fatalf("archive: %+v %v", p, err)
	}
	if _, err := e.ArchiveProduct(desk, ProductTVBasic); CodeOf(err) != api.ErrConflict {
		t.Errorf("archiving twice: %v", err)
	}
	if _, err := e.Quote(desk, api.QuoteRequest{CustomerID: "C-1001", Bundle: BundleNone, Options: []string{ProductTVBasic}}, ""); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("quote of an archived product: %v", err)
	}
	if _, err := e.RequestChange(desk, api.ChangeRequest{CustomerID: "C-1001", Kind: api.ChangeAddOption, Target: ProductTVBasic}, false); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("selling an archived product: %v", err)
	}
	if lukas, _ := e.Overview(desk, "C-1004", ""); lukas.Bundle == nil || lukas.Bundle.Name != "Kombi Duo" {
		t.Errorf("a customer lost the archived product: %+v", lukas.Bundle)
	}
	// A bundle that needs TV now brings the cheapest TV product still sold.
	if q, err = e.Quote(desk, api.QuoteRequest{CustomerID: "C-1001", Bundle: BundleTrio}, ""); err != nil ||
		!slices.ContainsFunc(q.Lines, func(l api.QuoteLine) bool { return l.Label == "TV Plus 4K" }) {
		t.Errorf("trio without TV Basic: %+v %v", q, err)
	}

	// Bundles and the retention offers are edited the same way.
	discount := int64(2000)
	b, err := e.UpdateBundle(desk, "Kombi Duo", BundlePatch{DiscountRappen: &discount})
	if err != nil || b.DiscountRappen != 2000 || b.Code != BundleDuo || len(b.Requires) != 1 {
		t.Fatalf("bundle: %+v %v", b, err)
	}
	if anna, _ = e.Overview(desk, "C-1001", ""); anna.Bundle.DiscountRappen != 2000 {
		t.Errorf("bundle discount after the edit: %+v", anna.Bundle)
	}
	if _, err := e.UpdateBundle(desk, "kombi_ultra", BundlePatch{}); CodeOf(err) != api.ErrNotFound {
		t.Errorf("unknown bundle: %v", err)
	}
	o, err := e.SaveRetentionOffer(desk, RetentionOffer{Code: "ret_10_3m", Name: "Stay 10", DiscountPercent: 10, DurationMonths: 3, Active: true})
	if err != nil || o.Description == "" {
		t.Fatalf("offer: %+v %v", o, err)
	}
	if _, err := e.SaveRetentionOffer(desk, RetentionOffer{Code: "ret_90", Name: "x", DiscountPercent: 90, DurationMonths: 3}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("a 90 %% offer: %v", err)
	}
	if gone, err := e.DeleteRetentionOffer(desk, Retention15For6); err != nil || gone.Active {
		t.Errorf("delete offer: %+v %v", gone, err)
	}
	cat := e.Catalog()
	if len(cat.Products) != 21 || len(cat.RetentionOffers) != 4 || cat.FamilyDiscountPercent != 20 ||
		slices.ContainsFunc(cat.RetentionOffers, func(o RetentionOffer) bool { return o.Code == Retention15For6 }) {
		t.Errorf("catalog: %d products, offers %+v", len(cat.Products), cat.RetentionOffers)
	}
	// The seed catalog behind the package functions never changes.
	if p, _ := ProductByCode(ProductFiber1G); p.MonthlyRappen != 5900 {
		t.Error("an edit reached the seed catalog")
	}
}

func TestPriceAnnouncementGivesASpecialCancellationRight(t *testing.T) {
	e := testEngine(t, nil)
	a, err := e.AnnouncePrice(desk, PriceAnnouncementRequest{ProductCode: ProductFiber10G, NewMonthlyRappen: 8400})
	if err != nil || a.ID != "PA-0001" || a.OldMonthlyRappen != 7900 || a.EffectiveDate != "2027-01-20" ||
		a.SpecialCancellationUntil != "2027-01-20" || a.AffectedCustomers != 8 {
		t.Fatalf("announcement: %+v %v", a, err)
	}
	if _, err := e.AnnouncePrice(desk, PriceAnnouncementRequest{ProductCode: ProductFiber10G, NewMonthlyRappen: 8400}); CodeOf(err) != api.ErrConflict {
		t.Errorf("the same price again: %v", err)
	}
	if _, err := e.AnnouncePrice(desk, PriceAnnouncementRequest{ProductCode: HWMeshPod, NewMonthlyRappen: 100}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("hardware: %v", err)
	}
	if _, err := e.AnnouncePrice(desk, PriceAnnouncementRequest{ProductCode: ProductLandline, NewMonthlyRappen: 1200, EffectiveDate: "2026-01-01"}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("a date in the past: %v", err)
	}
	// Simon has Fiber 10G inside its minimum term (until 2027-02-28).
	simon, _ := e.Overview(desk, "C-1014", "")
	k := simon.Contracts[0]
	if k.MonthlyRappen != 8400 || k.SpecialCancellationUntil != "2027-01-20" || k.MinTermEnd != "2027-02-28" {
		t.Fatalf("contract after the announcement: %+v", k)
	}
	if other := simon.Contracts[1]; other.SpecialCancellationUntil != "" || other.MonthlyRappen != 6900 {
		t.Errorf("another product got the right: %+v", other)
	}
	res, err := e.CancelContract(desk, "C-1014", k.ID, api.CancellationRequest{Mode: api.CancelExtraordinary, Reason: "price increase"})
	if err != nil || res.Outcome != api.OutcomeOK || res.Contract.EarlyTerminationFeeRappen != 0 || res.Contract.EffectiveDate != "2027-01-04" {
		t.Fatalf("fee-free cancellation: %+v %v", res, err)
	}
	// Without the right the same cancellation costs half of the two months left.
	fresh := testEngine(t, nil)
	res, _ = fresh.CancelContract(desk, "C-1014", k.ID, api.CancellationRequest{Mode: api.CancelExtraordinary, Reason: "moving"})
	if res.Contract.EarlyTerminationFeeRappen != 7900 {
		t.Errorf("early termination fee %d, want 7900", res.Contract.EarlyTerminationFeeRappen)
	}
	if got := e.Catalog().PriceAnnouncements; len(got) != 1 || got[0] != a {
		t.Errorf("announcements: %+v", got)
	}
}

func TestOnboardingChecksTheCoverage(t *testing.T) {
	e := testEngine(t, nil)
	req := api.CustomerCreateRequest{Name: "Flurina Cavegn", Segment: "private", Language: "de", Street: "Beispielweg 4",
		PostalCode: "7000", BirthDate: "1991-04-02", Products: []string{ProductFiber10G, ProductMobilePlus5G}}
	if _, err := e.CreateCustomer(desk, req); CodeOf(err) != api.ErrConflict || !strings.Contains(err.Error(), "5G Home") {
		t.Fatalf("fibre in Chur: %v", err)
	}
	req.Products = []string{Product5GHome, ProductMobilePlus5G, ProductTVBasic, ProductTVReplay}
	ov, err := e.CreateCustomer(desk, req)
	if err != nil {
		t.Fatal(err)
	}
	c := ov.Customer
	if c.ID != "C-1031" || c.City != "Chur" || c.PostalCode != "7000" || c.Email != "flurina.cavegn@example.com" || c.Phone != "+41 00 000 00 31" ||
		c.IBAN != "CH00 0000 0000 0000 1031 X" || c.Status != "active" || c.CustomerSince != "2026-12-21" {
		t.Errorf("customer: %+v", c)
	}
	if len(ov.Contracts) != 4 || ov.Contracts[0].ID != "K-2048" || ov.Contracts[0].MinTermEnd != "2028-12-20" || ov.Contracts[1].MinTermEnd != "2027-12-20" ||
		len(ov.Devices) != 3 || ov.Devices[0].ID != "D-3042" || ov.Devices[0].ContractID != "K-2048" || ov.Devices[0].Model != "5G HomeBox" {
		t.Errorf("provisioning: %+v %+v", ov.Contracts, ov.Devices)
	}
	if ov.Bundle == nil || ov.Bundle.Name != "Kombi Trio" || len(ov.Invoices) != 1 || ov.Invoices[0].ID != "R-2026-12-1031" ||
		ov.Invoices[0].AmountRappen != 4900+4900+1500+500-2500 || ov.Invoices[0].Status != api.InvoiceOpen || len(ov.Invoices[0].LineItems) != 5 {
		t.Errorf("bundle %+v invoice %+v", ov.Bundle, ov.Invoices)
	}
	if ov.Coverage == nil || ov.Coverage.RecommendedProduct != Product5GHome {
		t.Errorf("coverage: %+v", ov.Coverage)
	}
	// The new customer verifies like any other.
	if res, err := e.Verify(voice, "C-1031", "7000", "1991-04-02"); err != nil || res.Outcome != api.OutcomeOK {
		t.Errorf("verify: %+v %v", res, err)
	}
	for name, mutate := range map[string]func(*api.CustomerCreateRequest){
		"real e-mail":      func(r *api.CustomerCreateRequest) { r.Email = "someone@gmail.com" },
		"real phone":       func(r *api.CustomerCreateRequest) { r.Phone = "+41 79 123 45 67" },
		"no street":        func(r *api.CustomerCreateRequest) { r.Street = " " },
		"bad postcode":     func(r *api.CustomerCreateRequest) { r.PostalCode = "70000" },
		"future birth":     func(r *api.CustomerCreateRequest) { r.BirthDate = "2030-01-01" },
		"bad segment":      func(r *api.CustomerCreateRequest) { r.Segment = "vip" },
		"bad language":     func(r *api.CustomerCreateRequest) { r.Language = "rm" },
		"no products":      func(r *api.CustomerCreateRequest) { r.Products = nil },
		"two internet":     func(r *api.CustomerCreateRequest) { r.Products = []string{Product5GHome, Product5GHome} },
		"hardware":         func(r *api.CustomerCreateRequest) { r.Products = []string{HWMeshPod} },
		"add-on, no base":  func(r *api.CustomerCreateRequest) { r.Products = []string{ProductMobileStart, ProductTVReplay} },
		"unknown product":  func(r *api.CustomerCreateRequest) { r.Products = []string{"fiber_100g"} },
		"one-letter name":  func(r *api.CustomerCreateRequest) { r.Name = "X" },
		"control and trim": func(r *api.CustomerCreateRequest) { r.Name = "\x00\n" },
	} {
		bad := req
		mutate(&bad)
		if _, err := e.CreateCustomer(desk, bad); CodeOf(err) != api.ErrBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.CreateCustomer(Caller{Agent: AgentAIL1, Via: ViaREST}, req); CodeOf(err) != api.ErrForbidden {
		t.Errorf("onboarding by the voice AI: %v", err)
	}
	if len(e.Customers("", 50)) != 31 {
		t.Error("a refused onboarding created a customer")
	}
	// A business gets an info@ address; two mobile plans get two SIMs.
	biz, err := e.CreateCustomer(desk, api.CustomerCreateRequest{Name: "Büro Müller & Söhne AG", Segment: "business", Language: "de", Street: "Musterweg 1",
		PostalCode: "8001", City: "Zürich", BirthDate: "1970-01-01", Products: []string{ProductFiber10G, ProductMobilePlus5G, ProductMobilePlus5G}})
	if err != nil || biz.Customer.ID != "C-1032" || biz.Customer.Email != "info@buero-mueller.example.com" || len(biz.Devices) != 3 ||
		biz.Devices[1].Firmware == biz.Devices[2].Firmware {
		t.Errorf("business: %+v %+v %v", biz.Customer, biz.Devices, err)
	}
}

func TestMasterDataEditWarnsOnAMoveOutOfTheFibreArea(t *testing.T) {
	e := testEngine(t, nil)
	// Search results never carry the postcode; the 360° view does.
	for _, c := range e.Customers("", 50) {
		if c.PostalCode != "" {
			t.Fatalf("%s: postcode in a search result", c.ID)
		}
	}
	if ov, _ := e.Overview(desk, "C-1002", ""); ov.Customer.PostalCode != "8004" || ov.Customer.Street == "" {
		t.Errorf("overview: %+v", ov.Customer)
	}
	street, plz := "Beispielweg 9", "7270"
	res, err := e.UpdateCustomer(desk, "C-1002", api.CustomerPatch{Street: &street, PostalCode: &plz})
	if err != nil {
		t.Fatal(err)
	}
	if res.Customer.City != "Davos Platz" || res.Customer.PostalCode != "7270" || res.Customer.Street != street ||
		res.Coverage.Fiber1G || !res.Coverage.Home5G || !strings.Contains(res.MoveWarning, "Fiber 10G") || !strings.Contains(res.MoveWarning, "5G Home") {
		t.Errorf("move to Davos: %+v", res)
	}
	// The postcode verifies the caller, so the new one counts from now on.
	if v, _ := e.Verify(voice, "C-1002", "8004", "1991-07-02"); v.Outcome == api.OutcomeOK {
		t.Error("the old postcode still verifies")
	}
	if v, _ := e.Verify(voice, "C-1002", "7270", "1991-07-02"); v.Outcome != api.OutcomeOK {
		t.Errorf("the new postcode does not verify: %+v", v)
	}
	// A move inside the fibre area and an edit without a move warn nobody.
	plz, city := "3007", "Bern-Mattenhof"
	if res, err = e.UpdateCustomer(desk, "C-1002", api.CustomerPatch{PostalCode: &plz, City: &city}); err != nil || res.MoveWarning != "" || res.Customer.City != city {
		t.Errorf("move to Bern: %+v %v", res, err)
	}
	name, email, status := "Jonas Keller-Muster", "Jonas.Keller@Example.com", api.CustomerStatusSuspended
	if res, err = e.UpdateCustomer(desk, "C-1002", api.CustomerPatch{Name: &name, Email: &email, Status: &status}); err != nil ||
		res.Customer.Name != name || res.Customer.Email != "jonas.keller@example.com" || res.Customer.Status != status || res.MoveWarning != "" {
		t.Errorf("edit: %+v %v", res, err)
	}
	bad := "someone@gmail.com"
	for name, patch := range map[string]api.CustomerPatch{"nothing": {}, "real e-mail": {Email: &bad}, "postcode": {PostalCode: &bad}, "status": {Status: &bad}, "language": {Language: &bad}} {
		if _, err := e.UpdateCustomer(desk, "C-1002", patch); CodeOf(err) != api.ErrBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.UpdateCustomer(desk, "C-9999", api.CustomerPatch{Name: &name}); CodeOf(err) != api.ErrNotFound {
		t.Errorf("unknown customer: %v", err)
	}
}

func TestCancellationTerms(t *testing.T) {
	k := func(minEnd string, monthly int64) *Contract {
		return &Contract{Contract: api.Contract{MinTermEnd: minEnd, MonthlyRappen: monthly, NoticeDays: 60}}
	}
	const today = "2026-12-21"
	for _, tc := range []struct {
		name, mode, special string
		k                   *Contract
		effective           string
		fee                 int64
	}{
		// Notice of 60 days ends on 2027-02-19; the month ends on the 28th.
		{"ordinary after the minimum term", api.CancelOrdinary, "", k("2022-09-30", 5900), "2027-02-28", 0},
		{"ordinary inside the minimum term", api.CancelOrdinary, "", k("2027-06-15", 5900), "2027-06-30", 0},
		{"ordinary with a special right", api.CancelOrdinary, "2027-01-20", k("2027-06-15", 5900), "2027-01-31", 0},
		{"an expired special right", api.CancelOrdinary, "2026-12-01", k("2027-06-15", 5900), "2027-06-30", 0},
		{"extraordinary after the minimum term", api.CancelExtraordinary, "", k("2022-09-30", 5900), "2027-01-04", 0},
		// Six started months to 2027-06-30 at half of CHF 59.
		{"extraordinary inside the minimum term", api.CancelExtraordinary, "", k("2027-06-30", 5900), "2027-01-04", 17700},
		{"the fee is capped at CHF 400", api.CancelExtraordinary, "", k("2028-06-30", 9900), "2027-01-04", 40000},
		{"extraordinary with a special right", api.CancelExtraordinary, "2026-12-21", k("2028-06-30", 9900), "2027-01-04", 0},
		{"fraud ends at once", api.CancelProviderFraud, "", k("2028-06-30", 9900), "2026-12-21", 0},
		{"dunning ends in a week", api.CancelProviderDunning, "", k("2028-06-30", 9900), "2026-12-28", 0},
	} {
		tc.k.SpecialCancellationUntil = tc.special
		got := calculateCancellation(tc.k, tc.mode, today)
		if got.Effective != tc.effective || got.FeeRappen != tc.fee {
			t.Errorf("%s: ends %s with a fee of %d, want %s and %d", tc.name, got.Effective, got.FeeRappen, tc.effective, tc.fee)
		}
		by := api.CancelledByCustomer
		if strings.HasPrefix(tc.mode, "provider") {
			by = api.CancelledByProvider
		}
		if got.CancelledBy != by {
			t.Errorf("%s: cancelled by %s", tc.name, got.CancelledBy)
		}
	}
}

func TestRetentionSavesAContractUnderNotice(t *testing.T) {
	e := testEngine(t, nil)
	st := e.LifecycleStatus()
	if st.LifecycleDate != "2026-12-21" || len(st.PendingCancellations) != 1 || st.PendingCancellations[0].CustomerID != "C-1023" ||
		st.PendingCancellations[0].DaysLeft != 10 || st.SuspendedCustomersCount != 1 || st.TerminatedCount != 0 || st.DunningInvoicesCount != 9 {
		t.Fatalf("status: %+v", st)
	}
	fiber := st.PendingCancellations[0].ContractID
	if _, err := e.RetainContract(desk, "C-1023", fiber, api.RetentionRequest{OfferCode: "ret_free_forever"}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("unknown offer: %v", err)
	}
	if _, err := e.RetainContract(desk, "C-1023", contractOf(t, e, "C-1023", ProductTVBasic), api.RetentionRequest{OfferCode: Retention20For12}); CodeOf(err) != api.ErrConflict {
		t.Errorf("retaining an active contract: %v", err)
	}
	// The voice AI is bound by its discount limit: level 1 has none, level 2
	// has 10 %. A human applies every offer of the catalog.
	ver := verify(t, e, voice, "C-1023")
	res, err := e.RetainContract(voice, "C-1023", fiber, api.RetentionRequest{OfferCode: Retention20For12, VerificationID: ver})
	if err != nil || res.Outcome != api.OutcomeDenied || res.Trace[len(res.Trace)-1].Rule != "retention.ai_discount_cap" || res.Contract.Status != api.ContractStatusPendingCancellation {
		t.Fatalf("20 %% by the level-1 AI: %+v %v", res, err)
	}
	if res, _ = e.RetainContract(voice, "C-1023", fiber, api.RetentionRequest{OfferCode: Retention20For12}); res.Outcome != api.OutcomeVerificationRequired {
		t.Errorf("unverified: %+v", res)
	}
	res, err = e.RetainContract(desk, "C-1023", fiber, api.RetentionRequest{OfferCode: Retention20For12, Reason: "matched the competitor"})
	k := res.Contract
	if err != nil || res.Outcome != api.OutcomeOK || k.Status != api.ContractStatusActive || k.MonthlyRappen != 4720 || k.RetentionDiscountPercent != 20 ||
		k.RetentionOfferCode != Retention20For12 || k.RetentionUntil != "2027-12-31" || k.MinTermEnd != "2027-12-31" ||
		k.EffectiveDate != "" || k.CancelledBy != "" || k.CancellationReason != "" {
		t.Fatalf("retained: %+v %v", res, err)
	}
	ov, _ := e.Overview(desk, "C-1023", "")
	if ov.Bundle.MonthlyRappen != 4720+1500+2900-2500 || len(e.LifecycleStatus().PendingCancellations) != 0 {
		t.Errorf("bundle after the retention: %+v", ov.Bundle)
	}
	// The discount ends with the offer.
	if _, err := e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 365}); err != nil {
		t.Fatal(err)
	}
	if ov, _ = e.Overview(desk, "C-1023", ""); ov.Contracts[0].MonthlyRappen != 4720 {
		t.Errorf("the discount ended early: %+v", ov.Contracts[0])
	}
	if _, err := e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 20}); err != nil {
		t.Fatal(err)
	}
	if ov, _ = e.Overview(desk, "C-1023", ""); ov.Contracts[0].MonthlyRappen != 5900 || ov.Contracts[0].RetentionDiscountPercent != 0 {
		t.Errorf("the discount outlived the offer: %+v", ov.Contracts[0])
	}

	// A loyalty credit is set off against the open invoice.
	e = testEngine(t, nil)
	ver = verify(t, e, voice, "C-1023")
	res, err = e.RetainContract(voice, "C-1023", fiber, api.RetentionRequest{OfferCode: RetentionLoyalty, VerificationID: ver})
	if err != nil || res.Outcome != api.OutcomeOK || res.Contract.MonthlyRappen != 5900 || res.Contract.RetentionUntil != "" {
		t.Fatalf("loyalty credit by the level-1 AI: %+v %v", res, err)
	}
	inv, _ := e.Invoices(desk, "C-1023", "", 1)
	if inv[0].AmountRappen != 5900+1500+2900-2500-5000 || inv[0].LineItems[len(inv[0].LineItems)-1].TotalRappen != -5000 {
		t.Errorf("invoice after the loyalty credit: %+v", inv[0])
	}
}

func TestLifecycleTerminatesWhatIsDue(t *testing.T) {
	e := testEngine(t, nil)
	if _, err := e.AdvanceLifecycle(desk, api.LifecycleAdvanceRequest{Days: 400}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("more than a year: %v", err)
	}
	if _, err := e.AdvanceLifecycle(Caller{Agent: AgentAIL2, Via: ViaMCP}, api.LifecycleAdvanceRequest{Days: 1}); CodeOf(err) != api.ErrForbidden {
		t.Errorf("the voice AI moved the date: %v", err)
	}
	// David has 5G Home only, past its minimum term; Simon's Fiber 10G is
	// inside it. Both leave in 14 days.
	home := contractOf(t, e, "C-1009", Product5GHome)
	if res, err := e.CancelContract(desk, "C-1009", home, api.CancellationRequest{Mode: api.CancelExtraordinary, Reason: "moving abroad"}); err != nil ||
		res.Contract.Status != api.ContractStatusPendingCancellation || res.Contract.EffectiveDate != "2027-01-04" || res.Contract.EarlyTerminationFeeRappen != 0 ||
		res.Contract.CancelledBy != api.CancelledByCustomer || res.Contract.CancelledAt == "" || !strings.Contains(res.Message, "2027-01-04") {
		t.Fatalf("cancel C-1009: %+v %v", res, err)
	}
	simon, _ := e.Overview(desk, "C-1014", "")
	if _, err := e.CancelContract(desk, "C-1014", simon.Contracts[0].ID, api.CancellationRequest{Mode: api.CancelExtraordinary}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.CancelContract(desk, "C-1014", simon.Contracts[0].ID, api.CancellationRequest{Mode: api.CancelOrdinary}); CodeOf(err) != api.ErrConflict {
		t.Errorf("cancelling twice: %v", err)
	}
	if _, err := e.CancelContract(desk, "C-1014", "K-2001", api.CancellationRequest{Mode: api.CancelOrdinary}); CodeOf(err) != api.ErrNotFound {
		t.Errorf("another customer's contract: %v", err)
	}
	if _, err := e.CancelContract(desk, "C-1014", simon.Contracts[1].ID, api.CancellationRequest{Mode: "at_once"}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("unknown mode: %v", err)
	}
	if got := e.LifecycleStatus().PendingCancellations; len(got) != 3 || got[0].CustomerID != "C-1023" || got[1].DaysLeft != 14 {
		t.Fatalf("pending: %+v", got)
	}

	// Nine days on nothing is due; on the tenth Petra's fibre ends.
	res, err := e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 9})
	if err != nil || res.LifecycleDate != "2026-12-30" || len(res.TerminatedContracts) != 0 || len(res.GeneratedInvoices) != 0 {
		t.Fatalf("nine days: %+v %v", res, err)
	}
	res, err = e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 1})
	if err != nil || res.LifecycleDate != "2026-12-31" || len(res.TerminatedContracts) != 1 || res.TerminatedContracts[0].CustomerID != "C-1023" ||
		res.TerminatedContracts[0].Status != api.ContractStatusTerminated || len(res.DeprovisionedDevices) != 1 || res.DeprovisionedDevices[0].Kind != "router" ||
		res.DeprovisionedDevices[0].Status != api.DeviceStatusDeprovisioned || len(res.GeneratedInvoices) != 1 {
		t.Fatalf("the tenth day: %+v %v", res, err)
	}
	// December was billed in full and ends on the last day: nothing is owed.
	if inv := res.GeneratedInvoices[0]; inv.ID != "R-2026-12-1023-F1" || inv.AmountRappen != 0 || inv.Status != api.InvoiceCredited || len(inv.LineItems) != 1 {
		t.Errorf("final invoice of C-1023: %+v", inv)
	}
	petra, _ := e.Overview(desk, "C-1023", "")
	if petra.Customer.Status != api.CustomerStatusActive || petra.Bundle != nil || petra.Invoices[0].ID != "R-2026-12-1023-F1" || petra.Devices[1].Status != api.DeviceStatusOnline {
		t.Errorf("C-1023 after the termination: %+v", petra)
	}

	// Four more days: both extraordinary cancellations are due.
	res, err = e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 4})
	if err != nil || res.LifecycleDate != "2027-01-04" || len(res.TerminatedContracts) != 2 || len(res.GeneratedInvoices) != 2 || len(res.DeprovisionedDevices) != 2 {
		t.Fatalf("day 14: %+v %v", res, err)
	}
	final := map[string]api.Invoice{}
	for _, inv := range res.GeneratedInvoices {
		final[inv.CustomerID] = inv
	}
	// Four of 31 days of CHF 49: CHF 6.32.
	if inv := final["C-1009"]; inv.AmountRappen != 632 || inv.Status != api.InvoiceOpen || inv.Period != "2027-01" || inv.DueDate != "2027-02-03" || inv.VATRappen != includedVAT(632, 810) {
		t.Errorf("final invoice of C-1009: %+v", inv)
	}
	// Four days of CHF 79 and the early termination fee, which carries no VAT.
	if inv := final["C-1014"]; inv.AmountRappen != 1019+7900 || len(inv.LineItems) != 2 || inv.LineItems[1].VATRateBps != 0 || inv.VATRappen != includedVAT(1019, 810) {
		t.Errorf("final invoice of C-1014: %+v", inv)
	}
	if david, _ := e.Overview(desk, "C-1009", ""); david.Customer.Status != api.CustomerStatusCancelled || david.Devices[0].Status != api.DeviceStatusDeprovisioned {
		t.Errorf("a customer without a contract stays active: %+v", david.Customer)
	}
	if simon, _ = e.Overview(desk, "C-1014", ""); simon.Customer.Status != api.CustomerStatusActive || simon.Devices[1].Status != api.DeviceStatusOnline {
		t.Errorf("C-1014 keeps the mobile plan: %+v", simon)
	}
	if st := e.LifecycleStatus(); st.TerminatedCount != 3 || len(st.PendingCancellations) != 0 {
		t.Errorf("status at the end: %+v", st)
	}
	if _, err := e.CancelContract(desk, "C-1009", home, api.CancellationRequest{Mode: api.CancelOrdinary}); CodeOf(err) != api.ErrConflict {
		t.Errorf("cancelling for a cancelled customer: %v", err)
	}
}

// A provider cancellation needs a human level-2 specialist or supervisor,
// and an add-on ends with the subscription it belongs to.
func TestProviderCancellationAndAddOns(t *testing.T) {
	e := testEngine(t, nil)
	laura, _ := e.Overview(desk, "C-1010", "")
	tv := laura.Contracts[1] // TV Plus 4K; the Cinema & Sports add-on follows
	req := api.CancellationRequest{Mode: api.CancelProviderFraud, Reason: "chargeback fraud"}
	for _, c := range []Caller{desk, {Agent: AgentAIL2, Via: ViaMCP}} {
		if res, err := e.CancelContract(c, "C-1010", tv.ID, req); err != nil || res.Outcome != api.OutcomeDenied {
			t.Errorf("%s cancelled for the provider: %+v %v", c.Agent, res, err)
		}
	}
	res, err := e.CancelContract(l2desk, "C-1010", tv.ID, req)
	if err != nil || res.Outcome != api.OutcomeOK || res.Contract.CancelledBy != api.CancelledByProvider || res.Contract.EffectiveDate != "2026-12-21" {
		t.Fatalf("provider cancellation: %+v %v", res, err)
	}
	if _, err := e.RetainContract(desk, "C-1010", tv.ID, api.RetentionRequest{OfferCode: Retention20For12}); CodeOf(err) != api.ErrConflict {
		t.Errorf("a retention offer undid a provider cancellation: %v", err)
	}
	out, err := e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{})
	if err != nil || out.LifecycleDate != "2026-12-21" || len(out.TerminatedContracts) != 2 || out.TerminatedContracts[1].Product != "TV Cinema & Sports" ||
		len(out.DeprovisionedDevices) != 1 || out.DeprovisionedDevices[0].Kind != "tv_box" {
		t.Fatalf("advance by zero days: %+v %v", out, err)
	}
	// Ten of 31 December days stay unused on both: a refund, kept as credit.
	inv := out.GeneratedInvoices[0]
	refund := int64(2900*10/31 + 2500*10/31)
	if inv.AmountRappen != 0 || inv.Status != api.InvoiceCredited || len(inv.LineItems) != 3 || inv.LineItems[2].TotalRappen != refund {
		t.Errorf("final invoice with a refund: %+v", inv)
	}
	if laura, _ = e.Overview(desk, "C-1010", ""); laura.Bundle.Name != "Kombi Duo" || laura.Customer.Status != api.CustomerStatusActive {
		t.Errorf("C-1010 after losing TV: %+v", laura.Bundle)
	}

	// The cancellation level 2 approves (v2) gets an effective date too.
	d, _ := e.RequestChange(desk, api.ChangeRequest{CustomerID: "C-1016", Kind: api.ChangeCancellation, Reason: "moves to a care home"}, false)
	if _, err := e.Decide(l2desk, d.CaseID, api.DecisionRequest{Decision: api.DecisionApprove}); err != nil {
		t.Fatal(err)
	}
	reto, _ := e.Overview(desk, "C-1016", "")
	if k := reto.Contracts[0]; k.Status != api.ContractStatusEnding || k.EffectiveDate != "2027-02-28" || k.CancelledBy != api.CancelledByCustomer {
		t.Errorf("approved cancellation: %+v", k)
	}
	// Ninety days on, the landline has ended, and so has Petra's fibre.
	out, _ = e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 90})
	if len(out.TerminatedContracts) != 2 || out.TerminatedContracts[0].CustomerID != "C-1016" || out.GeneratedInvoices[0].AmountRappen != 1000 ||
		out.GeneratedInvoices[0].Period != "2027-02" {
		t.Errorf("the ending contract was not terminated: %+v", out)
	}
	if reto, _ = e.Overview(desk, "C-1016", ""); reto.Customer.Status != api.CustomerStatusCancelled {
		t.Errorf("C-1016: %+v", reto.Customer)
	}
}

func TestInvoicesPaymentsAndDunning(t *testing.T) {
	e := testEngine(t, nil)
	inv, err := e.CreateInvoice(l2desk, "C-1002", api.InvoiceCreateRequest{Period: "2026-12", DueDate: "2027-01-15", LineItems: []api.InvoiceLineItem{
		{Description: "Technician visit", Quantity: 2, UnitRappen: 9500},
		{Description: "Goodwill", UnitRappen: -2000, VATRateBps: 810},
		{Description: "Late fee", UnitRappen: 1000, VATRateBps: 0, TotalRappen: 99},
	}})
	if err != nil || inv.ID != "R-2026-12-1002-M1" || inv.AmountRappen != 19000-2000+1000 || inv.Status != api.InvoiceOpen ||
		inv.LineItems[0].TotalRappen != 19000 || inv.LineItems[2].VATRateBps != 810 || inv.VATRappen != includedVAT(18000, 810) || len(inv.QRReference) != 27 {
		t.Fatalf("manual invoice: %+v %v", inv, err)
	}
	for name, req := range map[string]api.InvoiceCreateRequest{
		"no items":   {Period: "2026-12", DueDate: "2027-01-15"},
		"bad period": {Period: "December", DueDate: "2027-01-15", LineItems: []api.InvoiceLineItem{{Description: "x", UnitRappen: 1}}},
		"bad date":   {Period: "2026-12", DueDate: "15.01.2027", LineItems: []api.InvoiceLineItem{{Description: "x", UnitRappen: 1}}},
		"negative":   {Period: "2026-12", DueDate: "2027-01-15", LineItems: []api.InvoiceLineItem{{Description: "x", UnitRappen: -1}}},
		"no text":    {Period: "2026-12", DueDate: "2027-01-15", LineItems: []api.InvoiceLineItem{{UnitRappen: 100}}},
		"odd VAT":    {Period: "2026-12", DueDate: "2027-01-15", LineItems: []api.InvoiceLineItem{{Description: "x", UnitRappen: 100, VATRateBps: 1900}}},
	} {
		if _, err := e.CreateInvoice(l2desk, "C-1002", req); CodeOf(err) != api.ErrBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	if inv, err = e.AddInvoiceItem(l2desk, "C-1002", inv.ID, api.InvoiceLineItem{Description: "Credit for the outage", UnitRappen: -3000}); err != nil ||
		inv.AmountRappen != 15000 || len(inv.LineItems) != 4 || inv.SubtotalRappen+inv.VATRappen != 15000 {
		t.Fatalf("credit item: %+v %v", inv, err)
	}
	if _, err := e.AddInvoiceItem(l2desk, "C-1002", inv.ID, api.InvoiceLineItem{Description: "Too much", UnitRappen: -20000}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("a credit above the invoice: %v", err)
	}
	if _, err := e.AddInvoiceItem(l2desk, "C-1002", "R-2026-09-1002", api.InvoiceLineItem{Description: "x", UnitRappen: 100}); CodeOf(err) != api.ErrConflict {
		t.Errorf("an item on a paid invoice: %v", err)
	}
	if _, err := e.PayInvoice(l2desk, "C-1002", inv.ID, api.PaymentRequest{Method: "cash"}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("unknown method: %v", err)
	}
	if inv, err = e.PayInvoice(l2desk, "C-1002", inv.ID, api.PaymentRequest{Method: api.PaymentTWINT, Reference: "TW-1"}); err != nil ||
		inv.Status != api.InvoicePaid || inv.PaidAt == "" || inv.PaymentMethod != api.PaymentTWINT {
		t.Fatalf("payment: %+v %v", inv, err)
	}
	if _, err := e.PayInvoice(l2desk, "C-1002", inv.ID, api.PaymentRequest{Method: api.PaymentTWINT}); CodeOf(err) != api.ErrConflict {
		t.Errorf("paying twice: %v", err)
	}
	if _, err := e.DunInvoice(l2desk, "C-1002", inv.ID, api.DunningRequest{}); CodeOf(err) != api.ErrConflict {
		t.Errorf("dunning a paid invoice: %v", err)
	}
	if _, err := e.DunInvoice(Caller{Agent: AgentAIL2, Via: ViaMCP}, "C-1008", "R-2026-12-1008", api.DunningRequest{}); CodeOf(err) != api.ErrForbidden {
		t.Errorf("dunning by the voice AI: %v", err)
	}

	// The whole dunning ladder on Nora's December invoice (CHF 73).
	const id = "R-2026-12-1008"
	want := []struct {
		status string
		level  int
		amount int64
	}{{api.InvoiceOverdue, 0, 7300}, {api.InvoiceReminder1, 1, 9300}, {api.InvoiceReminder2, 2, 12800}, {api.InvoiceDunningSuspended, 3, 12800}}
	for _, w := range want {
		if inv, err = e.DunInvoice(l2desk, "C-1008", id, api.DunningRequest{Reason: "no payment"}); err != nil || inv.Status != w.status ||
			inv.DunningLevel != w.level || inv.AmountRappen != w.amount || inv.VATRappen != includedVAT(7300, 810) {
			t.Fatalf("dunning to %s: %+v %v", w.status, inv, err)
		}
	}
	nora, _ := e.Overview(desk, "C-1008", "")
	if nora.Customer.Status != api.CustomerStatusSuspended || nora.Devices[0].Status != api.DeviceStatusSuspended || nora.Devices[1].Status != api.DeviceStatusSuspended ||
		inv.DunningFeeRappen != 5500 {
		t.Fatalf("suspension: %+v %+v", nora.Customer, nora.Devices)
	}
	if st := e.LifecycleStatus(); st.SuspendedCustomersCount != 2 || st.DunningInvoicesCount != 10 {
		t.Errorf("status: %+v", st)
	}
	// Paying lifts the suspension, the devices are back.
	if _, err = e.PayInvoice(desk, "C-1008", id, api.PaymentRequest{Method: api.PaymentQRBill}); err != nil {
		t.Fatal(err)
	}
	if nora, _ = e.Overview(desk, "C-1008", ""); nora.Customer.Status != api.CustomerStatusActive || nora.Devices[0].Status != api.DeviceStatusOnline {
		t.Errorf("after the payment: %+v %+v", nora.Customer, nora.Devices)
	}
	// Fabian (suspended since v2) has three overdue invoices: only the last
	// payment reactivates him.
	for i, period := range []string{"2026-09", "2026-10", "2026-11"} {
		if _, err := e.PayInvoice(desk, "C-1019", "R-"+period+"-1019", api.PaymentRequest{Method: api.PaymentCard}); err != nil {
			t.Fatal(err)
		}
		fabian, _ := e.Overview(desk, "C-1019", "")
		if active := fabian.Customer.Status == api.CustomerStatusActive; active != (i == 2) {
			t.Errorf("after %d payments the customer is %s", i+1, fabian.Customer.Status)
		}
	}

	// The last stage: the provider terminates. Léa has one mobile plan.
	for _, status := range []string{api.InvoiceReminder2, api.InvoiceDunningSuspended, api.InvoiceTerminatedByProvider} {
		if inv, err = e.DunInvoice(supdesk, "C-1029", "R-2026-11-1029", api.DunningRequest{}); err != nil || inv.Status != status {
			t.Fatalf("dunning to %s: %+v %v", status, inv, err)
		}
	}
	lea, _ := e.Overview(desk, "C-1029", "")
	if lea.Customer.Status != api.CustomerStatusCancelled || lea.Contracts[0].Status != api.ContractStatusTerminated || lea.Contracts[0].CancelledBy != api.CancelledByProvider ||
		lea.Devices[0].Status != api.DeviceStatusDeprovisioned || !strings.HasSuffix(lea.Invoices[0].ID, "-F2") {
		t.Errorf("termination by the provider: %+v", lea)
	}
	if _, err := e.DunInvoice(supdesk, "C-1029", "R-2026-11-1029", api.DunningRequest{}); CodeOf(err) != api.ErrConflict {
		t.Errorf("dunning past the end: %v", err)
	}
	// The debt stays payable; the customer stays cancelled.
	if _, err := e.PayInvoice(desk, "C-1029", "R-2026-11-1029", api.PaymentRequest{Method: api.PaymentLSV}); err != nil {
		t.Error(err)
	}
	if lea, _ = e.Overview(desk, "C-1029", ""); lea.Customer.Status != api.CustomerStatusCancelled {
		t.Errorf("a payment reactivated a cancelled customer: %+v", lea.Customer)
	}
}

func TestTimeline(t *testing.T) {
	e := testEngine(t, nil)
	if _, err := e.Timeline(voice, "C-1023", "", 50, false); CodeOf(err) != api.ErrVerificationRequired {
		t.Fatalf("the voice AI read a timeline unverified: %v", err)
	}
	seed, err := e.Timeline(desk, "C-1023", "", 50, false)
	if err != nil || len(seed) != 2 || seed[0].Kind != api.EventCustomerCreated || seed[0].TS != "2020-10-01T09:00:00+02:00" ||
		seed[1].Kind != api.EventCancellationScheduled || seed[1].Seq != 0 {
		t.Fatalf("history of the seed: %+v %v", seed, err)
	}
	if got, _ := e.Timeline(desk, "C-1011", "", 50, false); len(got) != 2 || !strings.Contains(got[1].Summary, "L2-0001") {
		t.Errorf("a seeded case is missing: %+v", got)
	}
	st := e.LifecycleStatus().PendingCancellations[0]
	if _, err := e.RetainContract(desk, "C-1023", st.ContractID, api.RetentionRequest{OfferCode: Retention15For6}); err != nil {
		t.Fatal(err)
	}
	d, _ := e.RequestChange(desk, api.ChangeRequest{CustomerID: "C-1023", Kind: api.ChangeCredit, AmountRappen: 500, Reason: "goodwill"}, false)
	if _, err := e.Confirm(desk, d.ID); err != nil {
		t.Fatal(err)
	}
	phone := "+41 00 000 00 99"
	if _, err := e.UpdateCustomer(desk, "C-1023", api.CustomerPatch{Phone: &phone}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PayInvoice(desk, "C-1023", "R-2026-12-1023", api.PaymentRequest{Method: api.PaymentCard}); err != nil {
		t.Fatal(err)
	}
	// Another customer's events stay out.
	if _, err := e.Diagnostics(desk, "C-1002", Seed().customer("C-1002").Devices[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := e.Timeline(desk, "C-1023", "", 50, false)
	var kinds []api.EventKind
	for i, ev := range got {
		kinds = append(kinds, ev.Kind)
		if ev.Summary == "" || ev.Summary == string(ev.Kind) || (i > 0 && parseTS(ev.TS).Before(parseTS(got[i-1].TS))) {
			t.Errorf("event %d: %+v", i, ev)
		}
	}
	want := []api.EventKind{api.EventCustomerCreated, api.EventCancellationScheduled, api.EventContractRetained, api.EventChangeDrafted,
		api.EventChangeConfirmed, api.EventCustomerUpdated, api.EventInvoicePaid}
	if !slices.Equal(kinds, want) {
		t.Fatalf("timeline: %v", kinds)
	}
	if got[5].Summary != "Master data updated: phone." || got[2].Via != ViaREST || got[2].Actor != AgentL1 || got[2].Seq == 0 {
		t.Errorf("entries: %+v %+v", got[2], got[5])
	}
	latest, _ := e.Timeline(desk, "C-1023", "", 2, true)
	if len(latest) != 2 || latest[0].Kind != api.EventInvoicePaid || latest[1].Kind != api.EventCustomerUpdated {
		t.Errorf("the two latest, newest first: %+v", latest)
	}
}

// state = fold(seed, journal) holds for every operation of v3.
func TestReplayOfV3(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j, _, err := OpenJournal(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	e := testEngine(t, j)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.CreateUser(desk, api.UserCreateRequest{Username: "replay", Role: api.PlatformRoleAdmin, Password: strongPassword}, nil)
	must(err)
	role := api.PlatformRoleAgentL2
	_, err = e.UpdateUser(desk, "replay", api.UserPatch{Role: &role})
	must(err)
	_, err = e.ResetPassword(desk, "replay", "another-passphrase-2")
	must(err)
	_, err = e.DeleteUser(desk, "paul.produkt")
	must(err)
	_, err = e.CreateProduct(desk, ProductInput{Code: "tv_kids", Name: "TV Kids", Kind: KindAddOn, ContractKind: KindTV, MonthlyRappen: 600})
	must(err)
	_, err = e.ArchiveProduct(desk, ProductTVReplay)
	must(err)
	discount := int64(3500)
	_, err = e.UpdateBundle(desk, BundleQuattro, BundlePatch{DiscountRappen: &discount})
	must(err)
	_, err = e.SaveRetentionOffer(desk, RetentionOffer{Code: "ret_5_3m", Name: "Stay 5", DiscountPercent: 5, DurationMonths: 3, Active: true})
	must(err)
	_, err = e.DeleteRetentionOffer(desk, RetentionMeshPod)
	must(err)
	_, err = e.AnnouncePrice(desk, PriceAnnouncementRequest{ProductCode: ProductMobilePlus5G, NewMonthlyRappen: 5200})
	must(err)
	_, err = e.CreateCustomer(desk, api.CustomerCreateRequest{Name: "Replay Probe", Segment: "private", Language: "en", Street: "Sample Lane 1",
		PostalCode: "8004", BirthDate: "1990-01-01", Products: []string{ProductFiber10G, "tv_plus_4k", "tv_kids"}})
	must(err)
	city := "Zürich-Wiedikon"
	_, err = e.UpdateCustomer(desk, "C-1031", api.CustomerPatch{City: &city})
	must(err)
	_, err = e.CancelContract(desk, "C-1031", contractOf(t, e, "C-1031", ProductTVPlus4K), api.CancellationRequest{Mode: api.CancelExtraordinary, Reason: "regret"})
	must(err)
	_, err = e.RetainContract(desk, "C-1023", contractOf(t, e, "C-1023", ProductFiber1G), api.RetentionRequest{OfferCode: "ret_5_3m"})
	must(err)
	_, err = e.CancelContract(l2desk, "C-1005", contractOf(t, e, "C-1005", ProductMobileWorldPro), api.CancellationRequest{Mode: api.CancelProviderDunning})
	must(err)
	inv, err := e.CreateInvoice(l2desk, "C-1031", api.InvoiceCreateRequest{Period: "2026-12", DueDate: "2027-01-10",
		LineItems: []api.InvoiceLineItem{{Description: "Installation", UnitRappen: 9900}}})
	must(err)
	_, err = e.AddInvoiceItem(l2desk, "C-1031", inv.ID, api.InvoiceLineItem{Description: "Cable", Quantity: 3, UnitRappen: 500})
	must(err)
	for range 4 {
		_, err = e.DunInvoice(l2desk, "C-1031", inv.ID, api.DunningRequest{})
		must(err)
	}
	_, err = e.PayInvoice(desk, "C-1031", inv.ID, api.PaymentRequest{Method: api.PaymentQRBill})
	must(err)
	for range 3 {
		_, err = e.DunInvoice(l2desk, "C-1029", "R-2026-11-1029", api.DunningRequest{})
		must(err)
	}
	out, err := e.AdvanceLifecycle(supdesk, api.LifecycleAdvanceRequest{Days: 30})
	must(err)
	// Mobile World Pro of C-1005, and TV Plus 4K of C-1031 with its TV Kids add-on.
	if len(out.TerminatedContracts) != 3 || len(out.GeneratedInvoices) != 2 {
		t.Fatalf("terminated: %+v", out.TerminatedContracts)
	}
	want, wantSeq := e.Fingerprint(), func() int64 { s, _ := e.Head(); return s }()
	wantTimeline, _ := e.Timeline(desk, "C-1031", "", 50, false)
	_ = j.Close()

	j2, rec, err := OpenJournal(path, 0)
	if err != nil || !rec.Verify.OK {
		t.Fatalf("reopen: %+v %v", rec, err)
	}
	defer func() { _ = j2.Close() }()
	e2 := testEngine(t, j2)
	if e2.Broken() != "" {
		t.Fatalf("replay broke: %s", e2.Broken())
	}
	if s, _ := e2.Head(); s != wantSeq || e2.Fingerprint() != want {
		t.Errorf("replayed state differs (head %d, want %d)", s, wantSeq)
	}
	if !e2.VerifyLogin("replay", "another-passphrase-2").OK {
		t.Error("the account does not survive a restart")
	}
	gotTimeline, _ := e2.Timeline(desk, "C-1031", "", 50, false)
	a, _ := json.Marshal(wantTimeline)
	b, _ := json.Marshal(gotTimeline)
	if string(a) != string(b) || len(gotTimeline) < 8 {
		t.Errorf("timeline after the replay:\n%s\n%s", a, b)
	}
}
