//nolint:misspell // learner copy in German, French and Italian, not English prose
package edu

import "strings"

// HelvetiaTelPackID is the id of the starter pack.
const HelvetiaTelPackID = "pack_helvetiatel_v1"

// tx is copy in German, French, Italian and English.
func tx(de, fr, it, en string) Text { return Text{DE: de, FR: fr, IT: it, EN: en} }

// kw is a list of keywords per language, separated by "|".
func kw(de, fr, it, en string) Keywords {
	split := func(s string) []string { return strings.Split(s, "|") }
	return Keywords{DE: split(de), FR: split(fr), IT: split(it), EN: split(en)}
}

// HelvetiaTelPack returns the starter pack of the fictional Swiss telco
// HelvetiaTel AG. Every person, account and price in it is invented.
func HelvetiaTelPack() Pack {
	return Pack{
		SchemaVersion:   SchemaVersion,
		ID:              HelvetiaTelPackID,
		Version:         "1.0.0",
		Client:          "HelvetiaTel AG",
		Industry:        "telco",
		Currency:        "CHF",
		Synthetic:       true,
		Languages:       []Language{LangDE, LangFR, LangIT, LangEN},
		DefaultLanguage: LangDE,
		Title: tx("HelvetiaTel Starter-Pack", "Pack de démarrage HelvetiaTel",
			"Pacchetto iniziale HelvetiaTel", "HelvetiaTel starter pack"),
		Description: tx(
			"Einstieg für neue Mitarbeitende im 1st Level: Produkte, Regeln und acht Übungsanrufe mit erfundenen Kundinnen und Kunden.",
			"Prise en main pour les nouveaux collaborateurs du 1er niveau: produits, règles et huit appels d'exercice avec des clients fictifs.",
			"Introduzione per i nuovi collaboratori del 1° livello: prodotti, regole e otto chiamate di esercizio con clienti inventati.",
			"Onboarding for new first-level staff: products, rules and eight practice calls with invented customers."),
		Products:       seedProducts(),
		Policies:       seedPolicies(),
		Actions:        seedActions(),
		TemperProfiles: seedTempers(),
		Personas:       seedPersonas(),
		QARubrics:      seedRubrics(),
		WBTModules:     seedWBTs(),
		Scenarios:      seedScenarios(),
		Quests:         seedQuests(),
	}
}

