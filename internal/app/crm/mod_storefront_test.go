package crm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/omni"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// shopCall sends a request the way wallboard-api's shop proxy does: no
// staff user, the client address in X-Hotline-Client.
func shopCall(t *testing.T, h http.Handler, method, path, body, clientAddr string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if clientAddr != "" {
		req.Header.Set(clientHeader, clientAddr)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeInto(t *testing.T, rec *httptest.ResponseRecorder, want int, v any) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
	}
	if v != nil {
		if err := strict(rec.Body.Bytes(), v); err != nil {
			t.Fatalf("decode: %v\n%s", err, rec.Body)
		}
	}
}

const orderBody = `{"products":["mobile_plus_5g","fiber_10g"],"name":"Fantasia Muster","birth_year":1988,` +
	`"street":"Demoweg 1","postal_code":"8004","password":"a-long-demo-passphrase","accept_fiction":true}`

func TestStorefrontVATIncludedNotDoubled(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	codes := []string{telco.ProductMobilePlus5G, telco.ProductFiber10G, telco.ProductTVPlus4K}
	b, _ := json.Marshal(shopQuoteRequest{Products: codes, PostalCode: "8004"})
	var q shopQuoteResult
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/quote", string(b), "192.0.2.1"), http.StatusOK, &q)

	// The same engine as the CRM quotes.
	want, err := telco.Price(codes)
	if err != nil {
		t.Fatal(err)
	}
	if q.MonthlyRappen != want.MonthlyRappen || q.Bundle != telco.BundleTrio || q.SavingsRappen != want.DiscountRappen {
		t.Fatalf("quote %+v, engine %+v", q, want)
	}
	// 49 + 79 + 29 - 25 (Kombi Trio) = CHF 132.00, VAT inside: 13200 * 810 / 10810 = 989.
	if q.MonthlyRappen != 13200 || q.ListRappen != 15700 || q.MonthlyVATRappen != 989 || !q.VATIncluded || q.VATRateBps != 810 {
		t.Errorf("VAT not taken out of the inclusive price: %+v", q)
	}
	var lines int64
	for _, l := range q.Lines {
		lines += l.MonthlyRappen
	}
	if lines != q.MonthlyRappen {
		t.Errorf("lines add up to %d, total %d: VAT must not be a line on top", lines, q.MonthlyRappen)
	}
	if h := q.NextBundleHint; h == nil || h.Bundle != telco.BundleQuattro || h.AddProduct != telco.ProductLandline ||
		h.AddMonthlyRappen != 500 || h.ExtraSavingsRappen != 500 {
		t.Errorf("upsell hint %+v", q.NextBundleHint)
	}

	// The first invoice of an order carries the same total and the same VAT.
	var order shopOrderResult
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "192.0.2.1"), http.StatusCreated, &order)
	var inv api.Page[api.Invoice]
	rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}.ok(http.MethodGet, "/v1/customers/"+order.CustomerID+"/invoices", "", &inv)
	if len(inv.Items) != 1 {
		t.Fatalf("invoices %+v", inv)
	}
	first := inv.Items[0]
	if first.AmountRappen != order.MonthlyRappen || first.VATRappen != order.MonthlyVATRappen ||
		first.SubtotalRappen+first.VATRappen != first.AmountRappen {
		t.Errorf("invoice %+v, order %+v", first, order)
	}
	if first.AmountRappen != 11300 || first.VATRappen != telco.IncludedVAT(11300, api.VATRateBps) {
		t.Errorf("Kombi Duo invoice %d (VAT %d), want 11300 incl. VAT", first.AmountRappen, first.VATRappen)
	}
}

