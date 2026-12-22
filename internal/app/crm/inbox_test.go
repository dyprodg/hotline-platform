package crm

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestInboxRoutesEndToEnd(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	desk := rest{t: t, h: h, persona: telco.AgentL1, user: "lea"}
	sup := rest{t: t, h: h, persona: telco.AgentSupervisor, user: "sara"}

	events, cancel := s.eng.Hub().Subscribe(32)
	defer cancel()

	// 1. List and stats
	var list ticketListResponse
	desk.ok(http.MethodGet, "/v1/tickets", "", &list)
	if len(list.Items) == 0 || list.Stats.Total != len(list.Items) {
		t.Fatalf("unexpected initial list: count=%d stats=%+v", len(list.Items), list.Stats)
	}
	var stats omni.InboxStats
	desk.ok(http.MethodGet, "/v1/tickets/stats", "", &stats)
	if stats.Total != list.Stats.Total {
		t.Errorf("stats mismatch: %+v vs %+v", stats, list.Stats)
	}

	// Filter by channel, status, priority, customer_id, q
	var filtered ticketListResponse
	desk.ok(http.MethodGet, "/v1/tickets?channel=email&priority=vip", "", &filtered)
	if len(filtered.Items) == 0 {
		t.Fatal("expected VIP email tickets in seed")
	}
	for _, item := range filtered.Items {
		if item.Channel != omni.ChannelEmail || item.Priority != omni.PriorityVIP {
			t.Errorf("filter leaked ticket %+v", item)
		}
	}

	// Get single ticket
	var single omni.Ticket
	desk.ok(http.MethodGet, "/v1/tickets/"+list.Items[0].ID, "", &single)
	if single.ID != list.Items[0].ID {
		t.Errorf("got %s want %s", single.ID, list.Items[0].ID)
	}

	// 2. Create ticket -> 201 + live CRMEvent
	rec := desk.do(http.MethodPost, "/v1/tickets",
		`{"customer_id":"C-1012","channel":"email","subject":"Facture double CHF 180.00!","body":"C'est inacceptable!! Double facturation sur R-2026-12-1012."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/tickets = %d %s", rec.Code, rec.Body)
	}
	var created omni.Ticket
	if err := strict(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created ticket: %v", err)
	}
	if created.CustomerName != "Muster Schreinerei GmbH" || created.Priority != omni.PriorityVIP || created.Language != "fr" {
		t.Errorf("unexpected created ticket: %+v", created)
	}
	select {
	case ev := <-events:
		if ev.Kind != eventTicketCreated || ev.Edge != api.EdgeAgentCRM || ev.Severity != api.SeverityAnomaly || ev.CustomerID != "C-1012" {
			t.Errorf("unexpected create event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected CRMEvent for created ticket")
	}

	// 3. Assign (auto-assign current persona when agent_id is omitted)
	var assigned omni.Ticket
	desk.ok(http.MethodPost, "/v1/tickets/"+created.ID+"/assign", `{}`, &assigned)
	if assigned.AssignedAgent != telco.AgentL1 || assigned.Status != omni.StatusAssigned {
		t.Errorf("auto-assign: %+v", assigned)
	}
	<-events // ticket.assigned

	// Explicit assign
	desk.ok(http.MethodPost, "/v1/tickets/"+created.ID+"/assign", `{"agent_id":"marco-l2"}`, &assigned)
	if assigned.AssignedAgent != telco.AgentL2 {
		t.Errorf("explicit assign: %+v", assigned)
	}
	<-events // ticket.assigned

	// 4. Reply (internal note then public reply)
	var replied omni.Ticket
	desk.ok(http.MethodPost, "/v1/tickets/"+created.ID+"/reply", `{"body":"Checking billing log.","internal_note":true}`, &replied)
	last := replied.Messages[len(replied.Messages)-1]
	if last.Sender != omni.SenderInternalNote || last.AuthorName != "Lea Muster" {
		t.Errorf("internal note message: %+v", last)
	}
	<-events // ticket.replied

	desk.ok(http.MethodPost, "/v1/tickets/"+created.ID+"/reply", `{"body":"Nous créditons le montant.","status":"resolved"}`, &replied)
	if replied.Status != omni.StatusResolved {
		t.Errorf("reply status: %s", replied.Status)
	}
	select {
	case ev := <-events:
		if ev.Kind != eventTicketReplied || ev.Edge != api.EdgeCRMAudit {
			t.Errorf("unexpected reply event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected CRMEvent for reply")
	}

	// 5. Status patch with linked L2 case
	var patched omni.Ticket
	desk.ok(http.MethodPatch, "/v1/tickets/"+created.ID+"/status", `{"status":"escalated_l2","linked_case_id":"L2-0004"}`, &patched)
	if patched.Status != omni.StatusEscalatedL2 || patched.LinkedCaseID != "L2-0004" {
		t.Errorf("patched ticket: %+v", patched)
	}
	select {
	case ev := <-events:
		if ev.Edge != api.EdgeCRML2 || ev.CaseID != "L2-0004" {
			t.Errorf("expected L2 edge & linked case id: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected CRMEvent for status patch")
	}

	// 6. Generate batch
	var batch ticketListResponse
	desk.ok(http.MethodPost, "/v1/tickets/generate", `{"count":3}`, &batch)
	if len(batch.Items) != 3 || batch.Stats.Total != list.Stats.Total+4 {
		t.Errorf("generate batch: got %d items, total %d", len(batch.Items), batch.Stats.Total)
	}
	for range 3 {
		select {
		case <-events:
		case <-time.After(time.Second):
			t.Fatal("expected CRMEvent per generated ticket")
		}
	}

	// 7. Reset also resets inbox
	sup.ok(http.MethodPost, "/v1/demo/reset", `{}`, &api.AuditEntry{})
	var afterReset omni.InboxStats
	desk.ok(http.MethodGet, "/v1/tickets/stats", "", &afterReset)
	if afterReset.Total != list.Stats.Total {
		t.Errorf("inbox did not reset: total=%d want=%d", afterReset.Total, list.Stats.Total)
	}
}

func TestPortalRoutesEndToEnd(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	h := s.APIHandler()
	anon := rest{t: t, h: h}

	events, cancel := s.eng.Hub().Subscribe(32)
	defer cancel()

	// 1. Portal customer overview + tickets
	var bundle portalCustomerResponse
	anon.ok(http.MethodGet, "/v1/portal/customers/C-1007", "", &bundle)
	if bundle.Overview.Customer.Name != "Luca Beispiel" || bundle.Overview.Bundle == nil {
		t.Fatalf("unexpected portal overview: %+v", bundle.Overview)
	}
	if len(bundle.Tickets) == 0 {
		t.Fatal("expected existing seed ticket for C-1007")
	}
	// Drain customer.viewed event from Overview
	<-events

	// 2. Submit ticket via portal -> 201 + visible in /v1/tickets + emits CRMEvent
	rec := anon.do(http.MethodPost, "/v1/portal/customers/C-1007/submit",
		`{"channel":"web_form","category":"billing","subject":"Domanda fattura R-2026-12-1007","body":"Buongiorno, ho una domanda sulla fattura R-2026-12-1007."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("portal submit = %d %s", rec.Code, rec.Body)
	}
	var created omni.Ticket
	if err := strict(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode portal ticket: %v", err)
	}
	if created.CustomerID != "C-1007" || created.CustomerName != "Luca Beispiel" || created.Channel != omni.ChannelWebForm || created.Language != "it" {
		t.Errorf("unexpected portal ticket: %+v", created)
	}
	select {
	case ev := <-events:
		if ev.Kind != eventPortalSubmitted || ev.Actor != "portal" || ev.CustomerID != "C-1007" || ev.Edge != api.EdgeAgentCRM {
			t.Errorf("unexpected portal event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected CRMEvent for portal submit")
	}

	// Verify it appears in portal customer bundle immediately
	var updated portalCustomerResponse
	anon.ok(http.MethodGet, "/v1/portal/customers/C-1007", "", &updated)
	if len(updated.Tickets) != len(bundle.Tickets)+1 {
		t.Errorf("portal tickets count = %d want %d", len(updated.Tickets), len(bundle.Tickets)+1)
	}

	// 3. Self-service remote action on C-1013 router (Wi-Fi congestion) heals the fault live
	var c1013 portalCustomerResponse
	anon.ok(http.MethodGet, "/v1/portal/customers/C-1013", "", &c1013)
	var routerID string
	for _, d := range c1013.Overview.Devices {
		if d.Kind == "router" {
			routerID = d.ID
			break
		}
	}
	if routerID == "" {
		t.Fatal("expected router device for C-1013")
	}
	var act api.RemoteActionResult
	anon.ok(http.MethodPost, "/v1/portal/customers/C-1013/self-service-action", `{"device_id":"`+routerID+`","action":"optimize_wifi"}`, &act)
	if act.Outcome != api.OutcomeOK || act.Action != api.ActionOptimizeWiFi {
		t.Errorf("unexpected self-service action result: %+v", act)
	}
	var healed portalCustomerResponse
	anon.ok(http.MethodGet, "/v1/portal/customers/C-1013", "", &healed)
	for _, d := range healed.Overview.Devices {
		if d.ID == routerID && d.Status != "online" {
			t.Errorf("expected router %s to become online after optimize_wifi, got %s", routerID, d.Status)
		}
	}
}

func TestInboxAndPortalErrorCases(t *testing.T) {
	s := newService(t, Config{PublicWrites: false})
	h := s.APIHandler()
	anon := rest{t: t, h: h}
	desk := rest{t: t, h: h, persona: telco.AgentL1, user: "lea"}

	// Read-only guard when anonymous and PublicWrites is false
	anon.code(http.MethodPost, "/v1/tickets", `{"channel":"email","subject":"x","body":"y"}`, http.StatusForbidden, api.ErrReadOnly)
	anon.code(http.MethodPost, "/v1/portal/customers/C-1001/submit", `{"channel":"web_form","subject":"x","body":"y"}`, http.StatusForbidden, api.ErrReadOnly)

	// Invalid query filters
	desk.code(http.MethodGet, "/v1/tickets?status=bogus", "", http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodGet, "/v1/tickets?channel=sms", "", http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodGet, "/v1/tickets?category=other", "", http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodGet, "/v1/tickets?priority=urgent", "", http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodGet, "/v1/tickets?q="+strings.Repeat("a", 201), "", http.StatusBadRequest, api.ErrBadRequest)

	// Not found
	desk.code(http.MethodGet, "/v1/tickets/TKT-9999", "", http.StatusNotFound, api.ErrNotFound)
	desk.code(http.MethodGet, "/v1/portal/customers/C-9999", "", http.StatusNotFound, api.ErrNotFound)
	desk.code(http.MethodPost, "/v1/portal/customers/C-9999/submit", `{"channel":"web_form","subject":"x","body":"y"}`, http.StatusNotFound, api.ErrNotFound)

	// Invalid payloads
	desk.code(http.MethodPost, "/v1/tickets", `{"channel":"pigeon","subject":"x","body":"y"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/tickets", `{"channel":"email","subject":"","body":"y"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/tickets/TKT-4001/assign", `{"agent_id":"BAD AGENT!"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPatch, "/v1/tickets/TKT-4001/status", `{"status":"bogus"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/portal/customers/C-1001/submit", `{"channel":"email","subject":"x","body":"y"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/portal/customers/C-1001/submit", `{"channel":"web_form","category":"bogus","subject":"x","body":"y"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/portal/customers/C-1007/self-service-action", `{"device_id":"","action":"reboot_router"}`, http.StatusBadRequest, api.ErrBadRequest)
	desk.code(http.MethodPost, "/v1/portal/customers/C-1007/self-service-action", `{"device_id":"D-3001","action":"format_disk"}`, http.StatusBadRequest, api.ErrBadRequest)

	// Conflict: replying publicly to an already resolved ticket
	var list ticketListResponse
	desk.ok(http.MethodGet, "/v1/tickets?status=resolved", "", &list)
	if len(list.Items) == 0 {
		t.Fatal("expected resolved ticket in seed")
	}
	desk.code(http.MethodPost, "/v1/tickets/"+list.Items[0].ID+"/reply", `{"body":"hello again"}`, http.StatusConflict, api.ErrConflict)
}

func TestInboxConcurrentAccess(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	s.writes = newBucket(500, 500)
	h := s.APIHandler()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			c := rest{t: t, h: h, persona: telco.AgentL1, user: "lea"}
			var list ticketListResponse
			c.ok(http.MethodGet, "/v1/tickets", "", &list)
			c.ok(http.MethodGet, "/v1/tickets/stats", "", &omni.InboxStats{})
			if n%2 == 0 {
				rec := c.do(http.MethodPost, "/v1/portal/customers/C-1001/submit",
					`{"channel":"app_chat","subject":"Concurrent chat","body":"Hallo, kurze Frage zu meiner Rechnung."}`)
				if rec.Code != http.StatusCreated {
					t.Errorf("concurrent submit = %d %s", rec.Code, rec.Body)
				}
			} else {
				var batch ticketListResponse
				c.ok(http.MethodPost, "/v1/tickets/generate", `{"count":1}`, &batch)
			}
		}(i)
	}
	wg.Wait()
}
