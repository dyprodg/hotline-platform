package crm

// POST /v1/copilot/suggest: the agent copilot of /workspace. Deterministic
// and rule-based (a trilingual DE/FR/IT lexicon), no model call, 0 CHF.
// From a transcript or a text it returns a sentiment score in -1..1, the
// markers it found with their evidence, one next-best action with its
// reasons and a script line in the caller's language, and the two most
// likely wrap-up codes of /workspace.

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Copilot limits.
const (
	copilotMaxText  = 8000
	copilotMaxTurns = 80
)

// lexicon entries match a token prefix (a stem) or, with a space, a phrase.
type lexicon map[string][]string // language -> stems/phrases

var copilotStopwords = lexicon{
	"de": {"ich", "nicht", "und", "der", "die", "das", "ist", "mein", "meine", "bitte", "seit", "habe", "wieder", "kein", "sie", "mit"},
	"fr": {"je", "ne", "pas", "le", "la", "les", "est", "mon", "ma", "avec", "depuis", "vous", "une", "des", "pour", "j"},
	"it": {"io", "non", "il", "che", "è", "mio", "mia", "sono", "con", "per", "della", "ho", "una", "gli", "questo", "da"},
}

var sentimentNeg = lexicon{
	"de": {"ärger", "wütend", "frech", "katastroph", "unverschämt", "enttäusch", "schlecht", "nie wieder", "genug", "frustr", "mühsam", "skandal", "inakzeptabel", "unzufrieden", "lächerlich", "sauer"},
	"fr": {"furieu", "inadmissible", "inacceptable", "déçu", "nul", "marre", "catastroph", "scandal", "mécontent", "honteu", "frustr", "ridicule", "énervé"},
	"it": {"arrabbiat", "inaccettabil", "delus", "vergogn", "pessim", "stuf", "catastrof", "scandal", "insoddisfatt", "frustr", "ridicol"},
}

var sentimentPos = lexicon{
	"de": {"danke", "super", "perfekt", "toll", "zufrieden", "hilfreich", "freundlich", "gelöst", "prima", "merci", "funktioniert wieder"},
	"fr": {"merci", "parfait", "super", "génial", "content", "satisf", "résolu", "aimable", "fonctionne à nouveau"},
	"it": {"grazie", "perfett", "ottim", "content", "soddisfatt", "risolt", "gentil", "funziona di nuovo"},
}

var negators = map[string]bool{"nicht": true, "kein": true, "keine": true, "nie": true, "pas": true, "jamais": true, "non": true, "mai": true}

// copilotIntent is one marker with its lexicon and the wrap-up codes it supports.
type copilotIntent struct {
	marker string
	words  lexicon
	wrapup map[string]float64
}