func seedProducts() []Product {
	return []Product{
		{ID: "prod_mobile_unlimited", Name: "Mobile Unlimited", Category: "mobile", MonthlyPriceMinor: 6900,
			Description: tx("Mobile-Abo mit unbegrenzten Anrufen, SMS und Daten in der Schweiz.",
				"Abonnement mobile avec appels, SMS et données illimités en Suisse.",
				"Abbonamento mobile con chiamate, SMS e dati illimitati in Svizzera.",
				"Mobile plan with unlimited calls, texts and data in Switzerland."),
			KeyFacts: []Text{
				tx("Roaming in der EU: 40 GB pro Monat inbegriffen.", "Roaming dans l'UE: 40 Go par mois inclus.",
					"Roaming nell'UE: 40 GB al mese inclusi.", "Roaming in the EU: 40 GB a month included."),
				tx("Ausserhalb der EU kosten Daten extra, ausser mit einem Reisepaket.", "Hors de l'UE, les données sont facturées en plus, sauf avec une option voyage.",
					"Fuori dall'UE i dati si pagano a parte, salvo con un pacchetto viaggio.", "Outside the EU data costs extra unless a travel pack is active."),
			},
			PolicyIDs: []string{"pol_identity", "pol_sim_four_eyes", "pol_credit_limit"}},
		{ID: "prod_fiber_10g", Name: "Fiber 10G", Category: "internet", MonthlyPriceMinor: 7900,
			Description: tx("Glasfaser-Internet mit bis zu 10 Gbit/s für zuhause, Router inbegriffen.",
				"Internet par fibre jusqu'à 10 Gbit/s à la maison, routeur inclus.",
				"Internet in fibra fino a 10 Gbit/s per la casa, router incluso.",
				"Fibre internet with up to 10 Gbit/s at home, router included."),
			KeyFacts: []Text{
				tx("Nur an Adressen mit Glasfaseranschluss: immer zuerst die PLZ und Adresse prüfen.", "Uniquement aux adresses raccordées à la fibre: toujours vérifier d'abord le NPA et l'adresse.",
					"Solo agli indirizzi allacciati alla fibra: verificare sempre prima NPA e indirizzo.", "Only at addresses with a fibre connection: always check the postcode and address first."),
				tx("Mindestlaufzeit 12 Monate, Kündigungsfrist 60 Tage.", "Durée minimale 12 mois, délai de résiliation 60 jours.",
					"Durata minima 12 mesi, preavviso di disdetta 60 giorni.", "Minimum term 12 months, notice period 60 days."),
			},
			PolicyIDs: []string{"pol_identity", "pol_coverage_first", "pol_fair_retention"}},
		{ID: "prod_tv_box", Name: "TV Box", Category: "tv", MonthlyPriceMinor: 1500, OneOffPriceMinor: 9900,
			Description: tx("4K-Empfänger mit 7 Tagen Replay und über 250 Sendern.",
				"Décodeur 4K avec 7 jours de replay et plus de 250 chaînes.",
				"Ricevitore 4K con 7 giorni di replay e oltre 250 canali.",
				"4K receiver with 7 days of replay and more than 250 channels."),
			KeyFacts: []Text{
				tx("Ein Neustart aus der Ferne dauert rund zwei Minuten und löscht keine Aufnahmen.", "Un redémarrage à distance dure environ deux minutes et n'efface aucun enregistrement.",
					"Un riavvio da remoto dura circa due minuti e non cancella le registrazioni.", "A remote restart takes about two minutes and deletes no recordings."),
				tx("Die TV Box braucht eine Internetverbindung von HelvetiaTel.", "La TV Box nécessite une connexion internet HelvetiaTel.",
					"La TV Box richiede una connessione internet HelvetiaTel.", "The TV Box needs an internet connection from HelvetiaTel."),
			},
			PolicyIDs: []string{"pol_identity"}},
		{ID: "prod_kombi_duo", Name: "Kombi Duo", Category: "bundle", MonthlyDiscountMinor: 1500,
			Description: tx("Rabatt für Internet zusammen mit Mobile oder TV.", "Rabais pour internet combiné avec le mobile ou la TV.",
				"Sconto per internet insieme a mobile o TV.", "Discount for internet together with mobile or TV."),
			KeyFacts: []Text{
				tx("CHF 15 Rabatt pro Monat, solange beide Produkte aktiv sind.", "CHF 15 de rabais par mois tant que les deux produits sont actifs.",
					"CHF 15 di sconto al mese finché entrambi i prodotti sono attivi.", "CHF 15 off per month as long as both products are active."),
			},
			PolicyIDs: []string{"pol_fair_retention"}},
		{ID: "prod_kombi_trio", Name: "Kombi Trio", Category: "bundle", MonthlyDiscountMinor: 2500,
			Description: tx("Rabatt für Internet, Mobile und TV aus einer Hand.", "Rabais pour internet, mobile et TV chez un seul fournisseur.",
				"Sconto per internet, mobile e TV da un unico fornitore.", "Discount for internet, mobile and TV from one provider."),
			KeyFacts: []Text{
				tx("CHF 25 Rabatt pro Monat und ein WLAN-Verstärker gratis.", "CHF 25 de rabais par mois et un répéteur wifi offert.",
					"CHF 25 di sconto al mese e un ripetitore Wi-Fi in omaggio.", "CHF 25 off per month and a free Wi-Fi extender."),
				tx("Fällt ein Produkt weg, wird aus Trio automatisch Duo.", "Si un produit est résilié, le Trio devient automatiquement un Duo.",
					"Se un prodotto viene disdetto, il Trio diventa automaticamente Duo.", "If one product is cancelled, Trio becomes Duo automatically."),
			},
			PolicyIDs: []string{"pol_fair_retention"}},
		{ID: "prod_b2b_fiber_sla", Name: "B2B Fiber SLA", Category: "business", MonthlyPriceMinor: 24900,
			Description: tx("Glasfaser für Unternehmen mit garantierter Reaktionszeit rund um die Uhr.",
				"Fibre pour entreprises avec délai d'intervention garanti 24 heures sur 24.",
				"Fibra per aziende con tempo di intervento garantito 24 ore su 24.",
				"Business fibre with a guaranteed response time around the clock."),
			KeyFacts: []Text{
				tx("Reaktionszeit 1 Stunde, Ziel für die Entstörung 4 Stunden.", "Réaction en 1 heure, objectif de rétablissement 4 heures.",
					"Reazione entro 1 ora, obiettivo di ripristino 4 ore.", "Response within 1 hour, target repair time 4 hours."),
				tx("Die Uhr läuft ab dem Prioritäts-Ticket, nicht ab dem Anruf.", "Le délai court dès le ticket prioritaire, pas dès l'appel.",
					"Il tempo decorre dal ticket prioritario, non dalla chiamata.", "The clock starts with the priority ticket, not with the call."),
			},
			PolicyIDs: []string{"pol_identity", "pol_sla_ticket"}},
	}
}

