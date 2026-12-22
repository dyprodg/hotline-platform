package crm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const testPassword = "test-only-passphrase-1"

// Every route of v3 answers with JSON that decodes strictly into its type.
func TestEveryV3RouteAnswers(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	desk := rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}
	l2 := rest{t: t, h: h, persona: telco.AgentL2, user: "admin"}
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}

	var cat telco.CatalogView
	desk.ok("GET", "/v1/catalog", "", &cat)
	if len(cat.Products) != 20 || len(cat.Bundles) != 3 || cat.FamilyDiscountPercent != 20 || len(cat.RetentionOffers) != 4 || cat.PriceAnnouncements == nil {
		t.Errorf("catalog: %+v", cat)
	}
	var cov api.Coverage
	desk.ok("GET", "/v1/coverage?postal_code=7000", "", &cov)
	if cov.City != "Chur" || cov.Fiber1G || !cov.Home5G || cov.RecommendedProduct != telco.Product5GHome {
		t.Errorf("coverage: %+v", cov)
	}
	desk.code("GET", "/v1/coverage?postal_code=70", "", http.StatusBadRequest, api.ErrBadRequest)
	desk.code("GET", "/v1/coverage", "", http.StatusBadRequest, api.ErrBadRequest)

	// Onboarding, master data, timeline.
	var ov api.CustomerOverview
	desk.created("/v1/customers", `{"name":"Flurina Cavegn","segment":"private","language":"de","street":"Beispielweg 4",
		"postal_code":"8004","city":"Zürich","birth_date":"1991-04-02","products":["fiber_10g","mobile_plus_5g"]}`, &ov)
	if ov.Customer.ID != "C-1031" || ov.Customer.PostalCode != "8004" || len(ov.Contracts) != 2 || len(ov.Invoices) != 1 || ov.Coverage == nil || ov.Bundle == nil {
		t.Fatalf("onboarding: %+v", ov)
	}
	desk.code("POST", "/v1/customers", `{"name":"Flurina Cavegn","segment":"private","language":"de","street":"Beispielweg 4",
		"postal_code":"7000","birth_date":"1991-04-02","products":["fiber_10g"]}`, http.StatusConflict, api.ErrConflict)
	var upd api.CustomerUpdateResult
	desk.ok("PATCH", "/v1/customers/C-1031", `{"street":"Beispielgasse 1","postal_code":"7000"}`, &upd)
	if upd.Customer.City != "Chur" || upd.Coverage.PostalCode != "7000" || !strings.Contains(upd.MoveWarning, "Fiber 10G") {
		t.Errorf("move: %+v", upd)
	}
	desk.code("PATCH", "/v1/customers/C-1031", `{"iban":"CH00"}`, http.StatusBadRequest, api.ErrBadRequest)
	var all api.Page[api.Customer]
	desk.ok("GET", "/v1/customers?q=cavegn", "", &all)
	if len(all.Items) != 1 || all.Items[0].PostalCode != "" || all.Items[0].Street != "Beispielgasse 1" {
		t.Errorf("search result: %+v", all.Items)
	}
	var tl api.Page[api.TimelineEvent]
	desk.ok("GET", "/v1/customers/C-1031/timeline?limit=50", "", &tl)
	if len(tl.Items) != 2 || tl.Items[0].Kind != api.EventCustomerCreated || tl.Items[1].Kind != api.EventCustomerUpdated {
		t.Errorf("timeline: %+v", tl.Items)
	}
	desk.ok("GET", "/v1/customers/C-1031/timeline?order=desc&limit=1", "", &tl)
	if len(tl.Items) != 1 || tl.Items[0].Kind != api.EventCustomerUpdated {
		t.Errorf("timeline, newest first: %+v", tl.Items)
	}
	desk.code("GET", "/v1/customers/C-1031/timeline?order=random", "", http.StatusBadRequest, api.ErrBadRequest)
	rest{t: t, h: h, persona: telco.AgentAIL1}.code("GET", "/v1/customers/C-1031/timeline", "", http.StatusForbidden, api.ErrVerificationRequired)

	// Notice, retention and the ticker.
	var st api.LifecycleStatus
	desk.ok("GET", "/v1/lifecycle/status", "", &st)
	if st.LifecycleDate != "2026-12-21" || len(st.PendingCancellations) != 1 {
		t.Fatalf("lifecycle status: %+v", st)
	}
	petra := st.PendingCancellations[0]
	var k api.Contract
	desk.ok("POST", "/v1/customers/C-1023/contracts/"+petra.ContractID+"/retain", `{"offer_code":"ret_15_6m","reason":"stays"}`, &k)
	if k.Status != api.ContractStatusActive || k.RetentionDiscountPercent != 15 || k.MonthlyRappen != 5015 || k.Code != telco.ProductFiber1G {
		t.Errorf("retained: %+v", k)
	}
	desk.ok("POST", "/v1/customers/C-1031/contracts/"+ov.Contracts[0].ID+"/cancel", `{"mode":"extraordinary","reason":"regret"}`, &k)
	if k.Status != api.ContractStatusPendingCancellation || k.EffectiveDate != "2027-01-04" || k.EarlyTerminationFeeRappen != 40000 || k.CancelledBy != api.CancelledByCustomer {
		t.Errorf("cancelled: %+v", k)
	}
	desk.code("POST", "/v1/customers/C-1031/contracts/"+ov.Contracts[0].ID+"/cancel", `{"mode":"ordinary"}`, http.StatusConflict, api.ErrConflict)
	desk.code("POST", "/v1/customers/C-1031/contracts/K-9999/cancel", `{"mode":"ordinary"}`, http.StatusNotFound, api.ErrNotFound)
	// A provider cancellation needs a specialist's persona; the voice AI
	// persona needs a verification.
	desk.code("POST", "/v1/customers/C-1031/contracts/"+ov.Contracts[1].ID+"/cancel", `{"mode":"provider_fraud"}`, http.StatusForbidden, api.ErrForbidden)
	rest{t: t, h: h, persona: telco.AgentAIL1}.code("POST", "/v1/customers/C-1031/contracts/"+ov.Contracts[1].ID+"/cancel", `{"mode":"ordinary"}`,
		http.StatusForbidden, api.ErrVerificationRequired)
	var adv api.LifecycleAdvanceResult
	sup.ok("POST", "/v1/lifecycle/advance", `{"days":14}`, &adv)
	if adv.LifecycleDate != "2027-01-04" || len(adv.TerminatedContracts) != 1 || len(adv.DeprovisionedDevices) != 1 || len(adv.GeneratedInvoices) != 1 ||
		adv.GeneratedInvoices[0].AmountRappen != 7900*4/31+40000 {
		t.Errorf("advance: %+v", adv)
	}
	sup.code("POST", "/v1/lifecycle/advance", `{"days":-1}`, http.StatusBadRequest, api.ErrBadRequest)

	// Billing.
	var inv api.Invoice
	l2.created("/v1/customers/C-1002/invoices", `{"period":"2027-01","due_date":"2027-02-15","line_items":[{"description":"Technician visit","quantity":1,"unit_rappen":9500,"total_rappen":9500,"vat_rate_bps":810}]}`, &inv)
	if inv.AmountRappen != 9500 || inv.VATRappen != 712 || inv.SubtotalRappen != 8788 || inv.Status != api.InvoiceOpen {
		t.Errorf("invoice: %+v", inv)
	}
	l2.ok("POST", "/v1/customers/C-1002/invoices/"+inv.ID+"/items", `{"description":"Goodwill","quantity":1,"unit_rappen":-1500}`, &inv)
	if inv.AmountRappen != 8000 || len(inv.LineItems) != 2 {
		t.Errorf("item: %+v", inv)
	}
	l2.ok("POST", "/v1/customers/C-1002/invoices/"+inv.ID+"/dunning", `{"reason":"not paid"}`, &inv)
	l2.ok("POST", "/v1/customers/C-1002/invoices/"+inv.ID+"/dunning", ``, &inv)
	if inv.Status != api.InvoiceReminder1 || inv.DunningLevel != 1 || inv.DunningFeeRappen != 2000 || inv.AmountRappen != 10000 {
		t.Errorf("dunning: %+v", inv)
	}
	desk.ok("POST", "/v1/customers/C-1002/invoices/"+inv.ID+"/pay", `{"method":"qr_bill","reference":"RF18 0000"}`, &inv)
	if inv.Status != api.InvoicePaid || inv.PaymentMethod != api.PaymentQRBill || inv.PaidAt == "" {
		t.Errorf("payment: %+v", inv)
	}
	desk.code("POST", "/v1/customers/C-1002/invoices/"+inv.ID+"/pay", `{"method":"qr_bill"}`, http.StatusConflict, api.ErrConflict)
	desk.code("POST", "/v1/customers/C-1002/invoices/R-0000/pay", `{"method":"qr_bill"}`, http.StatusNotFound, api.ErrNotFound)
	// The existing invoice list carries the new fields next to the old ones.
	var invoices api.Page[api.Invoice]
	desk.ok("GET", "/v1/customers/C-1007/invoices?limit=1", "", &invoices)
	if i := invoices.Items[0]; i.ID != "R-2026-12-1007" || i.AmountRappen != 9800 || len(i.LineItems) != 4 || i.CreditorIBAN != api.CreditorIBAN || len(i.QRReference) != 27 {
		t.Errorf("seeded invoice: %+v", i)
	}

	// The catalog.
	var p telco.Product
	desk.created("/v1/catalog/products", `{"code":"tv_kids","name":"TV Kids","kind":"addon","contract_kind":"tv","monthly_rappen":600,"description":"Children's channels."}`, &p)
	if !p.Active || p.NoticeDays != 60 || p.MinTermMonths != 12 {
		t.Errorf("product: %+v", p)
	}
	desk.code("POST", "/v1/catalog/products", `{"code":"tv_kids","name":"TV Kids","kind":"addon","contract_kind":"tv","monthly_rappen":600}`, http.StatusConflict, api.ErrConflict)
	desk.ok("PATCH", "/v1/catalog/products/tv_kids", `{"code":"tv_kids","kind":"addon","monthly_rappen":700,"active":true}`, &p)
	if p.MonthlyRappen != 700 {
		t.Errorf("patched product: %+v", p)
	}
	desk.ok("DELETE", "/v1/catalog/products/tv_kids", "", &p)
	if p.Active {
		t.Errorf("archived product: %+v", p)
	}
	desk.code("DELETE", "/v1/catalog/products/nope", "", http.StatusNotFound, api.ErrNotFound)
	var b telco.Bundle
	desk.ok("PATCH", "/v1/catalog/bundles/kombi_trio", `{"discount_rappen":2800}`, &b)
	if b.DiscountRappen != 2800 || b.Name != "Kombi Trio" {
		t.Errorf("bundle: %+v", b)
	}
	var o telco.RetentionOffer
	desk.ok("POST", "/v1/catalog/retention-offers", `{"code":"ret_10_3m","name":"Stay 10","discount_percent":10,"duration_months":3,"description":"Ten percent."}`, &o)
	if !o.Active {
		t.Errorf("a new offer is on sale by default: %+v", o)
	}
	desk.ok("DELETE", "/v1/catalog/retention-offers/ret_10_3m", "", &o)
	var a telco.PriceAnnouncement
	desk.ok("POST", "/v1/catalog/price-announcement", `{"product_code":"mobile_start","new_monthly_rappen":3100,"effective_date":"2027-03-01"}`, &a)
	if a.ID != "PA-0001" || a.OldMonthlyRappen != 2900 || a.SpecialCancellationUntil != "2027-03-01" || a.AffectedCustomers == 0 {
		t.Errorf("announcement: %+v", a)
	}
	desk.ok("GET", "/v1/catalog", "", &cat)
	if len(cat.Products) != 21 || len(cat.PriceAnnouncements) != 1 || len(cat.RetentionOffers) != 4 {
		t.Errorf("catalog after the edits: %d products, %d announcements", len(cat.Products), len(cat.PriceAnnouncements))
	}
	var v api.AuditVerifyResult
	desk.ok("GET", "/v1/audit/verify", "", &v)
	if !v.OK || v.Entries < 15 {
		t.Errorf("audit after v3 writes: %+v", v)
	}
}