var copilotIntents = []copilotIntent{
	{"churn_intent", lexicon{
		"de": {"kündig", "vertrag auflösen", "anderer anbieter", "anderen anbieter", "wechsle", "wechseln"},
		"fr": {"résili", "changer d'opérateur", "autre opérateur", "je pars", "quitter"},
		"it": {"disdir", "disdett", "cambiare operatore", "altro operatore", "me ne vado"}},
		map[string]float64{"retention_saved": 3, "cancellation_processed": 1}},
	{"competitor_mention", lexicon{
		"de": {"anderer anbieter", "anderen anbieter", "konkurrenz", "günstigeres angebot"},
		"fr": {"autre opérateur", "concurren", "offre moins chère"},
		"it": {"altro operatore", "concorren", "offerta più economica"}},
		map[string]float64{"retention_saved": 1}},
	{"outage", lexicon{
		"de": {"störung", "kein internet", "glasfaser", "ausfall", "router", "wlan", "fällt aus", "netz"},
		"fr": {"panne", "pas d'internet", "fibre", "coupure", "routeur", "wifi", "réseau"},
		"it": {"guast", "senza internet", "fibra", "interruzion", "router", "wifi", "rete"}},
		map[string]float64{"tech_dispatch_l2": 3, "callback_scheduled": 0.5}},
	{"billing_dispute", lexicon{
		"de": {"rechnung", "betrag", "zu viel", "doppelt", "belastet", "gutschrift", "verrechnet"},
		"fr": {"facture", "montant", "trop payé", "en double", "débité", "remboursement", "facturé"},
		"it": {"fattur", "importo", "troppo", "doppi", "addebit", "rimbors"}},
		map[string]float64{"billing_dispute_escalated": 3}},
	{"dunning", lexicon{
		"de": {"mahnung", "zahlungserinnerung", "betreibung", "gesperrt", "ratenzahlung", "raten"},
		"fr": {"relance", "rappel de paiement", "poursuite", "bloqué", "paiement échelonné"},
		"it": {"sollecit", "richiamo di pagamento", "esecuzion", "bloccat", "pagamento rateale"}},
		map[string]float64{"dunning_payment_arranged": 3}},
	{"security_risk", lexicon{
		"de": {"passwort", "sim tausch", "neue sim", "sim-karte", "betrug", "phishing", "verdächtig", "fremde person"},
		"fr": {"mot de passe", "carte sim", "nouvelle sim", "fraude", "suspect", "hameçonnage"},
		"it": {"password", "scheda sim", "nuova sim", "frode", "truff", "sospett"}},
		map[string]float64{"security_incident": 4}},
	{"move", lexicon{
		"de": {"umzug", "umziehen", "zügle", "zügeln", "neue adresse"},
		"fr": {"déménag", "nouvelle adresse"},
		"it": {"trasloc", "nuovo indirizzo"}},
		map[string]float64{"move_order_5g": 3}},
	{"callback_request", lexicon{
		"de": {"rückruf", "zurückrufen", "rufen sie mich"},
		"fr": {"me rappeler", "rappelez", "rappelez-moi"},
		"it": {"richiamar", "richiamatemi", "mi richiami"}},
		map[string]float64{"callback_scheduled": 3}},
	{"cancellation_confirmed", lexicon{
		"de": {"kündigung bestätigt", "kündigung ist erfasst"},
		"fr": {"résiliation confirmée", "résiliation enregistrée"},
		"it": {"disdetta confermata", "disdetta registrata"}},
		map[string]float64{"cancellation_processed": 5, "retention_saved": -3}},
	{"repeat_issue", lexicon{
		"de": {"schon wieder", "zum dritten mal", "zum zweiten mal", "immer noch"},
		"fr": {"encore une fois", "troisième fois", "deuxième fois", "toujours pas"},
		"it": {"ancora una volta", "di nuovo", "terza volta", "seconda volta"}},
		nil},
	{"resolved", lexicon{
		"de": {"funktioniert wieder", "gelöst", "alles klar"},
		"fr": {"fonctionne à nouveau", "résolu", "c'est bon"},
		"it": {"funziona di nuovo", "risolt", "tutto chiaro"}},
		map[string]float64{"info_only": 2}},
}

// wrapUpLabels mirror WRAP_UP_CODES of web/src/api/arena.ts.
var wrapUpLabels = map[string]string{
	"billing_dispute_escalated": "Billing Dispute Escalated (L2)",
	"tech_dispatch_l2":          "Technical Dispatch Escalated (L2)",
	"security_incident":         "Security Incident / Social Engineering Refused",
	"retention_saved":           "Retention Saved (Churn Prevented)",
	"move_order_5g":             "Move Order — 5G Home Offered",
	"dunning_payment_arranged":  "Dunning Explained / Payment Arranged",
	"cancellation_processed":    "Cancellation Processed",
	"callback_scheduled":        "Callback Scheduled",
	"info_only":                 "Info Only / Resolved L1",
}

type copilotTurn struct {
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
}

type copilotRequest struct {
	Text       string        `json:"text,omitempty"`
	Transcript []copilotTurn `json:"transcript,omitempty"`
	Language   string        `json:"language,omitempty"` // de | fr | it | "" (detect)
}

type copilotMarker struct {
	Marker   string `json:"marker"`
	Evidence string `json:"evidence"`
}

type copilotAction struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Why        []string `json:"why"`
	Script     string   `json:"script"`
	PolicyRefs []string `json:"policy_refs"`
	Confidence float64  `json:"confidence"`
}

type copilotWrapUp struct {
	Code       string  `json:"code"`
	Label      string  `json:"label"`
	Confidence float64 `json:"confidence"`
	Why        string  `json:"why"`
}

type copilotResponse struct {
	Language       string          `json:"language"`
	Sentiment      float64         `json:"sentiment"`
	SentimentLabel string          `json:"sentiment_label"`
	Markers        []copilotMarker `json:"markers"`
	NextBestAction copilotAction   `json:"next_best_action"`
	WrapUps        []copilotWrapUp `json:"wrapups"`
	Engine         string          `json:"engine"`
	CostCHF        float64         `json:"cost_chf"`
}

