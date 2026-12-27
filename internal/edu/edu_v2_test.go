package edu

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestEngine() (*Engine, *fakeClock) {
	c := newFakeClock()
	return NewEngine(NewStore(), c), c
}

func reasons(ms []AssignedMission) []MissionReason {
	out := []MissionReason{}
	for _, m := range ms {
		if m.Status == MissionOpen {
			out = append(out, m.Reason)
		}
	}
	return out
}

func TestEduSandboxIsIsolated(t *testing.T) {
	e, _ := newTestEngine()
	before := string(must[[]byte](t)(e.store.ExportJSON(HelvetiaTelPackID)))
	a := must[Sandbox](t)(e.CreateSandbox("lrn_a", HelvetiaTelPackID))
	b := must[Sandbox](t)(e.CreateSandbox("lrn_b", HelvetiaTelPackID))
	if a.ID == b.ID || a.TemplateVersion != HelvetiaTelPack().Version || a.ResetCount != 0 || a.State.Accounts == nil {
		t.Fatalf("sandbox = %+v", a)
	}

	// Whatever is done to the copy, template and neighbour stay as they are.
	own := e.sandboxes[a.ID].pack
	own.Scenarios[0].Opening.EN = "changed"
	own.Products[0].KeyFacts[0].DE = "geändert"
	own.Scenarios[0].Turns[0].Keywords.EN[0] = "changed"
	if after := string(must[[]byte](t)(e.store.ExportJSON(HelvetiaTelPackID))); after != before {
		t.Fatal("practising in a sandbox changed the starter pack")
	}
	if e.sandboxes[b.ID].pack.Scenarios[0].Opening.EN == "changed" {
		t.Fatal("two sandboxes share a pack")
	}
	s := must[PracticeSession](t)(e.StartSessionWith("lrn_a", HelvetiaTelPackID, "scn_tv_box_reset", StartOptions{Language: LangEN, SandboxID: a.ID}))
	if !strings.Contains(s.Transcript[0].Text, "changed") || s.SandboxID != a.ID {
		t.Errorf("the call does not play on the sandbox: %+v", s.Transcript)
	}
	must[TurnResult](t)(e.SendTurn(s.ID, "", "verify_identity"))
	a = must[Sandbox](t)(e.GetSandbox(a.ID))
	if a.State.Calls != 1 || len(a.State.Accounts["EDU-1001"]) != 1 || a.State.Accounts["EDU-1001"][0].ActionCode != "verify_identity" {
		t.Errorf("state = %+v", a.State)
	}

	a = must[Sandbox](t)(e.ResetSandbox(a.ID))
	if a.ResetCount != 1 || a.State.Calls != 0 || len(a.State.Accounts) != 0 {
		t.Errorf("after reset = %+v", a)
	}
	if !reflect.DeepEqual(*e.sandboxes[a.ID].pack, HelvetiaTelPack()) {
		t.Error("the reset did not bring the template back")
	}
	// The call from before the reset goes on but leaves no trace.
	must[TurnResult](t)(e.SendTurn(s.ID, "internet", ""))
	must[TurnResult](t)(e.SendTurn(s.ID, "restart", "reset_tv_box"))
	if a = must[Sandbox](t)(e.GetSandbox(a.ID)); len(a.State.Accounts) != 0 {
		t.Errorf("an old call wrote to the reset sandbox: %+v", a.State)
	}

	_, err := e.StartSessionWith("lrn_b", HelvetiaTelPackID, "scn_tv_box_reset", StartOptions{SandboxID: a.ID})
	wantErr(t, err, ErrNotFound) // somebody else's
	_, err = e.GetSandbox("sbx_ghost")
	wantErr(t, err, ErrNotFound)
	_, err = e.CreateSandbox("Anna Muster", HelvetiaTelPackID)
	wantErr(t, err, ErrInvalid)
	_, err = e.CreateSandbox("lrn_a", "pack_ghost")
	wantErr(t, err, ErrNotFound)
	for range maxSandboxesPerLearner {
		must[Sandbox](t)(e.CreateSandbox("lrn_a", HelvetiaTelPackID))
	}
	_, err = e.GetSandbox(a.ID)
	wantErr(t, err, ErrNotFound) // the oldest made room
	must[Sandbox](t)(e.GetSandbox(b.ID))
}