func TestAccountsOverREST(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	admin := rest{t: t, h: h, persona: telco.AgentL1, user: "dispo", role: "admin", bootstrap: "dispo, root@example.com, bad name!"}

	var list api.Page[api.UserAccount]
	admin.ok("GET", "/v1/users", "", &list)
	if len(list.Items) != 7 || list.Items[0].Username != "dispo" || list.Items[0].Source != api.UserSourceBootstrap || list.Items[0].Role != api.PlatformRoleAdmin ||
		list.Items[2].Source != api.UserSourceCRM || list.Items[2].HasPassword {
		t.Fatalf("accounts: %+v", list.Items)
	}
	var u api.UserAccount
	admin.created("/v1/users", `{"username":"petra.pm","display_name":"Petra Produkt","email":"petra@example.com","role":"product_manager","password":"`+testPassword+`"}`, &u)
	if u.Username != "petra.pm" || !u.HasPassword || !u.Active {
		t.Fatalf("created: %+v", u)
	}
	admin.code("POST", "/v1/users", `{"username":"dispo","role":"admin","password":"`+testPassword+`"}`, http.StatusConflict, api.ErrConflict)
	admin.code("POST", "/v1/users", `{"username":"short","role":"admin","password":"123456789"}`, http.StatusBadRequest, api.ErrBadRequest)
	admin.code("POST", "/v1/users", `{"username":"x","role":"admin","password":"`+testPassword+`","password_hash":"x"}`, http.StatusBadRequest, api.ErrBadRequest)
	admin.ok("PATCH", "/v1/users/petra.pm", `{"role":"supervisor","agent_id":"sara-sup"}`, &u)
	if u.Role != api.PlatformRoleSupervisor || u.AgentID != telco.AgentSupervisor {
		t.Errorf("patched: %+v", u)
	}
	admin.ok("POST", "/v1/users/lea.muster/password", `{"password":"`+testPassword+`"}`, &u)
	if !u.HasPassword {
		t.Errorf("password set on a directory account: %+v", u)
	}
	// Bootstrap accounts live in the users file.
	admin.code("PATCH", "/v1/users/dispo", `{"active":false}`, http.StatusConflict, api.ErrConflict)
	admin.code("DELETE", "/v1/users/dispo", "", http.StatusConflict, api.ErrConflict)
	admin.code("POST", "/v1/users/dispo/password", `{"password":"`+testPassword+`"}`, http.StatusConflict, api.ErrConflict)
	admin.code("DELETE", "/v1/users/nobody", "", http.StatusNotFound, api.ErrNotFound)

	// The internal routes answer wallboard-api only: no proxied request, with
	// or without public writes.
	direct := rest{t: t, h: h}
	var res api.AuthVerifyResult
	direct.ok("POST", "/v1/internal/auth/verify", `{"username":"petra.pm","password":"`+testPassword+`"}`, &res)
	if !res.OK || res.Role != api.PlatformRoleSupervisor || res.DisplayName != "Petra Produkt" || len(res.Tag) != 12 {
		t.Fatalf("verify: %+v", res)
	}
	var wrong api.AuthVerifyResult
	direct.ok("POST", "/v1/internal/auth/verify", `{"username":"petra.pm","password":"wrong-password"}`, &wrong)
	if wrong != (api.AuthVerifyResult{}) {
		t.Errorf("wrong password: %+v", wrong)
	}
	var status api.AuthUserStatus
	direct.ok("GET", "/v1/internal/auth/user/petra.pm", "", &status)
	if !status.Exists || !status.Active || len(status.Tag) != 12 {
		t.Errorf("status: %+v", status)
	}
	var unknown api.AuthUserStatus
	direct.ok("GET", "/v1/internal/auth/user/nobody", "", &unknown)
	if unknown != (api.AuthUserStatus{}) {
		t.Errorf("unknown account: %+v", unknown)
	}
	admin.code("POST", "/v1/internal/auth/verify", `{"username":"petra.pm","password":"`+testPassword+`"}`, http.StatusNotFound, api.ErrNotFound)
	admin.code("GET", "/v1/internal/auth/user/petra.pm", "", http.StatusNotFound, api.ErrNotFound)

	admin.ok("DELETE", "/v1/users/petra.pm", "", &u)
	var gone api.AuthUserStatus
	direct.ok("GET", "/v1/internal/auth/user/petra.pm", "", &gone)
	if gone.Exists {
		t.Error("a deleted account still exists")
	}
	// No answer carries a password hash, the audit log included.
	for _, path := range []string{"/v1/users", "/v1/audit?limit=200"} {
		if body := admin.do("GET", path, "").Body.String(); strings.Contains(body, "argon2") || strings.Contains(body, testPassword) {
			t.Errorf("%s leaks a password or its hash", path)
		}
	}
	if body := admin.do("GET", "/v1/audit?limit=200", "").Body.String(); !strings.Contains(body, `"password_hash":"[redacted]"`) {
		t.Errorf("the audit log does not show the redaction: %s", body)
	}
}

