package crm

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Omnichannel inbox and customer self-service portal event kinds pushed onto
// the live CRM event stream so /flow pulses alongside voice calls.
const (
	eventTicketCreated       api.EventKind = "ticket.created"
	eventTicketReplied       api.EventKind = "ticket.replied"
	eventTicketAssigned      api.EventKind = "ticket.assigned"
	eventTicketStatusChanged api.EventKind = "ticket.status_changed"
	eventPortalSubmitted     api.EventKind = "portal.submitted"

	defaultGenerateCount = 3
	maxTicketQueryLen    = 200
)

type ticketListResponse struct {
	Items []omni.Ticket   `json:"items"`
	Stats omni.InboxStats `json:"stats"`
}

type portalCustomerResponse struct {
	Overview api.CustomerOverview `json:"overview"`
	Tickets  []omni.Ticket        `json:"tickets"`
}

type portalSubmitRequest struct {
	Channel  omni.Channel  `json:"channel"`
	Category omni.Category `json:"category"`
	Subject  string        `json:"subject"`
	Body     string        `json:"body"`
	Language string        `json:"language"`
}

// routesInbox registers the written inbox (/v1/tickets/*) and customer
// self-service portal (/v1/portal/*) routes on the internal REST mux.
func (s *Service) routesInbox(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/tickets", s.listTickets)
	mux.HandleFunc("GET /v1/tickets/stats", s.ticketStats)
	mux.HandleFunc("GET /v1/tickets/{id}", s.getTicket)
	mux.HandleFunc("POST /v1/tickets", s.createTicket)
	mux.HandleFunc("POST /v1/tickets/{id}/reply", s.replyTicket)
	mux.HandleFunc("POST /v1/tickets/{id}/assign", s.assignTicket)
	mux.HandleFunc("PATCH /v1/tickets/{id}/status", s.updateTicketStatus)
	mux.HandleFunc("POST /v1/tickets/generate", s.generateTickets)

	mux.HandleFunc("GET /v1/portal/customers/{id}", s.portalCustomer)
	mux.HandleFunc("POST /v1/portal/customers/{id}/submit", s.portalSubmit)
	mux.HandleFunc("POST /v1/portal/customers/{id}/self-service-action", s.portalSelfServiceAction)
}

func (s *Service) now() time.Time {
	if s.cfg.Clock != nil {
		return s.cfg.Clock.Now()
	}
	return time.Now().In(omni.Zurich)
}

func (s *Service) failOmni(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, omni.ErrNotFound):
		writeError(w, http.StatusNotFound, api.ErrNotFound, err.Error())
	case errors.Is(err, omni.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
	case errors.Is(err, omni.ErrConflict):
		writeError(w, http.StatusConflict, api.ErrConflict, err.Error())
	default:
		s.log.Error("inbox request failed", "err", err)
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
	}
}

func (s *Service) publishTicketEvent(kind api.EventKind, actor string, t omni.Ticket, edge api.EdgeID) {
	sev := api.SeverityNormal
	if t.Triage.Sentiment == omni.SentimentAngry || t.Priority == omni.PriorityVIP {
		sev = api.SeverityAnomaly
	}
	caseID := t.ID
	if t.LinkedCaseID != "" {
		caseID = t.LinkedCaseID
	}
	s.eng.Hub().Publish(api.CRMEvent{
		TS:         s.now().In(omni.Zurich).Format(time.RFC3339),
		Kind:       kind,
		Actor:      actor,
		CustomerID: t.CustomerID,
		CaseID:     caseID,
		Edge:       edge,
		Severity:   sev,
	})
}

func (s *Service) lookupCRMCustomer(id string) (api.Customer, bool) {
	want := strings.ToUpper(strings.TrimSpace(id))
	if want == "" {
		return api.Customer{}, false
	}
	for _, c := range s.eng.Customers(want, api.MaxPageLimit) {
		if c.ID == want {
			return c, true
		}
	}
	return api.Customer{}, false
}

func (s *Service) listTickets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	search := q.Get("q")
	if len(search) > maxTicketQueryLen {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "query too long")
		return
	}
	filter := omni.TicketFilter{
		Status:        omni.TicketStatus(q.Get("status")),
		Channel:       omni.Channel(q.Get("channel")),
		Category:      omni.Category(q.Get("category")),
		Priority:      omni.Priority(q.Get("priority")),
		CustomerID:    strings.TrimSpace(q.Get("customer_id")),
		AssignedAgent: strings.TrimSpace(q.Get("assigned_agent")),
		Query:         search,
	}
	if filter.Status != "" && !filter.Status.Valid() {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown status")
		return
	}
	if filter.Channel != "" && !filter.Channel.Valid() {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown channel")
		return
	}
	if filter.Category != "" && !filter.Category.Valid() {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown category")
		return
	}
	if filter.Priority != "" && !filter.Priority.Valid() {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown priority")
		return
	}
	writeJSON(w, http.StatusOK, ticketListResponse{
		Items: s.inbox.List(filter),
		Stats: s.inbox.Stats(),
	})
}

func (s *Service) ticketStats(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.inbox.Stats())
}

