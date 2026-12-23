package omni

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Channel is how a written request reached HelvetiaTel.
type Channel string

// Channels of the written inbox.
const (
	ChannelEmail            Channel = "email"
	ChannelAppChat          Channel = "app_chat"
	ChannelWebForm          Channel = "web_form"
	ChannelRegisteredLetter Channel = "registered_letter"
)

// Channels lists every channel in display order.
var Channels = []Channel{ChannelEmail, ChannelAppChat, ChannelWebForm, ChannelRegisteredLetter}

// Category is what a written request is about.
type Category string

// Categories of the written inbox.
const (
	CategoryCancellation Category = "cancellation"
	CategoryBilling      Category = "billing"
	CategoryTechnical    Category = "technical"
	CategoryMove         Category = "move"
	CategoryComplaint    Category = "complaint"
	CategoryGeneral      Category = "general"
)

// Categories lists every category in display order.
var Categories = []Category{CategoryCancellation, CategoryBilling, CategoryTechnical, CategoryMove, CategoryComplaint, CategoryGeneral}

// TicketStatus is where a ticket stands.
type TicketStatus string

// Ticket statuses.
const (
	StatusNew             TicketStatus = "new"
	StatusAssigned        TicketStatus = "assigned"
	StatusWaitingCustomer TicketStatus = "waiting_customer"
	StatusEscalatedL2     TicketStatus = "escalated_l2"
	StatusResolved        TicketStatus = "resolved"
)

// TicketStatuses lists every status in workflow order.
var TicketStatuses = []TicketStatus{StatusNew, StatusAssigned, StatusWaitingCustomer, StatusEscalatedL2, StatusResolved}

// Priority ranks a ticket.
type Priority string

// Priorities. VIP is every business customer and has the short SLA.
const (
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
	PriorityVIP    Priority = "vip"
)

// Sender says who wrote a message of a ticket.
type Sender string

// Senders.
const (
	SenderCustomer     Sender = "customer"
	SenderAgent        Sender = "agent"
	SenderSystem       Sender = "system"
	SenderInternalNote Sender = "internal_note"
)

// Written inbox constants.
const (
	// WrittenInboxVQ is the virtual queue every written request lands in.
	WrittenInboxVQ = "VQ_WRITTEN_INBOX"
	// SLAVIPHours is the time to a first answer for a VIP ticket.
	SLAVIPHours = 4
	// SLAStandardHours is the time to a first answer for every other ticket.
	SLAStandardHours = 24
	// MaxBatch is the most tickets GenerateBatch creates at once.
	MaxBatch = 10

	maxSubjectLen = 200
	maxBodyLen    = 10_000
	maxNameLen    = 120
	maxTickets    = 2000
	firstTicketNo = 4001
)

// Valid reports whether c is a known channel.
func (c Channel) Valid() bool { return slices.Contains(Channels, c) }

// Valid reports whether c is a known category.
func (c Category) Valid() bool { return slices.Contains(Categories, c) }

// Valid reports whether s is a known status.
func (s TicketStatus) Valid() bool { return slices.Contains(TicketStatuses, s) }

// Valid reports whether p is a known priority.
func (p Priority) Valid() bool {
	return p == PriorityNormal || p == PriorityHigh || p == PriorityVIP
}

// TicketMessage is one entry of a ticket's thread.
type TicketMessage struct {
	ID         string    `json:"id"`
	Sender     Sender    `json:"sender"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// Ticket is a written request with its thread and its triage.
type Ticket struct {
	ID             string          `json:"id"`
	CustomerID     string          `json:"customer_id"`
	CustomerName   string          `json:"customer_name"`
	Segment        string          `json:"segment"`
	Channel        Channel         `json:"channel"`
	Language       string          `json:"language"`
	Subject        string          `json:"subject"`
	Category       Category        `json:"category"`
	Priority       Priority        `json:"priority"`
	VQ             string          `json:"vq"`
	AssignedAgent  string          `json:"assigned_agent"`
	Status         TicketStatus    `json:"status"`
	SLATargetHours int             `json:"sla_target_hours"`
	SLADueAt       time.Time       `json:"sla_due_at"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	Messages       []TicketMessage `json:"messages"`
	Triage         AITriage        `json:"triage"`
	LinkedCaseID   string          `json:"linked_case_id"`
}

