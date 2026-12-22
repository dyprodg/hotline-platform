package omni

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sentiment is the mood a written request was sent in.
type Sentiment string

// Sentiments.
const (
	SentimentPositive   Sentiment = "positive"
	SentimentNeutral    Sentiment = "neutral"
	SentimentFrustrated Sentiment = "frustrated"
	SentimentAngry      Sentiment = "angry"
)

// ActionKind names the one-click action the triage proposes.
type ActionKind string

// Action kinds.
const (
	ActionScheduleCancellation ActionKind = "schedule_cancellation"
	ActionApplyRetention       ActionKind = "apply_retention"
	ActionCreditDraft          ActionKind = "credit_draft"
	ActionRunDiagnostics       ActionKind = "run_diagnostics"
	ActionAddressMove          ActionKind = "address_move"
	ActionEscalateL2           ActionKind = "escalate_l2"
	ActionNone                 ActionKind = "none"
)

// SuggestedAction is the next step the triage proposes for a ticket. Params
// carries what the CRM call needs, for example amount_rappen or invoice_id.
type SuggestedAction struct {
	Kind   ActionKind        `json:"kind"`
	Label  string            `json:"label"`
	Params map[string]string `json:"params"`
}

// AITriage is the result of AnalyzeTicket.
type AITriage struct {
	DetectedIntent   string          `json:"detected_intent"`
	DetectedLanguage string          `json:"detected_language"`
	Sentiment        Sentiment       `json:"sentiment"`
	Confidence       int             `json:"confidence"` // 0..100
	ExtractedRefs    []string        `json:"extracted_refs"`
	Summary          string          `json:"summary"`
	SuggestedReply   string          `json:"suggested_reply"`
	SuggestedAction  SuggestedAction `json:"suggested_action"`
	// Category is what the triage filed the request under; the store copies
	// it to the ticket.
	Category Category `json:"category"`
}

// TriageInput is what AnalyzeTicket reads.
type TriageInput struct {
	Subject      string
	Body         string
	Segment      string
	Channel      Channel
	CustomerID   string
	CustomerName string
	// LanguageHint is the language of the customer profile. It decides a tie
	// and is the answer when the text gives no clue.
	LanguageHint string
}

// Intents the triage tells apart inside a category.
const (
	IntentCancelContract   = "cancel_contract"
	IntentDuplicateCharge  = "duplicate_charge"
	IntentDunningDispute   = "dunning_dispute"
	IntentDisputedCharge   = "disputed_charge"
	IntentInvoiceQuestion  = "invoice_question"
	IntentLandlineIssue    = "landline_issue"
	IntentInternetOutage   = "internet_outage"
	IntentTVIssue          = "tv_issue"
	IntentRoamingIssue     = "roaming_issue"
	IntentMobileIssue      = "mobile_issue"
	IntentSIMLostStolen    = "sim_lost_stolen"
	IntentAddressMove      = "address_move"
	IntentServiceComplaint = "service_complaint"
	IntentGeneralInquiry   = "general_inquiry"
)

// L1CreditLimitRappen is the credit a first-level agent may grant alone
// (CHF 50.00). A disputed amount above it goes to the second level.
const L1CreditLimitRappen int64 = 5000

// RetentionDiscountPercent is the loyalty discount the triage proposes.
const RetentionDiscountPercent = 20

// AnalyzeTicket is the deterministic triage of a written request. It reads
// subject, body, segment and channel and returns the language, category,
// intent and sentiment it found, the ids and postcodes the text mentions, a
// reply draft in the customer's language and the next step for the agent.
// The same input always yields the same result; no model is called.
func AnalyzeTicket(in TriageInput) AITriage {
	raw := in.Subject + "\n" + in.Body
	subject, text := normalize(in.Subject), normalize(raw)

	lang, langMargin := detectLanguage(text, in.LanguageHint)
	category, score := detectCategory(subject, text)
	sentiment := detectSentiment(text, raw)
	refs := extractRefs(raw)
	amount := extractAmountRappen(raw)
	intent := detectIntent(category, text)
	newPostal := ""
	if category == CategoryMove {
		newPostal = destinationPostalCode(raw, in.CustomerID)
	}
	action := suggestAction(actionInput{
		category: category, intent: intent, channel: in.Channel, sentiment: sentiment,
		amount: amount, disputed: containsAny(text, disputeWords) || containsAny(text, duplicateWords),
		invoice: firstInvoice(refs), newPostal: newPostal, customerID: in.CustomerID, text: text,
	})

	confidence := 52 + 5*min(score, 6) + 2*min(langMargin, 5) + 2*min(len(refs), 3)
	if category == CategoryGeneral {
		confidence = 48 + 2*min(langMargin, 5)
	}
	confidence = max(35, min(confidence, 97))

	t := AITriage{
		DetectedIntent: intent, DetectedLanguage: lang, Sentiment: sentiment, Confidence: confidence,
		ExtractedRefs: refs, SuggestedAction: action, Category: category,
	}
	t.SuggestedReply = draftReply(lang, category, in, action, firstInvoice(refs))
	t.Summary = summarize(in, t)
	return t
}