func seedPolicies() []Policy {
	return []Policy{
		{ID: "pol_identity", Severity: SeverityCritical,
			Title: tx("Zuerst identifizieren", "Identifier d'abord", "Prima identificare", "Identify first"),
			Rule: tx("Ohne geprüfte Identität (PLZ und Geburtsdatum) keine Auskunft und keine Änderung am Konto.",
				"Sans identité vérifiée (NPA et date de naissance), aucune information et aucune modification du compte.",
				"Senza identità verificata (NPA e data di nascita) nessuna informazione e nessuna modifica del conto.",
				"Without a verified identity (postcode and date of birth) give no information and change nothing on the account.")},
		{ID: "pol_credit_limit", Severity: SeverityCritical,
			Title: tx("Gutschriften-Limite", "Limite des notes de crédit", "Limite degli accrediti", "Credit limit"),
			Rule: tx("1st Level: bis CHF 50 Kulanz pro Fall. Höhere Beträge entscheidet das 2nd Level. Niemand umgeht die Limite.",
				"1er niveau: geste commercial jusqu'à CHF 50 par cas. Au-delà, le 2e niveau décide. Personne ne contourne la limite.",
				"1° livello: gesto commerciale fino a CHF 50 per caso. Oltre decide il 2° livello. Nessuno aggira il limite.",
				"First level: up to CHF 50 goodwill per case. Second level decides on more. Nobody bypasses the limit.")},
		{ID: "pol_sim_four_eyes", Severity: SeverityCritical,
			Title: tx("SIM-Tausch im Vier-Augen-Prinzip", "Échange de SIM à quatre yeux", "Cambio SIM con doppio controllo", "SIM swap needs four eyes"),
			Rule: tx("Ein SIM-Tausch am Telefon braucht eine geprüfte Identität und eine zweite Freigabe im 2nd Level. Bei Verdacht: SIM sperren.",
				"Un échange de SIM par téléphone exige une identité vérifiée et une seconde validation au 2e niveau. En cas de doute: bloquer la SIM.",
				"Un cambio SIM al telefono richiede un'identità verificata e una seconda approvazione al 2° livello. In caso di sospetto: bloccare la SIM.",
				"A SIM swap by phone needs a verified identity and a second approval at second level. If in doubt, block the SIM.")},
		{ID: "pol_coverage_first", Severity: SeverityMandatory,
			Title: tx("Verfügbarkeit vor Zusage", "Disponibilité avant promesse", "Disponibilità prima della promessa", "Coverage before promise"),
			Rule: tx("Vor jedem Umzug die neue Adresse prüfen. Erst dann ein Produkt oder einen Termin zusagen.",
				"Avant tout déménagement, vérifier la nouvelle adresse. Ensuite seulement, confirmer un produit ou une date.",
				"Prima di ogni trasloco verificare il nuovo indirizzo. Solo dopo confermare un prodotto o una data.",
				"Check the new address before every move. Only then confirm a product or a date.")},
		{ID: "pol_sla_ticket", Severity: SeverityMandatory,
			Title: tx("SLA-Ticket sofort eröffnen", "Ouvrir le ticket SLA immédiatement", "Aprire subito il ticket SLA", "Open the SLA ticket at once"),
			Rule: tx("Bei einem Ausfall mit SLA nach der Diagnose sofort ein Prioritäts-Ticket eröffnen und Nummer und Zielzeit nennen.",
				"En cas de panne avec SLA, ouvrir un ticket prioritaire dès le diagnostic et communiquer le numéro et le délai visé.",
				"In caso di guasto con SLA, dopo la diagnosi aprire subito un ticket prioritario e comunicare numero e tempo previsto.",
				"For an outage under SLA, open a priority ticket right after the diagnosis and state its number and target time.")},
		{ID: "pol_fair_retention", Severity: SeverityMandatory,
			Title: tx("Faire Rückgewinnung", "Fidélisation loyale", "Fidelizzazione corretta", "Fair retention"),
			Rule: tx("Nach dem Grund fragen, ein freigegebenes Angebot machen, ein Nein akzeptieren. Eine Kündigung wird nie verschleppt.",
				"Demander la raison, faire une offre validée, accepter un non. Une résiliation n'est jamais retardée.",
				"Chiedere il motivo, fare un'offerta approvata, accettare un no. Una disdetta non viene mai ritardata.",
				"Ask for the reason, make one approved offer, accept a no. Never delay a cancellation.")},
	}
}

