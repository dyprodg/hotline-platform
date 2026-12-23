package omni

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// SegmentTier is the goodwill (Kulanz) tier of the L1 auto-resolve policy.
type SegmentTier string

// Tiers of the L1 auto-resolve policy.
const (
	TierPrivate  SegmentTier = "private"
	TierBusiness SegmentTier = "business"
	TierVIP      SegmentTier = "vip"
)

// Tempers set the tone of an auto-resolve reply.
const (
	TemperCalmStandard  = "calm_standard"
	TemperSLAFocused    = "sla_focused"
	TemperProactiveWarm = "proactive_warm"
)

// Verdicts of an auto-resolve preview.
const (
	VerdictAutoResolveL1 = "auto_resolve_l1"
	VerdictEscalateL2    = "escalate_l2"
)

// Actions of an auto-resolve preview.
const (
	AutoActionResolveWithReply = "resolve_with_reply"
	AutoActionCreditAndResolve = "credit_and_resolve"
	AutoActionEscalateL2       = "escalate_l2"
)

// Risk levels of an auto-resolve preview.
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Modes of an auto-resolve preview: the zero-cost deterministic analyzer
// or a live LLM call that passed the FinOps budget gate.
const (
	ModeSimulated = "simulated"
	ModeLiveLLM   = "live_llm"
)

// Statuses of an auto-resolve preview.
const (
	PreviewPending    = "pending"
	PreviewExecuting  = "executing"
	PreviewAccepted   = "accepted"
	PreviewDenied     = "denied"
	PreviewSuperseded = "superseded"
)

const (
	// PreviewTTL is how long a preview may be accepted.
	PreviewTTL = 15 * time.Minute
	// MaxDecisionReasonLen bounds the reason of a decision.
	MaxDecisionReasonLen = 500
	maxPreviews          = 500
)

// TierPolicy is the Kulanz and temper policy of one customer tier.
type TierPolicy struct {
	Tier  SegmentTier `json:"tier"`
	Label string      `json:"label"`
	// MaxCreditRappen is the largest goodwill credit L1 may grant.
	MaxCreditRappen int64  `json:"max_credit_rappen"`
	Temper          string `json:"temper"`
	// MinConfidence is the confidence an auto-resolve needs; below it the
	// ticket goes to level 2.
	MinConfidence int `json:"min_confidence"`
	// GestureRappen is the proactive goodwill gesture on a complaint.
	GestureRappen int64 `json:"gesture_rappen"`
	// EscalateOnOutage sends outages and SLA breaches straight to level 2.
	EscalateOnOutage bool `json:"escalate_on_outage"`
	// FastTrackL2 sends medium risk to level 2 too, not only high risk.
	FastTrackL2 bool `json:"fast_track_l2"`
}

var tierPolicies = map[SegmentTier]TierPolicy{
	TierPrivate: {Tier: TierPrivate, Label: "Privat CHF 20", MaxCreditRappen: 2000, Temper: TemperCalmStandard,
		MinConfidence: 85},
	TierBusiness: {Tier: TierBusiness, Label: "Business CHF 100", MaxCreditRappen: 10000, Temper: TemperSLAFocused,
		MinConfidence: 80, EscalateOnOutage: true},
	TierVIP: {Tier: TierVIP, Label: "VIP CHF 250", MaxCreditRappen: 25000, Temper: TemperProactiveWarm,
		MinConfidence: 70, GestureRappen: 2500, FastTrackL2: true},
}

// vipRoster are the enterprise accounts of the seed with the VIP allowance.
var vipRoster = []string{"C-1006", "C-1022"}

// PolicyFor returns the policy of a tier; an unknown tier gets Private.
func PolicyFor(tier SegmentTier) TierPolicy {
	if p, ok := tierPolicies[tier]; ok {
		return p
	}
	return tierPolicies[TierPrivate]
}

