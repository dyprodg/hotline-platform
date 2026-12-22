//nolint:misspell // synthetic customer letters in German, French and Italian, not English prose
package omni

import "time"

// The written requests below are synthetic. They refer to the customers of
// the HelvetiaTel seed, their invoices (R-<period>-<number>) and contracts,
// and are written the way Swiss customers write: German with "ss", French,
// Italian and English.

// ticketTemplate is a written request as it arrives. lang and category are
// what the triage must find in it; the tests hold the triage to that.
type ticketTemplate struct {
	customerID string
	channel    Channel
	subject    string
	body       string
	lang       string
	category   Category
}

func (t ticketTemplate) request() CreateTicketRequest {
	req, _ := normalizeCreate(CreateTicketRequest{
		CustomerID: t.customerID, Channel: t.channel, Subject: t.subject, Body: t.body,
	})
	return req
}

// seedMessage is a follow-up in the thread of a seed ticket.
type seedMessage struct {
	sender Sender
	author string
	body   string
	after  time.Duration // after the ticket was created
}

// seedTicket is a ticket of the starting state: a request, its age and what
// has happened to it since.
type seedTicket struct {
	ticketTemplate
	age        time.Duration
	agent      string
	status     TicketStatus
	linkedCase string
	thread     []seedMessage
}

// apply plays the history of a seed ticket onto the freshly built ticket.
func (s seedTicket) apply(t *Ticket) {
	t.AssignedAgent = s.agent
	if s.status != "" {
		t.Status = s.status
	}
	t.LinkedCaseID = s.linkedCase
	for _, m := range s.thread {
		addMessage(t, m.sender, m.author, m.body, t.CreatedAt.Add(m.after))
	}
}

// Agents of the seed, as in internal/telco.
const (
	seedAgentL1     = "lea-l1"
	seedAgentL1Name = "Lea Muster"
	seedAgentL2     = "marco-l2"
)