// normalize lowers s and turns every run of characters that are neither
// letters nor digits into one space, with a space at both ends. A keyword
// with a leading or trailing space therefore matches at a word boundary.
func normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(' ')
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

func countHits(text string, words []string) int {
	n := 0
	for _, w := range words {
		if strings.Contains(text, w) {
			n++
		}
	}
	return n
}

func containsAny(text string, words []string) bool { return countHits(text, words) > 0 }

// detectLanguage counts stopwords. It returns the language and how many
// more hits it had than the runner-up.
func detectLanguage(text, hint string) (lang string, margin int) {
	score := map[string]int{}
	for _, tok := range strings.Fields(text) {
		for _, l := range languageOrder {
			if stopwordSets[l][tok] {
				score[l]++
			}
		}
	}
	best := languageOrder[0]
	for _, l := range languageOrder[1:] {
		if score[l] > score[best] {
			best = l
		}
	}
	if score[best] == 0 {
		if validLanguage(hint) {
			return hint, 0
		}
		return "de", 0
	}
	if validLanguage(hint) && score[hint] == score[best] {
		best = hint
	}
	second := 0
	for _, l := range languageOrder {
		if l != best {
			second = max(second, score[l])
		}
	}
	return best, score[best] - second
}

// minCategoryScore is the evidence a category needs: one weak keyword in
// passing ("my internet works fine, but ...") does not file a request.
const minCategoryScore = 2

// detectCategory scores the keyword groups. A keyword in the subject counts
// two points more than in the body. Ties go to the earlier rule.
func detectCategory(subject, text string) (Category, int) {
	best, bestScore := CategoryGeneral, 0
	for _, rule := range categoryRules {
		score := 0
		for _, w := range rule.words {
			if !strings.Contains(text, w) {
				continue
			}
			score += rule.weight
			if strings.Contains(subject, w) {
				score += 2
			}
		}
		if score > bestScore {
			best, bestScore = rule.category, score
		}
	}
	if bestScore < minCategoryScore {
		return CategoryGeneral, 0
	}
	return best, bestScore
}

// detectSentiment reads the tone: strong words or a row of exclamation
// marks make a request angry, complaints about repetition make it
// frustrated, praise makes it positive.
func detectSentiment(text, raw string) Sentiment {
	angry := countHits(text, angryWords)
	if strings.Contains(raw, "!!") || strings.Count(raw, "!") >= 3 {
		angry++
	}
	frustrated := countHits(text, frustratedWords)
	switch {
	case angry > 0:
		return SentimentAngry
	case frustrated > 0:
		return SentimentFrustrated
	case containsAny(text, positiveWords):
		return SentimentPositive
	}
	return SentimentNeutral
}

func detectIntent(category Category, text string) string {
	switch category {
	case CategoryCancellation:
		return IntentCancelContract
	case CategoryBilling:
		switch {
		case containsAny(text, duplicateWords):
			return IntentDuplicateCharge
		case containsAny(text, dunningWords):
			return IntentDunningDispute
		case containsAny(text, disputeWords):
			return IntentDisputedCharge
		}
		return IntentInvoiceQuestion
	case CategoryTechnical:
		switch {
		case containsAny(text, stolenWords):
			return IntentSIMLostStolen
		case containsAny(text, landlineWords):
			return IntentLandlineIssue
		case containsAny(text, roamingWords):
			return IntentRoamingIssue
		case countHits(text, tvWords) > countHits(text, internetWords):
			return IntentTVIssue
		case containsAny(text, mobileWords):
			return IntentMobileIssue
		}
		return IntentInternetOutage
	case CategoryMove:
		return IntentAddressMove
	case CategoryComplaint:
		return IntentServiceComplaint
	}
	return IntentGeneralInquiry
}

var (
	customerRefRE = regexp.MustCompile(`\bC-\d{3,6}\b`)
	contractRefRE = regexp.MustCompile(`\bK-\d{3,6}\b`)
	invoiceRefRE  = regexp.MustCompile(`\bR-\d{4}-\d{2}-\d+\b`)
	digitRunRE    = regexp.MustCompile(`\d+`)
	amountRE      = regexp.MustCompile(`(?i)(?:chf|sfr\.?|fr\.)\s*(\d{1,6})(?:[.,](\d{2}))?`)
	amountAfterRE = regexp.MustCompile(`(?i)(\d{1,6})(?:[.,](\d{2}))?\s*(?:chf|franken|francs|franchi)`)
)

