package crm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	eduWho   = `"learner_id":"lrn_1","pack_id":"` + edu.HelvetiaTelPackID + `"`
	eduQuery = "?learner=lrn_1&pack=" + edu.HelvetiaTelPackID
)

func TestEduSandboxAndRecordingRoutes(t *testing.T) {
	c := eduRest(t, api.PlatformRoleAgentL1)
	var box edu.Sandbox
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sandboxes", `{`+eduWho+`}`), &box)
	if box.ID == "" || box.LearnerID != "lrn_1" || box.PackID != edu.HelvetiaTelPackID || box.TemplateVersion == "" || box.CreatedAt.IsZero() {
		t.Fatalf("sandbox = %+v", box)
	}
	var s edu.PracticeSession
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sessions", `{`+eduWho+`,"scenario_id":"scn_tv_box_reset","sandbox_id":"`+box.ID+`"}`), &s)
	at := "/v1/edu/sessions/" + s.ID
	var turn edu.TurnResult
	decodeLoose(t, c.do(http.MethodPost, at+"/turn", `{"reply":"?","mode":"live"}`), &turn)
	if decodeLoose(t, c.do(http.MethodPost, at+"/break", `{"on":true}`), &s); !s.OnBreak {
		t.Errorf("break = %+v", s)
	}
	decodeLoose(t, c.do(http.MethodPost, at+"/turn", `{"action":"verify_identity"}`), &turn)
	var fin edu.FinishResult
	decodeLoose(t, c.do(http.MethodPost, at+"/finish", `{}`), &fin)
	if len(fin.Missions) == 0 || fin.Session.RecordingID == "" {
		t.Fatalf("finish = %+v", fin)
	}

	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/sandboxes/"+box.ID, ""), &box)
	if box.State.Calls != 1 || len(box.State.Accounts) != 1 {
		t.Errorf("state = %+v", box.State)
	}
	var recs api.Page[edu.RecordingInfo]
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/recordings"+eduQuery, ""), &recs)
	if len(recs.Items) != 1 || recs.Items[0].ID != fin.Session.RecordingID || recs.Items[0].Mode != edu.ModeLive {
		t.Fatalf("recordings = %+v", recs.Items)
	}
	var rec edu.Recording
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/recordings/"+recs.Items[0].ID, ""), &rec)
	if len(rec.Turns) != 5 || len(rec.Misses) == 0 {
		t.Errorf("recording = %+v", rec)
	}
	var missions api.Page[edu.AssignedMission]
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/missions"+eduQuery, ""), &missions)
	if len(missions.Items) != len(fin.Missions) {
		t.Fatalf("missions = %+v", missions.Items)
	}
	done := "/v1/edu/missions/" + missions.Items[0].ID + "/complete"
	if rec := c.do(http.MethodPost, done, `{"learner_id":"lrn_2"}`); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger completes a mission: %d", rec.Code)
	}
	var m edu.AssignedMission
	if decodeLoose(t, c.do(http.MethodPost, done, `{"learner_id":"lrn_1"}`), &m); m.Status != edu.MissionCompleted {
		t.Errorf("mission = %+v", m)
	}
}

// eduClock stands still until a test moves it.
type eduClock struct{ ns atomic.Int64 }

func (c *eduClock) Now() time.Time { return telco.SeedTime.Add(time.Duration(c.ns.Load())) }