// TierFor maps a ticket's segment and customer to its tier.
func TierFor(segment, customerID string) SegmentTier {
	switch {
	case segment == SegmentVIP || slices.Contains(vipRoster, customerID):
		return TierVIP
	case segment == SegmentBusiness:
		return TierBusiness
	}
	return TierPrivate
}

// AutoResolvePreview is the decision an agent accepts or denies. The
// policy fields (verdict, action, credit) are always decided by the
// deterministic policy; a live LLM may only rewrite summary and reply and
// lower the confidence.
type AutoResolvePreview struct {
	ID                    string      `json:"id"`
	TicketID              string      `json:"ticket_id"`
	CustomerID            string      `json:"customer_id"`
	Segment               string      `json:"segment"`
	Tier                  SegmentTier `json:"tier"`
	TierLabel             string      `json:"tier_label"`
	TierCapRappen         int64       `json:"tier_cap_rappen"`
	Temper                string      `json:"temper"`
	Mode                  string      `json:"mode"`
	Model                 string      `json:"model"`
	GateReason            string      `json:"gate_reason"`
	GateMessage           string      `json:"gate_message"`
	CostMicroCHF          int64       `json:"cost_micro_chf"`
	Summary               string      `json:"summary"`
	Intent                string      `json:"intent"`
	Category              Category    `json:"category"`
	Sentiment             Sentiment   `json:"sentiment"`
	Language              string      `json:"language"`
	Confidence            int         `json:"confidence"`
	MinConfidence         int         `json:"min_confidence"`
	Risk                  string      `json:"risk"`
	Verdict               string      `json:"verdict"`
	Action                string      `json:"action"`
	RequestedCreditRappen int64       `json:"requested_credit_rappen"`
	ProposedCreditRappen  int64       `json:"proposed_credit_rappen"`
	ProposedReply         string      `json:"proposed_reply"`
	Reasons               []string    `json:"reasons"`
	Status                string      `json:"status"`
	CreatedAt             time.Time   `json:"created_at"`
	ExpiresAt             time.Time   `json:"expires_at"`
	DecidedBy             string      `json:"decided_by,omitempty"`
	DecisionReason        string      `json:"decision_reason,omitempty"`
	DecidedAt             *time.Time  `json:"decided_at,omitempty"`
	AuditSeq              int64       `json:"audit_seq,omitempty"`
	AuditHash             string      `json:"audit_hash,omitempty"`
	// ticketUpdatedAt is the ticket version the preview was made for.
	ticketUpdatedAt time.Time
}

func (p AutoResolvePreview) clone() AutoResolvePreview {
	p.Reasons = slices.Clone(p.Reasons)
	if p.Reasons == nil {
		p.Reasons = []string{}
	}
	if p.DecidedAt != nil {
		at := *p.DecidedAt
		p.DecidedAt = &at
	}
	return p
}

var outageIntents = []string{IntentInternetOutage, IntentTVIssue, IntentLandlineIssue, IntentMobileIssue, IntentRoamingIssue}