func TestEduRecordingAndMissions(t *testing.T) {
	e, clock := newTestEngine()
	s := must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_billing_dispute", "", LangEN))
	clock.advance(10 * time.Second)
	must[TurnResult](t)(e.SendTurn(s.ID, "Take it", "override_credit_limit")) // forbidden
	clock.advance(10 * time.Second)
	must[TurnResult](t)(e.SendTurnIn(s.ID, "Here is your money", "issue_credit", ModeLive)) // out of order
	clock.advance(time.Duration(s.TargetSeconds) * time.Second)
	fin := must[FinishResult](t)(e.FinishSession(s.ID))

	want := []MissionReason{ReasonForbiddenAction, ReasonOutOfOrder, ReasonMissedRubric, ReasonLowPatience, ReasonTimeOverrun}
	if got := reasons(fin.Missions); !slices.Equal(got, want) {
		t.Fatalf("missions = %v, want %v", got, want)
	}
	for _, m := range fin.Missions {
		lesson := m.Reason != ReasonLowPatience && m.Reason != ReasonTimeOverrun
		if m.ID == "" || m.ScenarioID != "scn_billing_dispute" || (m.WBTID != "") != lesson || len(m.Details) == 0 || m.RecordingID != fin.Session.RecordingID {
			t.Errorf("mission = %+v", m)
		}
	}

	list := must[[]RecordingInfo](t)(e.Recordings("lrn_a", HelvetiaTelPackID))
	if len(list) != 1 || list[0].ID != fin.Session.RecordingID || list[0].Mode != ModeLive || list[0].Passed {
		t.Fatalf("recordings = %+v", list)
	}
	r := must[Recording](t)(e.GetRecording(list[0].ID))
	if len(r.Turns) != 5 || r.Turns[1].AtSecond != 10 || r.Turns[3].AtSecond != 20 {
		t.Fatalf("turns = %+v", r.Turns)
	}
	if first := r.Turns[1]; first.Verdict != VerdictMiss || first.Result != ActionForbidden || first.StepID != "verify" || first.Hint == "" || !slices.Contains(first.WBTIDs, "wbt_billing") {
		t.Errorf("forbidden step = %+v", first)
	}
	if r.Turns[0].Verdict != "" || r.Turns[2].Verdict != "" {
		t.Error("a line of the caller has a verdict")
	}
	if !slices.ContainsFunc(r.Misses, func(i RubricItem) bool { return i.Kind == ItemAction && i.ID == "override_credit_limit" }) || len(r.Coaching) != 3 {
		t.Errorf("misses = %+v, coaching = %v", r.Misses, r.Coaching)
	}
	if raw, _ := json.Marshal(r); strings.Contains(string(raw), "lrn_a") {
		t.Error("a recording names its learner")
	}

	// The same mistakes again do not pile up missions.
	s = must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_billing_dispute", "", LangEN))
	must[TurnResult](t)(e.SendTurn(s.ID, "", "override_credit_limit"))
	again := must[FinishResult](t)(e.FinishSession(s.ID))
	all := must[[]AssignedMission](t)(e.Missions("lrn_a", HelvetiaTelPackID))
	if len(all) != len(want) || all[0].Priority != PriorityHigh || all[0].RecordingID != again.Session.RecordingID || all[len(all)-1].Priority != PriorityLow {
		t.Fatalf("missions = %+v", all)
	}

	// Passing the lesson settles what asks for it, a clean call the rest.
	must[QuizResult](t)(e.SubmitStandaloneWBT("lrn_a", HelvetiaTelPackID, "wbt_billing", rightAnswers(HelvetiaTelPack(), "wbt_billing")))
	open := reasons(must[[]AssignedMission](t)(e.Missions("lrn_a", "")))
	if !slices.Equal(open, []MissionReason{ReasonLowPatience, ReasonTimeOverrun}) {
		t.Fatalf("open after the lesson = %v", open)
	}
	clean := play(t, e, HelvetiaTelPack(), must[PracticeSession](t)(e.StartSession("lrn_a", HelvetiaTelPackID, "scn_billing_dispute", TemperCalm, LangEN)))
	if len(clean.Missions) != 0 {
		t.Errorf("a clean call assigned %+v", clean.Missions)
	}
	all = must[[]AssignedMission](t)(e.Missions("lrn_a", ""))
	if len(reasons(all)) != 0 || all[0].Evidence != EvidencePassed || all[0].CompletedAt == nil {
		t.Errorf("missions after a clean call = %+v", all)
	}
	r = must[Recording](t)(e.GetRecording(clean.Session.RecordingID))
	if len(r.Misses) != 0 || len(r.Hits) == 0 || r.Turns[1].Verdict != VerdictHit || r.Mode != ModeText {
		t.Errorf("clean recording = %+v", r)
	}
}

