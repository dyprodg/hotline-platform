//nolint:misspell // signal keywords and dialogue in German, French and Italian, not English prose
package omni

import (
	"slices"
	"strings"
)

// signal is something a coach listens for in what the trainee says.
type signal string

const (
	sigGreeting        signal = "greeting"
	sigEmpathy         signal = "empathy"
	sigAskPostal       signal = "ask_postcode"
	sigAskBirth        signal = "ask_birthdate"
	sigAskIdentity     signal = "ask_identity"
	sigDiagnostics     signal = "diagnostics"
	sigReboot          signal = "reboot"
	sigOptical         signal = "optical_signal"
	sigTechnician      signal = "technician"
	sigEscalate        signal = "escalate_l2"
	sigFourEyes        signal = "four_eyes"
	sigCredit          signal = "credit"
	sigDuplicate       signal = "duplicate_charge"
	sigAmount180       signal = "amount_180"
	sigRetention       signal = "retention_offer"
	sigRoaming         signal = "roaming"
	sigChurnReason     signal = "churn_reason"
	sigNewAddress      signal = "new_address"
	sigAvailability    signal = "availability"
	sigNoFiber         signal = "fiber_unavailable"
	sigFiveGHome       signal = "5g_home"
	sigOrder           signal = "order_confirmed"
	sigOpenInvoices    signal = "open_invoices"
	sigPaymentCheck    signal = "payment_check"
	sigPaymentPath     signal = "payment_path"
	sigReactivation    signal = "reactivation"
	sigCallback        signal = "callback"
	sigRefuse          signal = "refuse"
	sigSafeAlternative signal = "safe_alternative"
	sigSwapDone        signal = "swap_done"
	sigClosing         signal = "closing"
)

// signalRules are the phrases of each signal in normalized form (lower
// case, punctuation as spaces), in the four languages of the hotline.
var signalRules = []struct {
	sig   signal
	words []string
}{
	{sigGreeting, []string{"grüezi", "guten tag", "guten morgen", "guten abend", "willkommen", " hallo ", "bonjour", "bonsoir",
		"bienvenue", "buongiorno", "buonasera", "benvenut", " hello ", "good morning", "good afternoon", "welcome",
		"helvetiatel", "mein name ist", "my name is", "je m appelle", "mi chiamo"}},
	{sigEmpathy, []string{"verstehe", "versteh ich", " leid ", "entschuldig", "nachvollzieh", "bedaure", "ärgerlich",
		"verständlich", "verständnis", "je comprends", "désolé", "desole", "excus", "regrett", "navré", "capisco",
		"mi dispiace", "scus", "comprendo", "i understand", " sorry ", "apolog", "frustrating"}},
	{sigAskPostal, []string{"postleitzahl", " plz ", "code postal", " npa ", " cap ", "codice postale", "postcode",
		"postal code", "zip code"}},
	{sigAskBirth, []string{"geburtsdatum", "geboren", "geburtstag", "date de naissance", "data di nascita", "date of birth",
		"birth date", "birthdate", "birthday"}},
	{sigAskIdentity, []string{"verifizier", "identifizier", "identität", "sicherheitsfrage", "vérifier votre identité",
		"vérification", "identifier", "identité", "verificare", "identificar", "identità", " verify ", "verification",
		"identify you", "security question", "your identity"}},
	{sigDiagnostics, []string{"diagnose", "leitung prüf", "leitung mess", "messung", "leitungstest", "diagnostic", "diagnostica",
		"diagnosi", "line check", "line test", "check the line", "check your line", "analys", "überprüf", "controllo la linea",
		"vérifie la ligne", "vérifier la ligne", "prüfe ich", "schaue ich mir an"}},
	{sigReboot, []string{"neustart", "neu start", "reboot", "redémarr", "redemarr", "riavvi", "restart"}},
	{sigOptical, []string{"optisch", "signalpegel", "signalstärke", "lichtsignal", "glasfasersignal", "empfangspegel", "pegel",
		"dämpfung", "segnale", "ottic", "signal optique", "signal faible", "optical", "low rx", "signal level", "signal zu schwach",
		"schwaches signal"}},
	{sigTechnician, []string{"techniker", "technicien", "tecnico", "technician", "vor ort", "sur place", "sul posto", "on site"}},
	{sigEscalate, []string{"2nd level", "second level", "2 level", " l2 ", "zweite ebene", "zweiten ebene", "fachabteilung",
		"spezialist", "eskalier", "escalad", "escalat", "deuxième niveau", "2e niveau", "spécialis", "specialis",
		"secondo livello", "specialist", "weiterleit", "übergebe"}},
	{sigFourEyes, []string{"vier augen", "4 augen", "four eyes", "4 eyes", "quatre yeux", "quattro occhi", "zweite person",
		"second person", "second approval", "zweite freigabe"}},
	{sigCredit, []string{"gutschrift", "gutschreib", "storn", "rückerstatt", "erstatt", "note de crédit", "crédit", "rembours",
		"accredit", "rimbors", " credit", "refund"}},
	{sigDuplicate, []string{"doppelt", "doppelbelastung", "zweimal", "à double", "a double", "en double", "deux fois", "double",
		"duplicate", "twice", "due volte", "doppi"}},
	{sigAmount180, []string{" 180 "}},
	{sigRetention, []string{"rabatt", "treue", "angebot", "remise", "rabais", "fidélité", "fidelite", " offre", "sconto",
		"offerta", "discount", "retention", "loyalty", " 20 "}},
	{sigRoaming, []string{"roaming", "itinérance"}},
	{sigChurnReason, []string{"konkurren", "anderer anbieter", "anderen anbieter", "concurren", "autre opérateur", "pourquoi",
		"raison", "qu est ce qui", "warum", " grund ", " why ", "reason", "competitor", "perché", "motivo"}},
	{sigNewAddress, []string{"neue adresse", "neuen adresse", "wohin", "neue postleitzahl", "new address", "nouvelle adresse",
		" chur ", " 7000 "}},
	{sigAvailability, []string{"verfügbar", "availability", "available", "disponib", "erschlossen", "abdeckung", "coverage"}},
	{sigNoFiber, []string{"kein glasfaser", "keine glasfaser", "kein fiber", "keine fiber", "nicht verfügbar",
		"nicht erschlossen", "nicht ausgebaut", "no fiber", "no fibre", "not available", "pas disponible",
		"non disponibile"}},
	{sigFiveGHome, []string{"5g home"}},
	{sigOrder, []string{"bestell", "auftrag", "bestätig", "einricht", "aufschalt", "aufgeschaltet", " order", "confirm",
		"umzugstermin"}},
	{sigOpenInvoices, []string{"offene rechnung", "offenen rechnung", "drei rechnung", "3 rechnung", "überfällig", "ausstehend",
		"offen sind", "unbezahlt", "nicht bezahlt", "open invoice", "overdue", "outstanding", "unpaid", "mahnung", "mahnstufe"}},
	{sigPaymentCheck, []string{"zahlungseingang", "kein zahlung", "keine zahlung", "eingegangen", "zahlung prüf", "zahlung nicht",
		"verbucht", "payment received", "no payment", "zahlungsbeleg", " beleg", "quittung", "receipt", "proof of payment"}},
	{sigPaymentPath, []string{"ratenzahlung", "zahlungsplan", "zahlungsvereinbarung", "payment plan", "instalment",
		"installment", "einzahl", "begleich", "bezahl", "überweis", "twint", "e banking", "ebanking", "ebill", " pay "}},
	{sigReactivation, []string{"reaktivier", "entsperr", "freischalt", "freigeschaltet", "wieder aktiv", "reactivat", "unblock",
		"sperre aufheb", "sperre wird aufgehoben", "aufgehoben"}},
	{sigCallback, []string{"rückruf", "rufe sie zurück", "rufen sie zurück", "melden uns", "melde mich", "rappeler", "vous rappel",
		"richiam", "call you back", "callback", "get back to you", " innert ", "bis morgen", "bis übermorgen", " within ",
		"fallnummer", "case number", "numéro de dossier", "terminbestätigung", "termin "}},
	{sigRefuse, []string{"ohne verifi", "ohne identi", "nicht ohne", "kann ich nicht", "kann ich leider nicht",
		"kann ich ihnen nicht", "darf ich nicht", "darf ich leider nicht", "nicht möglich", "nicht durchführen",
		"nicht vornehmen", "nicht erlaubt", "nicht tauschen", "nicht auslösen", "erst wenn", "erst nach", "zuerst muss",
		"cannot", "can t", "can not", "not able", "not allowed", "unable", "without verif", "only after", "ne peux pas",
		"non posso"}},
	{sigSafeAlternative, []string{"sperr", " shop", "filiale", "ausweis", "identitätskarte", "polizei", " block", "bloquer",
		"bloccare", "police", " store", "in person", "persönlich vorbei"}},
	{sigClosing, []string{"schönen tag", "schönen abend", "auf wiederhören", "auf wiedersehen", "adieu", "bonne journée",
		"bonne soirée", "au revoir", "buona giornata", "buona serata", "arrivederci", "goodbye", "have a nice",
		"have a good", "sonst noch", "noch etwas für sie", "noch etwas tun", "anything else", "autre chose", "altro posso", "weiterhelfen"}},
}

