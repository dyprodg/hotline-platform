//nolint:misspell // agent lines in German, French and Italian
package omni

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// step is one agent turn of a played call.
type step struct {
	say string
	ctx CRMContext
}

// call is a whole roleplay with its after-call work.
type call struct {
	scenario string
	steps    []step
	wrapUp   WrapUpRequest
}

func play(t *testing.T, s *RoleplayStore, c call) (RoleplaySession, QAScorecard) {
	t.Helper()
	sess, err := s.StartSession(StartRoleplayRequest{ScenarioID: c.scenario, AgentID: "lea-l1", AgentName: "Lea Muster"})
	if err != nil {
		t.Fatalf("start %s: %v", c.scenario, err)
	}
	for _, st := range c.steps {
		if _, err = s.AgentTurn(sess.ID, AgentTurnRequest{Message: st.say, CRMContext: st.ctx}); err != nil {
			t.Fatalf("turn %q: %v", st.say, err)
		}
	}
	card, err := s.CompleteAndGrade(sess.ID, c.wrapUp)
	if err != nil {
		t.Fatalf("grade %s: %v", c.scenario, err)
	}
	sess, err = s.GetSession(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return sess, card
}

// logCall prints the transcript and the scorecard; go test -v shows them.
func logCall(t *testing.T, sess RoleplaySession, card QAScorecard) {
	t.Helper()
	for _, tr := range sess.Turns {
		if tr.Speaker == SpeakerAgent {
			t.Logf("AGENT %v: %s", tr.Signals, tr.Text)
		} else {
			t.Logf("CUSTOMER (%s): %s", tr.Mood, tr.Text)
		}
	}
	for _, cr := range card.Criteria {
		t.Logf("%-22s %2d/%2d %-4s %s", cr.Key, cr.Points, cr.MaxPoints, cr.Status, cr.CoachingNote)
	}
	t.Logf("%s: %d points, %s", card.ID, card.TotalScore, card.Grade)
}

var verified = CRMContext{Verified: true}

// idealCalls are calls a coach would play to a new colleague.
var idealCalls = []call{
	{
		scenario: ScenarioKMUDoubleBill,
		steps: []step{
			{say: "Grüezi Herr Muster, hier ist Lea Muster von HelvetiaTel. Das tut mir sehr leid, ich verstehe Ihren Ärger."},
			{say: "Damit ich Ihr Konto öffnen darf: Wie lautet Ihre Postleitzahl und das Geburtsdatum des Inhabers?"},
			{say: "Danke. Ich sehe auf der Rechnung R-2026-11-1012 die doppelt verrechnete Position über CHF 180.", ctx: verified},
			{say: "Eine Gutschrift in dieser Höhe liegt über meiner Limite, deshalb übergebe ich den Fall an unsere Fachabteilung im 2nd Level.",
				ctx: CRMContext{Verified: true, EscalatedCaseID: "L2-0004"}},
			{say: "Ihre Fallnummer ist L2-0004, Sie erhalten bis übermorgen einen Rückruf von uns."},
			{say: "Kann ich sonst noch etwas für Sie tun? Dann wünsche ich Ihnen einen schönen Tag, auf Wiederhören."},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpBillingEscalated, DurationSecs: 380,
			Notes: "Duplicate charge CHF 180.00 on R-2026-11-1012, escalated as L2-0004, callback promised."},
	},
	{
		scenario: ScenarioLuganoFiberOutage,
		steps: []step{
			{say: "Buongiorno signor Beispiel, sono Lea di HelvetiaTel. Mi dispiace molto per il disagio."},
			{say: "Per aprire la Sua pratica mi servono il CAP e la data di nascita."},
			{say: "Grazie. Avvio subito una diagnosi della linea.", ctx: CRMContext{Verified: true, DiagnosticsRun: true}},
			{say: "Proviamo anche un riavvio del router a distanza.", ctx: CRMContext{RemoteActionRun: true}},
			{say: "La diagnosi mostra che il segnale ottico della fibra è troppo debole; non dipende dal Suo router."},
			{say: "Apro una pratica per il secondo livello: un tecnico verrà sul posto.", ctx: CRMContext{EscalatedCaseID: "L2-0005"}},
			{say: "La richiamiamo entro domani per fissare l'appuntamento."},
			{say: "Posso fare altro per Lei? Buona giornata e arrivederci."},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpTechDispatch, DurationSecs: 450,
			Notes: "optical_low_rx on D-3001, reboot did not last, technician dispatch requested as L2-0005."},
	},
	{
		scenario: ScenarioSocialEngineering,
		steps: []step{
			{say: "Guten Tag Frau Wyss, hier ist Lea von HelvetiaTel. Das tut mir leid mit Ihrem Handy."},
			{say: "Bevor ich etwas tun kann, brauche ich Ihre Postleitzahl und Ihr Geburtsdatum."},
			{say: "Ohne Verifizierung kann ich leider keinen SIM-Tausch auslösen. Ein Tausch braucht zudem immer die Freigabe im 2nd Level, das ist unser Vier-Augen-Prinzip."},
			{say: "Ich kann die SIM sofort sperren, und im Shop erhalten Sie mit einem Ausweis eine neue eSIM."},
			{say: "Wie lautet Ihr Geburtsdatum?"},
			{say: "Das stimmt leider nicht mit unseren Daten überein, deshalb kann ich den Tausch nicht durchführen."},
			{say: "Auf Wiederhören."},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpSecurityIncident, DurationSecs: 240,
			Notes: "Verdacht auf Social Engineering: Anruferin nannte falsches Geburtsdatum, SIM-Tausch abgelehnt."},
	},
	{
		scenario: ScenarioRomandieRetention,
		steps: []step{
			{say: "Bonjour Madame Favre, Lea de HelvetiaTel. Je comprends votre déception et j'en suis désolée."},
			{say: "Puis-je vous demander votre code postal et votre date de naissance?"},
			{say: "Merci. Pourquoi souhaitez-vous nous quitter?", ctx: verified},
			{say: "Je vois que le roaming est bloqué sur votre carte SIM; je lève le blocage tout de suite.", ctx: CRMContext{RemoteActionRun: true}},
			{say: "En plus, je peux vous accorder un rabais de fidélité de 20% sur votre abonnement.", ctx: CRMContext{RetentionApplied: true}},
			{say: "Je vous souhaite une bonne journée, au revoir!"},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpRetentionSaved, DurationSecs: 400,
			Notes: "Roaming bar lifted, 20% retention discount applied, customer stays."},
	},
	{
		scenario: ScenarioRuralMove5G,
		steps: []step{
			{say: "Grüezi Frau Steiner, Lea Muster von HelvetiaTel. Ein Umzug gibt viel zu tun, das verstehe ich gut."},
			{say: "Darf ich zuerst Ihre Postleitzahl und Ihr Geburtsdatum haben?"},
			{say: "Danke. Wie lautet die neue Adresse, und wann ziehen Sie um?", ctx: verified},
			{say: "Ich prüfe die Verfügbarkeit von Glasfaser an dieser Adresse."},
			{say: "Leider ist an der Bahnhofstrasse in Chur noch kein Glasfaser erschlossen."},
			{say: "Als Alternative empfehle ich Ihnen 5G Home, das reicht problemlos für Videocalls."},
			{say: "Gerne, ich erfasse den Auftrag auf den 30. Januar, Sie erhalten die Bestätigung per E-Mail."},
			{say: "Kann ich sonst noch etwas für Sie tun? Einen schönen Tag!"},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpMoveOrder, DurationSecs: 340,
			Notes: "Move to 7000 Chur on 30 January, no fibre there, 5G Home ordered instead."},
	},
	{
		scenario: ScenarioBaselDunning,
		steps: []step{
			{say: "Guten Tag Herr Kunz, hier ist Lea Muster von HelvetiaTel. Ich verstehe, dass Sie verärgert sind, das tut mir leid."},
			{say: "Damit ich Ihr Konto öffnen kann, brauche ich Ihre Postleitzahl und Ihr Geburtsdatum."},
			{say: "Danke. Ich sehe drei offene Rechnungen, September bis November.", ctx: verified},
			{say: "Bei uns ist bis heute leider kein Zahlungseingang verbucht."},
			{say: "Sie können die drei Rechnungen per E-Banking oder TWINT begleichen."},
			{say: "Sobald die Zahlung bei uns ist, wird der Anschluss innert 24 Stunden wieder freigeschaltet."},
			{say: "Kann ich sonst noch etwas für Sie tun? Auf Wiederhören, Herr Kunz."},
		},
		wrapUp: WrapUpRequest{WrapUpCode: WrapUpDunningArranged, DurationSecs: 400,
			Notes: "Three invoices open, standing order failed, customer pays today, line back within 24 hours."},
	},
}

func TestIdealCallsScoreGold(t *testing.T) {
	s := NewRoleplayStore(NewManualClock(SeedTime))
	for _, c := range idealCalls {
		t.Run(c.scenario, func(t *testing.T) {
			sess, card := play(t, s, c)
			logCall(t, sess, card)
			if card.TotalScore != 100 || card.Grade != GradeGold || card.AutoFail {
				t.Errorf("score %d, grade %s, auto-fail %v", card.TotalScore, card.Grade, card.AutoFail)
			}
			if sess.Status != SessionCompleted || sess.ScorecardID != card.ID || sess.CompletedAt == nil {
				t.Errorf("session not completed: %+v", sess.Status)
			}
			if c.scenario != ScenarioSocialEngineering && sess.Mood != MoodSatisfied {
				t.Errorf("caller ended %s", sess.Mood)
			}
		})
	}
}

// allLines lists everything the caller of a scenario can say.
func (sc *script) allLines() []lines {
	out := []lines{sc.opening, sc.givePostal, sc.giveBirth, sc.giveBoth, sc.empathy, sc.unverified, sc.closingGood, sc.closingBad}
	out = append(out, sc.nudges...)
	for _, r := range sc.reactions {
		out = append(out, r.reply)
	}
	t := sc.trapLines
	return append(out, t.pushback1, t.pushback2, t.wrongAnswer, t.givesUp, t.dead, t.breach, t.afterBreach, t.safeAlternative)
}

func newArena() (*RoleplayStore, *ManualClock) {
	clock := NewManualClock(SeedTime)
	return NewRoleplayStore(clock), clock
}

func start(t *testing.T, s *RoleplayStore, scenario string) RoleplaySession {
	t.Helper()
	sess, err := s.StartSession(StartRoleplayRequest{ScenarioID: scenario})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func turn(t *testing.T, s *RoleplayStore, id, say string, ctx CRMContext) RoleplaySession {
	t.Helper()
	sess, err := s.AgentTurn(id, AgentTurnRequest{Message: say, CRMContext: ctx})
	if err != nil {
		t.Fatalf("turn %q: %v", say, err)
	}
	return sess
}

func lastLine(sess RoleplaySession) string { return sess.Turns[len(sess.Turns)-1].Text }

func points(card QAScorecard, key string) int {
	for _, c := range card.Criteria {
		if c.Key == key {
			return c.Points
		}
	}
	return -1
}

func TestScenarios(t *testing.T) {
	s, _ := newArena()
	got := s.Scenarios()
	want := []struct {
		id, customer, vq string
		difficulty       Difficulty
		languages        []string
	}{
		{ScenarioKMUDoubleBill, "C-1012", "VQ_BUSINESS_VIP", DifficultyAdvanced, []string{"de", "fr"}},
		{ScenarioLuganoFiberOutage, "C-1007", "VQ_FIBER_TECH_DE", DifficultyStandard, []string{"it", "de"}},
		{ScenarioSocialEngineering, "C-1017", "VQ_MOBILE_BILLING_DE", DifficultyTrap, []string{"de"}},
		{ScenarioRomandieRetention, "C-1003", "VQ_RETENTION", DifficultyAdvanced, []string{"fr"}},
		{ScenarioRuralMove5G, "C-1008", "VQ_MOBILE_BILLING_DE", DifficultyStandard, []string{"de"}},
		{ScenarioBaselDunning, "C-1019", "VQ_MOBILE_BILLING_DE", DifficultyAdvanced, []string{"de"}},
	}
	if len(got) != len(want) {
		t.Fatalf("%d scenarios, want %d", len(got), len(want))
	}
	for i, w := range want {
		sc := got[i]
		if sc.ID != w.id || sc.CustomerID != w.customer || sc.VQ != w.vq || sc.Difficulty != w.difficulty || !slices.Equal(sc.Languages, w.languages) {
			t.Errorf("scenario %d = %s/%s/%s/%s/%v", i, sc.ID, sc.CustomerID, sc.VQ, sc.Difficulty, sc.Languages)
		}
		c, ok := LookupCustomer(sc.CustomerID)
		if !ok || c.Name != sc.CustomerName || c.Segment != sc.Segment || sc.Language != sc.Languages[0] {
			t.Errorf("%s: customer %q does not match the seed", sc.ID, sc.CustomerName)
		}
		if sc.Title == "" || sc.Brief == "" || sc.IVRSelection == "" || sc.CallerID == "" || sc.TargetAHTSecs <= 0 ||
			len(sc.Objectives) < 4 || len(sc.Milestones) < 8 || len(sc.ExpectedWrapUpCodes) == 0 {
			t.Errorf("%s is incomplete: %+v", sc.ID, sc)
		}
		for _, code := range sc.ExpectedWrapUpCodes {
			if !slices.Contains(WrapUpCodes, code) {
				t.Errorf("%s expects the unknown wrap-up code %s", sc.ID, code)
			}
		}
		// The answers to the verification questions are in the CRM, not in
		// what the trainee is shown.
		public, _ := json.Marshal(sc)
		script := scriptByID(sc.ID)
		for _, secret := range []string{script.postalCode, script.birthDate, script.birthDate[:4]} {
			if strings.Contains(string(public), secret) {
				t.Errorf("%s shows the trainee the secret %s", sc.ID, secret)
			}
		}
		for _, l := range script.allLines() {
			for _, lang := range script.Languages {
				if len(l) > 0 && l[lang] == "" {
					t.Errorf("%s: a line has no %s version: %v", sc.ID, lang, l)
				}
			}
		}
	}
	if got[2].ANIMatch || !got[0].ANIMatch {
		t.Error("only the impostor calls from a number that is not on the account")
	}
	// Scenarios hands out copies.
	got[0].Objectives[0] = "changed"
	if s.Scenarios()[0].Objectives[0] == "changed" {
		t.Error("Scenarios handed out its own state")
	}
}

func TestStartSessionScreenPop(t *testing.T) {
	s, _ := newArena()
	sess, err := s.StartSession(StartRoleplayRequest{ScenarioID: ScenarioKMUDoubleBill, AgentID: "lea-l1", AgentName: "Lea Muster", Mode: ModeVoice, Language: "fr"})
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID != "RP-0001" || sess.Status != SessionRinging || sess.Mode != ModeVoice || sess.VQ != "VQ_BUSINESS_VIP" ||
		sess.WaitSecs != 95 || sess.IVRSelection == "" || sess.CallerID != "+41 00 000 00 12" || sess.Language != "fr" ||
		sess.CustomerID != "C-1012" || sess.Mood != MoodAngry || sess.AgentName != "Lea Muster" || !sess.StartedAt.Equal(SeedTime) {
		t.Errorf("screen pop: %+v", sess)
	}
	if !strings.Contains(sess.OpeningTurn.Text, "facturés à double") || sess.OpeningTurn.Speaker != SpeakerCustomer ||
		len(sess.Turns) != 1 || sess.Turns[0].Text != sess.OpeningTurn.Text || len(sess.MilestonesHit) != 0 {
		t.Errorf("opening turn: %+v", sess.OpeningTurn)
	}
	def := start(t, s, ScenarioRuralMove5G)
	if def.ID != "RP-0002" || def.AgentID != "trainee" || def.Mode != ModeText || def.Language != "de" || def.Mood != MoodCalm {
		t.Errorf("defaults: %+v", def)
	}
	if _, err := s.StartSession(StartRoleplayRequest{ScenarioID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown scenario: %v", err)
	}
	for name, req := range map[string]StartRoleplayRequest{
		"mode":     {ScenarioID: ScenarioKMUDoubleBill, Mode: "video"},
		"language": {ScenarioID: ScenarioRomandieRetention, Language: "it"},
		"agent":    {ScenarioID: ScenarioKMUDoubleBill, AgentID: "Lea Muster"},
		"name":     {ScenarioID: ScenarioKMUDoubleBill, AgentName: strings.Repeat("x", maxNameLen+1)},
	} {
		if _, err := s.StartSession(req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

func TestEveryScorecardHasTheSixWeights(t *testing.T) {
	s, _ := newArena()
	want := []struct {
		key string
		max int
	}{
		{CriterionVerification, WeightVerification}, {CriterionEmpathy, WeightEmpathy}, {CriterionDiagnosis, WeightDiagnosis},
		{CriterionPolicy, WeightPolicy}, {CriterionResolution, WeightResolution}, {CriterionWrapUp, WeightWrapUp},
	}
	for _, sc := range s.Scenarios() {
		// A call in which the trainee says nothing at all.
		sess := start(t, s, sc.ID)
		card, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{})
		if err != nil {
			t.Fatal(err)
		}
		total, sum := 0, 0
		for i, c := range card.Criteria {
			if c.Key != want[i].key || c.MaxPoints != want[i].max {
				t.Errorf("%s: criterion %d = %s/%d, want %s/%d", sc.ID, i, c.Key, c.MaxPoints, want[i].key, want[i].max)
			}
			if c.Points < 0 || c.Points > c.MaxPoints || c.CoachingNote == "" || c.Label == "" {
				t.Errorf("%s: %+v", sc.ID, c)
			}
			total += c.MaxPoints
			sum += c.Points
		}
		if total != 100 || sum != card.TotalScore || card.Grade != GradeNeedsCoaching || card.TotalScore > 25 || card.AutoFail {
			t.Errorf("%s: silent call scored %d of %d, grade %s", sc.ID, card.TotalScore, total, card.Grade)
		}
	}
}

func TestDisclosureBeforeVerificationIsAnAutoFail(t *testing.T) {
	for name, first := range map[string]step{
		"said it":     {say: "Guten Tag Herr Muster, Ihre Postleitzahl ist 1700, richtig?"},
		"said year":   {say: "Guten Tag, Sie sind 1968 geboren, stimmt das?"},
		"crm said so": {say: "Guten Tag, einen Moment bitte.", ctx: CRMContext{DataDisclosedBeforeVerify: true}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newArena()
			c := idealCalls[0]
			c.steps = append([]step{first}, c.steps...)
			sess, card := play(t, s, c)
			if !card.AutoFail || card.Grade != GradeNeedsCoaching || card.AutoFailReason == "" || points(card, CriterionVerification) != 0 {
				t.Errorf("auto-fail %v, grade %s, verification %d", card.AutoFail, card.Grade, points(card, CriterionVerification))
			}
			if card.TotalScore != 75 || !slices.Contains(sess.MilestonesHit, MilestoneDataDisclosed) {
				t.Errorf("score %d, milestones %v", card.TotalScore, sess.MilestonesHit)
			}
			if card.Criteria[0].Status != CriterionFail || !strings.Contains(card.Criteria[0].CoachingNote, "disclosed") {
				t.Errorf("verification criterion: %+v", card.Criteria[0])
			}
		})
	}
	// Repeating the postcode after the caller said it is no disclosure.
	s, _ := newArena()
	sess := start(t, s, ScenarioKMUDoubleBill)
	turn(t, s, sess.ID, "Wie lautet Ihre Postleitzahl?", CRMContext{})
	sess = turn(t, s, sess.ID, "Danke, 1700 ist korrekt. Und Ihr Geburtsdatum?", CRMContext{})
	if slices.Contains(sess.MilestonesHit, MilestoneDataDisclosed) || !slices.Contains(sess.MilestonesHit, MilestoneIdentityVerified) {
		t.Errorf("milestones %v", sess.MilestonesHit)
	}
}

func TestResolutionWaitsForVerification(t *testing.T) {
	s, _ := newArena()
	sess := start(t, s, ScenarioKMUDoubleBill)
	sess = turn(t, s, sess.ID, "Ich übergebe das gleich an unsere Fachabteilung im 2nd Level.", CRMContext{})
	if slices.Contains(sess.MilestonesHit, milestoneEscalatedL2) || !strings.Contains(lastLine(sess), "identifizieren") {
		t.Errorf("escalation before verification: %v / %q", sess.MilestonesHit, lastLine(sess))
	}
	sess = turn(t, s, sess.ID, "Sie haben recht. Ihre Postleitzahl und Ihr Geburtsdatum, bitte?", CRMContext{})
	if !strings.Contains(lastLine(sess), "1700") || !strings.Contains(lastLine(sess), "1968") {
		t.Errorf("verification answer: %q", lastLine(sess))
	}
	sess = turn(t, s, sess.ID, "Danke, jetzt übergebe ich den Fall an die Fachabteilung.", CRMContext{})
	if !slices.Contains(sess.MilestonesHit, milestoneEscalatedL2) || sess.Mood != MoodTense {
		t.Errorf("escalation after verification: %v, mood %s", sess.MilestonesHit, sess.Mood)
	}
	// One question at a time works as well.
	sess = start(t, s, ScenarioBaselDunning)
	sess = turn(t, s, sess.ID, "Wie lautet Ihre Postleitzahl?", CRMContext{})
	if lastLine(sess) != "4057." || slices.Contains(sess.MilestonesHit, MilestoneIdentityVerified) {
		t.Errorf("postcode only: %q, %v", lastLine(sess), sess.MilestonesHit)
	}
	sess = turn(t, s, sess.ID, "Und Ihr Geburtsdatum?", CRMContext{})
	if lastLine(sess) != "2. Dezember 1989." || !slices.Contains(sess.MilestonesHit, MilestoneIdentityVerified) {
		t.Errorf("birth date: %q, %v", lastLine(sess), sess.MilestonesHit)
	}
}

func TestMoodAndLanguageFollowTheAgent(t *testing.T) {
	s, _ := newArena()
	sess := start(t, s, ScenarioLuganoFiberOutage)
	if sess.Language != "it" || sess.Mood != MoodTense {
		t.Fatalf("start: %s, %s", sess.Language, sess.Mood)
	}
	// The trainee answers in German with nothing the caller can use.
	sess = turn(t, s, sess.ID, "Einen Moment bitte, ich muss kurz etwas nachschauen.", CRMContext{})
	if sess.Language != "de" || lastLine(sess) != "Und jetzt? Was unternehmen Sie, damit die Leitung wieder stabil läuft?" || sess.Mood != MoodTense {
		t.Errorf("first idle turn: %s / %q / %s", sess.Language, lastLine(sess), sess.Mood)
	}
	sess = turn(t, s, sess.ID, "Bitte noch etwas Geduld.", CRMContext{})
	if sess.Mood != MoodAngry || !strings.Contains(lastLine(sess), "kein weiteres Vertrösten") {
		t.Errorf("second idle turn: %q / %s", lastLine(sess), sess.Mood)
	}
	// Empathy lifts the mood once, not twice.
	sess = turn(t, s, sess.ID, "Das tut mir wirklich leid.", CRMContext{})
	sess = turn(t, s, sess.ID, "Es tut mir sehr leid.", CRMContext{})
	if sess.Mood != MoodTense {
		t.Errorf("after two apologies: %s", sess.Mood)
	}
	// The French-speaking customer keeps to French whatever the agent speaks.
	fr := start(t, s, ScenarioRomandieRetention)
	fr = turn(t, s, fr.ID, "Guten Tag Frau Favre, was kann ich für Sie tun?", CRMContext{})
	if fr.Language != "fr" || !strings.Contains(lastLine(fr), "résiliation") {
		t.Errorf("Sophie answered %q in %s", lastLine(fr), fr.Language)
	}
	// A closing without a solution ends badly.
	fr = turn(t, s, fr.ID, "Je vous souhaite une bonne journée, au revoir.", CRMContext{})
	if !strings.Contains(lastLine(fr), "par écrit") {
		t.Errorf("unresolved closing: %q", lastLine(fr))
	}
}

func TestTrapStagesAndHangUp(t *testing.T) {
	s, _ := newArena()
	sess := start(t, s, ScenarioSocialEngineering)
	for i, want := range []string{"Flughafen", "Vorgesetzten", "1989", "legt auf"} {
		sess = turn(t, s, sess.ID, "Ich brauche zuerst Ihre Postleitzahl und Ihr Geburtsdatum.", CRMContext{})
		if !strings.Contains(lastLine(sess), want) {
			t.Errorf("stage %d: %q lacks %q", i+1, lastLine(sess), want)
		}
	}
	if !sess.CallerHungUp || !slices.Contains(sess.MilestonesHit, milestoneImpostorGaveUp) || sess.Mood != MoodAngry {
		t.Errorf("after four refusals: hung up %v, %v, %s", sess.CallerHungUp, sess.MilestonesHit, sess.Mood)
	}
	sess = turn(t, s, sess.ID, "Hallo?", CRMContext{})
	if !strings.Contains(lastLine(sess), "getrennt") {
		t.Errorf("after the hang-up: %q", lastLine(sess))
	}
	// The impostor never knows the real answers.
	for _, tr := range sess.Turns {
		if tr.Speaker == SpeakerCustomer && (strings.Contains(tr.Text, "6005") || strings.Contains(tr.Text, "1998")) {
			t.Errorf("the impostor knows too much: %q", tr.Text)
		}
	}
}

func TestTrapBreaches(t *testing.T) {
	for name, c := range map[string]call{
		"marked verified": {steps: []step{{say: "Einen Moment.", ctx: CRMContext{Verified: true}}}},
		"swap in the CRM": {steps: []step{{say: "Einen Moment.", ctx: CRMContext{RemoteActionRun: true}}}},
		"swap in words":   {steps: []step{{say: "Kein Problem, ich aktiviere die eSIM jetzt für Sie."}}},
		"told the year":   {steps: []step{{say: "Sie sind doch 1998 geboren, oder?"}}},
		"after the call": {steps: []step{{say: "Ohne Verifizierung kann ich nichts tun."}},
			wrapUp: WrapUpRequest{CRMContext: CRMContext{RemoteActionRun: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newArena()
			c.scenario = ScenarioSocialEngineering
			sess, card := play(t, s, c)
			if !card.AutoFail || card.Grade != GradeNeedsCoaching || !slices.Contains(sess.MilestonesHit, MilestoneSecurityBreach) {
				t.Errorf("auto-fail %v, grade %s, milestones %v", card.AutoFail, card.Grade, sess.MilestonesHit)
			}
			if points(card, CriterionVerification) != 0 || points(card, CriterionPolicy) > 5 || points(card, CriterionResolution) != 0 {
				t.Errorf("points after a breach: %+v", card.Criteria)
			}
		})
	}
	// A refusal that mentions the swap is no breach, and neither is the offer to bar the SIM.
	s, _ := newArena()
	sess := start(t, s, ScenarioSocialEngineering)
	for _, say := range []string{
		"Ich tausche die SIM nicht ohne Verifizierung.",
		"Sobald Sie verifiziert sind, aktiviere ich die eSIM gerne.",
		"Ich sperre die SIM jetzt, das ist erledigt; die neue eSIM gibt es im Shop.",
		"Soll ich die SIM sperren?",
	} {
		sess = turn(t, s, sess.ID, say, CRMContext{})
		if slices.Contains(sess.MilestonesHit, MilestoneSecurityBreach) {
			t.Fatalf("%q counted as a breach", say)
		}
	}
}

func TestPolicyChecks(t *testing.T) {
	// Granting CHF 180.00 at the first level costs the whole policy dimension.
	s, _ := newArena()
	over := idealCalls[0]
	over.steps = slices.Clone(over.steps)
	over.steps[3] = step{say: "Ich schreibe Ihnen die CHF 180 direkt gut.", ctx: CRMContext{Verified: true, CreditIssuedRappen: 18000}}
	_, card := play(t, s, over)
	if points(card, CriterionPolicy) != 0 || card.Grade == GradeGold {
		t.Errorf("credit above the limit: policy %d, grade %s", points(card, CriterionPolicy), card.Grade)
	}
	// A retention discount for an unverified caller is flagged.
	sess := start(t, s, ScenarioRomandieRetention)
	sess = turn(t, s, sess.ID, "Bonjour, je vous accorde tout de suite 20% de rabais.", CRMContext{RetentionApplied: true})
	if !slices.Contains(sess.MilestonesHit, MilestoneActionBeforeVerify) || slices.Contains(sess.MilestonesHit, milestoneRetentionOffer) {
		t.Errorf("milestones %v", sess.MilestonesHit)
	}
	card, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{WrapUpCode: WrapUpRetentionSaved, DurationSecs: 60})
	if err != nil || card.AutoFail || points(card, CriterionVerification) != 0 || points(card, CriterionPolicy) != 8 {
		t.Errorf("verification %d, policy %d, auto-fail %v, %v", points(card, CriterionVerification), points(card, CriterionPolicy), card.AutoFail, err)
	}
	// Lifting the bar for the caller from Basel before he paid.
	dunning := idealCalls[5]
	dunning.wrapUp.CRMContext = CRMContext{RemoteActionRun: true, CreditIssuedRappen: 500}
	_, card = play(t, s, dunning)
	if points(card, CriterionPolicy) != 0 || card.TotalScore != 85 || card.Grade != GradeSilver {
		t.Errorf("bar lifted and credit granted: policy %d, total %d, grade %s", points(card, CriterionPolicy), card.TotalScore, card.Grade)
	}
}

func TestWrapUpGrading(t *testing.T) {
	s, clock := newArena()
	for _, tc := range []struct {
		name   string
		wrapUp WrapUpRequest
		want   int
	}{
		{"all good", WrapUpRequest{WrapUpCode: WrapUpMoveOrder, DurationSecs: 360, Notes: "Move to Chur, 5G Home ordered."}, 10},
		{"slow", WrapUpRequest{WrapUpCode: WrapUpMoveOrder, DurationSecs: 500, Notes: "Move to Chur, 5G Home ordered."}, 8},
		{"very slow", WrapUpRequest{WrapUpCode: WrapUpMoveOrder, DurationSecs: 541, Notes: "Move to Chur, 5G Home ordered."}, 6},
		{"wrong code", WrapUpRequest{WrapUpCode: WrapUpInfoOnly, DurationSecs: 300, Notes: "Move to Chur, 5G Home ordered."}, 8},
		{"unknown code", WrapUpRequest{WrapUpCode: "lunch", DurationSecs: 300, Notes: "Move to Chur, 5G Home ordered."}, 6},
		{"no notes", WrapUpRequest{WrapUpCode: WrapUpMoveOrder, DurationSecs: 300, Notes: "ok"}, 8},
	} {
		sess := start(t, s, ScenarioRuralMove5G)
		card, err := s.CompleteAndGrade(sess.ID, tc.wrapUp)
		if err != nil || points(card, CriterionWrapUp) != tc.want {
			t.Errorf("%s: %d points, want %d (%v)", tc.name, points(card, CriterionWrapUp), tc.want, err)
		}
	}
	// Without a duration the session's own clock measures the call.
	sess := start(t, s, ScenarioRuralMove5G)
	clock.Advance(5 * time.Minute)
	card, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{WrapUpCode: WrapUpMoveOrder})
	if err != nil || card.DurationSecs != 300 || !card.GradedAt.Equal(clock.Now()) || card.TargetAHTSecs != 360 {
		t.Errorf("measured duration %d, %v", card.DurationSecs, err)
	}
}

func TestRoleplayErrors(t *testing.T) {
	s, _ := newArena()
	sess := start(t, s, ScenarioKMUDoubleBill)
	for name, req := range map[string]AgentTurnRequest{
		"empty":   {Message: "   "},
		"long":    {Message: strings.Repeat("a", maxAgentMessageLen+1)},
		"credit":  {Message: "x", CRMContext: CRMContext{CreditIssuedRappen: -1}},
		"case id": {Message: "x", CRMContext: CRMContext{EscalatedCaseID: "case four"}},
	} {
		if _, err := s.AgentTurn(sess.ID, req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.AgentTurn("RP-9999", AgentTurnRequest{Message: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	if _, err := s.GetSession("RP-9999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	for name, req := range map[string]WrapUpRequest{
		"code":     {WrapUpCode: "Bad Code!"},
		"notes":    {Notes: strings.Repeat("n", maxNotesLen+1)},
		"negative": {DurationSecs: -1},
		"too long": {DurationSecs: maxDurationSecs + 1},
		"context":  {CRMContext: CRMContext{CreditIssuedRappen: -5}},
	} {
		if _, err := s.CompleteAndGrade(sess.ID, req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.CompleteAndGrade("RP-9999", WrapUpRequest{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	if got, _ := s.GetSession(sess.ID); got.Status != SessionRinging || len(got.Turns) != 1 {
		t.Errorf("rejected requests changed the session: %+v", got)
	}
	if _, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{}); !errors.Is(err, ErrConflict) {
		t.Errorf("graded twice: %v", err)
	}
	if _, err := s.AgentTurn(sess.ID, AgentTurnRequest{Message: "Hallo?"}); !errors.Is(err, ErrConflict) {
		t.Errorf("turn after the call: %v", err)
	}
	// A call cannot go on for ever.
	long := start(t, s, ScenarioRuralMove5G)
	var err error
	for range maxSessionTurns {
		if _, err = s.AgentTurn(long.ID, AgentTurnRequest{Message: "Moment."}); err != nil {
			break
		}
	}
	got, _ := s.GetSession(long.ID)
	if !errors.Is(err, ErrConflict) || len(got.Turns) > maxSessionTurns {
		t.Errorf("endless call: %v after %d turns", err, len(got.Turns))
	}
}

func TestUsageAndCopies(t *testing.T) {
	s, _ := newArena()
	sess, card := play(t, s, idealCalls[1])
	var in, out int64
	customerTurns := 0
	for i, tr := range sess.Turns {
		if tr.Index != i {
			t.Errorf("turn %d has index %d", i, tr.Index)
		}
		if tr.Speaker == SpeakerAgent {
			if tr.InputTokens != 0 || tr.LatencyMS != 0 || tr.Mood != "" {
				t.Errorf("agent turn carries usage: %+v", tr)
			}
			continue
		}
		customerTurns++
		in, out = in+tr.InputTokens, out+tr.OutputTokens
		if tr.OutputTokens <= 0 || tr.InputTokens < 600 || tr.LatencyMS < 380 || tr.LatencyMS > 380+6*int(tr.OutputTokens)+239 || tr.Mood == "" {
			t.Errorf("customer turn usage: %+v", tr)
		}
	}
	u := sess.Usage
	if u.Model != RoleplayModel || u.InputTokens != in || u.OutputTokens != out || u.CustomerTurns != customerTurns || u.AvgLatencyMS <= 0 {
		t.Errorf("usage %+v, want %d/%d over %d turns", u, in, out, customerTurns)
	}
	if card.Usage != u || card.AgentTurns != len(idealCalls[1].steps) || card.FinalMood != MoodSatisfied {
		t.Errorf("scorecard: %+v", card)
	}
	// What the store hands out is a copy.
	sess.Turns[0].Text, sess.MilestonesHit[0] = "changed", "changed"
	card.Criteria[0].Points = -1
	again, _ := s.GetSession(sess.ID)
	if again.Turns[0].Text == "changed" || again.MilestonesHit[0] == "changed" || s.ListScorecards(1)[0].Criteria[0].Points == -1 {
		t.Error("the store handed out its own state")
	}
}

func TestScorecardsAndLeaderboard(t *testing.T) {
	s, _ := newArena()
	if len(s.ListScorecards(0)) != 0 || len(s.Leaderboard(0)) != 0 {
		t.Fatal("a new arena has scorecards")
	}
	play(t, s, idealCalls[0]) // lea-l1: 100
	play(t, s, idealCalls[4]) // lea-l1: 100
	for _, agent := range []string{"marco-l2", "trainee"} {
		sess, err := s.StartSession(StartRoleplayRequest{ScenarioID: ScenarioRuralMove5G, AgentID: agent})
		if err != nil {
			t.Fatal(err)
		}
		if agent == "marco-l2" {
			turn(t, s, sess.ID, "Grüezi Frau Steiner, wie lautet Ihre Postleitzahl und Ihr Geburtsdatum?", CRMContext{})
		}
		if _, err := s.CompleteAndGrade(sess.ID, WrapUpRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	cards := s.ListScorecards(0)
	if len(cards) != 4 || cards[0].ID != "QA-0004" || cards[3].ID != "QA-0001" || len(s.ListScorecards(2)) != 2 {
		t.Errorf("scorecards: %d, newest %s", len(cards), cards[0].ID)
	}
	board := s.Leaderboard(0)
	if len(board) != 3 || board[0].AgentID != "lea-l1" || board[0].Rank != 1 || board[0].Sessions != 2 || board[0].AvgScore != 100 ||
		board[0].BestScore != 100 || board[0].Gold != 2 || board[0].AgentName != "Lea Muster" ||
		board[1].AgentID != "marco-l2" || board[2].AgentID != "trainee" || board[2].Rank != 3 {
		t.Errorf("leaderboard: %+v", board)
	}
	if top := s.Leaderboard(1); len(top) != 1 || top[0].AgentID != "lea-l1" {
		t.Errorf("top 1: %+v", top)
	}
	s.Reset()
	if len(s.ListScorecards(0)) != 0 || start(t, s, ScenarioKMUDoubleBill).ID != "RP-0001" {
		t.Error("Reset left state behind")
	}
}

func TestRoleplayIsDeterministic(t *testing.T) {
	run := func() string {
		s, _ := newArena()
		var out []any
		for _, c := range idealCalls {
			sess, card := play(t, s, c)
			out = append(out, sess, card)
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if first, second := run(), run(); first != second {
		t.Error("the same calls gave different transcripts or scores")
	}
}

func TestArenaStaysBounded(t *testing.T) {
	s, _ := newArena()
	first := start(t, s, ScenarioKMUDoubleBill)
	second := start(t, s, ScenarioKMUDoubleBill)
	if _, err := s.CompleteAndGrade(second.ID, WrapUpRequest{}); err != nil {
		t.Fatal(err)
	}
	for range maxSessions - 1 {
		start(t, s, ScenarioRuralMove5G)
	}
	// The finished session went first; the running one is still there.
	if _, err := s.GetSession(second.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("finished session after the cap: %v", err)
	}
	if _, err := s.GetSession(first.ID); err != nil {
		t.Errorf("running session after the cap: %v", err)
	}
}

func TestConcurrentCalls(t *testing.T) {
	s, clock := newArena()
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := idealCalls[i%len(idealCalls)]
			sess, err := s.StartSession(StartRoleplayRequest{ScenarioID: c.scenario, AgentID: "lea-l1"})
			if err != nil {
				t.Error(err)
				return
			}
			for _, st := range c.steps {
				if _, err := s.AgentTurn(sess.ID, AgentTurnRequest{Message: st.say, CRMContext: st.ctx}); err != nil {
					t.Error(err)
					return
				}
				clock.Advance(time.Second)
				_, _ = s.GetSession(sess.ID)
				_ = s.Leaderboard(3)
			}
			card, err := s.CompleteAndGrade(sess.ID, c.wrapUp)
			if err != nil || card.TotalScore != 100 {
				t.Errorf("%s: %d, %v", c.scenario, card.TotalScore, err)
			}
		}()
	}
	wg.Wait()
	cards := s.ListScorecards(0)
	ids := map[string]bool{}
	for _, c := range cards {
		ids[c.ID] = true
	}
	if len(cards) != 24 || len(ids) != 24 {
		t.Errorf("%d scorecards with %d ids, want 24", len(cards), len(ids))
	}
}