// The platform role wallboard-api passes decides who may use the write
// routes of v3; the routes of v2 stay as they were.
func TestPlatformRoles(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	as := func(role, persona string) rest {
		return rest{t: t, h: h, persona: persona, user: "someone", role: role}
	}
	type call struct{ method, path, body string }
	users := call{"GET", "/v1/users", ""}
	createUser := call{"POST", "/v1/users", `{"username":"new.user","role":"agent_l1","password":"` + testPassword + `"}`}
	product := call{"PATCH", "/v1/catalog/products/landline", `{"description":"Flat rate."}`}
	announce := call{"POST", "/v1/catalog/price-announcement", `{"product_code":"landline","new_monthly_rappen":1100}`}
	customer := call{"PATCH", "/v1/customers/C-1001", `{"language":"fr"}`}
	pay := call{"POST", "/v1/customers/C-1001/invoices/R-2026-12-1001/pay", `{"method":"card"}`}
	item := call{"POST", "/v1/customers/C-1002/invoices/R-2026-12-1002/items", `{"description":"Fee","unit_rappen":100}`}
	dun := call{"POST", "/v1/customers/C-1003/invoices/R-2026-12-1003/dunning", `{}`}
	advance := call{"POST", "/v1/lifecycle/advance", `{"days":0}`}
	forbidden := map[string][]call{
		"agent_l1":        {users, createUser, product, announce, item, dun, advance},
		"agent_l2":        {users, createUser, product, announce, advance},
		"wfm_planner":     {users, createUser, product, announce, customer, pay, item, dun, advance},
		"product_manager": {users, createUser, customer, pay, item, dun, advance},
		"supervisor":      {users, createUser, product, announce},
		"root":            {users, createUser, product, announce, customer, pay, item, dun, advance},
	}
	for role, calls := range forbidden {
		for _, c := range calls {
			as(role, telco.AgentL2).code(c.method, c.path, c.body, http.StatusForbidden, api.ErrForbidden)
		}
	}
	allowed := []struct {
		role string
		c    call
	}{
		{"product_manager", product}, {"product_manager", announce}, {"agent_l1", customer}, {"agent_l1", pay},
		{"agent_l2", item}, {"agent_l2", dun}, {"supervisor", advance}, {"admin", users}, {"admin", createUser}, {"admin", advance},
	}
	for _, a := range allowed {
		if rec := as(a.role, telco.AgentL2).do(a.c.method, a.c.path, a.c.body); rec.Code/100 != 2 {
			t.Errorf("%s %s %s = %d %s", a.role, a.c.method, a.c.path, rec.Code, rec.Body)
		}
	}
	// A provider cancellation is back-office work.
	k := telco.Seed().Customers[0].Contracts[0].ID
	as("agent_l1", telco.AgentL2).code("POST", "/v1/customers/C-1001/contracts/"+k+"/cancel", `{"mode":"provider_fraud"}`, http.StatusForbidden, api.ErrForbidden)
	if rec := as("agent_l2", telco.AgentL2).do("POST", "/v1/customers/C-1001/contracts/"+k+"/cancel", `{"mode":"provider_fraud"}`); rec.Code != http.StatusOK {
		t.Errorf("provider cancellation by level 2: %d %s", rec.Code, rec.Body)
	}
	// Reads and the routes of v2 do not depend on the platform role.
	planner := as("wfm_planner", telco.AgentL1)
	planner.ok("GET", "/v1/catalog", "", nil)
	planner.ok("GET", "/v1/lifecycle/status", "", &api.LifecycleStatus{})
	planner.ok("GET", "/v1/customers/C-1001/timeline", "", nil)
	planner.ok("POST", "/v1/changes", `{"customer_id":"C-1004","kind":"credit","amount_rappen":100,"reason":"x"}`, &api.ChangeDraft{})
	planner.ok("POST", "/v1/calllab/runs", `{"scenario":"tv_box_freeze"}`, nil)
}

