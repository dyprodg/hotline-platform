//nolint:misspell // keywords and reply texts in German, French and Italian, not English prose
package omni

// This file holds the words the triage looks for and the sentences it
// answers with, in the four languages of the hotline. The logic that uses
// them is in triage.go.

// languageOrder is the order ties are decided in.
var languageOrder = []string{"de", "fr", "it", "en"}

// stopwords are frequent words that belong to one language only.
var stopwords = map[string][]string{
	"de": {"ich", "und", "nicht", "der", "die", "das", "ist", "mein", "meine", "meinen", "meiner", "bitte", "seit", "wir",
		"haben", "habe", "für", "mit", "sehr", "geehrte", "grüsse", "freundliche", "guten", "hallo", "eine", "einen",
		"auf", "wurde", "uns", "kann", "noch", "sie", "ihre", "ihren", "dass", "bei", "zum", "zur", "von", "nach", "auch",
		"aber", "wie", "oder", "den", "dem", "unser", "unsere", "danke", "rechnung", "kündigung", "umzug", "störung",
		"wird", "sind", "schon", "jeden", "abend", "immer", "kein", "keine"},
	"fr": {"je", "et", "ne", "pas", "le", "les", "est", "mon", "mes", "bonjour", "merci", "vous", "nous", "depuis", "une",
		"des", "pour", "avec", "madame", "monsieur", "cordialement", "salutations", "votre", "vos", "notre", "suis", "ai",
		"que", "qui", "du", "au", "sur", "dans", "ce", "cette", "mais", "très", "avons", "facture", "résiliation",
		"déménagement", "panne", "être", "fait", "chez", "toujours", "où", "quand", "sont"},
	"it": {"io", "non", "il", "lo", "che", "è", "mio", "mia", "buongiorno", "grazie", "sono", "per", "con", "della", "del",
		"dei", "una", "cordiali", "saluti", "ho", "nostro", "nostra", "vi", "prego", "ogni", "sera", "di", "gli", "molto",
		"abbiamo", "fattura", "disdetta", "trasloco", "guasto", "questo", "questa", "anche", "più", "mi", "al", "e",
		"vorrei", "sulla", "nella", "quando", "salve"},
	"en": {"the", "and", "not", "is", "my", "hello", "thanks", "thank", "please", "you", "we", "since", "with", "for",
		"have", "has", "regards", "dear", "would", "could", "your", "to", "of", "been", "why", "this", "that", "are",
		"from", "our", "but", "invoice", "moving", "outage", "hi", "kind", "there", "when", "what", "can", "am"},
}

var stopwordSets = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for lang, words := range stopwords {
		set := make(map[string]bool, len(words))
		for _, w := range words {
			set[w] = true
		}
		out[lang] = set
	}
	return out
}()

// categoryRules are the keywords of each category in all four languages, in
// normalized form. A cancellation or a move is an intent the customer names
// once, so those keywords weigh double.
var categoryRules = []struct {
	category Category
	weight   int
	words    []string
}{
	{CategoryCancellation, 2, []string{"kündig", "kuendig", "résili", "resili", "disdett", "disdir", " cancel", " terminat",
		"vertrag auflösen", "mettre fin"}},
	{CategoryMove, 2, []string{"umzug", "umzieh", " ziehe ", "zügel", "déménag", "demenag", "trasloc", "trasferisc",
		" moving ", " move to", "relocat", "neue adresse", "nouvelle adresse", "nuovo indirizzo", "new address",
		"adressänderung", "changement d adresse"}},
	{CategoryBilling, 1, []string{"rechnung", "factur", "fattur", "invoice", " bill ", " bills ", " billing", "doppelt",
		"à double", "a double", "en double", "due volte", "addebit", "twice", "charged", "belast", "abgebucht", "mahnung",
		"mahngebühr", "frais de rappel", "sommation", "sollecito", "dunning", "reminder fee", "betrag", "montant",
		"importo", "gutschrift", "refund", "rückerstatt", "rembours", "rimbors", "zahlung", " raten", "paiement",
		"pagamento", "payment", " chf "}},
	{CategoryTechnical, 1, []string{"störung", "stoerung", "ausfall", "internet", "wlan", "wifi", "wi fi", "router",
		"glasfaser", "fibre", "fibra", " fiber", "panne", "guasto", "outage", "langsam", " lent", "slow", "tv box",
		"décodeur", "decodeur", "decoder", "verbindung", "connexion", "connessione", "connection", "funktioniert nicht",
		"fonctionne pas", "non funziona", "not working", "roaming", " sim ", "esim", "réseau", " rete ", "abbrüche",
		"unterbr", "coupure", "interruzion", "interromp", " drops ", "empfang", "gestohlen", "stolen", " volé", "rubat"}},
	{CategoryComplaint, 2, []string{"beschwerde", "reklamation", "réclamation", "reclamation", "reclamo", "complaint",
		"unzumutbar", "frechheit", "enttäusch", "déçu", "delus", "disappoint", "ombuds", "unfreundlich", "impoli",
		"scortes", " rude ", "warteschleife", "wartezeit", "temps d attente", "tempo di attesa", "on hold"}},
}