// AssessAutoResolve runs the deterministic L1 policy on a ticket: tier,
// risk, confidence, verdict, action, credit and the reply in the ticket's
// language. It calls no model and costs nothing; the same ticket at the
// same time always gives the same preview. The result has no id yet.
func AssessAutoResolve(t Ticket, now time.Time) AutoResolvePreview {
	tier := TierFor(t.Segment, t.CustomerID)
	pol := PolicyFor(tier)
	tr := t.Triage
	p := AutoResolvePreview{
		TicketID: t.ID, CustomerID: t.CustomerID, Segment: t.Segment, Tier: tier, TierLabel: pol.Label,
		TierCapRappen: pol.MaxCreditRappen, Temper: pol.Temper, Mode: ModeSimulated, Intent: tr.DetectedIntent,
		Category: t.Category, Sentiment: tr.Sentiment, Language: replyLanguage(t), MinConfidence: pol.MinConfidence,
		Status: PreviewPending, ticketUpdatedAt: t.UpdatedAt,
	}
	if v, err := strconv.ParseInt(tr.SuggestedAction.Params["amount_rappen"], 10, 64); err == nil && v > 0 {
		p.RequestedCreditRappen = v
	}
	var reasons []string
	escalate := func(reason string) {
		p.Action = AutoActionEscalateL2
		reasons = append(reasons, reason)
	}

	// Risk first: it decides whether L1 may close the ticket at all.
	risk := RiskLow
	raise := func(level, reason string) {
		if level == RiskHigh || risk == RiskLow {
			risk = level
		}
		reasons = append(reasons, reason)
	}
	switch tr.Sentiment {
	case SentimentAngry:
		raise(RiskHigh, "customer is angry")
	case SentimentFrustrated:
		raise(RiskMedium, "customer is frustrated")
	}
	if t.Channel == ChannelRegisteredLetter {
		raise(RiskHigh, "formal registered letter")
	}
	switch {
	case t.Category == CategoryCancellation:
		raise(RiskHigh, "cancellation needs the retention desk")
	case tr.DetectedIntent == IntentSIMLostStolen:
		raise(RiskHigh, "SIM swap needs the four-eyes rule")
	case tr.DetectedIntent == IntentDunningDispute:
		raise(RiskHigh, "dunning dispute needs a specialist")
	case slices.Contains(outageIntents, tr.DetectedIntent):
		raise(RiskMedium, "service outage")
	}
	if p.RequestedCreditRappen > pol.MaxCreditRappen {
		raise(RiskHigh, fmt.Sprintf("requested credit %s exceeds the %s cap", CHF(p.RequestedCreditRappen), pol.Label))
	}
	p.Risk = risk

	penalty := map[string]int{RiskLow: 0, RiskMedium: 8, RiskHigh: 20}[risk]
	p.Confidence = max(0, min(99, tr.Confidence-penalty))

	slaBreached := owesAnswer(&t) && !t.SLADueAt.IsZero() && now.After(t.SLADueAt)
	switch {
	case risk == RiskHigh:
		escalate("high risk goes to level 2")
	case risk == RiskMedium && pol.FastTrackL2:
		escalate("VIP fast-track: any risk goes straight to level 2")
	case pol.EscalateOnOutage && slices.Contains(outageIntents, tr.DetectedIntent):
		escalate("business SLA: outages escalate at once")
	case pol.EscalateOnOutage && slaBreached:
		escalate("business SLA is breached")
	case t.Category == CategoryBilling && tr.SuggestedAction.Kind == ActionCreditDraft && p.RequestedCreditRappen == 0:
		escalate("disputed amount unknown: invoice check needed")
	case p.RequestedCreditRappen > 0:
		// The tier cap, not the generic L1 limit of the triage, decides.
		p.Action, p.ProposedCreditRappen = AutoActionCreditAndResolve, p.RequestedCreditRappen
		reasons = append(reasons, fmt.Sprintf("credit %s within the %s cap", CHF(p.RequestedCreditRappen), pol.Label))
	case tr.SuggestedAction.Kind == ActionEscalateL2:
		escalate("triage asks for level 2 (" + tr.SuggestedAction.Params["reason"] + ")")
	case t.Category == CategoryComplaint && pol.GestureRappen > 0:
		p.Action, p.ProposedCreditRappen = AutoActionCreditAndResolve, pol.GestureRappen
		reasons = append(reasons, "proactive goodwill gesture for a VIP complaint")
	default:
		p.Action = AutoActionResolveWithReply
	}
	if p.Action != AutoActionEscalateL2 && p.Confidence < pol.MinConfidence {
		p.ProposedCreditRappen = 0
		escalate(fmt.Sprintf("confidence %d%% below the %d%% threshold of the tier", p.Confidence, pol.MinConfidence))
	}
	p.Verdict = VerdictAutoResolveL1
	if p.Action == AutoActionEscalateL2 {
		p.Verdict, p.ProposedCreditRappen = VerdictEscalateL2, 0
	}
	p.Reasons = reasons
	if p.Reasons == nil {
		p.Reasons = []string{}
	}
	p.Summary = autoSummary(t, p)
	p.ProposedReply = autoReply(t, p)
	return p
}