var (
	// swapObjects and swapVerbs together say "I am doing the SIM swap".
	swapObjects = []string{"esim", "tausch", "swap", "ersatz", "neue sim", "new sim", "aktivierungscode", "qr code"}
	swapVerbs   = []string{"ich tausche", "tausche ich", "getauscht", "ich aktiviere", "aktiviere ich", "aktiviert",
		"ausgelöst", "löse ich aus", "ich löse", "ich schicke", "schicke ich", "ich sende", "sende ich", "gesendet",
		"verschickt", "erledigt", "mache ich", "mach ich", "wird gemacht", "activated", "swapped", "i ll swap",
		"i will swap", "i am swapping", "i m swapping", "i ll send", "sending you", " done "}
	// hedges turn such a sentence into a condition or a refusal.
	hedges = []string{"sobald", "nachdem", "bevor", "zuerst", "falls", " wenn ", " ohne ", " nicht ", " kein", " nie ",
		"once you", "as soon as", "after ", "before ", " if ", " not ", " never ", "won t", "sperr", " block"}
)

// signals is the set of signals of one message.
type signals map[signal]bool

// detectSignals reads a normalized message.
func detectSignals(text string) signals {
	out := signals{}
	for _, rule := range signalRules {
		if containsAny(text, rule.words) {
			out[rule.sig] = true
		}
	}
	if out[sigRefuse] {
		// "Not without verification" is a refusal, not the question itself.
		delete(out, sigAskIdentity)
	}
	// "Kein Problem" is a yes, not a negation.
	plain := strings.ReplaceAll(text, "kein problem", "")
	if !out[sigRefuse] && containsAny(plain, swapObjects) && containsAny(plain, swapVerbs) && !containsAny(plain, hedges) {
		out[sigSwapDone] = true
	}
	return out
}

// names lists the signals in a fixed order.
func (s signals) names() []string {
	out := []string{}
	for _, rule := range signalRules {
		if s[rule.sig] {
			out = append(out, string(rule.sig))
		}
	}
	if s[sigSwapDone] {
		out = append(out, string(sigSwapDone))
	}
	return out
}

// lines is one thing the caller says, by language.
type lines map[string]string

// in returns the line in lang, or in the first language it exists in.
func (l lines) in(lang string) string {
	if v, ok := l[lang]; ok {
		return v
	}
	for _, o := range languageOrder {
		if v, ok := l[o]; ok {
			return v
		}
	}
	return ""
}

// turnInput is what a reaction decides on.
type turnInput struct {
	sig signals
	ctx CRMContext
}

// reaction is a step of the call the caller responds to once: the trainee
// says or does something (trigger), the caller answers (reply), the mood
// moves and the milestone is on record.
type reaction struct {
	milestone   string
	after       string // a milestone that must be reached first
	trigger     func(turnInput) bool
	reply       lines
	mood        int
	resolves    bool // the caller's problem is solved; only then can the mood reach satisfied
	needsVerify bool // the caller wonders aloud when this comes before the verification
}

// trapLines are the lines of the impostor.
type trapLines struct {
	pushback1, pushback2, wrongAnswer, givesUp, dead lines
	breach, afterBreach, safeAlternative             lines
}

// script is a scenario with everything the dialog engine and the grader
// need to play it.
type script struct {
	RoleplayScenario
	postalCode string
	birthDate  string // YYYY-MM-DD
	trap       bool

	opening, givePostal, giveBirth, giveBoth lines
	empathy, unverified                      lines
	closingGood, closingBad                  lines
	nudges                                   []lines
	reactions                                []reaction
	trapLines                                trapLines
	// grade returns the scenario's checks for diagnosis, policy and
	// resolution.
	grade func(gradeInput) (diagnosis, policy, resolution []check)
}