// TicketFilter narrows List. Empty fields do not filter. Query is matched
// without regard to case against id, subject, customer and message bodies.
type TicketFilter struct {
	Status        TicketStatus `json:"status"`
	Channel       Channel      `json:"channel"`
	Category      Category     `json:"category"`
	Priority      Priority     `json:"priority"`
	CustomerID    string       `json:"customer_id"`
	AssignedAgent string       `json:"assigned_agent"`
	Query         string       `json:"query"`
}

// CreateTicketRequest is a new written request. Name, segment and language
// may stay empty for a customer of the seed.
type CreateTicketRequest struct {
	CustomerID   string  `json:"customer_id"`
	CustomerName string  `json:"customer_name"`
	Segment      string  `json:"segment"`
	Channel      Channel `json:"channel"`
	Language     string  `json:"language"`
	Subject      string  `json:"subject"`
	Body         string  `json:"body"`
}

// ReplyRequest adds an agent's answer or an internal note to a ticket.
// Status is optional: an answer without it leaves the ticket waiting for
// the customer, a note without it changes nothing.
type ReplyRequest struct {
	AgentID      string       `json:"agent_id"`
	AuthorName   string       `json:"author_name"`
	Body         string       `json:"body"`
	InternalNote bool         `json:"internal_note"`
	Status       TicketStatus `json:"status"`
}

// InboxStats is the state of the inbox at a glance.
type InboxStats struct {
	Total      int                  `json:"total"`
	Open       int                  `json:"open"`
	ByStatus   map[TicketStatus]int `json:"by_status"`
	ByChannel  map[Channel]int      `json:"by_channel"`
	ByCategory map[Category]int     `json:"by_category"`
	ByPriority map[Priority]int     `json:"by_priority"`
	ByLanguage map[string]int       `json:"by_language"`
	// SLABreached counts tickets HelvetiaTel owes an answer whose due time
	// has passed; SLAAtRisk those in the last quarter of their SLA window.
	SLABreached       int       `json:"sla_breached"`
	SLAAtRisk         int       `json:"sla_at_risk"`
	AvgConfidence     int       `json:"avg_confidence"`
	UnassignedBacklog int       `json:"unassigned_backlog"`
	GeneratedAt       time.Time `json:"generated_at"`
}

// InboxStore is the written inbox. It is safe for concurrent use; every
// ticket it returns is a copy.
type InboxStore struct {
	mu          sync.RWMutex
	clock       Clock
	tickets     []*Ticket
	nextNo      int
	batchCursor int
}

// NewInboxStore returns an inbox filled with the seed. A nil clock is the
// wall clock; the seed tickets are dated relative to the clock's reading.
func NewInboxStore(clock Clock) *InboxStore {
	s := &InboxStore{clock: clockOrSystem(clock)}
	s.Reset()
	return s
}

// Reset drops every ticket and loads the seed again.
func (s *InboxStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickets, s.nextNo, s.batchCursor = nil, firstTicketNo, 0
	now := s.clock.Now()
	for _, seed := range seedTickets {
		t := s.build(seed.request(), now.Add(-seed.age))
		seed.apply(t)
		s.tickets = append(s.tickets, t)
	}
}