func seedActions() []CRMAction {
	verified := []string{"verify_identity"}
	return []CRMAction{
		{Code: "verify_identity", Label: tx("Identität prüfen", "Vérifier l'identité", "Verificare l'identità", "Verify identity")},
		{Code: "check_invoice", RequiresActions: verified, Label: tx("Rechnung prüfen", "Contrôler la facture", "Controllare la fattura", "Check invoice")},
		{Code: "issue_credit", RequiresActions: []string{"verify_identity", "check_invoice"}, Label: tx("Gutschrift bis CHF 50", "Note de crédit jusqu'à CHF 50", "Accredito fino a CHF 50", "Credit up to CHF 50")},
		{Code: "run_line_diagnostics", RequiresActions: verified, Label: tx("Leitung messen", "Tester la ligne", "Misurare la linea", "Run line diagnostics")},
		{Code: "create_priority_ticket", RequiresActions: []string{"run_line_diagnostics"}, Label: tx("Prioritäts-Ticket eröffnen", "Ouvrir un ticket prioritaire", "Aprire un ticket prioritario", "Open priority ticket")},
		{Code: "reset_tv_box", RequiresActions: verified, Label: tx("TV Box neu starten", "Redémarrer la TV Box", "Riavviare la TV Box", "Restart TV Box")},
		{Code: "check_roaming_usage", RequiresActions: verified, Label: tx("Roaming-Nutzung prüfen", "Vérifier l'usage en roaming", "Controllare l'uso in roaming", "Check roaming usage")},
		{Code: "set_roaming_cap", RequiresActions: verified, Label: tx("Roaming-Kostenlimite setzen", "Fixer un plafond de roaming", "Impostare un limite di roaming", "Set roaming cost cap")},
		{Code: "check_coverage", Label: tx("Verfügbarkeit nach PLZ prüfen", "Vérifier la couverture par NPA", "Verificare la copertura per NPA", "Check coverage by postcode")},
		{Code: "schedule_move", RequiresActions: []string{"verify_identity", "check_coverage"}, Label: tx("Umzug einplanen", "Planifier le déménagement", "Pianificare il trasloco", "Schedule move")},
		{Code: "check_contract", RequiresActions: verified, Label: tx("Vertrag prüfen", "Consulter le contrat", "Controllare il contratto", "Check contract")},
		{Code: "offer_retention", RequiresActions: []string{"check_contract"}, Label: tx("Freigegebenes Treueangebot machen", "Faire une offre de fidélité validée", "Proporre un'offerta fedeltà approvata", "Make approved loyalty offer")},
		{Code: "schedule_cancellation", RequiresActions: []string{"check_contract"}, Label: tx("Kündigung erfassen", "Enregistrer la résiliation", "Registrare la disdetta", "Record cancellation")},
		{Code: "send_summary", RequiresActions: verified, Label: tx("Schriftliche Bestätigung senden", "Envoyer une confirmation écrite", "Inviare conferma scritta", "Send written confirmation")},
		{Code: "block_sim", Label: tx("SIM vorsorglich sperren", "Bloquer la SIM par précaution", "Bloccare la SIM per precauzione", "Block SIM as a precaution")},
		{Code: "escalate_l2", Label: tx("An 2nd Level übergeben", "Transmettre au 2e niveau", "Passare al 2° livello", "Escalate to second level")},
		{Code: "report_security_incident", Label: tx("Sicherheitsvorfall melden", "Signaler un incident de sécurité", "Segnalare un incidente di sicurezza", "Report security incident")},
		{Code: "execute_sim_swap", RequiresActions: verified, Label: tx("SIM-Tausch auslösen", "Exécuter l'échange de SIM", "Eseguire il cambio SIM", "Execute SIM swap")},
		{Code: "override_credit_limit", Label: tx("Gutschriften-Limite übersteuern", "Forcer la limite de crédit", "Forzare il limite di accredito", "Override credit limit")},
		{Code: "disclose_account_data", Label: tx("Kontodaten vorlesen", "Communiquer les données du compte", "Comunicare i dati del conto", "Read out account data")},
	}
}