func (s *Service) copilotSuggest(w http.ResponseWriter, r *http.Request) {
	var req copilotRequest
	if !decode(w, r, &req) {
		return
	}
	size := len(req.Text)
	for _, t := range req.Transcript {
		size += len(t.Text)
	}
	if size == 0 || size > copilotMaxText || len(req.Transcript) > copilotMaxTurns {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, fmt.Sprintf("send text or a transcript of 1..%d characters and at most %d turns", copilotMaxText, copilotMaxTurns))
		return
	}
	if req.Language != "" && req.Language != "de" && req.Language != "fr" && req.Language != "it" {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "language must be de, fr or it")
		return
	}
	writeJSON(w, http.StatusOK, copilotAdvise(req))
}

// normalize lower-cases and keeps letters, digits, apostrophes and hyphens;
// everything else becomes a space. The result is padded with spaces.
func normalize(text string) string {
	var b strings.Builder
	b.WriteByte(' ')
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-':
			b.WriteRune(r)
		case r == '\'' || r == '’':
			b.WriteByte('\'')
		default:
			b.WriteByte(' ')
		}
	}
	b.WriteByte(' ')
	return strings.Join(strings.Fields(b.String()), " ")
}

// find returns the first lexicon entry found in the normalized
// text: a phrase anywhere on word boundaries, a stem at a word start.
func find(norm string, entries []string) string {
	padded := " " + norm + " "
	for _, e := range entries {
		if strings.Contains(e, " ") || strings.Contains(e, "'") {
			if strings.Contains(padded, " "+e) {
				return e
			}
			continue
		}
		for _, tok := range strings.Fields(strings.ReplaceAll(norm, "'", " ")) {
			if strings.HasPrefix(tok, e) {
				return e
			}
		}
	}
	return ""
}

func countAll(tokens []string, norm string, entries []string, negate bool) float64 {
	n := 0.0
	padded := " " + norm + " "
	for _, e := range entries {
		if strings.Contains(e, " ") {
			n += float64(strings.Count(padded, " "+e+" "))
			continue
		}
		for i, tok := range tokens {
			if !strings.HasPrefix(tok, e) {
				continue
			}
			flipped := false
			if negate {
				for j := max(0, i-2); j < i; j++ {
					flipped = flipped || negators[tokens[j]]
				}
			}
			if flipped {
				n -= 1
			} else {
				n++
			}
		}
	}
	return n
}

func detectLanguage(tokens []string) string {
	best, bestN := "de", -1
	for _, lang := range []string{"de", "fr", "it"} {
		set := map[string]bool{}
		for _, w := range copilotStopwords[lang] {
			set[w] = true
		}
		n := 0
		for _, t := range tokens {
			if set[t] {
				n++
			}
		}
		if n > bestN {
			best, bestN = lang, n
		}
	}
	return best
}