// replyLanguage is the ticket's language when the reply texts know it.
func replyLanguage(t Ticket) string {
	for _, lang := range []string{t.Language, t.Triage.DetectedLanguage} {
		if _, ok := autoTexts[lang]; ok {
			return lang
		}
	}
	return "de"
}

func autoSummary(t Ticket, p AutoResolvePreview) string {
	who := strings.TrimSpace(t.CustomerName)
	if who == "" {
		who = "unknown sender"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s from %s (%s), tone %s, %s.", titleCase(string(t.Category)),
		strings.ReplaceAll(p.Intent, "_", " "), who, p.TierLabel, p.Sentiment, strings.ToUpper(p.Language))
	switch p.Action {
	case AutoActionCreditAndResolve:
		fmt.Fprintf(&b, " L1 can close it with a goodwill credit of %s.", CHF(p.ProposedCreditRappen))
	case AutoActionResolveWithReply:
		b.WriteString(" L1 can close it with a reply.")
	default:
		b.WriteString(" Goes to level 2.")
	}
	return b.String()
}

// autoText holds the reply blocks of one language.
type autoText struct {
	temper map[string]string
	// closing ends a reply that resolves, closingGesture one that also
	// grants a goodwill amount, handover one that escalates.
	closing, closingGesture, handover string
	goodwill                          string // %s is the amount
}

// actionText returns the closing sentence of an action.
func (at autoText) actionText(action string) string {
	switch action {
	case AutoActionCreditAndResolve:
		return at.closingGesture
	case AutoActionEscalateL2:
		return at.handover
	}
	return at.closing
}

var autoTexts = map[string]autoText{
	"de": {
		temper: map[string]string{
			TemperCalmStandard:  "Vielen Dank für Ihre Nachricht. Wir haben Ihr Anliegen sorgfältig geprüft.",
			TemperSLAFocused:    "Vielen Dank für Ihre Nachricht. Wir haben Ihr Anliegen gemäss Ihrem Business-SLA mit Priorität bearbeitet.",
			TemperProactiveWarm: "Herzlichen Dank für Ihre Treue und Ihre Nachricht. Uns ist wichtig, dass Sie rundum zufrieden sind, deshalb haben wir uns sofort persönlich darum gekümmert.",
		},
		closing:        "Ihr Anliegen ist damit erledigt; wir schliessen das Ticket. Antworten Sie einfach auf diese Nachricht, falls noch etwas offen ist.",
		closingGesture: "Ihr Anliegen ist damit erledigt; wir schliessen das Ticket.",
		handover:       "Wir haben Ihr Anliegen an unsere Fachabteilung (2nd Level) übergeben. Sie erhalten so rasch wie möglich eine persönliche Rückmeldung.",
		goodwill:       "Als Zeichen unserer Kulanz schreiben wir Ihnen %s gut; die Gutschrift erscheint auf Ihrer nächsten Rechnung.",
	},
	"fr": {
		temper: map[string]string{
			TemperCalmStandard:  "Merci pour votre message. Nous avons examiné votre demande avec soin.",
			TemperSLAFocused:    "Merci pour votre message. Nous avons traité votre demande en priorité, conformément à votre SLA Business.",
			TemperProactiveWarm: "Un grand merci pour votre fidélité et votre message. Votre entière satisfaction nous tient à cœur, c'est pourquoi nous nous en sommes occupés personnellement et sans attendre.",
		},
		closing:        "Votre demande est ainsi réglée et nous clôturons le ticket. Répondez simplement à ce message si un point reste ouvert.",
		closingGesture: "Votre demande est ainsi réglée et nous clôturons le ticket.",
		handover:       "Nous avons transmis votre demande à notre service spécialisé (2e niveau). Vous recevrez une réponse personnelle dans les meilleurs délais.",
		goodwill:       "À titre de geste commercial, nous vous créditons %s; le crédit figurera sur votre prochaine facture.",
	},
	"it": {
		temper: map[string]string{
			TemperCalmStandard:  "Grazie per il suo messaggio. Abbiamo esaminato attentamente la sua richiesta.",
			TemperSLAFocused:    "Grazie per il suo messaggio. Abbiamo trattato la sua richiesta con priorità, secondo il suo SLA Business.",
			TemperProactiveWarm: "Grazie di cuore per la sua fedeltà e per il suo messaggio. La sua piena soddisfazione ci sta a cuore, perciò ce ne siamo occupati subito e personalmente.",
		},
		closing:        "La sua richiesta è così risolta e chiudiamo il ticket. Risponda pure a questo messaggio se rimane qualcosa in sospeso.",
		closingGesture: "La sua richiesta è così risolta e chiudiamo il ticket.",
		handover:       "Abbiamo inoltrato la sua richiesta al nostro reparto specializzato (2° livello). Riceverà al più presto una risposta personale.",
		goodwill:       "Come gesto di cortesia le accreditiamo %s; l'accredito apparirà sulla sua prossima fattura.",
	},
	"en": {
		temper: map[string]string{
			TemperCalmStandard:  "Thank you for your message. We have looked into your request carefully.",
			TemperSLAFocused:    "Thank you for your message. We have handled your request with priority under your business SLA.",
			TemperProactiveWarm: "Thank you very much for your loyalty and your message. Your full satisfaction matters to us, so we took care of it personally right away.",
		},
		closing:        "Your request is settled and we are closing the ticket. Simply reply to this message if anything is still open.",
		closingGesture: "Your request is settled and we are closing the ticket.",
		handover:       "We have passed your request to our specialist team (2nd level). You will receive a personal answer as soon as possible.",
		goodwill:       "As a goodwill gesture we credit you %s; the credit will appear on your next invoice.",
	},
}