// Anonymous visitors stay read-only on the routes of v3 too, a DELETE needs
// no content type, and a login check is not a write.
func TestV3WriteGuards(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	anon := rest{t: t, h: h, role: "admin"}
	anon.code("POST", "/v1/customers", `{}`, http.StatusForbidden, api.ErrReadOnly)
	anon.code("DELETE", "/v1/users/lea.muster", "", http.StatusForbidden, api.ErrReadOnly)
	anon.code("POST", "/v1/lifecycle/advance", `{"days":1}`, http.StatusForbidden, api.ErrReadOnly)
	anon.ok("GET", "/v1/lifecycle/status", "", nil)
	// The account list is no public read.
	anon.code("GET", "/v1/users", "", http.StatusForbidden, api.ErrReadOnly)
	rest{t: t, h: newService(t, Config{PublicWrites: true}).APIHandler()}.ok("GET", "/v1/users", "", &api.Page[api.UserAccount]{})

	del := httptest.NewRequest(http.MethodDelete, "/v1/users/marco.beispiel", nil)
	del.Header.Set(userHeader, "admin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, del)
	if rec.Code != http.StatusOK {
		t.Errorf("DELETE without a content type = %d %s", rec.Code, rec.Body)
	}
	post := httptest.NewRequest(http.MethodPost, "/v1/internal/auth/verify", strings.NewReader(`{"username":"x","password":"y"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, post)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a login check without JSON = %d", rec.Code)
	}
	// The write budget does not starve logins.
	s.writes = newBucket(1, 0.0001)
	signed := rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}
	signed.do("POST", "/v1/quotes", `{"customer_id":"C-1001","bundle":"none"}`)
	signed.code("POST", "/v1/quotes", `{"customer_id":"C-1001","bundle":"none"}`, http.StatusTooManyRequests, api.ErrRateLimited)
	rest{t: t, h: h}.ok("POST", "/v1/internal/auth/verify", `{"username":"x","password":"y"}`, &api.AuthVerifyResult{})
}