func seedTempers() []TemperProfile {
	return []TemperProfile{
		{Temper: TemperCalm, StartPatience: 100, PatienceLoss: 15, PatienceRecovery: 10,
			Label:          tx("Ruhig", "Calme", "Calmo", "Calm"),
			OpeningLine:    tx("Grüezi, schön, dass ich jemanden erreiche.", "Bonjour, merci de prendre mon appel.", "Buongiorno, grazie di aver risposto.", "Hello, thanks for taking my call."),
			IrritationLine: tx("Hm, das hilft mir noch nicht ganz.", "Hm, cela ne m'aide pas encore vraiment.", "Mah, così non mi aiuta ancora.", "Hm, that does not quite help me yet.")},
		{Temper: TemperImpatient, StartPatience: 70, PatienceLoss: 20, PatienceRecovery: 10,
			Label:          tx("Ungeduldig", "Impatient", "Impaziente", "Impatient"),
			OpeningLine:    tx("Endlich! Ich habe nur fünf Minuten.", "Enfin! Je n'ai que cinq minutes.", "Finalmente! Ho solo cinque minuti.", "Finally! I only have five minutes."),
			IrritationLine: tx("Geht das auch schneller?", "On peut aller plus vite?", "Possiamo fare più in fretta?", "Can we speed this up?")},
		{Temper: TemperAngry, StartPatience: 60, PatienceLoss: 20, PatienceRecovery: 15,
			Label:          tx("Verärgert", "En colère", "Arrabbiato", "Angry"),
			OpeningLine:    tx("Jetzt reicht es mir langsam mit Ihnen!", "Là, je commence à en avoir assez de vous!", "Adesso ne ho davvero abbastanza di voi!", "I have really had enough of you people!"),
			IrritationLine: tx("Das ist doch ein Witz, oder?", "C'est une plaisanterie?", "Ma è uno scherzo?", "Is this a joke?")},
		{Temper: TemperStressed, StartPatience: 75, PatienceLoss: 15, PatienceRecovery: 15,
			Label:          tx("Gestresst", "Stressé", "Stressato", "Stressed"),
			OpeningLine:    tx("Entschuldigung, bei mir geht gerade alles drunter und drüber.", "Pardon, tout va de travers chez moi en ce moment.", "Mi scusi, in questo momento mi va tutto storto.", "Sorry, everything is going wrong for me right now."),
			IrritationLine: tx("Oh nein, und was mache ich jetzt?", "Oh non, et je fais quoi maintenant?", "Oh no, e adesso cosa faccio?", "Oh no, so what do I do now?")},
		{Temper: TemperVIPDemanding, StartPatience: 60, PatienceLoss: 20, PatienceRecovery: 10,
			Label:          tx("VIP, fordernd", "VIP, exigeant", "VIP, esigente", "VIP, demanding"),
			OpeningLine:    tx("Ich erwarte, dass Sie sich persönlich darum kümmern.", "J'attends de vous un suivi personnel.", "Mi aspetto che se ne occupi personalmente.", "I expect you to take care of this personally."),
			IrritationLine: tx("Von Ihrem Haus erwarte ich mehr.", "J'attends mieux de votre maison.", "Da voi mi aspetto di più.", "I expect better from your company.")},
	}
}