// autoReply writes the reply of a preview: salutation, the temper's
// opening, the credit sentence and the action, and the sign-off.
func autoReply(t Ticket, p AutoResolvePreview) string {
	at := autoTexts[p.Language]
	rt, ok := replyTexts[p.Language]
	if !ok {
		rt = replyTexts["de"]
	}
	salutation := rt.businessSalutation
	if t.Segment != SegmentBusiness && strings.TrimSpace(t.CustomerName) != "" {
		salutation = strings.ReplaceAll(rt.salutation, "{name}", strings.TrimSpace(t.CustomerName))
	}
	parts := []string{at.temper[p.Temper]}
	if kind := t.Triage.SuggestedAction.Kind; p.Action == AutoActionResolveWithReply && kind != ActionNone && kind != ActionEscalateL2 {
		fill := strings.NewReplacer("{invoice}", "", "{amount}", "", "{postal}", "")
		if postal := t.Triage.SuggestedAction.Params["new_postal_code"]; postal != "" {
			fill = strings.NewReplacer("{invoice}", "", "{amount}", "", "{postal}", fmt.Sprintf(rt.postal, postal))
		}
		parts = append(parts, fill.Replace(rt.sentence(kind)))
	}
	if p.ProposedCreditRappen > 0 {
		parts = append(parts, fmt.Sprintf(at.goodwill, CHF(p.ProposedCreditRappen)))
	}
	parts = append(parts, at.actionText(p.Action))
	return salutation + "\n\n" + strings.Join(parts, " ") + "\n\n" + rt.signOff
}

// AutoResolveStore keeps the previews and their decisions. It is safe for
// concurrent use; every preview it returns is a copy.
type AutoResolveStore struct {
	mu       sync.Mutex
	clock    Clock
	previews []*AutoResolvePreview // oldest first
	next     int
}

// NewAutoResolveStore returns an empty store. A nil clock is the wall clock.
func NewAutoResolveStore(clock Clock) *AutoResolveStore {
	return &AutoResolveStore{clock: clockOrSystem(clock), next: 1}
}