func TestStorefrontCheckoutCreatesCRMRecords(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	events, cancel := s.eng.Hub().Subscribe(64)
	defer cancel()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sub, _ := s.v4.bus.Subscribe(ctx, 0, nil)
	defer sub.Close()

	// Without the fiction checkbox nothing is created.
	noConsent := strings.Replace(orderBody, `"accept_fiction":true`, `"accept_fiction":false`, 1)
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", noConsent, "192.0.2.2"); rec.Code != http.StatusBadRequest {
		t.Fatalf("order without consent = %d", rec.Code)
	}
	for _, bad := range []string{
		strings.Replace(orderBody, `"Fantasia Muster"`, `"max@real-mail.ch"`, 1),
		strings.Replace(orderBody, `"a-long-demo-passphrase"`, `"short"`, 1),
		strings.Replace(orderBody, `"8004"`, `"0123"`, 1),
		strings.Replace(orderBody, `"accept_fiction":true`, `"accept_fiction":true,"email":"real@person.ch"`, 1),
	} {
		if rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", bad, "192.0.2.2"); rec.Code != http.StatusBadRequest {
			t.Errorf("bad order = %d %s", rec.Code, rec.Body)
		}
	}

	var order shopOrderResult
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "192.0.2.2"), http.StatusCreated, &order)
	if order.CustomerID != "C-1031" || order.OrderID != "O-1031" || order.Login != "C-1031" || order.Bundle != telco.BundleDuo ||
		!strings.HasSuffix(order.Email, "example.com") || order.TicketID == "" || order.InvoiceID == "" {
		t.Fatalf("order %+v", order)
	}

	staff := rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}
	var ov api.CustomerOverview
	staff.ok(http.MethodGet, "/v1/customers/C-1031", "", &ov)
	if ov.Customer.Name != "Fantasia Muster" || len(ov.Contracts) != 2 || ov.Bundle == nil || ov.Bundle.Name != "Kombi Duo" {
		t.Errorf("customer %+v", ov)
	}
	if len(ov.Invoices) != 1 || len(ov.Invoices[0].QRReference) != 27 || !strings.HasPrefix(ov.Invoices[0].CreditorIBAN, "CH00") {
		t.Errorf("first QR invoice %+v", ov.Invoices)
	}
	var tk omni.Ticket
	staff.ok(http.MethodGet, "/v1/tickets/"+order.TicketID, "", &tk)
	if tk.CustomerID != "C-1031" || tk.Channel != omni.ChannelWebForm || !strings.Contains(tk.Subject, "O-1031") {
		t.Errorf("inbox ticket %+v", tk)
	}

	sawCustomer, sawTicket := false, false
	for !sawCustomer || !sawTicket {
		select {
		case ev := <-events:
			sawCustomer = sawCustomer || (ev.Kind == api.EventCustomerCreated && ev.CustomerID == "C-1031")
			sawTicket = sawTicket || (ev.Kind == eventTicketCreated && ev.CustomerID == "C-1031")
		case <-time.After(2 * time.Second):
			t.Fatalf("CRM events: customer %t, ticket %t", sawCustomer, sawTicket)
		}
	}
	sawOps := false
	for !sawOps {
		select {
		case batch := <-sub.Events():
			for _, ev := range batch.Events {
				sawOps = sawOps || (ev.Kind == opsapi.EventIntegrationActionExecuted && ev.ID == "O-1031" && ev.Data["action"] == "order.placed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no order event on the ops bus")
		}
	}

	// The new account signs in at once; a wrong password does not.
	verify := func(login, password string) customerVerifyResult {
		t.Helper()
		b, _ := json.Marshal(customerVerifyRequest{Login: login, Password: password})
		var res customerVerifyResult
		decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/internal/customer-auth/verify", string(b), ""), http.StatusOK, &res)
		return res
	}
	if res := verify("c-1031", "a-long-demo-passphrase"); !res.OK || res.CustomerID != "C-1031" || res.Demo || res.Tag == "" {
		t.Errorf("new account login %+v", res)
	}
	if res := verify(order.Email, "a-long-demo-passphrase"); !res.OK || res.CustomerID != "C-1031" {
		t.Errorf("login by e-mail %+v", res)
	}
	if res := verify("C-1031", demoPassword); res.OK {
		t.Error("a storefront account opens with the demo password")
	}
	if res := verify("C-1007", demoPassword); !res.OK || !res.Demo || res.DisplayName == "" {
		t.Errorf("demo account %+v", res)
	}
	if res := verify("C-9999", demoPassword); res.OK {
		t.Error("unknown account signed in")
	}
	// The login check is for wallboard-api only, never for the proxy.
	if rec := shopCall(t, h, http.MethodPost, "/v1/internal/customer-auth/verify", `{"login":"C-1007","password":"demo-helvetiatel"}`, "",
		userHeader, "admin"); rec.Code != http.StatusNotFound {
		t.Errorf("verify through the proxy = %d", rec.Code)
	}
}

