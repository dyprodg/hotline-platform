package crm

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/omni"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// L1 auto-resolve inbox event kinds on the live CRM event stream.
const (
	eventAutoResolvePreviewed api.EventKind = "ticket.auto_resolve_previewed"
	eventAutoResolveDecided   api.EventKind = "ticket.auto_resolve_decided"

	maxGeminiKeyBytes = 512
)

type autoResolveDecisionRequest struct {
	Decision  string `json:"decision"` // accept | deny
	Reason    string `json:"reason"`
	PreviewID string `json:"preview_id"` // optional: the newest preview of the ticket
}

type autoResolveDecisionResponse struct {
	Preview omni.AutoResolvePreview `json:"preview"`
	Ticket  omni.Ticket             `json:"ticket"`
	Audit   api.AuditEntry          `json:"audit"`
}

// geminiKey reads the mounted Gemini key. Missing, empty or oversized: no
// key, and the preview runs on the zero-cost deterministic analyzer.
func (s *Service) geminiKey() string {
	if s.cfg.GeminiAPIKeyFile == "" {
		return ""
	}
	b, err := os.ReadFile(s.cfg.GeminiAPIKeyFile)
	if err != nil || len(b) > maxGeminiKeyBytes {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Service) autoResolver() omni.AutoResolver {
	return omni.AutoResolver{
		Store: s.autoRes, FinOps: s.finops, Key: s.geminiKey,
		Model: s.cfg.GeminiModel, Endpoint: s.cfg.GeminiEndpoint,
	}
}

// autoResolvePreview analyzes a ticket and returns the decision to accept
// or deny. Nothing about the ticket changes.
func (s *Service) autoResolvePreview(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct{}
	if !decode(w, r, &body) {
		return
	}
	t, err := s.inbox.Get(r.PathValue("id"))
	if err != nil {
		s.failOmni(w, err)
		return
	}
	if t.Status == omni.StatusResolved {
		writeError(w, http.StatusConflict, api.ErrConflict, "the ticket is already resolved")
		return
	}
	p := s.autoResolver().Preview(r.Context(), t, s.now())
	s.publishTicketEvent(eventAutoResolvePreviewed, c.Agent, t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusOK, p)
}

// autoResolveDecision executes an accepted preview (reply, goodwill credit,
// resolve or escalate) or records a denial, and journals the decision in
// the hash-chained audit log first: no ticket changes without its entry.
func (s *Service) autoResolveDecision(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var req autoResolveDecisionRequest
	if !decode(w, r, &req) {
		return
	}
	reason, err := omni.CleanReason(req.Reason)
	switch {
	case err != nil:
		s.failOmni(w, err)
		return
	case req.Decision != "accept" && req.Decision != "deny":
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "decision must be accept or deny")
		return
	case req.Decision == "deny" && reason == "":
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "a denial needs a reason")
		return
	}
	id := r.PathValue("id")
	t, err := s.inbox.Get(id)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	if t.Status == omni.StatusResolved {
		writeError(w, http.StatusConflict, api.ErrConflict, "the ticket is already resolved")
		return
	}
	p, err := s.autoRes.Claim(id, strings.TrimSpace(req.PreviewID), t.UpdatedAt)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	released := false
	release := func() {
		if !released {
			s.autoRes.Release(p.ID)
			released = true
		}
	}
	defer release()

	pol := omni.PolicyFor(p.Tier)
	credit := int64(0)
	if req.Decision == "accept" && p.Action == omni.AutoActionCreditAndResolve {
		credit = p.ProposedCreditRappen
	}
	if credit > pol.MaxCreditRappen {
		writeError(w, http.StatusConflict, api.ErrConflict, "the credit exceeds the tier cap; preview the ticket again")
		return
	}
	resultStatus := t.Status
	if req.Decision == "accept" {
		resultStatus = omni.StatusResolved
		if p.Action == omni.AutoActionEscalateL2 {
			resultStatus = omni.StatusEscalatedL2
		}
	}
	sum := sha256.Sum256([]byte(p.ProposedReply))
	en, err := s.eng.RecordInboxDecision(c, telco.InboxDecision{
		PreviewID: p.ID, TicketID: p.TicketID, CustomerID: p.CustomerID, Decision: req.Decision,
		Action: p.Action, Verdict: p.Verdict, Tier: string(p.Tier), TierCapRappen: pol.MaxCreditRappen,
		CreditRappen: credit, Confidence: p.Confidence, Risk: p.Risk, Mode: p.Mode, Reason: reason,
		ResultStatus: string(resultStatus), ReplyChecksum: hex.EncodeToString(sum[:]), CostMicroCHF: p.CostMicroCHF,
	})
	if err != nil {
		s.fail(w, err)
		return
	}

	author := c.Agent
	if ag, found := s.eng.Agent(c.Agent); found {
		author = ag.Name
	}
	var updated omni.Ticket
	if req.Decision == "deny" {
		note := fmt.Sprintf("L1 auto-resolve %s denied by %s: %s (audit seq %d). The ticket stays open for manual handling.",
			p.ID, c.Agent, reason, en.Seq)
		updated, err = s.inbox.Reply(id, omni.ReplyRequest{AgentID: c.Agent, AuthorName: author, Body: note, InternalNote: true})
	} else {
		note := fmt.Sprintf("L1 auto-resolve %s accepted by %s: %s, %s, confidence %d%%, risk %s, mode %s (audit seq %d).",
			p.ID, c.Agent, p.Action, p.TierLabel, p.Confidence, p.Risk, p.Mode, en.Seq)
		if credit > 0 {
			note += " Goodwill credit " + omni.CHF(credit) + " booked."
		}
		if reason != "" {
			note += " Note: " + reason
		}
		if _, err = s.inbox.Reply(id, omni.ReplyRequest{AgentID: c.Agent, AuthorName: author, Body: note, InternalNote: true}); err == nil {
			updated, err = s.inbox.Reply(id, omni.ReplyRequest{AgentID: c.Agent, AuthorName: author, Body: p.ProposedReply, Status: resultStatus})
		}
	}
	if err != nil {
		s.failOmni(w, err)
		return
	}
	status := omni.PreviewAccepted
	if req.Decision == "deny" {
		status = omni.PreviewDenied
	}
	final, err := s.autoRes.Finish(p.ID, status, c.Agent, reason, en.Seq, en.Hash)
	if err != nil {
		s.failOmni(w, err)
		return
	}
	released = true
	edge := api.EdgeCRMAudit
	if updated.Status == omni.StatusEscalatedL2 {
		edge = api.EdgeCRML2
	}
	s.publishTicketEvent(eventAutoResolveDecided, c.Agent, updated, edge)
	writeJSON(w, http.StatusOK, autoResolveDecisionResponse{Preview: final, Ticket: updated, Audit: en})
}