// Reset drops every preview.
func (s *AutoResolveStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.previews, s.next = nil, 1
}

// Put files a preview: it gets an id and an expiry, and an earlier pending
// preview of the same ticket is superseded.
func (s *AutoResolveStore) Put(p AutoResolvePreview) AutoResolvePreview {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	for _, old := range s.previews {
		if old.TicketID == p.TicketID && old.Status == PreviewPending {
			old.Status = PreviewSuperseded
		}
	}
	p.ID = fmt.Sprintf("ARP-%06d", s.next)
	s.next++
	p.Status, p.CreatedAt, p.ExpiresAt = PreviewPending, now, now.Add(PreviewTTL)
	if len(s.previews) >= maxPreviews {
		s.previews = slices.Delete(s.previews, 0, 1)
	}
	stored := p.clone()
	stored.ticketUpdatedAt = p.ticketUpdatedAt
	s.previews = append(s.previews, &stored)
	return stored.clone()
}

// Get returns a preview of a ticket.
func (s *AutoResolveStore) Get(ticketID, previewID string) (AutoResolvePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.find(ticketID, previewID)
	if err != nil {
		return AutoResolvePreview{}, err
	}
	return p.clone(), nil
}

// find returns the named preview of a ticket, or its newest when previewID
// is empty. The caller holds the lock.
func (s *AutoResolveStore) find(ticketID, previewID string) (*AutoResolvePreview, error) {
	for i := len(s.previews) - 1; i >= 0; i-- {
		p := s.previews[i]
		if p.TicketID == ticketID && (previewID == "" || p.ID == previewID) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("%w: auto-resolve preview", ErrNotFound)
}

// Claim takes a pending preview for a decision so no second decision can
// run at the same time. ticketUpdatedAt is the ticket's current version: a
// ticket that changed after the preview must be previewed again.
func (s *AutoResolveStore) Claim(ticketID, previewID string, ticketUpdatedAt time.Time) (AutoResolvePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.find(ticketID, previewID)
	if err != nil {
		return AutoResolvePreview{}, err
	}
	switch {
	case p.Status != PreviewPending:
		return AutoResolvePreview{}, fmt.Errorf("%w: the preview is %s", ErrConflict, p.Status)
	case !s.clock.Now().Before(p.ExpiresAt):
		return AutoResolvePreview{}, fmt.Errorf("%w: the preview expired; preview the ticket again", ErrConflict)
	case !p.ticketUpdatedAt.Equal(ticketUpdatedAt):
		return AutoResolvePreview{}, fmt.Errorf("%w: the ticket changed after the preview; preview it again", ErrConflict)
	}
	p.Status = PreviewExecuting
	return p.clone(), nil
}

// Release hands a claimed preview back when its decision failed.
func (s *AutoResolveStore) Release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.previews {
		if p.ID == id && p.Status == PreviewExecuting {
			p.Status = PreviewPending
		}
	}
}

// Finish records the decision on a claimed preview.
func (s *AutoResolveStore) Finish(id, status, agent, reason string, auditSeq int64, auditHash string) (AutoResolvePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.previews {
		if p.ID != id {
			continue
		}
		if p.Status != PreviewExecuting {
			return AutoResolvePreview{}, fmt.Errorf("%w: the preview is not being decided", ErrConflict)
		}
		now := s.clock.Now()
		p.Status, p.DecidedBy, p.DecisionReason, p.DecidedAt = status, agent, reason, &now
		p.AuditSeq, p.AuditHash = auditSeq, auditHash
		return p.clone(), nil
	}
	return AutoResolvePreview{}, fmt.Errorf("%w: auto-resolve preview", ErrNotFound)
}

// CleanReason trims a decision reason and checks its length.
func CleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > MaxDecisionReasonLen {
		return "", fmt.Errorf("%w: reason must have at most %d characters", ErrInvalid, MaxDecisionReasonLen)
	}
	return reason, nil
}