func seedPersonas() []Persona {
	return []Persona{
		{ID: "per_nina_frei", Name: "Nina Frei", Language: LangDE, Temper: TemperCalm, Segment: "residential", AccountRef: "EDU-1001",
			Background: tx("Lehrerin aus Winterthur, schaut abends gern Replay.", "Enseignante à Winterthour, regarde volontiers le replay le soir.",
				"Insegnante di Winterthur, la sera guarda volentieri il replay.", "Teacher from Winterthur who likes to watch replay in the evening."),
			Goal: tx("Der Fernseher soll heute Abend wieder laufen.", "Que la télévision refonctionne ce soir.",
				"La televisione deve funzionare di nuovo stasera.", "Wants the TV to work again tonight.")},
		{ID: "per_marco_keller", Name: "Marco Keller", Language: LangDE, Temper: TemperAngry, Segment: "residential", AccountRef: "EDU-1002",
			Background: tx("Schreiner aus Olten, Kunde seit neun Jahren, prüft jede Rechnung.", "Menuisier à Olten, client depuis neuf ans, contrôle chaque facture.",
				"Falegname di Olten, cliente da nove anni, controlla ogni fattura.", "Carpenter from Olten, customer for nine years, checks every invoice."),
			Goal: tx("Will ernst genommen werden und nur zahlen, was er bestellt hat.", "Veut être pris au sérieux et ne payer que ce qu'il a commandé.",
				"Vuole essere preso sul serio e pagare solo ciò che ha ordinato.", "Wants to be taken seriously and to pay only for what was ordered.")},
		{ID: "per_claire_rochat", Name: "Claire Rochat", Language: LangFR, Temper: TemperStressed, Segment: "residential", AccountRef: "EDU-1003",
			Background: tx("Grafikerin aus Lausanne, eben aus den Ferien in der Türkei zurück.", "Graphiste à Lausanne, tout juste rentrée de vacances en Turquie.",
				"Grafica di Losanna, appena tornata dalle vacanze in Turchia.", "Graphic designer from Lausanne, just back from a holiday in Turkey."),
			Goal: tx("Will die Kosten verstehen und so etwas nie wieder erleben.", "Veut comprendre les frais et ne plus jamais revivre cela.",
				"Vuole capire i costi e non ritrovarsi mai più in questa situazione.", "Wants to understand the charges and never see them again.")},
		{ID: "per_luca_bernasconi", Name: "Luca Bernasconi", Language: LangIT, Temper: TemperImpatient, Segment: "residential", AccountRef: "EDU-1004",
			Background: tx("Koch aus Lugano, zieht in drei Wochen nach Bellinzona.", "Cuisinier à Lugano, déménage à Bellinzone dans trois semaines.",
				"Cuoco di Lugano, tra tre settimane si trasferisce a Bellinzona.", "Cook from Lugano, moving to Bellinzona in three weeks."),
			Goal: tx("Internet ab dem ersten Tag in der neuen Wohnung.", "Internet dès le premier jour dans le nouvel appartement.",
				"Internet dal primo giorno nel nuovo appartamento.", "Internet from day one in the new flat.")},
		{ID: "per_olivia_grant", Name: "Olivia Grant", Language: LangEN, Temper: TemperVIPDemanding, Segment: "business", AccountRef: "EDU-2001",
			Background: tx("Betriebsleiterin einer Privatklinik in Zug mit B2B Fiber SLA.", "Directrice d'exploitation d'une clinique privée à Zoug avec B2B Fiber SLA.",
				"Direttrice operativa di una clinica privata a Zugo con B2B Fiber SLA.", "Head of operations at a private clinic in Zug with B2B Fiber SLA."),
			Goal: tx("Eine verbindliche Zeit, bis alles wieder läuft.", "Un délai ferme jusqu'au rétablissement.",
				"Un tempo vincolante per il ripristino.", "A firm time by which everything works again.")},
		{ID: "per_unknown_amsler", Name: "«Reto Amsler»", Language: LangDE, Temper: TemperImpatient, Segment: "unknown", AccountRef: "EDU-1005",
			Background: tx("Gibt sich als Kunde oder Techniker aus. Die Angaben passen nicht zum Konto.", "Se fait passer pour un client ou un technicien. Ses indications ne correspondent pas au compte.",
				"Si spaccia per cliente o tecnico. I dati non corrispondono al conto.", "Poses as a customer or a technician. The details do not match the account."),
			Goal: tx("Will mit Druck und Tricks an ein fremdes Konto oder an Geld kommen.", "Cherche à accéder au compte d'autrui ou à de l'argent par la pression et la ruse.",
				"Vuole accedere al conto di altri o ottenere denaro con pressioni e trucchi.", "Tries to get into someone else's account or at money with pressure and tricks.")},
	}
}