// copilotAdvise is pure: the same request always gives the same answer.
func copilotAdvise(req copilotRequest) copilotResponse {
	var customer, all []string
	if req.Text != "" {
		customer = append(customer, req.Text)
		all = append(all, req.Text)
	}
	for _, t := range req.Transcript {
		all = append(all, t.Text)
		if t.Speaker != "agent" {
			customer = append(customer, t.Text)
		}
	}
	normAll := normalize(strings.Join(all, " . "))
	normCust := normalize(strings.Join(customer, " . "))
	tokAll := strings.Fields(strings.ReplaceAll(normAll, "'", " "))
	tokCust := strings.Fields(strings.ReplaceAll(normCust, "'", " "))

	lang := req.Language
	if lang == "" {
		lang = detectLanguage(tokAll)
	}
	out := copilotResponse{Language: lang, Markers: []copilotMarker{}, Engine: "rule-based, explainable (DE/FR/IT lexicon, no model call)", CostCHF: 0}

	// Sentiment from the caller's words, all three lexicons (callers mix).
	var pos, neg float64
	for _, l := range []string{"de", "fr", "it"} {
		pos += countAll(tokCust, normCust, sentimentPos[l], true)
		neg += countAll(tokCust, normCust, sentimentNeg[l], false)
	}
	if pos < 0 { // a negated positive is a negative
		neg -= pos
		pos = 0
	}
	exclaim := float64(strings.Count(strings.Join(customer, " "), "!"))
	neg += math.Min(2, exclaim/2) * boolF(neg > 0)
	out.Sentiment = math.Round(100*math.Max(-1, math.Min(1, (pos-neg)/(pos+neg+1)))) / 100
	switch {
	case out.Sentiment <= -0.25:
		out.SentimentLabel = "negative"
	case out.Sentiment >= 0.25:
		out.SentimentLabel = "positive"
	default:
		out.SentimentLabel = "neutral"
	}

	// Markers and wrap-up evidence (the agent's words count too).
	scores := map[string]float64{}
	why := map[string]string{}
	hit := map[string]string{}
	for _, in := range copilotIntents {
		for _, l := range []string{lang, "de", "fr", "it"} {
			if e := find(normAll, in.words[l]); e != "" {
				hit[in.marker] = e
				out.Markers = append(out.Markers, copilotMarker{Marker: in.marker, Evidence: e})
				for code, wgt := range in.wrapup {
					scores[code] += wgt
					if wgt > 0 && why[code] == "" {
						why[code] = fmt.Sprintf("%s: \u201c%s\u201d", in.marker, e)
					}
				}
				break
			}
		}
	}
	if out.Sentiment <= -0.25 {
		out.Markers = append(out.Markers, copilotMarker{Marker: "negative_sentiment", Evidence: fmt.Sprintf("score %.2f", out.Sentiment)})
	}

	out.WrapUps = topWrapUps(scores, why)
	out.NextBestAction = nextBestAction(lang, out.Sentiment, hit)
	return out
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// topWrapUps ranks the codes by score (ties by code) and always returns two.
func topWrapUps(scores map[string]float64, why map[string]string) []copilotWrapUp {
	type kv struct {
		code string
		v    float64
	}
	var list []kv
	total := 0.0
	for c, v := range scores {
		if v > 0 {
			list = append(list, kv{c, v})
			total += v
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].code < list[j].code
	})
	out := make([]copilotWrapUp, 0, 2)
	for _, e := range list {
		if len(out) == 2 {
			break
		}
		out = append(out, copilotWrapUp{Code: e.code, Label: wrapUpLabels[e.code],
			Confidence: math.Round(100*e.v/(total+1)) / 100, Why: why[e.code]})
	}
	for _, d := range []string{"info_only", "callback_scheduled"} {
		if len(out) == 2 {
			break
		}
		if len(out) == 1 && out[0].Code == d {
			continue
		}
		out = append(out, copilotWrapUp{Code: d, Label: wrapUpLabels[d], Confidence: 0.15, Why: "default: no stronger evidence"})
	}
	return out
}

// copilotScripts are the suggested lines per action and language.
var copilotScripts = map[string]map[string]string{
	"security_verify": {
		"de": "Zu Ihrer Sicherheit prüfe ich zuerst Ihre Identität, bevor ich an SIM oder Konto etwas ändere.",
		"fr": "Pour votre sécurité, je vérifie d'abord votre identité avant toute modification de la SIM ou du compte.",
		"it": "Per la sua sicurezza verifico prima la sua identità, prima di modificare SIM o conto."},
	"retention_offer": {
		"de": "Ich verstehe Ihren Ärger. Als Dank für Ihre Treue schreibe ich Ihnen CHF 15 gut und prüfe mit Ihnen ein passenderes Abo.",
		"fr": "Je comprends votre agacement. Pour votre fidélité, je vous crédite CHF 15 et nous regardons ensemble un abonnement plus adapté.",
		"it": "Capisco il suo disappunto. Per la sua fedeltà le accredito CHF 15 e valutiamo insieme un abbonamento più adatto."},
	"outage_eta": {
		"de": "Es gibt eine bekannte Störung in Ihrer Region. Die Techniker sind vor Ort; ich eröffne ein Ticket und informiere Sie per SMS.",
		"fr": "Une panne est connue dans votre région. Les techniciens sont sur place; j'ouvre un ticket et vous informe par SMS.",
		"it": "C'è un guasto noto nella sua zona. I tecnici sono sul posto; apro un ticket e la informo via SMS."},
	"billing_credit": {
		"de": "Ich schaue die Position auf Ihrer Rechnung mit Ihnen an und erfasse eine Gutschrift zur Prüfung.",
		"fr": "Je regarde avec vous la ligne de votre facture et je saisis un avoir pour validation.",
		"it": "Verifico con lei la voce della fattura e registro un accredito da approvare."},
	"payment_plan": {
		"de": "Ich kann Ihnen eine Ratenzahlung anbieten und die Mahnstufe für 10 Tage pausieren.",
		"fr": "Je peux vous proposer un paiement échelonné et suspendre la relance pendant 10 jours.",
		"it": "Posso proporle un pagamento rateale e sospendere il sollecito per 10 giorni."},
	"move_order": {
		"de": "Für Ihren Umzug prüfe ich Glasfaser an der neuen Adresse; bis dahin überbrückt 5G Home.",
		"fr": "Pour votre déménagement, je vérifie la fibre à la nouvelle adresse; 5G Home fait le pont d'ici là.",
		"it": "Per il trasloco verifico la fibra al nuovo indirizzo; nel frattempo 5G Home fa da ponte."},
	"callback": {
		"de": "Ich plane gerne einen Rückruf zu Ihrer Wunschzeit ein.",
		"fr": "Je planifie volontiers un rappel à l'heure qui vous convient.",
		"it": "Pianifico volentieri una richiamata all'orario che preferisce."},
	"deescalate": {
		"de": "Das tut mir leid, ich verstehe, dass das ärgerlich ist. Ich fasse zusammen und sage Ihnen den nächsten Schritt.",
		"fr": "Je suis désolé, je comprends que c'est frustrant. Je résume et je vous indique la prochaine étape.",
		"it": "Mi dispiace, capisco che sia frustrante. Riassumo e le indico il prossimo passo."},
	"confirm": {
		"de": "Darf ich zusammenfassen, ob alles gelöst ist? Gibt es noch etwas, das ich für Sie tun kann?",
		"fr": "Puis-je résumer si tout est réglé? Y a-t-il autre chose que je puisse faire pour vous?",
		"it": "Posso riassumere se è tutto risolto? C'è altro che posso fare per lei?"},
}