func (s *Service) getTicket(w http.ResponseWriter, r *http.Request) {
	t, err := s.inbox.Get(r.PathValue("id"))
	if err != nil {
		s.failOmni(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Service) createTicket(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req omni.CreateTicketRequest
	if !decode(w, r, &req) {
		return
	}
	if req.CustomerID != "" {
		if cust, found := s.lookupCRMCustomer(req.CustomerID); found {
			req.CustomerID = cust.ID
			if strings.TrimSpace(req.CustomerName) == "" {
				req.CustomerName = cust.Name
			}
			if strings.TrimSpace(req.Segment) == "" {
				req.Segment = cust.Segment
			}
			if strings.TrimSpace(req.Language) == "" {
				req.Language = cust.Language
			}
		}
	}
	t, err := s.inbox.Create(req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.publishTicketEvent(eventTicketCreated, c.Agent, t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusCreated, t)
}

func (s *Service) replyTicket(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req omni.ReplyRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.AgentID) == "" {
		req.AgentID = c.Agent
	}
	if strings.TrimSpace(req.AuthorName) == "" {
		if ag, found := s.eng.Agent(req.AgentID); found {
			req.AuthorName = ag.Name
		}
	}
	t, err := s.inbox.Reply(r.PathValue("id"), req)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	edge := api.EdgeCRMAudit
	if t.Status == omni.StatusEscalatedL2 {
		edge = api.EdgeCRML2
	}
	s.publishTicketEvent(eventTicketReplied, req.AgentID, t, edge)
	writeJSON(w, http.StatusOK, t)
}

func (s *Service) assignTicket(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		AgentID string `json:"agent_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	agentID := strings.TrimSpace(body.AgentID)
	if agentID == "" {
		agentID = c.Agent
	}
	t, err := s.inbox.Assign(r.PathValue("id"), agentID)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.publishTicketEvent(eventTicketAssigned, c.Agent, t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusOK, t)
}

func (s *Service) updateTicketStatus(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		Status       omni.TicketStatus `json:"status"`
		LinkedCaseID string            `json:"linked_case_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	t, err := s.inbox.UpdateStatus(r.PathValue("id"), body.Status, body.LinkedCaseID)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	edge := api.EdgeCRMAudit
	if t.Status == omni.StatusEscalatedL2 {
		edge = api.EdgeCRML2
	}
	s.publishTicketEvent(eventTicketStatusChanged, c.Agent, t, edge)
	writeJSON(w, http.StatusOK, t)
}

func (s *Service) generateTickets(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		Count *int `json:"count"`
	}
	if !decode(w, r, &body) {
		return
	}
	count := defaultGenerateCount
	if body.Count != nil {
		count = *body.Count
	}
	items := s.inbox.GenerateBatch(count)
	for _, t := range items {
		s.publishTicketEvent(eventTicketCreated, c.Agent, t, api.EdgeAgentCRM)
	}
	writeJSON(w, http.StatusOK, ticketListResponse{
		Items: items,
		Stats: s.inbox.Stats(),
	})
}

func portalCaller(r *http.Request) telco.Caller {
	return telco.Caller{Agent: telco.AgentL1, Via: telco.ViaREST, User: "portal:" + user(r)}
}

func (s *Service) portalCustomer(w http.ResponseWriter, r *http.Request) {
	ov, err := s.eng.Overview(portalCaller(r), r.PathValue("id"), "")
	if err != nil {
		s.fail(w, err)
		return
	}
	tickets := s.inbox.List(omni.TicketFilter{CustomerID: ov.Customer.ID})
	writeJSON(w, http.StatusOK, portalCustomerResponse{
		Overview: ov,
		Tickets:  tickets,
	})
}

func isPortalChannel(ch omni.Channel) bool {
	return ch == omni.ChannelWebForm || ch == omni.ChannelAppChat || ch == omni.ChannelRegisteredLetter
}

func (s *Service) portalSubmit(w http.ResponseWriter, r *http.Request) {
	cust, ok := s.lookupCRMCustomer(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "customer not found")
		return
	}
	var req portalSubmitRequest
	if !decode(w, r, &req) {
		return
	}
	ch := req.Channel
	if ch == "" {
		ch = omni.ChannelWebForm
	}
	if !isPortalChannel(ch) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "channel must be web_form, app_chat or registered_letter")
		return
	}
	if req.Category != "" && !req.Category.Valid() {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown category")
		return
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = cust.Language
	}
	t, err := s.inbox.Create(omni.CreateTicketRequest{
		CustomerID:   cust.ID,
		CustomerName: cust.Name,
		Segment:      cust.Segment,
		Channel:      ch,
		Language:     lang,
		Subject:      req.Subject,
		Body:         req.Body,
	})
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.publishTicketEvent(eventPortalSubmitted, "portal", t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusCreated, t)
}

func isSelfServiceAction(action string) bool {
	return action == api.ActionRebootRouter || action == api.ActionResetTVBox || action == api.ActionOptimizeWiFi
}

func (s *Service) portalSelfServiceAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeviceID string `json:"device_id"`
		Action   string `json:"action"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.DeviceID = strings.TrimSpace(body.DeviceID)
	body.Action = strings.TrimSpace(body.Action)
	if body.DeviceID == "" {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "device_id is required")
		return
	}
	if !isSelfServiceAction(body.Action) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "action must be reboot_router, reset_tv_box or optimize_wifi")
		return
	}
	res, err := s.eng.RemoteAction(portalCaller(r), r.PathValue("id"), body.DeviceID, api.RemoteActionRequest{Action: body.Action})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