// extractRefs returns the customer, contract and invoice ids and the Swiss
// postcodes a text mentions, each once, in that order.
func extractRefs(raw string) []string {
	refs := []string{}
	add := func(found []string) {
		for _, f := range found {
			if !slices.Contains(refs, f) {
				refs = append(refs, f)
			}
		}
	}
	add(customerRefRE.FindAllString(raw, -1))
	add(contractRefRE.FindAllString(raw, -1))
	add(invoiceRefRE.FindAllString(raw, -1))
	for _, h := range postalHits(raw) {
		add([]string{h.code})
	}
	return refs
}

func firstInvoice(refs []string) string {
	for _, r := range refs {
		if strings.HasPrefix(r, "R-") {
			return r
		}
	}
	return ""
}

type postalHit struct {
	code   string
	before string // lowered text in front of the code, trimmed
}

// postalHits finds four-digit Swiss postcodes. A number is not a postcode
// when it is part of an id, a date, a time or an amount, and a number that
// looks like a year (1900 to 2099) counts only after a word like "PLZ".
func postalHits(raw string) []postalHit {
	lower := strings.ToLower(raw)
	var hits []postalHit
	for _, loc := range digitRunRE.FindAllStringIndex(lower, -1) {
		if loc[1]-loc[0] != 4 || lower[loc[0]] == '0' {
			continue
		}
		before, after := lower[:loc[0]], lower[loc[1]:]
		if before != "" && strings.ContainsRune("-.,:/+'’", lastRune(before)) {
			continue
		}
		if len(after) >= 2 && strings.ContainsRune("-.,:/'’", rune(after[0])) && after[1] >= '0' && after[1] <= '9' {
			continue
		}
		trimmedBefore, trimmedAfter := strings.TrimRight(before, " \t"), strings.TrimLeft(after, " \t")
		if hasAnySuffix(trimmedBefore, moneyBefore) || hasAnyPrefix(trimmedAfter, unitAfter) {
			continue
		}
		code := lower[loc[0]:loc[1]]
		if n, _ := strconv.Atoi(code); n >= 1900 && n <= 2099 {
			window := trimmedBefore[max(0, len(trimmedBefore)-16):]
			if !containsAny(window, postalKeywords) {
				continue
			}
		}
		hits = append(hits, postalHit{code: code, before: trimmedBefore})
	}
	return hits
}

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

func hasAnySuffix(s string, suffixes []string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, x := range prefixes {
		if strings.HasPrefix(s, x) {
			return true
		}
	}
	return false
}

// destinationPostalCode picks the postcode of the new address: not the one
// in the customer profile, preferably the one after a word like "nach".
func destinationPostalCode(raw, customerID string) string {
	current := ""
	if c, ok := LookupCustomer(customerID); ok {
		current = c.PostalCode
	}
	fallback := ""
	for _, h := range postalHits(raw) {
		if h.code == current {
			continue
		}
		if hasAnySuffix(" "+h.before, directionWords) || strings.HasSuffix(h.before, ":") {
			return h.code
		}
		fallback = h.code
	}
	return fallback
}

// extractAmountRappen returns the first franc amount of a text in Rappen, 0
// when there is none. "CHF 180.00" and "180 Franken" both count; the number
// in front of a currency that already has its amount behind it does not.
func extractAmountRappen(raw string) int64 {
	masked := []byte(raw)
	matches := amountRE.FindAllStringSubmatchIndex(raw, -1)
	for _, loc := range matches {
		for i := loc[0]; i < loc[1]; i++ {
			masked[i] = ' '
		}
	}
	matches = append(matches, amountAfterRE.FindAllStringSubmatchIndex(string(masked), -1)...)
	first, at := int64(0), -1
	for _, loc := range matches {
		if at >= 0 && loc[0] >= at {
			continue
		}
		francs, _ := strconv.ParseInt(raw[loc[2]:loc[3]], 10, 64)
		var rappen int64
		if loc[4] >= 0 {
			rappen, _ = strconv.ParseInt(raw[loc[4]:loc[5]], 10, 64)
		}
		first, at = francs*100+rappen, loc[0]
	}
	return first
}

type actionInput struct {
	category   Category
	intent     string
	channel    Channel
	sentiment  Sentiment
	amount     int64
	disputed   bool
	invoice    string
	newPostal  string
	customerID string
	text       string
}