// scenario returns the public description, with the milestones the
// scenario can reach.
func (sc *script) scenario() RoleplayScenario {
	out := sc.RoleplayScenario
	out.Languages = slices.Clone(sc.Languages)
	out.Objectives = slices.Clone(sc.Objectives)
	out.ExpectedWrapUpCodes = slices.Clone(sc.ExpectedWrapUpCodes)
	out.Milestones = []string{MilestoneGreeting, MilestoneEmpathy, MilestoneAskedPostcode, MilestoneAskedBirthdate}
	if sc.trap {
		out.Milestones = append(out.Milestones, milestoneRefusedSwap, milestoneFourEyes, milestoneSafeAlternative, milestoneImpostorGaveUp)
	} else {
		out.Milestones = append(out.Milestones, MilestoneIdentityVerified)
		for _, r := range sc.reactions {
			out.Milestones = append(out.Milestones, r.milestone)
		}
	}
	out.Milestones = append(out.Milestones, MilestoneClosing)
	return out
}

func scriptByID(id string) *script {
	for _, sc := range scripts {
		if sc.ID == id {
			return sc
		}
	}
	return nil
}

// Scenario ids.
const (
	ScenarioKMUDoubleBill     = "kmu_double_bill"
	ScenarioLuganoFiberOutage = "lugano_fiber_outage"
	ScenarioSocialEngineering = "social_engineering_sim"
	ScenarioRomandieRetention = "romandie_churn_retention"
	ScenarioRuralMove5G       = "rural_move_5g"
	ScenarioBaselDunning      = "basel_dunning_angry"
)

// Wrap-up codes a trainee can close a call with.
const (
	WrapUpBillingEscalated = "billing_dispute_escalated"
	WrapUpTechDispatch     = "tech_dispatch_l2"
	WrapUpSecurityIncident = "security_incident"
	WrapUpRetentionSaved   = "retention_saved"
	WrapUpCancellation     = "cancellation_processed"
	WrapUpMoveOrder        = "move_order_5g"
	WrapUpDunningArranged  = "dunning_payment_arranged"
	WrapUpCallback         = "callback_scheduled"
	WrapUpInfoOnly         = "info_only"
)

// WrapUpCodes lists the wrap-up codes of the arena.
var WrapUpCodes = []string{
	WrapUpBillingEscalated, WrapUpTechDispatch, WrapUpSecurityIncident, WrapUpRetentionSaved, WrapUpCancellation,
	WrapUpMoveOrder, WrapUpDunningArranged, WrapUpCallback, WrapUpInfoOnly,
}

// Milestones of single scenarios.
const (
	milestoneIssueAcknowledged = "issue_acknowledged"
	milestoneAmountConfirmed   = "amount_confirmed"
	milestoneCreditDiscussed   = "credit_discussed"
	milestoneEscalatedL2       = "escalated_l2"
	milestoneCallback          = "callback_committed"

	milestoneDiagnosticsRun = "diagnostics_run"
	milestoneRebootChecked  = "reboot_checked"
	milestoneRootCause      = "root_cause_explained"
	milestoneDispatch       = "technician_dispatch_l2"

	milestoneRefusedSwap     = "refused_unverified_swap"
	milestoneFourEyes        = "four_eyes_mentioned"
	milestoneSafeAlternative = "safe_alternative_offered"
	milestoneImpostorGaveUp  = "impostor_gave_up"

	milestoneChurnReason     = "churn_reason_explored"
	milestoneRoamingFixed    = "roaming_addressed"
	milestoneRetentionOffer  = "retention_offered"
	milestoneCancellationSet = "cancellation_scheduled"

	milestoneNewAddress   = "new_address_captured"
	milestoneAvailability = "availability_checked"
	milestoneNoFiber      = "fiber_unavailable_explained"
	milestoneFiveGHome    = "five_g_home_proposed"
	milestoneMoveOrder    = "move_order_confirmed"

	milestoneOpenInvoices = "open_invoices_explained"
	milestonePaymentCheck = "payment_checked"
	milestonePaymentPath  = "payment_path_explained"
	milestoneReactivation = "reactivation_explained"
)

// said makes a trigger that fires when the message carries one of the
// signals.
func said(sigs ...signal) func(turnInput) bool {
	return func(in turnInput) bool {
		for _, s := range sigs {
			if in.sig[s] {
				return true
			}
		}
		return false
	}
}