var seedTickets = []seedTicket{
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1016", channel: ChannelRegisteredLetter, lang: "de", category: CategoryCancellation,
			subject: "Einschreiben: Kündigung Festnetzanschluss per 31. März 2027",
			body: "Sehr geehrte Damen und Herren\n\nHiermit kündige ich meinen Festnetzanschluss Landline Flat (Kundennummer C-1016) " +
				"fristgerecht per 31. März 2027. Da ich ins Alterszentrum übersiedle, benötige ich den Anschluss nicht mehr. " +
				"Bitte bestätigen Sie mir die Kündigung und das Enddatum schriftlich.\n\nFreundliche Grüsse\nReto Zimmermann, 3013 Bern",
		},
		age: 20 * time.Hour, agent: seedAgentL1, status: StatusAssigned,
		thread: []seedMessage{{SenderSystem, "System", "Assigned to " + seedAgentL1 + ".", 35 * time.Minute}},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1012", channel: ChannelEmail, lang: "fr", category: CategoryBilling,
			subject: "Facture R-2026-11-1012: CHF 180.00 facturés à double",
			body: "Madame, Monsieur,\n\nSur notre facture de novembre R-2026-11-1012, un montant de CHF 180.00 a été facturé à double. " +
				"C'est inacceptable: nous avons déjà signalé cette erreur par téléphone il y a deux semaines et rien n'a été corrigé. " +
				"Si le montant n'est pas crédité cette semaine, nous résilierons toutes nos lignes (Fiber 1G, ligne fixe et mobile).\n\n" +
				"Meilleures salutations\nMuster Schreinerei GmbH, 1700 Fribourg",
		},
		age: 3*time.Hour + 20*time.Minute,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1007", channel: ChannelAppChat, lang: "it", category: CategoryTechnical,
			subject: "Fibra e TV si interrompono ogni sera",
			body: "Buongiorno, da una settimana ogni sera verso le 20:30 internet e la TV si bloccano per diversi minuti. " +
				"Ho già riavviato il router più volte ma il problema continua. Abito a Lugano (6900), contratto K-2001. " +
				"Potete controllare la linea in fibra? Grazie, Luca Beispiel",
		},
		age: 25 * time.Minute,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1003", channel: ChannelEmail, lang: "fr", category: CategoryTechnical,
			subject: "Roaming bloqué en France voisine",
			body: "Bonjour,\n\nJe travaille régulièrement à Annemasse et depuis lundi mon mobile n'a plus de réseau dès que je passe la frontière: " +
				"le roaming semble bloqué sur ma carte SIM. J'ai pourtant l'abonnement Mobile Plus 5G. Pouvez-vous vérifier et, " +
				"si nécessaire, m'indiquer ce que coûterait l'option Roaming Europe?\n\nMerci d'avance et meilleures salutations\nSophie Favre",
		},
		age: 5 * time.Hour, agent: seedAgentL1, status: StatusWaitingCustomer,
		thread: []seedMessage{{SenderAgent, seedAgentL1Name,
			"Bonjour Madame Favre,\n\nNous avons lancé un diagnostic de votre carte SIM. Pourriez-vous nous confirmer depuis quelle date " +
				"exactement le roaming ne fonctionne plus et si vous avez redémarré votre téléphone une fois à l'étranger?\n\n" +
				"Meilleures salutations\nLea Muster, HelvetiaTel AG", 50 * time.Minute}},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1014", channel: ChannelWebForm, lang: "en", category: CategoryBilling,
			subject: "Question about my December invoice",
			body: "Hello,\n\nI have a question about invoice R-2026-12-1014. The total is higher than what I expected for Fiber 10G " +
				"and Mobile Europe 5G. Could you please explain how the Kombi discount is applied and when the payment is due?\n\n" +
				"Thanks and kind regards\nSimon Gerber",
		},
		age: 2 * time.Hour,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1008", channel: ChannelWebForm, lang: "de", category: CategoryMove,
			subject: "Umzug nach Chur per 1. Februar 2027",
			body: "Guten Tag\n\nIch ziehe per 1. Februar 2027 von 6003 Luzern nach 7000 Chur (Bahnhofstrasse 12). Ich möchte mein Internet " +
				"Fiber 1G und mein Mobile-Abo an die neue Adresse mitnehmen. Ist Glasfaser dort verfügbar, und was muss ich für den " +
				"Umzug tun?\n\nFreundliche Grüsse\nNora Steiner",
		},
		age: 9 * time.Hour, agent: seedAgentL1, status: StatusAssigned,
		thread: []seedMessage{{SenderSystem, "System", "Assigned to " + seedAgentL1 + ".", 2 * time.Hour}},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1019", channel: ChannelEmail, lang: "de", category: CategoryBilling,
			subject: "Anschluss gesperrt trotz Zahlung - Mahnung unberechtigt!",
			body: "Guten Tag\n\nSeit dem 19. Dezember ist mein Internet gesperrt, obwohl ich die Rechnungen überwiesen habe. " +
				"Jetzt erhalte ich noch eine dritte Mahnung mit Mahngebühr. Das ist eine Frechheit! Ich verlange, dass der Anschluss " +
				"sofort wieder freigeschaltet und die Mahngebühr storniert wird. Kundennummer C-1019.\n\nFabian Kunz, 4057 Basel",
		},
		age: 27 * time.Hour,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1001", channel: ChannelAppChat, lang: "de", category: CategoryBilling,
			subject: "Unbekannte Gebühr auf Rechnung R-2026-11-1001",
			body: "Hallo, auf meiner Novemberrechnung R-2026-11-1001 steht eine Gebühr von CHF 23.50, die ich nicht bestellt habe. " +
				"Können Sie mir sagen, wofür das ist, und den Betrag bitte gutschreiben? Danke, Anna Muster",
		},
		age: 50 * time.Minute,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1006", channel: ChannelEmail, lang: "de", category: CategoryTechnical,
			subject: "Fiber 10G liefert nur 1 Gbit/s - Störung seit Umstellung",
			body: "Sehr geehrte Damen und Herren\n\nSeit der Umstellung auf Fiber 10G messen wir in unserem Büro in Zug leider nur rund " +
				"1 Gbit/s statt der bestellten 10 Gbit/s. Für unsere Treuhandmandate sind wir auf schnelle Datensicherungen angewiesen. " +
				"Bitte prüfen Sie die Provisionierung von Vertrag K-2015 und beheben Sie die Störung so rasch wie möglich.\n\n" +
				"Freundliche Grüsse\nHuber Treuhand AG",
		},
		age: 5 * time.Hour, agent: seedAgentL2, status: StatusAssigned,
		thread: []seedMessage{{SenderSystem, "System", "Assigned to " + seedAgentL2 + ".", 40 * time.Minute}},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1020", channel: ChannelWebForm, lang: "de", category: CategoryCancellation,
			subject: "Kündigung TV Basic - günstigeres Angebot erhalten",
			body: "Guten Tag\n\nIch möchte mein TV-Abo TV Basic auf den nächstmöglichen Termin kündigen. Ein anderer Anbieter offeriert mir " +
				"TV und Internet zusammen deutlich günstiger. 5G Home und Mobile Start möchte ich vorerst behalten. " +
				"Bitte teilen Sie mir das Kündigungsdatum mit.\n\nFreundliche Grüsse\nLea Fischer",
		},
		age: 14 * time.Hour,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1015", channel: ChannelWebForm, lang: "fr", category: CategoryTechnical,
			subject: "Décodeur TV qui se fige pendant le téléjournal",
			body: "Bonjour,\n\nDepuis quelques jours, l'image de mon décodeur TV se fige toutes les dix minutes, surtout le soir pendant " +
				"le téléjournal. Internet fonctionne normalement. J'ai déjà redémarré le décodeur sans succès. Que puis-je faire?\n\n" +
				"Cordialement\nAmélie Dubois",
		},
		age: 30 * time.Hour, agent: seedAgentL1, status: StatusResolved,
		thread: []seedMessage{
			{SenderAgent, seedAgentL1Name,
				"Bonjour Madame Dubois,\n\nNotre diagnostic a montré des interruptions du flux sur votre décodeur. Nous avons redémarré " +
					"le décodeur à distance et installé la dernière version du logiciel. L'image devrait à nouveau être stable; " +
					"n'hésitez pas à nous recontacter si le problème persiste.\n\nMeilleures salutations\nLea Muster, HelvetiaTel AG",
				3 * time.Hour},
			{SenderCustomer, "Amélie Dubois", "Merci beaucoup, tout fonctionne à nouveau.", 22 * time.Hour},
			{SenderSystem, "System", "Status changed to resolved.", 23 * time.Hour},
		},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1011", channel: ChannelRegisteredLetter, lang: "de", category: CategoryComplaint,
			subject: "Einschreiben: Beschwerde über Roaming-Gebühren und Hotline",
			body: "Sehr geehrte Damen und Herren\n\nAuf meiner Rechnung R-2026-11-1011 wurden mir CHF 65.00 Roaming-Gebühren belastet, " +
				"obwohl ich die Schweiz im November nie verlassen habe. Am Telefon wurde ich zweimal vertröstet und musste über " +
				"20 Minuten in der Warteschleife warten. Das ist unzumutbar. Ich erwarte eine schriftliche Stellungnahme und die " +
				"Gutschrift innert 10 Tagen, andernfalls wende ich mich an die Ombudsstelle.\n\nFreundliche Grüsse\nThomas Frei, 4055 Basel",
		},
		age: 22 * time.Hour, agent: seedAgentL1, status: StatusEscalatedL2, linkedCase: "L2-0001",
		thread: []seedMessage{
			{SenderInternalNote, seedAgentL1Name,
				"Credit of CHF 65.00 is above the first-level limit. Case L2-0001 waits for the second level; " +
					"network log shows no roaming session in November.", 4 * time.Hour},
			{SenderSystem, "System", "Status changed to escalated_l2, linked case L2-0001.", 4 * time.Hour},
		},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1010", channel: ChannelEmail, lang: "de", category: CategoryGeneral,
			subject: "Herzlichen Dank an Ihren Techniker",
			body: "Guten Tag\n\nIhr Techniker hat gestern bei uns alles sauber eingerichtet - super Service, ich bin sehr zufrieden. " +
				"Eine Frage noch: Kann ich für mein Tablet eine MultiSIM zu meinem Mobile Plus 5G hinzufügen, und was kostet das?\n\n" +
				"Freundliche Grüsse\nLaura Brunner",
		},
		age: 40 * time.Hour, agent: seedAgentL1, status: StatusResolved,
		thread: []seedMessage{
			{SenderAgent, seedAgentL1Name,
				"Guten Tag Frau Brunner\n\nHerzlichen Dank für Ihre netten Worte - wir geben das Lob gerne an unseren Techniker weiter. " +
					"Die MultiSIM kostet CHF 10.00 pro Monat und kann direkt in der App oder durch uns aktiviert werden.\n\n" +
					"Freundliche Grüsse\nLea Muster, HelvetiaTel AG", 5 * time.Hour},
			{SenderSystem, "System", "Status changed to resolved.", 5 * time.Hour},
		},
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1017", channel: ChannelWebForm, lang: "de", category: CategoryTechnical,
			subject: "Handy gestohlen - bitte SIM sofort sperren",
			body: "Guten Tag\n\nMein Handy wurde mir heute Morgen am Bahnhof Luzern gestohlen. Bitte sperren Sie die SIM-Karte meines " +
				"Mobile Plus 5G umgehend und teilen Sie mir mit, wie ich eine Ersatz-eSIM erhalte. Ich bin unter der Nummer meiner " +
				"Schwester erreichbar.\n\nFreundliche Grüsse\nSara Wyss",
		},
		age: time.Hour,
	},
	{
		ticketTemplate: ticketTemplate{
			customerID: "C-1002", channel: ChannelAppChat, lang: "de", category: CategoryTechnical,
			subject: "WLAN im Homeoffice jeden Abend extrem langsam",
			body: "Hallo, seit etwa zwei Wochen ist unser WLAN jeden Abend ab 19 Uhr extrem langsam, Videocalls brechen ständig ab. " +
				"Tagsüber läuft alles normal. Wir haben Fiber 10G - das kann doch nicht sein. Können Sie das bitte prüfen? " +
				"Gruss, Jonas Keller",
		},
		age: 3 * time.Hour, agent: seedAgentL1, status: StatusWaitingCustomer,
		thread: []seedMessage{{SenderAgent, seedAgentL1Name,
			"Guten Tag Herr Keller\n\nUnsere Ferndiagnose zeigt, dass der WLAN-Kanal Ihres Routers abends stark überlastet ist. " +
				"Dürfen wir den Kanal aus der Ferne wechseln? Die Verbindung wäre dabei für rund zwei Minuten unterbrochen.\n\n" +
				"Freundliche Grüsse\nLea Muster, HelvetiaTel AG", 45 * time.Minute}},
	},
}