func TestStorefrontRateAndDailyCap(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	for i := range shopOrdersPerHour {
		if rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "198.51.100.7"); rec.Code != http.StatusCreated {
			t.Fatalf("order %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "198.51.100.7")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("4th order from one address = %d", rec.Code)
	}
	// Another address still may, until the day's cap.
	s.shop.orderDay = &dailyCap{limit: 4}
	s.shop.orderDay.take(s.now())
	s.shop.orderDay.take(s.now())
	s.shop.orderDay.take(s.now())
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "198.51.100.8"); rec.Code != http.StatusCreated {
		t.Fatalf("order from a second address = %d %s", rec.Code, rec.Body)
	}
	rec = shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "198.51.100.9")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "today") {
		t.Fatalf("order over the daily cap = %d %s", rec.Code, rec.Body)
	}
	// The cap holds across a demo reset and opens again the next day.
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "admin"}
	sup.ok(http.MethodPost, "/v1/demo/reset", "{}", nil)
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/orders", orderBody, "198.51.100.10"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("reset lifted the daily cap: %d", rec.Code)
	}
	if !s.shop.orderDay.take(s.now().Add(24 * time.Hour)) {
		t.Error("the daily cap did not open on the next day")
	}

	contact := `{"subject":"Frage","body":"Wie lange dauert die Aktivierung?"}`
	for i := range shopContactsPerHour {
		if rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", contact, "203.0.113.5"); rec.Code != http.StatusCreated {
			t.Fatalf("message %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", contact, "203.0.113.5"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("6th message from one address = %d", rec.Code)
	}
	s.shop.contactDy = &dailyCap{limit: 1}
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", contact, "203.0.113.6"); rec.Code != http.StatusCreated {
		t.Errorf("message from another address = %d", rec.Code)
	}
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", contact, "203.0.113.7"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("message over the daily cap = %d", rec.Code)
	}

	// The window of a quota slides on; the table of addresses stays bounded.
	q := newQuota(1, time.Minute)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	if !q.take("a", now) || q.take("a", now.Add(30*time.Second)) || !q.take("a", now.Add(time.Minute)) {
		t.Error("quota window")
	}
}

func TestContactFormTriageIntoInbox(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	staff := rest{t: t, h: h, persona: telco.AgentL1, user: "admin"}
	var before ticketListResponse
	staff.ok(http.MethodGet, "/v1/tickets", "", &before)

	// The preview runs the same triage and stores nothing.
	var preview shopTriageView
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/triage",
		`{"subject":"Rechnung doppelt belastet","body":"Sie haben mir die Rechnung zweimal abgebucht."}`, "192.0.2.9"), http.StatusOK, &preview)
	if preview.Category != omni.CategoryBilling || preview.Language != "de" {
		t.Errorf("preview %+v", preview)
	}

	body := `{"subject":"Internet geht nicht","body":"Seit heute Morgen habe ich kein Internet mehr, der Router blinkt rot.",` +
		`"postal_code":"6900","customer_ref":"C-1007"}`
	var res shopContactResult
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/contact", body, "192.0.2.9"), http.StatusCreated, &res)
	if res.TicketID == "" || res.Triage.Category != omni.CategoryTechnical || res.Triage.Intent != omni.IntentInternetOutage || res.Triage.Deflection != "" {
		t.Fatalf("contact %+v", res)
	}
	var tk omni.Ticket
	staff.ok(http.MethodGet, "/v1/tickets/"+res.TicketID, "", &tk)
	if tk.Channel != omni.ChannelWebForm || tk.Category != omni.CategoryTechnical || tk.Triage.DetectedIntent != omni.IntentInternetOutage {
		t.Errorf("inbox ticket %+v", tk)
	}
	// A customer number typed into a public form is quoted, never trusted.
	if tk.CustomerID != "" || !strings.Contains(tk.Messages[0].Body, "nicht verifiziert: C-1007") {
		t.Errorf("unverified customer number linked the ticket: %+v", tk)
	}

	// With the Lugano outage on, the same message is deflected.
	staff.ok(http.MethodPost, "/v1/wfm/incidents/"+"fiber_outage_lugano", `{"active":true}`, nil)
	decodeInto(t, shopCall(t, h, http.MethodPost, "/v1/shop/contact", body, "192.0.2.9"), http.StatusCreated, &res)
	if !strings.Contains(res.Triage.Deflection, "Bekannte Störung") {
		t.Errorf("no deflection during the outage: %+v", res.Triage)
	}

	// The honeypot answers like a success and files nothing.
	rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", `{"subject":"x","body":"y","website":"http://spam.example"}`, "192.0.2.9")
	if rec.Code != http.StatusAccepted {
		t.Errorf("honeypot = %d", rec.Code)
	}
	var after ticketListResponse
	staff.ok(http.MethodGet, "/v1/tickets", "", &after)
	if after.Stats.Total != before.Stats.Total+2 {
		t.Errorf("tickets %d -> %d, want +2", before.Stats.Total, after.Stats.Total)
	}
	if rec := shopCall(t, h, http.MethodPost, "/v1/shop/contact", `{"subject":"","body":""}`, "192.0.2.10"); rec.Code != http.StatusBadRequest {
		t.Errorf("empty message = %d", rec.Code)
	}
}