func TestEduMissionSelfReport(t *testing.T) {
	e, _ := newTestEngine()
	s := start(t, e, "lrn_a", "scn_tv_box_reset")
	must[TurnResult](t)(e.SendTurn(s.ID, "?", ""))
	id := must[FinishResult](t)(e.FinishSession(s.ID)).Missions[0].ID
	_, err := e.CompleteMission("lrn_b", id)
	wantErr(t, err, ErrNotFound)
	m := must[AssignedMission](t)(e.CompleteMission("lrn_a", id))
	if m.Status != MissionCompleted || m.Evidence != EvidenceSelf {
		t.Errorf("mission = %+v", m)
	}
	if other := must[[]AssignedMission](t)(e.Missions("lrn_b", "")); len(other) != 0 {
		t.Errorf("another learner sees %+v", other)
	}
}

func TestEduRecordingLimitPerLearner(t *testing.T) {
	e, _ := newTestEngine()
	other := must[FinishResult](t)(e.FinishSession(start(t, e, "lrn_b", "scn_tv_box_reset").ID)).Session.RecordingID
	var first string
	for i := range maxRecordingsPerLearner + 1 {
		id := must[FinishResult](t)(e.FinishSession(start(t, e, "lrn_a", "scn_tv_box_reset").ID)).Session.RecordingID
		if i == 0 {
			first = id
		}
	}
	if n := len(must[[]RecordingInfo](t)(e.Recordings("lrn_a", ""))); n != maxRecordingsPerLearner {
		t.Errorf("%d recordings", n)
	}
	_, err := e.GetRecording(first)
	wantErr(t, err, ErrNotFound)
	must[Recording](t)(e.GetRecording(other))
}

func TestEduAptitudeBank(t *testing.T) {
	seen, count := map[string]bool{}, map[Mandate]int{}
	for _, q := range aptitudeBank {
		if seen[q.id] || !validEnum(q.mandate) || q.correct < 0 || q.correct >= len(q.options) || len(q.options) < 2 {
			t.Errorf("question %+v", q)
		}
		seen[q.id] = true
		count[q.mandate]++
		for _, l := range Language("").values() {
			for _, text := range append([]Text{q.question, q.explanation}, q.options...) {
				if text.In(Language(l)) == "" {
					t.Errorf("%s lacks %s", q.id, l)
				}
				if strings.Contains(text.In(Language(l)), "ß") {
					t.Errorf("%s: Swiss spelling has no ß", q.id)
				}
			}
		}
	}
	for _, m := range Mandates {
		if count[m] < 3 {
			t.Errorf("%s has %d questions", m, count[m])
		}
	}
}