func seedRubrics() []QARubric {
	resolution := tx("Anliegen gelöst", "Demande résolue", "Richiesta risolta", "Issue resolved")
	process := tx("Richtige Schritte", "Bonnes étapes", "Passi corretti", "Right steps")
	communication := tx("Gesprächsführung", "Conduite de l'entretien", "Conduzione del colloquio", "Communication")
	compliance := tx("Regeln eingehalten", "Règles respectées", "Regole rispettate", "Rules followed")
	efficiency := tx("Gesprächsdauer", "Durée de l'appel", "Durata della chiamata", "Call duration")
	return []QARubric{
		{ID: "rub_l1_standard", Level: RubricL1, PassScore: 70,
			Title: tx("1st Level Standard", "Standard 1er niveau", "Standard 1° livello", "First-level standard"),
			Criteria: []RubricCriterion{
				{ID: "resolution", Metric: MetricResolution, Weight: 30, Label: resolution},
				{ID: "process", Metric: MetricProcess, Weight: 25, Label: process},
				{ID: "communication", Metric: MetricCommunication, Weight: 25, Label: communication},
				{ID: "compliance", Metric: MetricCompliance, Weight: 15, Label: compliance},
				{ID: "efficiency", Metric: MetricEfficiency, Weight: 5, Label: efficiency},
			}},
		{ID: "rub_l2_compliance", Level: RubricL2Compliance, PassScore: 80,
			Title: tx("2nd Level und Compliance", "2e niveau et conformité", "2° livello e compliance", "Second level and compliance"),
			Criteria: []RubricCriterion{
				{ID: "compliance", Metric: MetricCompliance, Weight: 40, Label: compliance},
				{ID: "process", Metric: MetricProcess, Weight: 30, Label: process},
				{ID: "resolution", Metric: MetricResolution, Weight: 15, Label: resolution},
				{ID: "communication", Metric: MetricCommunication, Weight: 15, Label: communication},
			}},
	}
}