func TestEduSilenceRoute(t *testing.T) {
	clock := &eduClock{}
	c := rest{t: t, h: newService(t, Config{Clock: clock}).APIHandler(), user: "kim", role: string(api.PlatformRoleAgentL1)}
	var s edu.PracticeSession
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sessions", `{`+eduWho+`,"scenario_id":"scn_move_plz_check","temper":"angry","language":"de"}`), &s)
	at := "/v1/edu/sessions/" + s.ID + "/silence"
	var r edu.SilenceResult
	for i, want := range []edu.SilenceStage{edu.SilenceCheckIn, edu.SilenceImpatient, edu.SilenceHungUp} {
		clock.ns.Add(int64(10 * time.Second))
		for _, stage := range []edu.SilenceStage{want, ""} { // the second report is a duplicate
			if want == edu.SilenceHungUp && stage == "" {
				break
			}
			r = edu.SilenceResult{}
			decodeLoose(t, c.do(http.MethodPost, at, fmt.Sprintf(`{"silent_seconds":%d}`, 10*(i+1))), &r)
			if r.Stage != stage || (r.CallerReply == "") != (stage == "") {
				t.Fatalf("report %d = %+v, want stage %q", i, r, stage)
			}
		}
	}
	if !r.Session.CallEnded || r.Session.EndReason != edu.EndSilence {
		t.Errorf("session = %+v", r.Session)
	}
	for path, want := range map[string]int{at: http.StatusConflict, "/v1/edu/sessions/eds_x/silence": http.StatusNotFound} {
		if rec := c.do(http.MethodPost, path, `{"silent_seconds":40}`); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
	if rec := c.do(http.MethodPost, at, `{"silent_seconds":-1}`); rec.Code != http.StatusBadRequest {
		t.Errorf("negative: %d", rec.Code)
	}
}

func TestEduSandboxResetRoute(t *testing.T) {
	c := eduRest(t, api.PlatformRoleAgentL1)
	var box edu.Sandbox
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sandboxes", `{`+eduWho+`}`), &box)
	if decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sandboxes/"+box.ID+"/reset", ""), &box); box.ResetCount != 1 {
		t.Errorf("sandbox = %+v", box)
	}
	for _, path := range []string{"/v1/edu/sandboxes/sbx_ghost", "/v1/edu/recordings/edr_ghost"} {
		if rec := c.do(http.MethodGet, path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, rec.Code)
		}
	}
}