func TestEduAptitudeNeverTouchesTheCall(t *testing.T) {
	run := func(questions bool) (Scorecard, LearnerProgress) {
		e, clock := newTestEngine()
		s := start(t, e, "lrn_a", "scn_tv_box_reset")
		if questions {
			s = must[PracticeSession](t)(e.TakeBreak(s.ID, true))
			if !s.OnBreak {
				t.Fatal("no break")
			}
			clock.advance(time.Hour) // far beyond the target time
			q := must[AptitudeQuestion](t)(e.NextAptitude("lrn_a", "", LangFR))
			right := aptitudeBank[slices.IndexFunc(aptitudeBank, func(b bankQuestion) bool { return b.id == q.ID })].correct
			if r := must[AptitudeResult](t)(e.AnswerAptitude("lrn_a", q.ID, (right+1)%len(q.Options), LangFR)); r.Correct || r.CorrectIndex != right || r.Explanation == "" {
				t.Errorf("result = %+v", r)
			}
			if s = must[PracticeSession](t)(e.TakeBreak(s.ID, false)); s.OnBreak || s.ActiveSeconds != 0 {
				t.Errorf("after the break = %+v", s)
			}
		}
		fin := play(t, e, HelvetiaTelPack(), s)
		if len(fin.Missions) != 0 {
			t.Errorf("missions = %+v", fin.Missions)
		}
		return fin.Scorecard, fin.Progress
	}
	card, progress := run(false)
	card2, progress2 := run(true)
	if !reflect.DeepEqual(card, card2) || !reflect.DeepEqual(progress, progress2) {
		t.Errorf("a wrong aptitude answer changed the call:\n%+v\n%+v", card, card2)
	}
}

func TestEduBreakEndsWithTheNextStep(t *testing.T) {
	e, clock := newTestEngine()
	s := start(t, e, "lrn_a", "scn_tv_box_reset")
	clock.advance(5 * time.Second)
	must[PracticeSession](t)(e.TakeBreak(s.ID, true))
	clock.advance(time.Minute)
	if r := must[TurnResult](t)(e.SendTurn(s.ID, "", "verify_identity")); r.Session.OnBreak || r.Session.ActiveSeconds != 5 {
		t.Errorf("session = %+v", r.Session)
	}
	clock.advance(5 * time.Second)
	if s = must[PracticeSession](t)(e.GetSession(s.ID)); s.ActiveSeconds != 10 {
		t.Errorf("active = %d, want 10", s.ActiveSeconds)
	}
	must[PracticeSession](t)(e.TakeBreak(s.ID, true))
	s = must[PracticeSession](t)(e.PauseForLearning(s.ID, "wbt_diagnostics"))
	if s.OnBreak {
		t.Error("a lesson keeps the break")
	}
	_, err := e.TakeBreak(s.ID, true)
	wantErr(t, err, ErrConflict)
}

func TestEduAptitudeDrawsFreshQuestionsFirst(t *testing.T) {
	e, clock := newTestEngine()
	seen := map[string]bool{}
	var first string
	for i := range 3 {
		q := must[AptitudeQuestion](t)(e.NextAptitude("lrn_a", MandateB2B, ""))
		if seen[q.ID] || q.Mandate != MandateB2B || q.Language != LangDE {
			t.Fatalf("question = %+v", q)
		}
		if i == 0 {
			first = q.ID
		}
		seen[q.ID] = true
		must[AptitudeResult](t)(e.AnswerAptitude("lrn_a", q.ID, 0, ""))
		clock.advance(time.Second)
	}
	if q := must[AptitudeQuestion](t)(e.NextAptitude("lrn_a", MandateB2B, "")); q.ID != first {
		t.Errorf("then comes %s, want the oldest, %s", q.ID, first)
	}
	_, err := e.NextAptitude("lrn_a", "sales", "")
	wantErr(t, err, ErrInvalid)
	_, err = e.NextAptitude("lrn_a", "", "rm")
	wantErr(t, err, ErrInvalid)
	_, err = e.AnswerAptitude("lrn_a", first, 9, "")
	wantErr(t, err, ErrInvalid)
	_, err = e.AnswerAptitude("lrn_a", "apt_ghost", 0, "")
	wantErr(t, err, ErrNotFound)
}