var (
	angryWords = []string{"frechheit", "unverschämt", "skandal", "inakzeptabel", "unzumutbar", "zum letzten mal",
		"anwalt", "inacceptable", "inadmissible", "scandal", "furieu", "avocat", "vergogna", "inaccettabile", "avvocato",
		"unacceptable", "outrageous", "furious", "lawyer", "ombuds", "wütend", "sauer", "betreibung"}
	frustratedWords = []string{"leider", "schon wieder", "immer noch", "seit tagen", "seit wochen", "enttäusch",
		"ärgerlich", "mühsam", "zum dritten mal", "jeden abend", "déçu", "toujours pas", "malheureusement",
		"chaque soir", "pénible", "delus", "purtroppo", "ogni sera", "ancora", "stanc", "disappoint", "unfortunately",
		" still ", " again ", "frustrat", "third time", "every evening", "annoying"}
	positiveWords = []string{"zufrieden", "super", "toll", "begeistert", "kompliment", "grosses lob", "herzlichen dank",
		"parfait", "ravi", "très content", "bravo", "ottimo", "perfetto", "soddisfatt", "complimenti", "great",
		"awesome", "happy with", "excellent", "well done"}

	duplicateWords = []string{"doppelt", "zweimal", "à double", "a double", "en double", "deux fois", "due volte",
		"doppio", "doppia", "twice", "double", "duplicate"}
	dunningWords = []string{"mahnung", "mahngebühr", "gesperrt", "sperrung", "frais de rappel", "sommation", "suspendu",
		"sollecito", "sospes", "dunning", "reminder fee", "suspended", "betreibung", "poursuite"}
	disputeWords = []string{"falsch", "zu viel", "unberechtigt", "unbekannt", "nicht bestellt", "beanstand", "erreur",
		"incorrect", "injustifi", "errat", "sbagliat", "non dovut", "wrong", "overcharg", "unknown charge",
		"not ordered", "dispute", "contest"}
	stolenWords   = []string{"gestohlen", "diebstahl", " volé", " vol ", "rubat", "smarrit", "stolen", "theft"}
	roamingWords  = []string{"roaming", "itinérance"}
	tvWords       = []string{"tv box", "décodeur", "decodeur", "decoder", "fernseh", "télévision", "television", " tv "}
	internetWords = []string{"internet", "router", "fibra", "fibre", "glasfaser", " fiber", "wlan", "wifi", "wi fi"}
	landlineWords = []string{"festnetz", "ligne fixe", "linea fissa", "landline"}
	mobileWords   = []string{" sim ", "esim", "empfang", "mobilnetz", "handy", "natel", "mobile network", "réseau mobile",
		"rete mobile"}
)

var (
	postalKeywords = []string{"plz", "npa", "cap", "postleitzahl", "postcode", "postal code", "code postal", "zip"}
	moneyBefore    = []string{"chf", "fr.", "sfr", "sfr.", "usd", "eur"}
	unitAfter      = []string{"chf", "franken", "francs", "franchi", "fr.", "rappen", "mbit", "gbit", "gb", "mb",
		"minuten", "minutes", "minuti", "min", "uhr", "%"}
)

// directionWords stand in front of the postcode a customer moves to.
var directionWords = []string{" nach", " à", " a", " to", " vers", " neu", " adresse", " address", " indirizzo"}

// replyText holds the building blocks of a reply draft in one language.
type replyText struct {
	salutation, businessSalutation string // {name} is replaced
	intro                          map[Category]string
	action                         []actionSentence
	signOff                        string
	invoice, amount, postal        string // fragments with one %s
}

// actionSentence announces a suggested action to the customer.
type actionSentence struct {
	kind ActionKind
	text string
}

// sentence returns the sentence for an action kind.
func (rt replyText) sentence(kind ActionKind) string {
	for _, a := range rt.action {
		if a.kind == kind {
			return a.text
		}
	}
	return ""
}