func TestPublicStatusReflectsOutage(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	status := func() shopStatusView {
		t.Helper()
		var st shopStatusView
		rec := shopCall(t, h, http.MethodGet, "/v1/shop/status", "", "")
		decodeInto(t, rec, http.StatusOK, &st)
		if strings.Contains(rec.Body.String(), "C-1") || strings.Contains(rec.Body.String(), "a-zh-") {
			t.Errorf("the public status carries customer or agent data: %s", rec.Body)
		}
		return st
	}
	region := func(st shopStatusView, code string) regionStatus {
		for _, r := range st.Regions {
			if r.Code == code {
				return r
			}
		}
		t.Fatalf("no region %s in %+v", code, st)
		return regionStatus{}
	}
	service := func(r regionStatus, kind string) string {
		for _, sv := range r.Services {
			if sv.Kind == kind {
				return sv.State
			}
		}
		return ""
	}

	st := status()
	if st.State != stateOperational || len(st.Regions) != 4 || len(st.Incidents) != 0 {
		t.Fatalf("calm status %+v", st)
	}
	for i, code := range []string{"ZH", "BE", "GE", "TI"} {
		if st.Regions[i].Code != code || !st.Regions[i].SiteUp {
			t.Errorf("region %d = %+v", i, st.Regions[i])
		}
	}

	staff := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "sara", role: string(api.PlatformRoleSupervisor)}
	staff.ok(http.MethodPost, "/v1/wfm/incidents/fiber_outage_lugano", `{"active":true}`, nil)
	st = status()
	ti := region(st, "TI")
	if st.State != stateOutage || ti.State != stateOutage || service(ti, "internet") != stateOutage || service(ti, "tv") != stateOutage {
		t.Errorf("Lugano outage not on the status page: %+v", st)
	}
	if zh := region(st, "ZH"); zh.State != stateOperational {
		t.Errorf("ZH %+v", zh)
	}
	if len(st.Incidents) != 1 || st.Incidents[0].Regions[0] != "TI" {
		t.Errorf("incidents %+v", st.Incidents)
	}

	staff.ok(http.MethodPost, "/v1/acd/chaos", `{"action":"site_down","site":"site_ge"}`, nil)
	ge := region(status(), "GE")
	if ge.SiteUp || service(ge, "support") != stateDegraded || service(ge, "internet") != stateOperational {
		t.Errorf("site down in Genève: %+v", ge)
	}

	staff.ok(http.MethodPost, "/v1/wfm/incidents/fiber_outage_lugano", `{"active":false}`, nil)
	staff.ok(http.MethodPost, "/v1/acd/chaos", `{"action":"site_up","site":"site_ge"}`, nil)
	if st := status(); st.State != stateOperational {
		t.Errorf("after the incident: %+v", st)
	}
	if regionForPostal("6900") != "TI" || regionForPostal("1203") != "GE" || regionForPostal("3011") != "BE" || regionForPostal("8004") != "ZH" {
		t.Error("postcode regions")
	}
}