// List returns the tickets that match the filter, newest first.
func (s *InboxStore) List(filter TicketFilter) []Ticket {
	s.mu.RLock()
	defer s.mu.RUnlock()
	query := strings.ToLower(strings.TrimSpace(filter.Query))
	out := []Ticket{}
	for _, t := range s.tickets {
		if matches(t, filter, query) {
			out = append(out, cloneTicket(t))
		}
	}
	slices.SortStableFunc(out, func(a, b Ticket) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func matches(t *Ticket, f TicketFilter, query string) bool {
	switch {
	case f.Status != "" && t.Status != f.Status,
		f.Channel != "" && t.Channel != f.Channel,
		f.Category != "" && t.Category != f.Category,
		f.Priority != "" && t.Priority != f.Priority,
		f.CustomerID != "" && t.CustomerID != f.CustomerID,
		f.AssignedAgent != "" && t.AssignedAgent != f.AssignedAgent:
		return false
	}
	if query == "" {
		return true
	}
	for _, field := range []string{t.ID, t.Subject, t.CustomerName, t.CustomerID, t.LinkedCaseID} {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	for _, m := range t.Messages {
		if strings.Contains(strings.ToLower(m.Body), query) {
			return true
		}
	}
	return false
}

// Get returns one ticket.
func (s *InboxStore) Get(id string) (Ticket, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, err := s.find(id)
	if err != nil {
		return Ticket{}, err
	}
	return cloneTicket(t), nil
}

func (s *InboxStore) find(id string) (*Ticket, error) {
	for _, t := range s.tickets {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, fmt.Errorf("%w: ticket", ErrNotFound)
}

var (
	customerIDRE = regexp.MustCompile(`^C-\d{3,6}$`)
	agentIDRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,39}$`)
	caseIDRE     = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,7}-[A-Za-z0-9-]{1,32}$`)
)

// Create files a new written request: it runs the triage, sets category,
// language and priority from it and starts the SLA clock (4 hours for a
// VIP, 24 hours otherwise).
func (s *InboxStore) Create(req CreateTicketRequest) (Ticket, error) {
	req, err := normalizeCreate(req)
	if err != nil {
		return Ticket{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.makeRoom(); err != nil {
		return Ticket{}, err
	}
	t := s.build(req, s.clock.Now())
	s.tickets = append(s.tickets, t)
	return cloneTicket(t), nil
}

// normalizeCreate validates a request and fills what the seed knows.
func normalizeCreate(req CreateTicketRequest) (CreateTicketRequest, error) {
	req.CustomerID = strings.TrimSpace(req.CustomerID)
	req.CustomerName = strings.TrimSpace(req.CustomerName)
	req.Subject = strings.TrimSpace(req.Subject)
	req.Body = strings.TrimSpace(req.Body)
	switch {
	case !req.Channel.Valid():
		return req, fmt.Errorf("%w: unknown channel", ErrInvalid)
	case req.Subject == "" || utf8.RuneCountInString(req.Subject) > maxSubjectLen:
		return req, fmt.Errorf("%w: subject must have 1 to %d characters", ErrInvalid, maxSubjectLen)
	case req.Body == "" || utf8.RuneCountInString(req.Body) > maxBodyLen:
		return req, fmt.Errorf("%w: body must have 1 to %d characters", ErrInvalid, maxBodyLen)
	case req.CustomerID != "" && !customerIDRE.MatchString(req.CustomerID):
		return req, fmt.Errorf("%w: customer id must look like C-1001", ErrInvalid)
	case utf8.RuneCountInString(req.CustomerName) > maxNameLen:
		return req, fmt.Errorf("%w: customer name is too long", ErrInvalid)
	case req.Segment != "" && req.Segment != SegmentPrivate && req.Segment != SegmentBusiness:
		return req, fmt.Errorf("%w: segment must be private or business", ErrInvalid)
	case req.Language != "" && !validLanguage(req.Language):
		return req, fmt.Errorf("%w: language must be de, fr, it or en", ErrInvalid)
	}
	if c, ok := LookupCustomer(req.CustomerID); ok {
		if req.CustomerName == "" {
			req.CustomerName = c.Name
		}
		if req.Segment == "" {
			req.Segment = c.Segment
		}
		if req.Language == "" {
			req.Language = c.Language
		}
	}
	if req.Segment == "" {
		req.Segment = SegmentPrivate
	}
	return req, nil
}

// makeRoom keeps the inbox bounded: a full inbox drops its oldest resolved
// ticket and refuses new ones when nothing is resolved.
func (s *InboxStore) makeRoom() error {
	if len(s.tickets) < maxTickets {
		return nil
	}
	for i, t := range s.tickets {
		if t.Status == StatusResolved {
			s.tickets = slices.Delete(s.tickets, i, i+1)
			return nil
		}
	}
	return fmt.Errorf("%w: the inbox is full", ErrConflict)
}

// build makes the ticket of a validated request. The caller holds the lock.
func (s *InboxStore) build(req CreateTicketRequest, at time.Time) *Ticket {
	triage := AnalyzeTicket(TriageInput{
		Subject: req.Subject, Body: req.Body, Segment: req.Segment, Channel: req.Channel,
		CustomerID: req.CustomerID, CustomerName: req.CustomerName, LanguageHint: req.Language,
	})
	priority, hours := PriorityNormal, SLAStandardHours
	switch {
	case req.Segment == SegmentBusiness:
		priority, hours = PriorityVIP, SLAVIPHours
	case triage.Sentiment == SentimentAngry, req.Channel == ChannelRegisteredLetter,
		triage.Category == CategoryCancellation, triage.DetectedIntent == IntentSIMLostStolen:
		priority = PriorityHigh
	}
	t := &Ticket{
		ID: fmt.Sprintf("TKT-%d", s.nextNo), CustomerID: req.CustomerID, CustomerName: req.CustomerName,
		Segment: req.Segment, Channel: req.Channel, Language: triage.DetectedLanguage, Subject: req.Subject,
		Category: triage.Category, Priority: priority, VQ: WrittenInboxVQ, Status: StatusNew,
		SLATargetHours: hours, SLADueAt: at.Add(time.Duration(hours) * time.Hour),
		CreatedAt: at, UpdatedAt: at, Triage: triage,
	}
	s.nextNo++
	author := req.CustomerName
	if author == "" {
		author = "Customer"
	}
	addMessage(t, SenderCustomer, author, req.Body, at)
	return t
}

func addMessage(t *Ticket, sender Sender, author, body string, at time.Time) {
	t.Messages = append(t.Messages, TicketMessage{
		ID: fmt.Sprintf("%s-M%d", t.ID, len(t.Messages)+1), Sender: sender, AuthorName: author, Body: body, CreatedAt: at,
	})
	t.UpdatedAt = at
}

// Reply adds an agent's answer or an internal note. An answer takes an
// unassigned ticket for the agent and leaves it waiting for the customer
// unless the request names another status. A resolved ticket takes notes
// only; reopen it with UpdateStatus first.
func (s *InboxStore) Reply(id string, req ReplyRequest) (Ticket, error) {
	req.AgentID = strings.TrimSpace(req.AgentID)
	req.AuthorName = strings.TrimSpace(req.AuthorName)
	req.Body = strings.TrimSpace(req.Body)
	switch {
	case !agentIDRE.MatchString(req.AgentID):
		return Ticket{}, fmt.Errorf("%w: agent id is required", ErrInvalid)
	case req.Body == "" || utf8.RuneCountInString(req.Body) > maxBodyLen:
		return Ticket{}, fmt.Errorf("%w: body must have 1 to %d characters", ErrInvalid, maxBodyLen)
	case utf8.RuneCountInString(req.AuthorName) > maxNameLen:
		return Ticket{}, fmt.Errorf("%w: author name is too long", ErrInvalid)
	case req.Status != "" && !req.Status.Valid():
		return Ticket{}, fmt.Errorf("%w: unknown status", ErrInvalid)
	}
	if req.AuthorName == "" {
		req.AuthorName = req.AgentID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(id)
	if err != nil {
		return Ticket{}, err
	}
	now := s.clock.Now()
	if req.InternalNote {
		if req.Status != "" {
			if err := checkStatus(t, req.Status); err != nil {
				return Ticket{}, err
			}
			t.Status = req.Status
		}
		addMessage(t, SenderInternalNote, req.AuthorName, req.Body, now)
		return cloneTicket(t), nil
	}
	if t.Status == StatusResolved {
		return Ticket{}, fmt.Errorf("%w: the ticket is resolved", ErrConflict)
	}
	status := req.Status
	if status == "" {
		status = StatusWaitingCustomer
	}
	if t.AssignedAgent == "" {
		if status == StatusNew {
			return Ticket{}, fmt.Errorf("%w: an answered ticket is not new", ErrConflict)
		}
		t.AssignedAgent = req.AgentID
	}
	if err := checkStatus(t, status); err != nil {
		return Ticket{}, err
	}
	t.Status = status
	addMessage(t, SenderAgent, req.AuthorName, req.Body, now)
	return cloneTicket(t), nil
}

// checkStatus reports whether the ticket may take the status.
func checkStatus(t *Ticket, status TicketStatus) error {
	switch {
	case status == StatusAssigned && t.AssignedAgent == "":
		return fmt.Errorf("%w: assign an agent first", ErrConflict)
	case status == StatusNew && t.AssignedAgent != "":
		return fmt.Errorf("%w: an assigned ticket is not new", ErrConflict)
	}
	return nil
}

// Assign gives the ticket to an agent. A new ticket becomes assigned; every
// other status stays as it is.
func (s *InboxStore) Assign(id, agentID string) (Ticket, error) {
	agentID = strings.TrimSpace(agentID)
	if !agentIDRE.MatchString(agentID) {
		return Ticket{}, fmt.Errorf("%w: agent id is required", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(id)
	if err != nil {
		return Ticket{}, err
	}
	if t.AssignedAgent == agentID {
		return cloneTicket(t), nil
	}
	t.AssignedAgent = agentID
	if t.Status == StatusNew {
		t.Status = StatusAssigned
	}
	addMessage(t, SenderSystem, "System", "Assigned to "+agentID+".", s.clock.Now())
	return cloneTicket(t), nil
}

// UpdateStatus moves the ticket to a status. linkedCaseID is optional and
// records the second-level case the ticket was escalated into.
func (s *InboxStore) UpdateStatus(id string, status TicketStatus, linkedCaseID string) (Ticket, error) {
	linkedCaseID = strings.TrimSpace(linkedCaseID)
	switch {
	case !status.Valid():
		return Ticket{}, fmt.Errorf("%w: unknown status", ErrInvalid)
	case linkedCaseID != "" && !caseIDRE.MatchString(linkedCaseID):
		return Ticket{}, fmt.Errorf("%w: case id must look like L2-0004", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(id)
	if err != nil {
		return Ticket{}, err
	}
	if err := checkStatus(t, status); err != nil {
		return Ticket{}, err
	}
	if t.Status == status && (linkedCaseID == "" || linkedCaseID == t.LinkedCaseID) {
		return cloneTicket(t), nil
	}
	note := "Status changed to " + string(status) + "."
	if linkedCaseID != "" {
		t.LinkedCaseID = linkedCaseID
		note = "Status changed to " + string(status) + ", linked case " + linkedCaseID + "."
	}
	t.Status = status
	addMessage(t, SenderSystem, "System", note, s.clock.Now())
	return cloneTicket(t), nil
}

// GenerateBatch files count fresh tickets (1 to MaxBatch; other values are
// clamped) from the template pool. The pool is walked in order, so the n-th
// generated ticket after a Reset is always the same.
func (s *InboxStore) GenerateBatch(count int) []Ticket {
	if count > MaxBatch {
		count = MaxBatch
	}
	if count < 1 {
		count = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	out := make([]Ticket, 0, count)
	for range count {
		if s.makeRoom() != nil {
			break
		}
		tpl := batchTemplates[s.batchCursor%len(batchTemplates)]
		s.batchCursor++
		t := s.build(tpl.request(), now)
		s.tickets = append(s.tickets, t)
		out = append(out, cloneTicket(t))
	}
	return out
}

// owesAnswer reports whether the SLA clock of a ticket is running: the
// customer waits for HelvetiaTel, not the other way round.
func owesAnswer(t *Ticket) bool {
	return t.Status == StatusNew || t.Status == StatusAssigned || t.Status == StatusEscalatedL2
}

// Stats counts the inbox.
func (s *InboxStore) Stats() InboxStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	st := InboxStats{
		ByStatus: map[TicketStatus]int{}, ByChannel: map[Channel]int{}, ByCategory: map[Category]int{},
		ByPriority: map[Priority]int{}, ByLanguage: map[string]int{}, GeneratedAt: now,
	}
	for _, status := range TicketStatuses {
		st.ByStatus[status] = 0
	}
	for _, c := range Channels {
		st.ByChannel[c] = 0
	}
	confidence := 0
	for _, t := range s.tickets {
		st.Total++
		st.ByStatus[t.Status]++
		st.ByChannel[t.Channel]++
		st.ByCategory[t.Category]++
		st.ByPriority[t.Priority]++
		st.ByLanguage[t.Language]++
		confidence += t.Triage.Confidence
		if t.Status == StatusResolved {
			continue
		}
		st.Open++
		if t.AssignedAgent == "" {
			st.UnassignedBacklog++
		}
		if !owesAnswer(t) {
			continue
		}
		left := t.SLADueAt.Sub(now)
		switch {
		case left < 0:
			st.SLABreached++
		case left <= time.Duration(t.SLATargetHours)*time.Hour/4:
			st.SLAAtRisk++
		}
	}
	if st.Total > 0 {
		st.AvgConfidence = int(ratio([]int64{int64(confidence)}, []int64{int64(st.Total)}))
	}
	return st
}

func cloneTicket(t *Ticket) Ticket {
	c := *t
	c.Messages = slices.Clone(t.Messages)
	c.Triage.ExtractedRefs = slices.Clone(t.Triage.ExtractedRefs)
	if c.Triage.ExtractedRefs == nil {
		c.Triage.ExtractedRefs = []string{}
	}
	params := make(map[string]string, len(t.Triage.SuggestedAction.Params))
	for k, v := range t.Triage.SuggestedAction.Params {
		params[k] = v
	}
	c.Triage.SuggestedAction.Params = params
	return c
}