func TestEduBoard(t *testing.T) {
	e, _ := newTestEngine()
	pack := HelvetiaTelPack()
	const secret = "lrn_secret"
	for _, q := range aptitudeBank {
		if q.mandate == MandateTechEscalation {
			must[AptitudeResult](t)(e.AnswerAptitude(secret, q.id, q.correct, ""))
		}
	}
	play(t, e, pack, start(t, e, secret, "scn_tv_box_reset"))
	s := start(t, e, "lrn_other", "scn_billing_dispute")
	must[TurnResult](t)(e.SendTurn(s.ID, "", "override_credit_limit"))
	must[FinishResult](t)(e.FinishSession(s.ID))

	b := must[Board](t)(e.Board(HelvetiaTelPackID))
	if len(b.Learners) != 2 || len(b.Team) != len(Mandates) {
		t.Fatalf("board = %+v", b)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "lrn_") || strings.Contains(string(raw), "edr_") {
		t.Errorf("the board leaks a key: %s", raw)
	}
	own := must[Board](t)(e.OwnBoard(secret, HelvetiaTelPackID))
	if len(own.Learners) != 1 || !slices.ContainsFunc(b.Learners, func(r BoardRow) bool { return reflect.DeepEqual(r, own.Learners[0]) }) {
		t.Fatalf("own row = %+v", own.Learners)
	}
	row := own.Learners[0]
	// Every question right, one of the two technical calls at 100 points.
	want := Readiness{Mandate: MandateTechEscalation, Score: 75, Badge: BadgeRecommended, Evidence: true}
	if row.Mandates[2] != want || row.Mandates[0] != (Readiness{Mandate: MandateRetention, Badge: BadgeDeveloping}) {
		t.Errorf("mandates = %+v", row.Mandates)
	}
	if row.Recordings != 1 || row.OpenMissions != 0 || row.WBTCompliance != 0 {
		t.Errorf("row = %+v", row)
	}
	if tech := b.Team[2]; tech.Learners != 1 || tech.Average != 75 || tech.Recommended != 1 {
		t.Errorf("team = %+v", tech)
	}
	must[QuizResult](t)(e.SubmitStandaloneWBT(secret, HelvetiaTelPackID, "wbt_security", rightAnswers(pack, "wbt_security")))
	if row = must[Board](t)(e.OwnBoard(secret, HelvetiaTelPackID)).Learners[0]; row.WBTCompliance != 100 {
		t.Errorf("compliance = %d", row.WBTCompliance)
	}
	if got := []Badge{badgeFor(80), badgeFor(79), badgeFor(50), badgeFor(49)}; !slices.Equal(got, []Badge{BadgeReady, BadgeRecommended, BadgeRecommended, BadgeDeveloping}) {
		t.Errorf("badges = %v", got)
	}
	_, err := e.Board("pack_ghost")
	wantErr(t, err, ErrNotFound)
}

func TestEduCampaigns(t *testing.T) {
	e, clock := newTestEngine()
	due := clock.Now().Add(24 * time.Hour)
	c := must[Campaign](t)(e.CreateCampaign(HelvetiaTelPackID, "wbt_roaming", "", &due))
	if c.Title == "" || c.ID == "" {
		t.Errorf("campaign = %+v", c)
	}
	_, err := e.CreateCampaign(HelvetiaTelPackID, "wbt_roaming", "again", nil)
	wantErr(t, err, ErrConflict)
	_, err = e.CreateCampaign(HelvetiaTelPackID, "wbt_ghost", "", nil)
	wantErr(t, err, ErrNotFound)
	past := clock.Now()
	_, err = e.CreateCampaign(HelvetiaTelPackID, "wbt_billing", "", &past)
	wantErr(t, err, ErrInvalid)
	must[QuizResult](t)(e.SubmitStandaloneWBT("lrn_a", HelvetiaTelPackID, "wbt_roaming", rightAnswers(HelvetiaTelPack(), "wbt_roaming")))
	list := must[[]CampaignView](t)(e.Campaigns("lrn_a", HelvetiaTelPackID))
	if len(list) != 2 || list[0].Done || !list[1].Done {
		t.Errorf("campaigns = %+v", list)
	}
}