func TestEduAptitudeAndBoardRoutes(t *testing.T) {
	h := newService(t, Config{}).APIHandler()
	agent := rest{t: t, h: h, user: "kim", role: string(api.PlatformRoleAgentL1)}
	lead := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	rec := agent.do(http.MethodGet, "/v1/edu/aptitude/next?learner=lrn_1&lang=it", "")
	var q edu.AptitudeQuestion
	decodeLoose(t, rec, &q)
	if q.ID == "" || q.Language != edu.LangIT || len(q.Options) < 2 || strings.Contains(rec.Body.String(), "correct") {
		t.Fatalf("question = %s", rec.Body)
	}
	var res edu.AptitudeResult
	decodeLoose(t, agent.do(http.MethodPost, "/v1/edu/aptitude/answer", `{"learner_id":"lrn_1","question_id":"`+q.ID+`","answer":0}`), &res)
	if res.QuestionID != q.ID || res.Explanation == "" {
		t.Errorf("result = %+v", res)
	}
	if rec := agent.do(http.MethodPost, "/v1/edu/aptitude/answer", `{"learner_id":"lrn_1","question_id":"`+q.ID+`"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("no answer = %d", rec.Code)
	}

	board := "/v1/edu/board?pack=" + edu.HelvetiaTelPackID
	for _, role := range []api.PlatformRole{api.PlatformRoleAgentL1, api.PlatformRoleAgentL2, api.PlatformRoleWFMPlanner, api.PlatformRoleProductManager} {
		if rec := (rest{t: t, h: h, user: "kim", role: string(role)}).do(http.MethodGet, board, ""); rec.Code != http.StatusForbidden {
			t.Errorf("%s sees the board: %d", role, rec.Code)
		}
	}
	var team, own edu.Board
	rec = lead.do(http.MethodGet, board, "")
	decodeLoose(t, rec, &team)
	if len(team.Learners) != 1 || strings.Contains(rec.Body.String(), "lrn_1") {
		t.Errorf("board = %s", rec.Body)
	}
	decodeLoose(t, agent.do(http.MethodGet, board+"&learner=lrn_1", ""), &own)
	if len(own.Learners) != 1 || own.Learners[0].Alias != team.Learners[0].Alias {
		t.Errorf("own board = %+v", own)
	}
}

func TestEduCampaignAndWorkspaceRoutes(t *testing.T) {
	h := newService(t, Config{}).APIHandler()
	agent := rest{t: t, h: h, user: "kim", role: string(api.PlatformRoleAgentL1)}
	lead := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	campaign := `{"pack_id":"` + edu.HelvetiaTelPackID + `","wbt_id":"wbt_billing","title":"Billing refresh"}`
	if rec := agent.do(http.MethodPost, "/v1/edu/campaigns", campaign); rec.Code != http.StatusForbidden {
		t.Errorf("an agent starts a campaign: %d", rec.Code)
	}
	var c edu.Campaign
	if decodeLoose(t, lead.do(http.MethodPost, "/v1/edu/campaigns", campaign), &c); c.Title != "Billing refresh" {
		t.Errorf("campaign = %+v", c)
	}
	var list api.Page[edu.CampaignView]
	if decodeLoose(t, agent.do(http.MethodGet, "/v1/edu/campaigns"+eduQuery, ""), &list); len(list.Items) != 2 {
		t.Errorf("campaigns = %+v", list.Items)
	}

	var w edu.Workspace
	decodeLoose(t, agent.do(http.MethodPost, "/v1/edu/workspace/presence", `{`+eduWho+`,"presence":"sim_idle"}`), &w)
	if w.Presence != edu.PresenceSimIdle || w.Offer == nil || len(w.Queue) != 2 {
		t.Fatalf("workspace = %+v", w)
	}
	decodeLoose(t, agent.do(http.MethodPost, "/v1/edu/workspace/offer", `{`+eduWho+`,"offer_id":"`+w.Offer.ID+`","accept":true}`), &w)
	if w.Presence != edu.PresenceTrainingWBT || w.TrainingWBTID == "" {
		t.Errorf("accepted = %+v", w)
	}
	var again edu.Workspace
	if decodeLoose(t, agent.do(http.MethodGet, "/v1/edu/workspace"+eduQuery, ""), &again); again.TrainingWBTID != w.TrainingWBTID {
		t.Errorf("workspace = %+v", again)
	}
	if rec := agent.do(http.MethodPost, "/v1/edu/workspace/presence", `{`+eduWho+`,"presence":"in_call"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("in_call by hand = %d", rec.Code)
	}
	if rec := (rest{t: t, h: h}).do(http.MethodPost, "/v1/edu/workspace/presence", `{`+eduWho+`,"presence":"ready"}`); rec.Code != http.StatusForbidden {
		t.Errorf("an anonymous visitor writes to a read-only stack: %d", rec.Code)
	}
}

func TestEduGuardStream(t *testing.T) {
	s := newService(t, Config{})
	c := rest{t: t, h: s.APIHandler(), user: "kim", persona: telco.AgentSupervisor, role: string(api.PlatformRoleAdmin)}
	srv := httptest.NewServer(s.APIHandler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/edu/guard/stream?session=lrn_1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %v", resp.StatusCode, resp.Header)
	}
	lines := bufio.NewScanner(resp.Body)
	next := func() (st edu.GuardStatus) {
		t.Helper()
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				if err := json.Unmarshal([]byte(data), &st); err != nil {
					t.Fatal(err)
				}
				return st
			}
		}
		t.Fatalf("the stream ended: %v", lines.Err())
		return st
	}
	if st := next(); st.Locked {
		t.Fatalf("first message = %+v", st)
	}
	var st edu.GuardStatus
	quiz := `{"session":"lrn_1","tab":"tab1","wbt_id":"wbt_billing"}`
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/guard/quiz-start", quiz), &st)
	if got := next(); !got.Locked || got.Quizzes[0].Tab != "tab1" {
		t.Errorf("after the start = %+v", got)
	}
	if decodeLoose(t, c.do(http.MethodGet, "/v1/edu/guard/status?session=lrn_1", ""), &st); !st.Locked {
		t.Errorf("status = %+v", st)
	}
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/guard/quiz-end", quiz), &st)
	if got := next(); got.Locked {
		t.Errorf("after the end = %+v", got)
	}
	// A demo reset ends quizzes and keeps the stream.
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/guard/quiz-start", quiz), &st)
	next()
	if rec := c.do(http.MethodPost, "/v1/demo/reset", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("reset = %d", rec.Code)
	}
	if got := next(); got.Locked {
		t.Errorf("after the reset = %+v", got)
	}
	if rec := c.do(http.MethodGet, "/v1/edu/guard/stream?session=Anna.Muster", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("a name as session = %d", rec.Code)
	}
}