// suggestAction maps what the triage found to the next step of the agent.
func suggestAction(in actionInput) SuggestedAction {
	params := map[string]string{}
	if in.customerID != "" {
		params["customer_id"] = in.customerID
	}
	action := func(kind ActionKind, label string) SuggestedAction {
		return SuggestedAction{Kind: kind, Label: label, Params: params}
	}
	escalate := func(reason string) SuggestedAction {
		params["reason"] = reason
		return action(ActionEscalateL2, "Escalate to 2nd level")
	}
	switch in.category {
	case CategoryCancellation:
		if in.channel == ChannelRegisteredLetter {
			params["notice_channel"] = string(ChannelRegisteredLetter)
			return action(ActionScheduleCancellation, "Schedule cancellation")
		}
		params["discount_percent"] = strconv.Itoa(RetentionDiscountPercent)
		return action(ActionApplyRetention, fmt.Sprintf("Offer %d%% retention discount", RetentionDiscountPercent))
	case CategoryBilling:
		if in.invoice != "" {
			params["invoice_id"] = in.invoice
		}
		if in.amount > 0 && in.disputed {
			params["amount_rappen"] = strconv.FormatInt(in.amount, 10)
		}
		switch {
		case in.intent == IntentDunningDispute:
			return escalate("dunning_dispute")
		case in.disputed && in.amount > L1CreditLimitRappen:
			return escalate("credit_above_l1_limit")
		case in.disputed && in.amount > 0:
			return action(ActionCreditDraft, "Draft credit of "+CHF(in.amount))
		case in.disputed:
			return action(ActionCreditDraft, "Draft credit after invoice check")
		}
	case CategoryTechnical:
		if in.intent == IntentSIMLostStolen {
			return escalate("sim_swap_four_eyes")
		}
		params["device"] = "router"
		switch in.intent {
		case IntentTVIssue:
			params["device"] = "tv_box"
		case IntentRoamingIssue, IntentMobileIssue:
			params["device"] = "sim"
		case IntentLandlineIssue:
			params["device"] = "landline"
		}
		return action(ActionRunDiagnostics, "Run remote diagnostics")
	case CategoryMove:
		if in.newPostal == "" {
			return action(ActionAddressMove, "Start address move")
		}
		params["new_postal_code"] = in.newPostal
		return action(ActionAddressMove, "Start address move to "+in.newPostal)
	case CategoryComplaint:
		if in.sentiment == SentimentAngry || in.channel == ChannelRegisteredLetter {
			return escalate("formal_complaint")
		}
	}
	return action(ActionNone, "No action suggested")
}

// draftReply writes the polite answer an agent can send after a look: a
// salutation, an opening that fits the category, the sentence that
// announces the suggested action and the sign-off.
func draftReply(lang string, category Category, in TriageInput, action SuggestedAction, invoice string) string {
	rt, ok := replyTexts[lang]
	if !ok {
		rt = replyTexts["de"]
	}
	salutation := rt.businessSalutation
	if in.Segment != SegmentBusiness && strings.TrimSpace(in.CustomerName) != "" {
		salutation = strings.ReplaceAll(rt.salutation, "{name}", strings.TrimSpace(in.CustomerName))
	}
	fragment := func(format, value string) string {
		if value == "" {
			return ""
		}
		return fmt.Sprintf(format, value)
	}
	amount := ""
	if v, err := strconv.ParseInt(action.Params["amount_rappen"], 10, 64); err == nil && v > 0 {
		amount = CHF(v)
	}
	fill := strings.NewReplacer(
		"{invoice}", fragment(rt.invoice, invoice),
		"{amount}", fragment(rt.amount, amount),
		"{postal}", fragment(rt.postal, action.Params["new_postal_code"]),
	)
	return salutation + "\n\n" + fill.Replace(rt.intro[category]) + " " + fill.Replace(rt.sentence(action.Kind)) + "\n\n" + rt.signOff
}

// summarize writes the one-line English summary the agent desktop shows.
func summarize(in TriageInput, t AITriage) string {
	who := strings.TrimSpace(in.CustomerName)
	if who == "" {
		who = "unknown sender"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s) from %s", titleCase(string(t.Category)), t.DetectedIntent, who)
	if in.Channel != "" {
		fmt.Fprintf(&b, " via %s", in.Channel)
	}
	fmt.Fprintf(&b, ", written in %s, tone %s.", t.DetectedLanguage, t.Sentiment)
	if len(t.ExtractedRefs) > 0 {
		fmt.Fprintf(&b, " Mentions %s.", strings.Join(t.ExtractedRefs, ", "))
	}
	fmt.Fprintf(&b, " Next step: %s.", t.SuggestedAction.Label)
	return b.String()
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