func TestEduSimIdlePush(t *testing.T) {
	e, clock := newTestEngine()
	const l, p = "lrn_a", HelvetiaTelPackID
	get := func() Workspace { t.Helper(); return must[Workspace](t)(e.Workspace(l, p)) }
	if w := get(); w.Presence != PresenceOffline || w.Offer != nil || len(w.Calls) != 0 || len(e.desks) != 0 {
		t.Fatalf("new workspace = %+v", w)
	}
	must[Campaign](t)(e.CreateCampaign(p, "wbt_billing", "", nil))

	w := must[Workspace](t)(e.SetPresence(l, p, PresenceSimIdle))
	if w.Offer == nil || w.Offer.WBTID != "wbt_security" || w.Offer.ExpiresIn != 30 || len(w.Calls) != 0 || w.Offer.Source != PushCampaign {
		t.Fatalf("idle = %+v", w)
	}
	clock.advance(10 * time.Second)
	if again := get(); again.Offer == nil || again.Offer.ID != w.Offer.ID || again.Offer.ExpiresIn != 20 {
		t.Errorf("the offer does not count down: %+v", again.Offer)
	}

	// Snoozed: the other lesson comes at once, this one goes to the back.
	next := must[Workspace](t)(e.AnswerOffer(l, p, w.Offer.ID, false))
	if next.Offer == nil || next.Offer.WBTID != "wbt_billing" || next.Queue[1].WBTID != "wbt_security" || next.Queue[1].Snoozed != 1 || next.Presence != PresenceSimIdle {
		t.Fatalf("after snooze = %+v", next)
	}
	_, err := e.AnswerOffer(l, p, w.Offer.ID, true)
	wantErr(t, err, ErrConflict)

	// No answer counts as snoozed, and nothing is pushed until the window opens.
	clock.advance(offerTimeout)
	if w = get(); w.Offer != nil || len(w.Queue) != 2 || w.Queue[0].Snoozed != 1 || w.Queue[1].Snoozed != 1 {
		t.Fatalf("after the timeout = %+v", w)
	}
	clock.advance(idleWindow)
	if w = get(); w.Offer == nil {
		t.Fatal("the next idle window pushes nothing")
	}
	// Going idle anew is a new window as well.
	must[Workspace](t)(e.AnswerOffer(l, p, w.Offer.ID, false))
	must[Workspace](t)(e.SetPresence(l, p, PresenceReady))
	if w = must[Workspace](t)(e.SetPresence(l, p, PresenceSimIdle)); w.Offer == nil {
		t.Fatal("a new idle period pushes nothing")
	}

	taken := w.Offer.WBTID
	w = must[Workspace](t)(e.AnswerOffer(l, p, w.Offer.ID, true))
	if w.Presence != PresenceTrainingWBT || w.TrainingWBTID != taken || w.Offer != nil {
		t.Fatalf("accepted = %+v", w)
	}
	clock.advance(time.Hour)
	if w = get(); w.Presence != PresenceTrainingWBT || w.Offer != nil {
		t.Errorf("training was interrupted: %+v", w)
	}
	must[QuizResult](t)(e.SubmitStandaloneWBT(l, p, taken, rightAnswers(HelvetiaTelPack(), taken)))
	if w = get(); w.Presence != PresenceSimIdle || len(w.Queue) != 1 || w.Queue[0].WBTID == taken {
		t.Errorf("after the lesson = %+v", w)
	}
	for _, bad := range []Presence{"", PresenceInCall, PresenceTrainingWBT, "lunch"} {
		_, err := e.SetPresence(l, p, bad)
		wantErr(t, err, ErrInvalid)
	}
}

func TestEduReadyOffersCalls(t *testing.T) {
	e, _ := newTestEngine()
	const l, p = "lrn_a", HelvetiaTelPackID
	w := must[Workspace](t)(e.SetPresence(l, p, PresenceReady))
	if w.Offer != nil || len(w.Calls) == 0 || slices.ContainsFunc(w.Calls, func(c CallOffer) bool { return c.Difficulty == DifficultyBoss }) {
		t.Fatalf("ready = %+v", w)
	}
	s := start(t, e, l, "scn_billing_dispute")
	if w = must[Workspace](t)(e.Workspace(l, p)); w.Presence != PresenceInCall || len(w.Calls) != 0 {
		t.Errorf("in the call = %+v", w)
	}
	must[TurnResult](t)(e.SendTurn(s.ID, "", "override_credit_limit"))
	must[FinishResult](t)(e.FinishSession(s.ID))
	w = must[Workspace](t)(e.Workspace(l, p))
	if w.Presence != PresenceReady || w.Calls[0].ScenarioID != "scn_billing_dispute" || w.Calls[0].MissionID == "" || w.Calls[0].Reason != ReasonForbiddenAction {
		t.Errorf("after the call = %+v", w)
	}
	if !slices.ContainsFunc(w.Queue, func(i PushItem) bool { return i.Source == PushMission && i.WBTID == "wbt_billing" }) {
		t.Errorf("the lesson of the mission is not in the queue: %+v", w.Queue)
	}
}