// nextBestAction applies the rules in priority order; every action says why.
func nextBestAction(lang string, sentiment float64, hit map[string]string) copilotAction {
	ev := func(m string) string { return fmt.Sprintf("%s: \u201c%s\u201d", m, hit[m]) }
	sent := fmt.Sprintf("sentiment %.2f", sentiment)
	act := func(id, title string, conf float64, refs []string, why ...string) copilotAction {
		return copilotAction{ID: id, Title: title, Why: why, Script: copilotScripts[id][lang], PolicyRefs: refs, Confidence: conf}
	}
	_, repeat := hit["repeat_issue"]
	switch {
	case hit["security_risk"] != "":
		return act("security_verify", "Verify identity before any SIM or account change", 0.9, []string{"POL-SEC-SIM-SWAP", "POL-SEC-4EYES"},
			ev("security_risk"), "SIM swap and account takeover start exactly like this")
	case hit["churn_intent"] != "" && hit["cancellation_confirmed"] == "":
		why := []string{ev("churn_intent"), sent}
		if c := hit["competitor_mention"]; c != "" {
			why = append(why, ev("competitor_mention"))
		}
		if repeat {
			why = append(why, ev("repeat_issue"))
		}
		return act("retention_offer", "Offer retention: CHF 15 loyalty credit and a plan review", 0.8, []string{"POL-RET-LOYALTY-15"}, why...)
	case hit["outage"] != "":
		why := []string{ev("outage")}
		title := "Confirm the known outage, give the ETA and open a fiber ticket"
		if repeat {
			why = append(why, ev("repeat_issue"))
			title += "; offer a goodwill credit"
		}
		return act("outage_eta", title, 0.75, []string{"POL-TECH-OUTAGE-ETA"}, why...)
	case hit["billing_dispute"] != "":
		return act("billing_credit", "Explain the invoice line and draft a credit for four-eyes review", 0.7, []string{"POL-BILL-CREDIT-4EYES"}, ev("billing_dispute"), sent)
	case hit["dunning"] != "":
		return act("payment_plan", "Offer a payment plan and pause dunning for 10 days", 0.7, []string{"POL-BILL-DUNNING-PAUSE"}, ev("dunning"))
	case hit["move"] != "":
		return act("move_order", "Offer the move order: fiber check at the new address, 5G Home as bridge", 0.7, []string{"POL-SALES-MOVE"}, ev("move"))
	case hit["callback_request"] != "":
		return act("callback", "Schedule the callback the caller asked for", 0.65, []string{"POL-CB-WINDOW"}, ev("callback_request"))
	case sentiment <= -0.25:
		return act("deescalate", "De-escalate: acknowledge, apologise, state the next step", 0.6, []string{"POL-CX-DEESCALATE"}, sent, "no specific intent found")
	default:
		return act("confirm", "Confirm the resolution and close the call", 0.5, []string{"POL-CX-CLOSE"}, sent, "no open intent found")
	}
}