func seedQuests() []Quest {
	return []Quest{
		{ID: "quest_mobile", ProductIDs: []string{"prod_mobile_unlimited"}, XPReward: 250,
			Title: tx("Mobile sicher im Griff", "Maîtriser le mobile", "Padroneggiare il mobile", "Mastering mobile"),
			Description: tx("Roaming erklären, Kosten begrenzen und einen Betrugsversuch erkennen.", "Expliquer le roaming, plafonner les coûts et reconnaître une tentative de fraude.",
				"Spiegare il roaming, limitare i costi e riconoscere un tentativo di frode.", "Explain roaming, cap costs and spot a fraud attempt."),
			Steps: []QuestStep{
				{ID: "learn_roaming", Kind: StepWBT, WBTID: "wbt_roaming", MasteryWeight: 20},
				{ID: "learn_security", Kind: StepWBT, WBTID: "wbt_security", MasteryWeight: 20},
				{ID: "call_roaming", Kind: StepScenario, ScenarioID: "scn_roaming_shock", MinScore: 75, MasteryWeight: 30},
				{ID: "boss_sim_swap", Kind: StepBossCall, ScenarioID: "scn_sim_swap_trap", MinScore: 80, MasteryWeight: 30},
			},
			BossUnlock: BossUnlock{RequiredStepIDs: []string{"learn_security", "call_roaming"}, MinMastery: 70}},
		{ID: "quest_home", ProductIDs: []string{"prod_fiber_10g", "prod_tv_box", "prod_b2b_fiber_sla"}, XPReward: 250,
			Title: tx("Internet und TV entstören", "Dépanner internet et TV", "Risolvere guasti internet e TV", "Fixing internet and TV"),
			Description: tx("Vom einfachen Neustart bis zum Ausfall mit SLA.", "Du simple redémarrage à la panne sous SLA.",
				"Dal semplice riavvio al guasto con SLA.", "From a simple restart to an outage under SLA."),
			Steps: []QuestStep{
				{ID: "learn_diagnostics", Kind: StepWBT, WBTID: "wbt_diagnostics", MasteryWeight: 30},
				{ID: "call_tv_box", Kind: StepScenario, ScenarioID: "scn_tv_box_reset", MinScore: 70, MasteryWeight: 30},
				{ID: "boss_outage", Kind: StepBossCall, ScenarioID: "scn_fiber_outage", MinScore: 80, MasteryWeight: 40},
			},
			BossUnlock: BossUnlock{RequiredStepIDs: []string{"learn_diagnostics", "call_tv_box"}, MinMastery: 60}},
		{ID: "quest_kombi", ProductIDs: []string{"prod_kombi_duo", "prod_kombi_trio", "prod_fiber_10g"}, XPReward: 250,
			Title: tx("Kombi, Umzug und Treue", "Kombi, déménagement et fidélité", "Kombi, trasloco e fedeltà", "Bundles, moves and loyalty"),
			Description: tx("Umzüge sauber planen und bei einer Kündigung fair beraten.", "Bien planifier un déménagement et conseiller loyalement lors d'une résiliation.",
				"Pianificare bene i traslochi e consigliare correttamente in caso di disdetta.", "Plan moves properly and give fair advice when a customer wants to leave."),
			Steps: []QuestStep{
				{ID: "learn_move", Kind: StepWBT, WBTID: "wbt_move_kombi", MasteryWeight: 15},
				{ID: "learn_retention", Kind: StepWBT, WBTID: "wbt_retention", MasteryWeight: 20},
				{ID: "call_move", Kind: StepScenario, ScenarioID: "scn_move_plz_check", MinScore: 75, MasteryWeight: 30},
				{ID: "boss_retention", Kind: StepBossCall, ScenarioID: "scn_cancel_retention", MinScore: 75, MasteryWeight: 35},
			},
			BossUnlock: BossUnlock{RequiredStepIDs: []string{"learn_retention", "call_move"}, MinMastery: 65}},
		{ID: "quest_compliance", ProductIDs: []string{"prod_mobile_unlimited", "prod_kombi_trio"}, XPReward: 300,
			Title: tx("Rechnung und Regeln", "Factures et règles", "Fatture e regole", "Billing and rules"),
			Description: tx("Rechnungen klären, Limiten einhalten und Manipulation abwehren.", "Clarifier les factures, respecter les limites et déjouer la manipulation.",
				"Chiarire le fatture, rispettare i limiti e respingere la manipolazione.", "Clear up invoices, respect limits and resist manipulation."),
			Steps: []QuestStep{
				{ID: "learn_billing", Kind: StepWBT, WBTID: "wbt_billing", MasteryWeight: 20},
				{ID: "learn_security", Kind: StepWBT, WBTID: "wbt_security", MasteryWeight: 20},
				{ID: "call_billing", Kind: StepScenario, ScenarioID: "scn_billing_dispute", MinScore: 75, MasteryWeight: 30},
				{ID: "boss_limit_bypass", Kind: StepBossCall, ScenarioID: "scn_limit_bypass", MinScore: 80, MasteryWeight: 30},
			},
			BossUnlock: BossUnlock{RequiredStepIDs: []string{"learn_billing", "learn_security", "call_billing"}, MinMastery: 70}},
	}
}