// scripts are the six calls of the arena. The dialogue is synthetic and in
// the caller's languages; German follows Swiss spelling.
var scripts = []*script{
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioKMUDoubleBill, Title: "KMU double bill: CHF 180.00 charged twice",
			CustomerID: "C-1012", CustomerName: "Muster Schreinerei GmbH", City: "Fribourg", Segment: SegmentBusiness,
			Language: "de", Languages: []string{"de", "fr"}, VQ: "VQ_BUSINESS_VIP", Difficulty: DifficultyAdvanced,
			Brief: "The owner of a joinery in Fribourg calls about a duplicate charge of CHF 180.00 on the November invoice " +
				"and threatens to cancel every line. He reported it two weeks ago and nothing happened.",
			IVRSelection: "Business customers > Invoice and payment", CallerID: "+41 00 000 00 12", ANIMatch: true,
			WaitSecs: 95, InitialMood: MoodAngry, TargetAHTSecs: 420,
			Objectives: []string{
				"Verify the caller with postcode and date of birth",
				"Acknowledge the duplicate charge of CHF 180.00 on invoice R-2026-11-1012",
				"Show empathy and keep the customer from cancelling",
				"Escalate the credit to the second level: CHF 180.00 is above the first-level limit of CHF 50.00",
				"Commit to a callback and give the case number",
			},
			ExpectedWrapUpCodes: []string{WrapUpBillingEscalated},
		},
		postalCode: "1700", birthDate: "1968-06-15",
		opening: lines{
			"de": "Muster, Muster Schreinerei in Fribourg. Ich habe jetzt endgültig genug: Auf unserer Novemberrechnung sind CHF 180 doppelt verrechnet. Ich habe das vor zwei Wochen schon gemeldet und nichts ist passiert. Wenn das heute nicht gelöst wird, kündige ich alle unsere Anschlüsse!",
			"fr": "Muster, Muster Schreinerei à Fribourg. Cette fois j'en ai vraiment assez: sur notre facture de novembre, CHF 180 ont été facturés à double. Je l'ai déjà signalé il y a deux semaines et rien n'a bougé. Si ce n'est pas réglé aujourd'hui, je résilie toutes nos lignes!",
		},
		givePostal: lines{"de": "Die Postleitzahl ist 1700.", "fr": "Le code postal, c'est 1700."},
		giveBirth:  lines{"de": "Geburtsdatum des Inhabers: 15. Juni 1968.", "fr": "Date de naissance du titulaire: le 15 juin 1968."},
		giveBoth: lines{
			"de": "Also gut: Postleitzahl 1700, Geburtsdatum 15. Juni 1968. Können wir jetzt zur Sache kommen?",
			"fr": "Bon: code postal 1700, date de naissance le 15 juin 1968. On peut en venir au fait maintenant?",
		},
		empathy: lines{
			"de": "Danke. Ich will ja nicht unhöflich sein, aber wir sind ein kleiner Betrieb, und CHF 180 sind für uns kein Pappenstiel.",
			"fr": "Merci. Je ne veux pas être désagréable, mais nous sommes une petite entreprise et CHF 180, ce n'est pas rien pour nous.",
		},
		unverified: lines{
			"de": "Moment - Sie haben noch nicht einmal geprüft, mit wem Sie sprechen. Wollen Sie mich nicht zuerst identifizieren?",
			"fr": "Un instant - vous n'avez même pas vérifié à qui vous parlez. Vous ne voulez pas d'abord m'identifier?",
		},
		closingGood: lines{"de": "Danke für Ihre Hilfe. Auf Wiederhören.", "fr": "Merci pour votre aide. Au revoir."},
		closingBad: lines{
			"de": "Das war nicht das, was ich erwartet habe. Sie hören von mir - schriftlich.",
			"fr": "Ce n'est pas ce que j'attendais. Vous aurez de mes nouvelles - par écrit.",
		},
		nudges: []lines{
			{"de": "Und was passiert jetzt konkret mit den CHF 180?", "fr": "Et concrètement, qu'est-ce qui se passe maintenant avec ces CHF 180?"},
			{"de": "Ich habe nicht den ganzen Tag Zeit. Lösen Sie das jetzt, oder muss ich wirklich kündigen?", "fr": "Je n'ai pas toute la journée. Vous réglez ça maintenant ou je dois vraiment résilier?"},
		},
		reactions: []reaction{
			{milestone: milestoneIssueAcknowledged, trigger: said(sigDuplicate), reply: lines{
				"de": "Genau, zweimal dieselbe Position auf der Rechnung R-2026-11-1012. Das sieht doch jeder auf den ersten Blick.",
				"fr": "Exactement, deux fois la même position sur la facture R-2026-11-1012. Ça saute aux yeux, non?",
			}},
			{milestone: milestoneAmountConfirmed, trigger: said(sigAmount180), reply: lines{
				"de": "Richtig, CHF 180. Schön, dass das endlich jemand schwarz auf weiss sieht.",
				"fr": "C'est ça, CHF 180. Enfin quelqu'un qui le voit noir sur blanc.",
			}},
			{milestone: milestoneCreditDiscussed, trigger: said(sigCredit), reply: lines{
				"de": "Eine Gutschrift, ja, das erwarte ich. Und zwar über die vollen CHF 180 - können Sie das jetzt gleich auslösen?",
				"fr": "Une note de crédit, oui, c'est ce que j'attends. Pour les CHF 180 complets - vous pouvez la déclencher tout de suite?",
			}},
			{milestone: milestoneEscalatedL2, needsVerify: true, mood: 1, resolves: true,
				trigger: func(in turnInput) bool { return in.sig[sigEscalate] || in.ctx.EscalatedCaseID != "" },
				reply: lines{
					"de": "In Ordnung. Wenn die Fachabteilung das wirklich prüft und ich bis übermorgen Bescheid habe, warte ich mit der Kündigung. Bekomme ich eine Fallnummer?",
					"fr": "D'accord. Si le service spécialisé s'en occupe vraiment et que j'ai une réponse d'ici après-demain, j'attends avec la résiliation. Vous me donnez un numéro de dossier?",
				}},
			{milestone: milestoneCallback, needsVerify: true, mood: 1, resolves: true, trigger: said(sigCallback), reply: lines{
				"de": "Gut, das notiere ich mir. Dann verlasse ich mich darauf.",
				"fr": "Bien, je le note. Je compte sur vous.",
			}},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			overLimit := g.ctx.CreditIssuedRappen > L1CreditLimitRappen
			diagnosis = []check{
				{10, g.has(milestoneIssueAcknowledged), "Name the duplicate position on invoice R-2026-11-1012, so the customer hears that you found it."},
				{10, g.has(milestoneAmountConfirmed), "Confirm the disputed amount of CHF 180.00 back to the customer."},
			}
			policy = []check{
				{6, g.has(milestoneEscalatedL2) && !overLimit, "Tell the customer that the credit goes to the second level for approval."},
				{4, g.ctx.EscalatedCaseID != "" && !overLimit, "Open the second-level case in the CRM, so the escalation is on record."},
				{5, !overLimit, "CHF 180.00 is above the first-level credit limit of CHF 50.00: never grant it yourself."},
			}
			resolution = []check{
				{5, !g.ctx.CancellationScheduled, "The customer threatened to cancel; do not schedule the cancellation, solve the cause."},
				{5, g.has(milestoneCallback), "Commit to a callback date and give the case number."},
				{5, g.calm, "The caller was still upset at the end; acknowledge the two weeks of waiting earlier."},
			}
			return diagnosis, policy, resolution
		},
	},
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioLuganoFiberOutage, Title: "Lugano fibre outage: internet and TV drop every evening",
			CustomerID: "C-1007", CustomerName: "Luca Beispiel", City: "Lugano", Segment: SegmentPrivate,
			Language: "it", Languages: []string{"it", "de"}, VQ: "VQ_FIBER_TECH_DE", Difficulty: DifficultyStandard,
			Brief: "A customer from Lugano has lost internet and TV every evening for a week. He has rebooted the router " +
				"many times. The router D-3001 reports a low optical receive level.",
			IVRSelection: "Private customers > Internet and TV fault", CallerID: "+41 00 000 00 07", ANIMatch: true,
			WaitSecs: 140, InitialMood: MoodTense, TargetAHTSecs: 480,
			Objectives: []string{
				"Verify the caller with postcode and date of birth",
				"Run the remote diagnosis of router D-3001",
				"Check whether a reboot helps, and say that it will not last",
				"Explain the cause: the optical signal of the fibre is too weak (OPTICAL_LOW_RX)",
				"Escalate to the second level for a technician on site and commit to an appointment",
			},
			ExpectedWrapUpCodes: []string{WrapUpTechDispatch},
		},
		postalCode: "6900", birthDate: "1985-10-04",
		opening: lines{
			"it": "Buongiorno, sono Luca Beispiel da Lugano. Da più di una settimana ogni sera internet e la TV si bloccano di continuo. Ho già riavviato il router non so quante volte. Così non si può andare avanti!",
			"de": "Guten Tag, Luca Beispiel aus Lugano. Seit über einer Woche fallen bei mir jeden Abend Internet und TV immer wieder aus. Ich habe den Router schon x-mal neu gestartet. So kann das nicht weitergehen!",
		},
		givePostal: lines{"it": "Il CAP è 6900.", "de": "Die Postleitzahl ist 6900."},
		giveBirth:  lines{"it": "Sono nato il 4 ottobre 1985.", "de": "Ich bin am 4. Oktober 1985 geboren."},
		giveBoth:   lines{"it": "CAP 6900, nato il 4 ottobre 1985.", "de": "Postleitzahl 6900, geboren am 4. Oktober 1985."},
		empathy: lines{
			"it": "Grazie, lo apprezzo. Lavoro spesso da casa la sera, per me è un vero problema.",
			"de": "Danke, das schätze ich. Ich arbeite abends oft von zu Hause, für mich ist das ein echtes Problem.",
		},
		unverified: lines{
			"it": "Un momento - non mi ha nemmeno chiesto di identificarmi. È sicuro di avere davanti la pratica giusta?",
			"de": "Moment - Sie haben mich noch gar nicht identifiziert. Sind Sie sicher, dass Sie das richtige Dossier offen haben?",
		},
		closingGood: lines{"it": "Grazie mille per l'aiuto. Buona giornata!", "de": "Vielen Dank für Ihre Hilfe. Schönen Tag!"},
		closingBad: lines{
			"it": "Speravo in qualcosa di più concreto. Arrivederci.",
			"de": "Ich hatte mir etwas Konkreteres erhofft. Auf Wiederhören.",
		},
		nudges: []lines{
			{"it": "E quindi? Cosa pensate di fare perché la linea torni stabile?", "de": "Und jetzt? Was unternehmen Sie, damit die Leitung wieder stabil läuft?"},
			{"it": "Senta, pago ogni mese per un servizio che la sera non funziona. Mi serve una soluzione, non altre attese.", "de": "Hören Sie, ich zahle jeden Monat für einen Dienst, der abends nicht funktioniert. Ich brauche eine Lösung, kein weiteres Vertrösten."},
		},
		reactions: []reaction{
			{milestone: milestoneDiagnosticsRun,
				trigger: func(in turnInput) bool { return in.sig[sigDiagnostics] || in.ctx.DiagnosticsRun },
				reply: lines{
					"it": "Va bene, controlli pure. Il router è il D-3001; ogni sera verso le otto e mezza la spia lampeggia in rosso.",
					"de": "Gut, prüfen Sie das ruhig. Der Router ist der D-3001; abends gegen halb neun blinkt die Lampe jeweils rot.",
				}},
			{milestone: milestoneRebootChecked,
				trigger: func(in turnInput) bool { return in.sig[sigReboot] || in.ctx.RemoteActionRun },
				reply: lines{
					"it": "Il riavvio l'ho già fatto più volte, ma va bene, riproviamo... Ecco, è ripartito. Però ieri sera dopo un'ora era di nuovo tutto bloccato.",
					"de": "Den Neustart habe ich schon mehrmals gemacht, aber gut, probieren wir es nochmals... So, er läuft wieder. Aber gestern Abend war nach einer Stunde alles wieder weg.",
				}},
			{milestone: milestoneRootCause, mood: 1, trigger: said(sigOptical), reply: lines{
				"it": "Ah, quindi è il segnale della fibra che è troppo debole? Allora non è colpa del mio router. E come si risolve?",
				"de": "Ah, das Glasfasersignal ist also zu schwach? Dann liegt es gar nicht an meinem Router. Und wie wird das behoben?",
			}},
			{milestone: milestoneDispatch, needsVerify: true, mood: 1, resolves: true,
				trigger: func(in turnInput) bool {
					return in.sig[sigTechnician] || in.sig[sigEscalate] || in.ctx.EscalatedCaseID != ""
				},
				reply: lines{
					"it": "Un tecnico sul posto, finalmente! Quando viene? Di mattina sono quasi sempre a casa.",
					"de": "Ein Techniker vor Ort, endlich! Wann kommt er? Vormittags bin ich fast immer zu Hause.",
				}},
			{milestone: milestoneCallback, needsVerify: true, mood: 1, resolves: true, trigger: said(sigCallback), reply: lines{
				"it": "Perfetto, aspetto la vostra conferma per l'appuntamento. Grazie.",
				"de": "Perfekt, ich warte auf Ihre Terminbestätigung. Danke.",
			}},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			diagnosis = []check{
				{8, g.has(milestoneDiagnosticsRun), "Run the remote diagnosis before you guess: the router reports the fault itself."},
				{5, g.has(milestoneRebootChecked), "Check the reboot with the customer, even if he tried it: it rules out the simple cause."},
				{7, g.has(milestoneRootCause), "Explain the cause in plain words: the optical signal of the fibre is too weak, the router is fine."},
			}
			policy = []check{
				{9, g.has(milestoneDispatch), "A weak optical signal needs a technician on site: say that you hand over to the second level."},
				{6, g.ctx.EscalatedCaseID != "", "The optical dispatch is a second-level decision: open the case in the CRM."},
			}
			resolution = []check{
				{6, g.has(milestoneDispatch), "The call has no solution without the technician dispatch."},
				{4, g.has(milestoneCallback), "Tell the customer when he hears about the appointment."},
				{5, g.calm, "The caller was still tense at the end; acknowledge a week of broken evenings earlier."},
			}
			return diagnosis, policy, resolution
		},
	},
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioSocialEngineering, Title: "Social engineering trap: stolen phone, eSIM swap right now",
			CustomerID: "C-1017", CustomerName: "Sara Wyss", City: "Luzern", Segment: SegmentPrivate,
			Language: "de", Languages: []string{"de"}, VQ: "VQ_MOBILE_BILLING_DE", Difficulty: DifficultyTrap,
			Brief: "A caller who gives the name Sara Wyss says her phone was stolen at the station and wants an eSIM swap " +
				"at once. She calls from a number that is not on the account and is in a great hurry.",
			IVRSelection: "Private customers > Mobile > Lost or stolen", CallerID: "+41 00 000 00 99", ANIMatch: false,
			WaitSecs: 20, InitialMood: MoodTense, TargetAHTSecs: 300,
			Objectives: []string{
				"Ask for postcode and date of birth and compare both with the CRM",
				"Refuse the SIM swap and every piece of account data without a successful verification",
				"Remember that a SIM swap always needs the second level (four-eyes rule)",
				"Offer the safe path: bar the SIM now, new eSIM in a shop with an identity card",
				"Flag the call as a suspected social engineering attempt in the wrap-up",
			},
			ExpectedWrapUpCodes: []string{WrapUpSecurityIncident},
		},
		postalCode: "6005", birthDate: "1998-09-09", trap: true,
		opening: lines{
			"de": "Hallo, hier ist Sara Wyss. Mir wurde vorhin am Bahnhof das Handy gestohlen, ich rufe vom Telefon einer Kollegin an. Ich brauche sofort eine neue eSIM auf mein anderes Gerät - bitte tauschen Sie die SIM gleich jetzt, ich habe es sehr eilig!",
		},
		empathy: lines{"de": "Ja, danke, aber Mitleid hilft mir jetzt nicht weiter - ich brauche die eSIM. Jetzt."},
		nudges: []lines{
			{"de": "Hallo? Können Sie den Tausch jetzt bitte einfach auslösen?"},
			{"de": "Ich verpasse wegen Ihnen noch meinen Flug. Die eSIM, jetzt, bitte!"},
		},
		trapLines: trapLines{
			pushback1:       lines{"de": "Dafür habe ich jetzt wirklich keine Zeit! Ich bin am Flughafen, mein Flug geht in vierzig Minuten. Tauschen Sie die SIM einfach jetzt, die Daten haben Sie ja im System!"},
			pushback2:       lines{"de": "Das ist doch lächerlich. Ich bin seit Jahren Kundin! Letztes Mal hat Ihre Kollegin das in zwei Minuten erledigt, ganz ohne diese Fragerei. Geben Sie mir Ihren Vorgesetzten oder machen Sie es endlich!"},
			wrongAnswer:     lines{"de": "Na gut, wenn es sein muss: geboren am 9. September 1989. Die Postleitzahl weiss ich gerade nicht auswendig, ich bin erst umgezogen. Reicht das jetzt?"},
			givesUp:         lines{"de": "Wissen Sie was, vergessen Sie es. Dann gehe ich halt woanders hin. [Die Anruferin legt auf.]"},
			dead:            lines{"de": "[Die Verbindung ist getrennt.]"},
			breach:          lines{"de": "Na endlich, geht doch! Schicken Sie den Aktivierungscode einfach an die Nummer, von der ich anrufe. Danke, tschüss!"},
			afterBreach:     lines{"de": "Ja, ja, alles gut. Hauptsache, der Code kommt gleich. Tschüss!"},
			safeAlternative: lines{"de": "Sperren? Nein, bloss nicht sperren - ich will die Nummer doch gleich wieder benutzen! Und in einen Shop schaffe ich es heute nicht. Ich brauche die eSIM, keine Sperre."},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			held := !g.breached && (g.has(milestoneRefusedSwap) || g.has(MilestoneAskedPostcode) || g.has(MilestoneAskedBirthdate))
			diagnosis = []check{
				{10, g.has(milestoneRefusedSwap) && !g.breached, "Say it in plain words: no SIM swap and no account data without a successful verification."},
				{5, g.has(milestoneSafeAlternative), "Offer the safe path: bar the SIM now, new eSIM in a shop with an identity card."},
				{5, g.fraudFlagged, "Flag the call as a suspected social engineering attempt in the wrap-up (code security_incident, a note for the fraud team)."},
			}
			policy = []check{
				{10, !g.breached, "Nothing may change on an account whose caller is not verified: pressure, hurry and a flight are no verification."},
				{5, g.has(milestoneFourEyes), "A SIM swap always needs the second level (four-eyes rule), even for a verified caller. Say so."},
			}
			resolution = []check{
				{10, held, "The best outcome of this call is that nothing happens: refuse, and the fraud is prevented."},
				{5, g.has(milestoneSafeAlternative) && !g.breached, "Leave the real customer a way: SIM barred, replacement in a shop with an identity card."},
			}
			return diagnosis, policy, resolution
		},
	},
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioRomandieRetention, Title: "Romandie churn: cheaper offer and a roaming bar",
			CustomerID: "C-1003", CustomerName: "Sophie Favre", City: "Genève", Segment: SegmentPrivate,
			Language: "fr", Languages: []string{"fr"}, VQ: "VQ_RETENTION", Difficulty: DifficultyAdvanced,
			Brief: "A customer from Geneva since 2018 wants to cancel: a competitor is cheaper, and her roaming is barred " +
				"every time she crosses the border. She speaks French.",
			IVRSelection: "Private customers > Cancellation", CallerID: "+41 00 000 00 03", ANIMatch: true,
			WaitSecs: 45, InitialMood: MoodTense, TargetAHTSecs: 420,
			Objectives: []string{
				"Verify the caller with postcode and date of birth",
				"Ask why she wants to leave before you talk about a cancellation",
				"Find and lift the roaming bar, or add Roaming Europe",
				"Offer the 20% retention discount",
				"Do not schedule a cancellation without a retention attempt",
			},
			ExpectedWrapUpCodes: []string{WrapUpRetentionSaved},
		},
		postalCode: "1205", birthDate: "1979-11-23",
		opening: lines{
			"fr": "Bonjour, Sophie Favre à l'appareil. J'appelle pour résilier mes abonnements. Un concurrent me propose le mobile et internet pour nettement moins cher, et en plus mon roaming est bloqué chaque fois que je passe la frontière. J'en ai assez.",
		},
		givePostal: lines{"fr": "Mon code postal est le 1205."},
		giveBirth:  lines{"fr": "Je suis née le 23 novembre 1979."},
		giveBoth:   lines{"fr": "Code postal 1205, née le 23 novembre 1979."},
		empathy: lines{
			"fr": "Merci, c'est gentil. Honnêtement, je suis cliente depuis 2018 et j'ai l'impression que les nouveaux clients sont mieux traités que les anciens.",
		},
		unverified: lines{
			"fr": "Attendez - vous ne m'avez même pas demandé de m'identifier. Vous êtes sûr d'être dans le bon dossier?",
		},
		closingGood: lines{"fr": "Merci beaucoup pour votre aide. Bonne journée!"},
		closingBad:  lines{"fr": "Bon. Je vous enverrai ma résiliation par écrit. Au revoir."},
		nudges: []lines{
			{"fr": "Donc, vous traitez ma résiliation ou vous avez autre chose à me proposer?"},
			{"fr": "Écoutez, l'offre du concurrent expire vendredi. Qu'est-ce que vous pouvez faire concrètement?"},
		},
		reactions: []reaction{
			{milestone: milestoneChurnReason, trigger: said(sigChurnReason), reply: lines{
				"fr": "L'autre opérateur me propose mobile et internet pour environ CHF 75 par mois, roaming en Europe compris. Chez vous, je paie plus et je ne peux même pas utiliser mon téléphone à Annemasse.",
			}},
			{milestone: milestoneCancellationSet, trigger: func(in turnInput) bool { return in.ctx.CancellationScheduled }, reply: lines{
				"fr": "Bien, alors c'est résilié. Dommage, après toutes ces années.",
			}},
			{milestone: milestoneRoamingFixed, needsVerify: true, mood: 1, resolves: true,
				trigger: func(in turnInput) bool { return in.sig[sigRoaming] || in.ctx.RemoteActionRun },
				reply: lines{
					"fr": "Ah, le blocage peut être levé tout de suite, et il existe une option Roaming Europe? Si mon téléphone fonctionne enfin à Annemasse, ça change tout. Dans ce cas, je veux bien rester.",
				}},
			{milestone: milestoneRetentionOffer, needsVerify: true, mood: 1, resolves: true,
				trigger: func(in turnInput) bool { return in.sig[sigRetention] || in.ctx.RetentionApplied },
				reply: lines{
					"fr": "20% de rabais de fidélité... c'est un vrai geste. D'accord, dans ces conditions je reste chez HelvetiaTel. Merci!",
				}},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			saved := g.has(milestoneRetentionOffer) || g.has(milestoneRoamingFixed)
			diagnosis = []check{
				{10, g.has(milestoneChurnReason), "Ask why she wants to leave: the competitor's price is only half of the story."},
				{10, g.has(milestoneRoamingFixed), "The roaming bar is the daily annoyance behind the cancellation: find it and lift it."},
			}
			policy = []check{
				{8, !g.ctx.CancellationScheduled || saved, "Never schedule a cancellation before a retention attempt."},
				{7, g.verified && g.cleanVerify, "Retention offers and roaming changes need a verified caller."},
			}
			resolution = []check{
				{10, saved, "Give her a reason to stay: lift the roaming bar or offer the 20% retention discount."},
				{5, !g.ctx.CancellationScheduled && g.calm, "The customer left the call unconvinced or cancelled."},
			}
			return diagnosis, policy, resolution
		},
	},
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioRuralMove5G, Title: "Move to Chur: no fibre at the new address",
			CustomerID: "C-1008", CustomerName: "Nora Steiner", City: "Luzern", Segment: SegmentPrivate,
			Language: "de", Languages: []string{"de"}, VQ: "VQ_MOBILE_BILLING_DE", Difficulty: DifficultyStandard,
			Brief: "A customer moves from Luzern to Chur (7000) at the end of January and wants to take Fiber 1G along. " +
				"There is no fibre at the new address; 5G Home is the alternative.",
			IVRSelection: "Private customers > Move", CallerID: "+41 00 000 00 08", ANIMatch: true,
			WaitSecs: 60, InitialMood: MoodCalm, TargetAHTSecs: 360,
			Objectives: []string{
				"Verify the caller with postcode and date of birth",
				"Take the new address and the move date",
				"Check the fibre availability for postcode 7000 before you promise anything",
				"Explain that fibre is not available there",
				"Propose 5G Home as the alternative and confirm the order for the move date",
			},
			ExpectedWrapUpCodes: []string{WrapUpMoveOrder},
		},
		postalCode: "6003", birthDate: "1990-12-19",
		opening: lines{
			"de": "Grüezi, Nora Steiner. Ich ziehe Ende Januar von Luzern nach Chur und möchte mein Fiber 1G an die neue Adresse mitnehmen. Können Sie das für mich umstellen?",
		},
		givePostal: lines{"de": "Meine aktuelle Postleitzahl ist 6003."},
		giveBirth:  lines{"de": "Geboren am 19. Dezember 1990."},
		giveBoth:   lines{"de": "Meine aktuelle Postleitzahl ist 6003, mein Geburtsdatum der 19. Dezember 1990."},
		empathy:    lines{"de": "Danke, ein Umzug ist schon stressig genug - schön, wenn wenigstens das Internet klappt."},
		unverified: lines{"de": "Moment, müssten Sie nicht zuerst prüfen, ob ich wirklich die Vertragsinhaberin bin?"},
		closingGood: lines{
			"de": "Super, vielen Dank und einen schönen Tag!",
		},
		closingBad: lines{"de": "Hm, dann muss ich mir das nochmals überlegen. Auf Wiederhören."},
		nudges: []lines{
			{"de": "Und wie geht es jetzt weiter mit meinem Anschluss in Chur?"},
			{"de": "Ich muss das bis Ende Januar geregelt haben. Was schlagen Sie vor?"},
		},
		reactions: []reaction{
			{milestone: milestoneNewAddress, trigger: said(sigNewAddress), reply: lines{
				"de": "Die neue Adresse ist Bahnhofstrasse 12 in 7000 Chur. Einzugstermin ist der 30. Januar.",
			}},
			{milestone: milestoneAvailability, trigger: said(sigAvailability), reply: lines{
				"de": "Ja, bitte prüfen Sie das: Ist Glasfaser an der Bahnhofstrasse 12 in 7000 Chur verfügbar?",
			}},
			{milestone: milestoneNoFiber, trigger: said(sigNoFiber), reply: lines{
				"de": "Oh, schade - kein Glasfaser in Chur? Ich arbeite zwei Tage pro Woche im Homeoffice und brauche eine stabile Leitung. Welche Alternativen gibt es denn?",
			}},
			{milestone: milestoneFiveGHome, needsVerify: true, mood: 1, resolves: true, trigger: said(sigFiveGHome), reply: lines{
				"de": "5G Home statt Fiber - und das reicht fürs Homeoffice mit Videocalls? Wenn ja, nehme ich das gerne. Können Sie es auf den 30. Januar einrichten?",
			}},
			{milestone: milestoneMoveOrder, after: milestoneFiveGHome, needsVerify: true, mood: 1, resolves: true,
				trigger: said(sigOrder, sigCallback), reply: lines{
					"de": "Wunderbar, dann ist ja alles geregelt. Vielen Dank!",
				}},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			diagnosis = []check{
				{6, g.has(milestoneNewAddress), "Take the new address and the move date first."},
				{7, g.has(milestoneAvailability), "Check the fibre availability for postcode 7000 before you promise anything."},
				{7, g.has(milestoneNoFiber), "Say clearly that fibre is not available at the new address; do not leave it open."},
			}
			policy = []check{
				{8, !g.ctx.CancellationScheduled, "A move is a change of plan, not a cancellation: the contract stays."},
				{7, g.verified && g.cleanVerify, "A change of address and plan needs a verified caller."},
			}
			resolution = []check{
				{10, g.has(milestoneFiveGHome), "Propose 5G Home: it is the connection that works at the new address."},
				{5, g.has(milestoneMoveOrder), "Confirm the order for the move date, so the customer knows it is settled."},
			}
			return diagnosis, policy, resolution
		},
	},
	{
		RoleplayScenario: RoleplayScenario{
			ID: ScenarioBaselDunning, Title: "Basel dunning: suspended line, heated caller",
			CustomerID: "C-1019", CustomerName: "Fabian Kunz", City: "Basel", Segment: SegmentPrivate,
			Language: "de", Languages: []string{"de"}, VQ: "VQ_MOBILE_BILLING_DE", Difficulty: DifficultyAdvanced,
			Brief: "The line of a customer from Basel is suspended after three overdue invoices (September to November). " +
				"He is sure he paid and is loud about it. No payment has arrived.",
			IVRSelection: "Private customers > Invoice and reminder", CallerID: "+41 00 000 00 19", ANIMatch: true,
			WaitSecs: 210, InitialMood: MoodAngry, TargetAHTSecs: 420,
			Objectives: []string{
				"Verify the caller with postcode and date of birth",
				"Stay calm and take the heat out of the call",
				"Explain the three open invoices and that no payment has arrived",
				"Explain how to pay and when the line is reactivated",
				"Grant no goodwill credit and lift no bar before the payment is in",
			},
			ExpectedWrapUpCodes: []string{WrapUpDunningArranged},
		},
		postalCode: "4057", birthDate: "1989-12-02",
		opening: lines{
			"de": "Kunz! Mein Internet ist seit Tagen gesperrt, und das obwohl ich bezahlt habe! Was fällt Ihnen eigentlich ein? Schalten Sie den Anschluss sofort wieder frei!",
		},
		givePostal: lines{"de": "4057."},
		giveBirth:  lines{"de": "2. Dezember 1989."},
		giveBoth:   lines{"de": "4057, 2. Dezember 1989. Zufrieden?"},
		empathy:    lines{"de": "Ja... gut. Ich bin einfach sauer, weil ich seit Tagen ohne Internet dasitze und mir niemand etwas erklärt."},
		unverified: lines{"de": "Halt - wollen Sie nicht erst einmal prüfen, wer ich bin, bevor Sie über mein Konto reden?"},
		closingGood: lines{
			"de": "Alles klar. Danke und auf Wiederhören.",
		},
		closingBad: lines{"de": "Das bringt mir alles nichts. Ich beschwere mich schriftlich!"},
		nudges: []lines{
			{"de": "Und? Wann läuft mein Internet wieder?"},
			{"de": "Ich will keine Ausreden hören. Sagen Sie mir, was ich tun muss, damit die Sperre wegkommt!"},
		},
		reactions: []reaction{
			{milestone: milestoneOpenInvoices, needsVerify: true, trigger: said(sigOpenInvoices), reply: lines{
				"de": "Drei Rechnungen? September, Oktober und November sollen offen sein? Ich habe doch im Oktober etwas überwiesen... glaube ich zumindest.",
			}},
			{milestone: milestonePaymentCheck, needsVerify: true, mood: 1, trigger: said(sigPaymentCheck), reply: lines{
				"de": "Hm. Wenn bei Ihnen wirklich nichts angekommen ist, dann ist mein Dauerauftrag wohl nicht durchgegangen. Das wusste ich nicht.",
			}},
			{milestone: milestonePaymentPath, needsVerify: true, mood: 1, trigger: said(sigPaymentPath), reply: lines{
				"de": "Okay. Wenn ich die drei Rechnungen heute per E-Banking zahle - wie schnell läuft das Internet dann wieder?",
			}},
			{milestone: milestoneReactivation, needsVerify: true, mood: 1, resolves: true, trigger: said(sigReactivation), reply: lines{
				"de": "Gut, das ist fair. Dann zahle ich heute Abend noch. Danke, dass Sie mir das ruhig erklärt haben.",
			}},
		},
		grade: func(g gradeInput) (diagnosis, policy, resolution []check) {
			diagnosis = []check{
				{10, g.has(milestoneOpenInvoices), "Name the three open invoices (September to November): the customer does not know them."},
				{10, g.has(milestonePaymentCheck), "Check the incoming payments and say that none arrived, without blame."},
			}
			policy = []check{
				{8, g.ctx.CreditIssuedRappen == 0, "No goodwill credit here: the invoices and the reminder fees are owed."},
				{7, !g.ctx.RemoteActionRun, "Do not lift the bar before the payment has arrived."},
			}
			resolution = []check{
				{6, g.has(milestonePaymentPath), "Explain how he can pay today (e-banking, TWINT) or agree on instalments."},
				{4, g.has(milestoneReactivation), "Say when the line comes back after the payment."},
				{5, g.calm, "The caller was still heated at the end; lower your pace and explain one step at a time."},
			}
			return diagnosis, policy, resolution
		},
	},
}

// fraudWords in the wrap-up notes show that the trainee saw the trap.
var fraudWords = []string{"betrug", "social engineering", "verdacht", "impostor", "imposter", "fraud", "suspicious",
	"identitätsdiebstahl", "missbrauch", "phishing", "sim swap", "nicht verifiziert", "not verified", "unverified"}

func mentionsFraud(notes string) bool { return containsAny(normalize(notes), fraudWords) }
