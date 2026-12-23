package crm

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// newTicket files a written request and returns it.
func newTicket(t *testing.T, c rest, customer, subject, body string) omni.Ticket {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"customer_id": customer, "channel": "email", "subject": subject, "body": body})
	var tk omni.Ticket
	c.created("/v1/tickets", string(b), &tk)
	return tk
}

func preview(t *testing.T, c rest, id string) omni.AutoResolvePreview {
	t.Helper()
	var p omni.AutoResolvePreview
	c.ok(http.MethodPost, "/v1/tickets/"+id+"/auto-resolve/preview", "", &p)
	return p
}

// lastDecision returns the newest inbox decision of the journal.
func lastDecision(t *testing.T, s *Service) (api.AuditEntry, telco.InboxDecision) {
	t.Helper()
	page := s.eng.Audit(0, api.MaxPageLimit)
	for i := len(page.Items) - 1; i >= 0; i-- {
		if en := page.Items[i]; en.Kind == api.EventInboxDecision {
			var d telco.InboxDecision
			if err := json.Unmarshal(en.Payload, &d); err != nil {
				t.Fatal(err)
			}
			return en, d
		}
	}
	t.Fatal("no inbox decision in the journal")
	return api.AuditEntry{}, telco.InboxDecision{}
}

func TestAutoResolveAcceptExecutesActionAndAudits(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "lea"}
	events, cancel := s.eng.Hub().Subscribe(64)
	defer cancel()

	tk := newTicket(t, desk, "C-1001", "Rechnung doppelt belastet",
		"Guten Tag, auf meiner Rechnung R-2026-11-1001 wurden CHF 15.00 doppelt belastet. Bitte um Gutschrift. Danke")
	p := preview(t, desk, tk.ID)
	if p.Mode != omni.ModeSimulated || p.CostMicroCHF != 0 || p.Tier != omni.TierPrivate || p.TierCapRappen != 2000 ||
		p.Action != omni.AutoActionCreditAndResolve || p.ProposedCreditRappen != 1500 || p.Verdict != omni.VerdictAutoResolveL1 {
		t.Fatalf("preview: %+v", p)
	}
	if got, _ := s.inbox.Get(tk.ID); got.Status != omni.StatusNew || len(got.Messages) != 1 {
		t.Fatalf("a preview changed the ticket: %+v", got)
	}
	headBefore, _ := s.eng.Head()

	var res autoResolveDecisionResponse
	desk.ok(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision", `{"decision":"accept","reason":"checked invoice"}`, &res)
	if res.Ticket.Status != omni.StatusResolved || res.Ticket.AssignedAgent != telco.AgentL1 {
		t.Fatalf("ticket after accept: %+v", res.Ticket)
	}
	msgs := res.Ticket.Messages
	if len(msgs) != 3 || msgs[1].Sender != omni.SenderInternalNote || !strings.Contains(msgs[1].Body, "Goodwill credit CHF 15.00 booked") ||
		msgs[2].Sender != omni.SenderAgent || msgs[2].Body != p.ProposedReply {
		t.Fatalf("thread after accept: %+v", msgs)
	}
	if res.Preview.Status != omni.PreviewAccepted || res.Preview.DecidedBy != telco.AgentL1 || res.Preview.AuditSeq != res.Audit.Seq {
		t.Fatalf("preview after accept: %+v", res.Preview)
	}
	en, d := lastDecision(t, s)
	if en.Seq != headBefore+1 || en.Hash != res.Audit.Hash || en.Actor != telco.AgentL1 {
		t.Fatalf("journal entry: %+v (head before %d)", en, headBefore)
	}
	if d.Decision != "accept" || d.CreditRappen != 1500 || d.TierCapRappen != 2000 || d.ResultStatus != string(omni.StatusResolved) ||
		d.TicketID != tk.ID || d.CustomerID != "C-1001" || d.Mode != omni.ModeSimulated || len(d.ReplyChecksum) != 64 {
		t.Fatalf("journal payload: %+v", d)
	}
	if v := s.eng.VerifyAudit(); !v.OK {
		t.Fatalf("audit chain broken: %+v", v)
	}
	seen := false
	for len(events) > 0 {
		if ev := <-events; ev.Kind == api.EventInboxDecision && ev.CustomerID == "C-1001" {
			seen = true
		}
	}
	if !seen {
		t.Error("no live event for the decision")
	}
	// A decided preview cannot be decided again; a resolved ticket takes no preview.
	if rec := desk.do(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision", `{"decision":"accept"}`); rec.Code != http.StatusConflict {
		t.Fatalf("second accept = %d %s", rec.Code, rec.Body)
	}
	if rec := desk.do(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/preview", ""); rec.Code != http.StatusConflict {
		t.Fatalf("preview of a resolved ticket = %d", rec.Code)
	}

	// A Business credit of CHF 80 is within the tier cap but above Lea's own
	// approval limit of CHF 50: a level-2 specialist must accept it.
	biz := newTicket(t, desk, "C-1012", "Facture double",
		"Bonjour, sur notre facture R-2026-11-1012, CHF 80.00 ont été facturés à double. Merci de corriger.")
	bp := preview(t, desk, biz.ID)
	if bp.Tier != omni.TierBusiness || bp.Temper != omni.TemperSLAFocused || bp.ProposedCreditRappen != 8000 || bp.Language != "fr" {
		t.Fatalf("business preview: %+v", bp)
	}
	if rec := desk.do(http.MethodPost, "/v1/tickets/"+biz.ID+"/auto-resolve/decision", `{"decision":"accept"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("accept above the agent's limit = %d %s", rec.Code, rec.Body)
	}
	l2 := rest{t: t, h: s.APIHandler(), persona: telco.AgentL2, user: "marco"}
	l2.ok(http.MethodPost, "/v1/tickets/"+biz.ID+"/auto-resolve/decision", `{"decision":"accept"}`, &res)
	if res.Ticket.Status != omni.StatusResolved {
		t.Fatalf("business after l2 accept: %+v", res.Ticket)
	}
	if _, d := lastDecision(t, s); d.CreditRappen != 8000 || d.ApprovingAgent != telco.AgentL2 || d.ApprovalLimit != 50000 {
		t.Fatalf("business journal payload: %+v", d)
	}

	// A ticket that changed after its preview must be previewed again.
	other := newTicket(t, desk, "C-1002", "Umzug", "Guten Tag, ich ziehe am 1. Februar nach 3011 Bern um. Bitte Anschluss umziehen. Danke")
	preview(t, desk, other.ID)
	desk.ok(http.MethodPost, "/v1/tickets/"+other.ID+"/reply", `{"body":"note","internal_note":true}`, nil)
	if rec := desk.do(http.MethodPost, "/v1/tickets/"+other.ID+"/auto-resolve/decision", `{"decision":"accept"}`); rec.Code != http.StatusConflict {
		t.Fatalf("accept of a stale preview = %d %s", rec.Code, rec.Body)
	}
}

func TestAutoResolveDenyKeepsTicketOpen(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "lea"}
	tk := newTicket(t, desk, "C-1001", "Rechnung doppelt belastet",
		"Guten Tag, auf meiner Rechnung R-2026-11-1001 wurden CHF 15.00 doppelt belastet. Bitte um Gutschrift. Danke")
	p := preview(t, desk, tk.ID)

	for _, body := range []string{`{"decision":"deny"}`, `{"decision":"deny","reason":"   "}`, `{"decision":"maybe","reason":"x"}`, `{"decision":"deny","reason":"x","extra":1}`} {
		if rec := desk.do(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := desk.do(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision",
		`{"decision":"deny","reason":"x","preview_id":"ARP-999999"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown preview = %d", rec.Code)
	}
	var res autoResolveDecisionResponse
	desk.ok(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision",
		`{"decision":"deny","reason":"Customer already got a credit by phone","preview_id":"`+p.ID+`"}`, &res)
	if res.Ticket.Status != omni.StatusNew || res.Ticket.AssignedAgent != "" {
		t.Fatalf("deny changed the ticket's status: %+v", res.Ticket)
	}
	last := res.Ticket.Messages[len(res.Ticket.Messages)-1]
	if len(res.Ticket.Messages) != 2 || last.Sender != omni.SenderInternalNote || !strings.Contains(last.Body, "Customer already got a credit by phone") {
		t.Fatalf("deny left no internal note: %+v", res.Ticket.Messages)
	}
	for _, m := range res.Ticket.Messages {
		if m.Sender == omni.SenderAgent {
			t.Fatal("a denied preview sent a reply to the customer")
		}
	}
	if res.Preview.Status != omni.PreviewDenied || res.Preview.DecisionReason != "Customer already got a credit by phone" {
		t.Fatalf("preview after deny: %+v", res.Preview)
	}
	if _, d := lastDecision(t, s); d.Decision != "deny" || d.CreditRappen != 0 || d.ResultStatus != string(omni.StatusNew) || d.Reason == "" {
		t.Fatalf("deny journal payload: %+v", d)
	}
	// The ticket stays open for manual handling: a fresh preview works.
	if again := preview(t, desk, tk.ID); again.ID == p.ID || again.Status != omni.PreviewPending {
		t.Fatalf("second preview: %+v", again)
	}
	if v := s.eng.VerifyAudit(); !v.OK {
		t.Fatalf("audit chain broken: %+v", v)
	}
}

func TestAutoResolveExceedingCapEscalatesL2(t *testing.T) {
	s := newService(t, Config{PublicWrites: true})
	desk := rest{t: t, h: s.APIHandler(), persona: telco.AgentL1, user: "lea"}
	tk := newTicket(t, desk, "C-1001", "Rechnung doppelt belastet",
		"Guten Tag, auf meiner Rechnung R-2026-11-1001 wurden CHF 35.00 doppelt belastet. Bitte um Gutschrift. Danke")
	p := preview(t, desk, tk.ID)
	if p.Verdict != omni.VerdictEscalateL2 || p.Action != omni.AutoActionEscalateL2 || p.RequestedCreditRappen != 3500 ||
		p.ProposedCreditRappen != 0 || p.Risk != omni.RiskHigh || p.TierCapRappen != 2000 {
		t.Fatalf("preview over the cap: %+v", p)
	}
	if strings.Contains(p.ProposedReply, "CHF") {
		t.Errorf("an escalation reply promises money:\n%s", p.ProposedReply)
	}
	var res autoResolveDecisionResponse
	desk.ok(http.MethodPost, "/v1/tickets/"+tk.ID+"/auto-resolve/decision", `{"decision":"accept"}`, &res)
	if res.Ticket.Status != omni.StatusEscalatedL2 {
		t.Fatalf("ticket after accepting an escalation: %+v", res.Ticket)
	}
	if _, d := lastDecision(t, s); d.CreditRappen != 0 || d.Action != omni.AutoActionEscalateL2 || d.ResultStatus != string(omni.StatusEscalatedL2) {
		t.Fatalf("escalation journal payload: %+v", d)
	}
}