// batchTemplates is the pool GenerateBatch walks through.
var batchTemplates = []ticketTemplate{
	{
		customerID: "C-1005", channel: ChannelAppChat, lang: "de", category: CategoryBilling,
		subject: "Ratenzahlung für offene Rechnungen möglich?",
		body: "Hallo, ich habe die Rechnungen R-2026-10-1005 und R-2026-11-1005 noch offen und kann im Moment nicht alles auf einmal " +
			"bezahlen. Kann ich den Betrag in drei Raten zahlen, damit mein Abo aktiv bleibt? Danke, Mia Schneider",
	},
	{
		customerID: "C-1014", channel: ChannelAppChat, lang: "en", category: CategoryTechnical,
		subject: "Fiber 10G connection drops during video calls",
		body: "Hi there, since Monday my Fiber 10G connection drops for a few seconds several times a day, usually in the middle of " +
			"video calls. The router shows a red light each time. I have already restarted it. Can you check the line, please? Thanks, Simon",
	},
	{
		customerID: "C-1003", channel: ChannelEmail, lang: "fr", category: CategoryCancellation,
		subject: "Résiliation de mon abonnement 5G Home",
		body: "Bonjour,\n\nJ'ai reçu une offre nettement moins chère d'un autre opérateur pour internet et mobile. Je souhaite donc " +
			"résilier mon abonnement 5G Home pour la prochaine échéance. Merci de me confirmer la date de fin du contrat.\n\n" +
			"Meilleures salutations\nSophie Favre",
	},
	{
		customerID: "C-1007", channel: ChannelEmail, lang: "it", category: CategoryBilling,
		subject: "Fattura R-2026-12-1007: addebito doppio",
		body: "Buongiorno,\n\nsulla fattura R-2026-12-1007 l'opzione TV è stata addebitata due volte: CHF 15.00 in più rispetto al mese " +
			"scorso. Vi prego di correggere l'errore e di accreditarmi l'importo.\n\nCordiali saluti\nLuca Beispiel",
	},
	{
		customerID: "C-1018", channel: ChannelEmail, lang: "de", category: CategoryGeneral,
		subject: "Offerte für zusätzlichen Standort",
		body: "Guten Tag\n\nWir eröffnen im Frühling eine zweite Filiale in Winterthur und benötigen dort Telefonie und einen " +
			"Kassenanschluss. Können Sie uns eine Offerte für einen zusätzlichen Geschäftsanschluss senden und uns mitteilen, " +
			"wer unser Ansprechpartner ist?\n\nFreundliche Grüsse\nBäckerei Moser AG",
	},
	{
		customerID: "C-1009", channel: ChannelWebForm, lang: "de", category: CategoryMove,
		subject: "Umzug nach St. Gallen im März",
		body: "Guten Tag\n\nIch ziehe am 15. März von Winterthur nach 9000 St. Gallen. Kann ich mein 5G Home einfach mitnehmen, " +
			"oder muss ich den Standort bei Ihnen ummelden?\n\nFreundliche Grüsse\nDavid Weber",
	},
	{
		customerID: "C-1015", channel: ChannelAppChat, lang: "fr", category: CategoryBilling,
		subject: "Question sur ma facture de décembre",
		body: "Bonjour, je ne comprends pas le montant de ma facture R-2026-12-1015: à quoi correspond la ligne TV Basic? " +
			"Je pensais que la TV était comprise dans mon offre Kombi. Merci, Amélie Dubois",
	},
	{
		customerID: "C-1004", channel: ChannelAppChat, lang: "de", category: CategoryTechnical,
		subject: "TV-Box bleibt immer wieder hängen",
		body: "Hallo, meine TV-Box bleibt seit dem Wochenende alle paar Minuten stehen, vor allem bei Live-Sport. Das Internet läuft " +
			"sonst problemlos. Ein Neustart hat leider nichts gebracht. Gruss, Lukas Meier",
	},
	{
		customerID: "C-1013", channel: ChannelEmail, lang: "de", category: CategoryComplaint,
		subject: "Beschwerde: 40 Minuten in der Warteschleife",
		body: "Guten Tag\n\nIch habe gestern Abend 40 Minuten in Ihrer Warteschleife verbracht und wurde dann aus der Leitung geworfen. " +
			"Ich bin enttäuscht - so stelle ich mir Kundendienst nicht vor. Bitte rufen Sie mich zurück.\n\n" +
			"Freundliche Grüsse\nCéline Baumann",
	},
	{
		customerID: "C-1014", channel: ChannelEmail, lang: "en", category: CategoryMove,
		subject: "Moving to Zug in March",
		body: "Dear HelvetiaTel team,\n\nI am moving to 6300 Zug on 1 March and would like to take my Fiber 10G subscription with me. " +
			"Could you confirm that fibre is available at the new address and tell me what I need to do?\n\nKind regards\nSimon Gerber",
	},
	{
		customerID: "C-1007", channel: ChannelWebForm, lang: "it", category: CategoryGeneral,
		subject: "Informazioni sull'opzione per l'estero",
		body: "Buongiorno,\n\na gennaio sarò due settimane in Italia per lavoro. Vorrei sapere quale opzione mi consigliate per usare " +
			"il telefono all'estero e come posso attivarla.\n\nGrazie e cordiali saluti\nLuca Beispiel",
	},
	{
		customerID: "C-1012", channel: ChannelWebForm, lang: "fr", category: CategoryTechnical,
		subject: "Panne de la ligne fixe à l'atelier",
		body: "Madame, Monsieur,\n\nDepuis ce matin, la ligne fixe de notre atelier à Fribourg est en panne: nos clients n'arrivent plus " +
			"à nous joindre. Internet fonctionne. Merci d'intervenir au plus vite, nous dépendons du téléphone pour nos commandes.\n\n" +
			"Meilleures salutations\nMuster Schreinerei GmbH",
	},
	{
		customerID: "C-1010", channel: ChannelAppChat, lang: "de", category: CategoryCancellation,
		subject: "TV Cinema & Sports kündigen",
		body: "Hallo, ich möchte die Option TV Cinema & Sports auf Ende Monat kündigen, wir schauen kaum noch Sport. " +
			"Der Rest soll bleiben. Danke, Laura Brunner",
	},
	{
		customerID: "C-1016", channel: ChannelRegisteredLetter, lang: "de", category: CategoryBilling,
		subject: "Einschreiben: Rechnung doppelt bezahlt",
		body: "Sehr geehrte Damen und Herren\n\nIch habe die Rechnung R-2026-11-1016 irrtümlich doppelt bezahlt: einmal am Postschalter " +
			"und einmal per Dauerauftrag. Bitte erstatten Sie mir die zu viel bezahlten CHF 10.00 auf mein Konto zurück.\n\n" +
			"Freundliche Grüsse\nReto Zimmermann",
	},
}