func TestEduGuard(t *testing.T) {
	clock := newFakeClock()
	g := NewGuard(clock)
	changed, stop, err := g.Watch("lrn_a")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	other, stopOther, err := g.Watch("lrn_b")
	if err != nil {
		t.Fatal(err)
	}
	defer stopOther()

	st := must[GuardStatus](t)(g.StartQuiz("lrn_a", "tab1", "wbt_billing"))
	if !st.Locked || len(st.Quizzes) != 1 || st.Quizzes[0].Tab != "tab1" || st.Quizzes[0].WBTID != "wbt_billing" {
		t.Fatalf("status = %+v", st)
	}
	select {
	case <-changed:
	default:
		t.Fatal("the stream was not told")
	}
	select {
	case <-other:
		t.Fatal("another session was told")
	default:
	}
	// Two tabs: the lock holds until both are done.
	must[GuardStatus](t)(g.StartQuiz("lrn_a", "tab1", ""))
	must[GuardStatus](t)(g.StartQuiz("lrn_a", "tab2", ""))
	if st = must[GuardStatus](t)(g.EndQuiz("lrn_a", "tab1")); !st.Locked || len(st.Quizzes) != 1 {
		t.Errorf("one of two ended = %+v", st)
	}
	if st = must[GuardStatus](t)(g.EndQuiz("lrn_a", "tab2")); st.Locked {
		t.Errorf("both ended = %+v", st)
	}
	must[GuardStatus](t)(g.EndQuiz("lrn_a", "tab2")) // twice is fine

	must[GuardStatus](t)(g.StartQuiz("lrn_a", "crashed", ""))
	clock.advance(quizLockTTL)
	if st = must[GuardStatus](t)(g.Status("lrn_a")); st.Locked {
		t.Error("the lock of a dead tab never ends")
	}
	must[GuardStatus](t)(g.StartQuiz("lrn_a", "tab1", ""))
	g.Reset()
	if st = must[GuardStatus](t)(g.Status("lrn_a")); st.Locked || st.Quizzes == nil {
		t.Errorf("after reset = %+v", st)
	}
	_, err = g.StartQuiz("Anna Muster", "", "")
	wantErr(t, err, ErrInvalid)
	_, err = g.StartQuiz("lrn_a", "a b", "")
	wantErr(t, err, ErrInvalid)
	_, err = g.StartQuiz("lrn_a", "", "<b>")
	wantErr(t, err, ErrInvalid)
	stop()
	stop()
	if len(g.streams) != 1 || g.open != 1 || len(g.locks) != 0 {
		t.Errorf("left behind: %d streams, %d open, %d locks", len(g.streams), g.open, len(g.locks))
	}
}

// Everything at once, for the race detector.
func TestEduV2Concurrency(t *testing.T) {
	e := NewEngine(NewStore(), nil)
	g := NewGuard(nil)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			l := "lrn_" + string(rune('a'+i%4))
			for range 10 {
				box, err := e.CreateSandbox(l, HelvetiaTelPackID)
				if err != nil {
					t.Error(err)
					return
				}
				// Parallel tabs may have pushed the sandbox out; that is no error here.
				_, _ = e.ResetSandbox(box.ID)
				if s, err := e.StartSessionWith(l, HelvetiaTelPackID, "scn_tv_box_reset", StartOptions{SandboxID: box.ID}); err == nil {
					_, _ = e.SendTurn(s.ID, "", "verify_identity")
					_, _ = e.FinishSession(s.ID)
				}
				_, _ = e.SetPresence(l, HelvetiaTelPackID, PresenceSimIdle)
				_, _ = e.Missions(l, "")
				_, _ = e.Board(HelvetiaTelPackID)
				_, stop, err := g.Watch(l)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = g.StartQuiz(l, "t", "")
				_, _ = g.EndQuiz(l, "t")
				stop()
			}
		})
	}
	wg.Wait()
}