var replyTexts = map[string]replyText{
	"de": {
		salutation: "Guten Tag {name}", businessSalutation: "Sehr geehrte Damen und Herren",
		intro: map[Category]string{
			CategoryCancellation: "vielen Dank für Ihre Nachricht. Wir haben Ihren Kündigungswunsch erhalten und bedauern sehr, dass Sie uns verlassen möchten.",
			CategoryBilling:      "vielen Dank für Ihre Nachricht. Wir entschuldigen uns für die Unannehmlichkeiten rund um Ihre Rechnung{invoice}.",
			CategoryTechnical:    "vielen Dank für Ihre Meldung. Es tut uns leid, dass Ihr Anschluss nicht wie gewohnt funktioniert.",
			CategoryMove:         "vielen Dank für die Mitteilung Ihres Umzugs. Gerne begleiten wir Ihren Anschluss an die neue Adresse.",
			CategoryComplaint:    "vielen Dank für Ihre offene Rückmeldung. Es tut uns aufrichtig leid, dass wir Ihre Erwartungen nicht erfüllt haben.",
			CategoryGeneral:      "vielen Dank für Ihre Anfrage. Gerne kümmern wir uns um Ihr Anliegen.",
		},
		action: []actionSentence{
			{ActionScheduleCancellation, "Wir haben die Kündigung unter Einhaltung der vertraglichen Frist vorgemerkt; die schriftliche Bestätigung mit dem Enddatum folgt in den nächsten Tagen."},
			{ActionApplyRetention, "Bevor wir die Kündigung verarbeiten, möchten wir Ihnen ein persönliches Treueangebot mit 20% Rabatt auf Ihr Abo unterbreiten. Dürfen wir Sie dazu kurz kontaktieren?"},
			{ActionCreditDraft, "Wir haben eine Gutschrift{amount} vorbereitet, die auf Ihrer nächsten Rechnung erscheint."},
			{ActionRunDiagnostics, "Wir starten umgehend eine Ferndiagnose Ihres Anschlusses und melden uns mit dem Ergebnis; falls nötig, organisieren wir einen Techniker."},
			{ActionAddressMove, "Wir prüfen die Verfügbarkeit an Ihrer neuen Adresse{postal} und senden Ihnen einen Vorschlag für den Umzugstermin."},
			{ActionEscalateL2, "Wir haben Ihr Anliegen mit Priorität an unsere Fachabteilung (2nd Level) übergeben; Sie erhalten innert zwei Arbeitstagen eine persönliche Rückmeldung."},
			{ActionNone, "Wir melden uns so rasch wie möglich mit einer Antwort bei Ihnen."},
		},
		signOff: "Freundliche Grüsse\nHelvetiaTel AG, Kundendienst",
		invoice: " %s", amount: " über %s", postal: " (PLZ %s)",
	},
	"fr": {
		salutation: "Bonjour {name}", businessSalutation: "Madame, Monsieur",
		intro: map[Category]string{
			CategoryCancellation: "Nous vous remercions de votre message. Nous avons bien reçu votre demande de résiliation et regrettons vivement que vous souhaitiez nous quitter.",
			CategoryBilling:      "Nous vous remercions de votre message et vous prions d'excuser les désagréments liés à votre facture{invoice}.",
			CategoryTechnical:    "Nous vous remercions de votre signalement. Nous sommes désolés que votre raccordement ne fonctionne pas comme d'habitude.",
			CategoryMove:         "Nous vous remercions de nous avoir annoncé votre déménagement. Nous transférons volontiers votre raccordement à votre nouvelle adresse.",
			CategoryComplaint:    "Nous vous remercions de votre franchise. Nous regrettons sincèrement de ne pas avoir répondu à vos attentes.",
			CategoryGeneral:      "Nous vous remercions de votre demande. Nous nous en occupons volontiers.",
		},
		action: []actionSentence{
			{ActionScheduleCancellation, "Nous avons enregistré la résiliation dans le respect du délai contractuel; la confirmation écrite avec la date de fin vous parviendra ces prochains jours."},
			{ActionApplyRetention, "Avant de traiter la résiliation, nous aimerions vous soumettre une offre de fidélité personnelle avec 20% de rabais sur votre abonnement. Pouvons-nous vous contacter brièvement à ce sujet?"},
			{ActionCreditDraft, "Nous avons préparé une note de crédit{amount}, qui figurera sur votre prochaine facture."},
			{ActionRunDiagnostics, "Nous lançons immédiatement un diagnostic à distance de votre raccordement et vous communiquons le résultat; si nécessaire, nous organisons le passage d'un technicien."},
			{ActionAddressMove, "Nous vérifions la disponibilité à votre nouvelle adresse{postal} et vous envoyons une proposition de date pour le transfert."},
			{ActionEscalateL2, "Nous avons transmis votre dossier en priorité à notre service spécialisé (2e niveau); vous recevrez une réponse personnelle dans un délai de deux jours ouvrables."},
			{ActionNone, "Nous vous répondrons dans les meilleurs délais."},
		},
		signOff: "Meilleures salutations\nHelvetiaTel AG, Service clientèle",
		invoice: " %s", amount: " de %s", postal: " (NPA %s)",
	},
	"it": {
		salutation: "Buongiorno {name}", businessSalutation: "Gentili Signore, egregi Signori",
		intro: map[Category]string{
			CategoryCancellation: "La ringraziamo per il Suo messaggio. Abbiamo ricevuto la Sua richiesta di disdetta e ci dispiace molto che desideri lasciarci.",
			CategoryBilling:      "La ringraziamo per il Suo messaggio e ci scusiamo per i disagi legati alla Sua fattura{invoice}.",
			CategoryTechnical:    "La ringraziamo per la segnalazione. Ci dispiace che il Suo collegamento non funzioni come di consueto.",
			CategoryMove:         "La ringraziamo per averci comunicato il Suo trasloco. Trasferiamo volentieri il Suo collegamento al nuovo indirizzo.",
			CategoryComplaint:    "La ringraziamo per la Sua franchezza. Ci dispiace sinceramente di non aver soddisfatto le Sue aspettative.",
			CategoryGeneral:      "La ringraziamo per la Sua richiesta. Ce ne occupiamo volentieri.",
		},
		action: []actionSentence{
			{ActionScheduleCancellation, "Abbiamo registrato la disdetta nel rispetto del termine contrattuale; la conferma scritta con la data di fine Le arriverà nei prossimi giorni."},
			{ActionApplyRetention, "Prima di elaborare la disdetta, desideriamo proporLe un'offerta fedeltà personale con il 20% di sconto sul Suo abbonamento. Possiamo contattarLa brevemente in merito?"},
			{ActionCreditDraft, "Abbiamo preparato un accredito{amount}, che comparirà sulla Sua prossima fattura."},
			{ActionRunDiagnostics, "Avviamo subito una diagnosi a distanza del Suo collegamento e Le comunichiamo l'esito; se necessario, organizziamo l'intervento di un tecnico."},
			{ActionAddressMove, "Verifichiamo la disponibilità al Suo nuovo indirizzo{postal} e Le inviamo una proposta per la data del trasloco."},
			{ActionEscalateL2, "Abbiamo inoltrato la Sua pratica con priorità al nostro reparto specializzato (2° livello); riceverà una risposta personale entro due giorni lavorativi."},
			{ActionNone, "Le risponderemo il più presto possibile."},
		},
		signOff: "Cordiali saluti\nHelvetiaTel AG, Servizio clienti",
		invoice: " %s", amount: " di %s", postal: " (CAP %s)",
	},
	"en": {
		salutation: "Dear {name}", businessSalutation: "Dear Sir or Madam",
		intro: map[Category]string{
			CategoryCancellation: "Thank you for your message. We have received your cancellation request and are very sorry that you would like to leave us.",
			CategoryBilling:      "Thank you for your message, and we apologise for the trouble with your invoice{invoice}.",
			CategoryTechnical:    "Thank you for letting us know. We are sorry that your connection is not working as usual.",
			CategoryMove:         "Thank you for telling us about your move. We are happy to take your connection to your new address.",
			CategoryComplaint:    "Thank you for your frank feedback. We are truly sorry that we did not meet your expectations.",
			CategoryGeneral:      "Thank you for your enquiry. We are happy to take care of it.",
		},
		action: []actionSentence{
			{ActionScheduleCancellation, "We have recorded the cancellation in line with the contractual notice period; you will receive the written confirmation with the end date within the next few days."},
			{ActionApplyRetention, "Before we process the cancellation, we would like to make you a personal loyalty offer with a 20% discount on your subscription. May we contact you briefly about it?"},
			{ActionCreditDraft, "We have prepared a credit{amount}, which will appear on your next invoice."},
			{ActionRunDiagnostics, "We are starting a remote diagnosis of your connection right away and will get back to you with the result; if necessary, we will arrange a technician visit."},
			{ActionAddressMove, "We are checking availability at your new address{postal} and will send you a proposal for the move date."},
			{ActionEscalateL2, "We have passed your case with priority to our specialist team (2nd level); you will receive a personal reply within two working days."},
			{ActionNone, "We will get back to you as soon as possible."},
		},
		signOff: "Kind regards\nHelvetiaTel AG, Customer Care",
		invoice: " %s", amount: " of %s", postal: " (postcode %s)",
	},
}
