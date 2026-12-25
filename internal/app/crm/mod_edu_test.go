package crm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const eduPack = "/v1/edu/packs/" + edu.HelvetiaTelPackID

// eduRest is a client on a fresh service, signed in with a role.
func eduRest(t *testing.T, role api.PlatformRole) rest {
	t.Helper()
	return rest{t: t, h: newService(t, Config{}).APIHandler(), user: "kim", role: string(role)}
}

func body(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func answersOf(t *testing.T, p edu.Pack, wbt string) []int {
	t.Helper()
	for _, m := range p.WBTModules {
		if m.ID == wbt {
			out := []int{}
			for _, q := range m.Quiz {
				out = append(out, q.CorrectIndex)
			}
			return out
		}
	}
	t.Fatalf("no module %s", wbt)
	return nil
}

func wantIssue(t *testing.T, rec *httptest.ResponseRecorder, code edu.IssueCode, path string) {
	t.Helper()
	var got eduInvalid
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusUnprocessableEntity || got.Code != api.ErrBadRequest {
		t.Fatalf("%d %s, want 422 with issues", rec.Code, rec.Body)
	}
	if !slices.ContainsFunc(got.Issues, func(i edu.ValidationIssue) bool { return i.Code == code && i.Path == path }) {
		t.Errorf("issues = %+v, want %s at %s", got.Issues, code, path)
	}
}

func TestEduPackExportImport(t *testing.T) {
	c := eduRest(t, api.PlatformRoleSupervisor)
	var list api.Page[edu.PackInfo]
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/packs", ""), &list)
	if len(list.Items) != 1 || list.Items[0].ID != edu.HelvetiaTelPackID {
		t.Fatalf("packs = %+v", list.Items)
	}
	var schema map[string]any
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/schema", ""), &schema)
	if schema["title"] != edu.SchemaVersion || schema["$defs"] == nil {
		t.Errorf("schema title = %v", schema["title"])
	}

	exp := c.do(http.MethodGet, eduPack+"/export", "")
	if exp.Code != http.StatusOK || exp.Header().Get("Content-Disposition") != `attachment; filename="`+edu.HelvetiaTelPackID+`.json"` {
		t.Fatalf("export = %d %v", exp.Code, exp.Header())
	}
	if exp.Body.Len() <= maxBody {
		t.Fatalf("the export has %d bytes; the test must cover a pack above the normal body limit", exp.Body.Len())
	}
	doc := strings.Replace(exp.Body.String(), edu.HelvetiaTelPackID, "pack_copy_v1", 1)
	var saved eduSaved
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/packs/import", doc), &saved)
	if saved.Pack.ID != "pack_copy_v1" || saved.Issues == nil || len(saved.Issues) != 0 {
		t.Fatalf("import = %s, issues %v", saved.Pack.ID, saved.Issues)
	}
	again := c.do(http.MethodGet, "/v1/edu/packs/pack_copy_v1/export", "")
	if !bytes.Equal(again.Body.Bytes(), []byte(doc)) {
		t.Error("export, import and export again change the document")
	}
	// POST /packs is the same write.
	if rec := c.do(http.MethodPost, "/v1/edu/packs", doc); rec.Code != http.StatusOK {
		t.Errorf("save = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(http.MethodDelete, "/v1/edu/packs/pack_copy_v1", ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if rec := c.do(m, "/v1/edu/packs/pack_copy_v1", ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s of a deleted pack = %d", m, rec.Code)
		}
	}
	if rec := c.do(http.MethodPost, "/v1/edu/packs/import", `{"schema_version":"`+strings.Repeat("x", edu.MaxPackBytes)+`"}`); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized pack = %d", rec.Code)
	}
}

func TestEduAuthoring(t *testing.T) {
	c := eduRest(t, api.PlatformRoleProductManager)
	p := edu.HelvetiaTelPack()
	put := func(part string, v any) eduSaved {
		t.Helper()
		var saved eduSaved
		decodeLoose(t, c.do(http.MethodPut, eduPack+"/"+part, body(t, v)), &saved)
		return saved
	}
	product := p.Products[0]
	product.ID, product.Name = "prod_new", "Mobile Test"
	if got := put("products", product).Pack.Products; len(got) != len(p.Products)+1 || got[len(got)-1].Name != "Mobile Test" {
		t.Errorf("products = %d", len(got))
	}
	persona := p.Personas[0]
	persona.Temper = edu.TemperAngry
	if got := put("personas", persona).Pack.Personas; len(got) != len(p.Personas) || got[0].Temper != edu.TemperAngry {
		t.Errorf("persona not replaced: %+v", got[0])
	}
	scenario := p.Scenarios[0]
	scenario.TargetSeconds = 999
	if got := put("scenarios", scenario).Pack.Scenarios[0]; got.TargetSeconds != 999 {
		t.Errorf("scenario = %+v", got)
	}
	module := p.WBTModules[0]
	module.XPReward = 7
	if got := put("wbts", module).Pack.WBTModules[0]; got.XPReward != 7 {
		t.Errorf("module = %+v", got)
	}
	quest := p.Quests[0]
	quest.XPReward = 8
	if got := put("quests", quest).Pack.Quests[0]; got.XPReward != 8 {
		t.Errorf("quest = %+v", got)
	}

	// An invalid part changes nothing and names the place in the pack.
	scenario.PersonaID = "per_ghost"
	wantIssue(t, c.do(http.MethodPut, eduPack+"/scenarios", body(t, scenario)), edu.CodeUnknownRef, "scenarios[0].persona_id")
	var stored edu.Pack
	decodeLoose(t, c.do(http.MethodGet, eduPack, ""), &stored)
	if stored.Scenarios[0].PersonaID != p.Scenarios[0].PersonaID {
		t.Error("a refused edit was stored")
	}
	if rec := c.do(http.MethodPut, "/v1/edu/packs/pack_ghost/products", body(t, product)); rec.Code != http.StatusNotFound {
		t.Errorf("part of an unknown pack = %d", rec.Code)
	}
	if rec := c.do(http.MethodPut, eduPack+"/policies", "{}"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown part = %d", rec.Code)
	}
}

func TestEduValidationErrors(t *testing.T) {
	c := eduRest(t, api.PlatformRoleAdmin)
	var res struct {
		Valid  bool                  `json:"valid"`
		Issues []edu.ValidationIssue `json:"issues"`
	}
	validate := func(p edu.Pack) {
		t.Helper()
		res.Valid, res.Issues = false, nil
		decodeLoose(t, c.do(http.MethodPost, "/v1/edu/packs/validate", body(t, p)), &res)
	}
	if validate(edu.HelvetiaTelPack()); !res.Valid || res.Issues == nil || len(res.Issues) != 0 {
		t.Errorf("starter pack = %+v", res)
	}
	p := edu.HelvetiaTelPack()
	p.Products[0].Description.FR = ""
	if validate(p); res.Valid || res.Issues[0].Code != edu.CodeMissingTranslation || res.Issues[0].Severity != edu.IssueError {
		t.Errorf("missing translation = %+v", res)
	}
	wantIssue(t, c.do(http.MethodPost, "/v1/edu/packs", body(t, p)), edu.CodeMissingTranslation, "products[0].description.fr")
	// A boss call without a quest is a warning: valid, and it can be saved.
	p = edu.HelvetiaTelPack()
	p.Quests = p.Quests[1:]
	if validate(p); !res.Valid || len(res.Issues) != 1 || res.Issues[0].Severity != edu.IssueWarning {
		t.Errorf("unreachable boss = %+v", res)
	}
	var saved eduSaved
	if decodeLoose(t, c.do(http.MethodPost, "/v1/edu/packs", body(t, p)), &saved); len(saved.Issues) != 1 {
		t.Errorf("saved with %+v, want the warning", saved.Issues)
	}

	for name, tt := range map[string]struct {
		method, path, body string
		code               int
		say                string
	}{
		"unknown field":      {http.MethodPost, "/v1/edu/packs/validate", `{"titel":1}`, 400, "titel"},
		"not JSON":           {http.MethodPost, "/v1/edu/packs/import", "Here is your pack", 400, "pack JSON"},
		"name as learner":    {http.MethodGet, "/v1/edu/progress?learner=Anna.Muster&pack=" + edu.HelvetiaTelPackID, "", 400, "pseudonym"},
		"progress of ghost":  {http.MethodGet, "/v1/edu/progress?learner=l1&pack=pack_ghost", "", 404, "pack_ghost"},
		"unknown session":    {http.MethodGet, "/v1/edu/sessions/eds_ghost", "", 404, "session"},
		"unknown scenario":   {http.MethodPost, "/v1/edu/sessions", `{"learner_id":"l1","pack_id":"` + edu.HelvetiaTelPackID + `","scenario_id":"scn_ghost"}`, 404, "scn_ghost"},
		"locked boss":        {http.MethodPost, "/v1/edu/sessions", `{"learner_id":"l1","pack_id":"` + edu.HelvetiaTelPackID + `","scenario_id":"scn_sim_swap_trap"}`, 409, "boss call"},
		"unknown difficulty": {http.MethodPost, "/v1/edu/sessions", `{"learner_id":"l1","pack_id":"` + edu.HelvetiaTelPackID + `","scenario_id":"scn_tv_box_reset","difficulty":"nightmare"}`, 400, "nightmare"},
		"too few answers":    {http.MethodPost, "/v1/edu/wbts/submit", `{"learner_id":"l1","pack_id":"` + edu.HelvetiaTelPackID + `","wbt_id":"wbt_billing","answers":[0]}`, 400, "answers"},
	} {
		if rec := c.do(tt.method, tt.path, tt.body); rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.say) {
			t.Errorf("%s = %d %s, want %d about %q", name, rec.Code, rec.Body, tt.code, tt.say)
		}
	}
}

func TestEduRoles(t *testing.T) {
	h := newService(t, Config{}).APIHandler()
	agent := rest{t: t, h: h, user: "kim", role: string(api.PlatformRoleAgentL1)}
	doc := body(t, edu.HelvetiaTelPack())
	for _, w := range [][3]string{
		{http.MethodPost, "/v1/edu/packs", doc}, {http.MethodPost, "/v1/edu/packs/import", doc}, {http.MethodDelete, eduPack, ""},
		{http.MethodPut, eduPack + "/products", "{}"}, {http.MethodPut, eduPack + "/personas", "{}"}, {http.MethodPut, eduPack + "/scenarios", "{}"},
		{http.MethodPut, eduPack + "/wbts", "{}"}, {http.MethodPut, eduPack + "/quests", "{}"},
	} {
		if rec := agent.do(w[0], w[1], w[2]); rec.Code != http.StatusForbidden {
			t.Errorf("an agent may %s %s: %d", w[0], w[1], rec.Code)
		}
	}
	start := `{"learner_id":"l1","pack_id":"` + edu.HelvetiaTelPackID + `","scenario_id":"scn_tv_box_reset"}`
	if rec := agent.do(http.MethodPost, "/v1/edu/sessions", start); rec.Code != http.StatusOK {
		t.Errorf("an agent may not practise: %d %s", rec.Code, rec.Body)
	}
	if rec := (rest{t: t, h: h}).do(http.MethodPost, "/v1/edu/sessions", start); rec.Code != http.StatusForbidden {
		t.Errorf("an anonymous visitor writes to a read-only stack: %d", rec.Code)
	}
}

func TestEduPauseAndLearnSession(t *testing.T) {
	c := eduRest(t, api.PlatformRoleAgentL1)
	pack := edu.HelvetiaTelPack()
	var s edu.PracticeSession
	decodeLoose(t, c.do(http.MethodPost, "/v1/edu/sessions", body(t, map[string]string{"learner_id": "lrn_1", "pack_id": pack.ID,
		"scenario_id": "scn_tv_box_reset", "language": "en", "temper": "angry", "difficulty": "advanced"})), &s)
	if s.State != edu.StateActive || s.Language != edu.LangEN || s.Temper != edu.TemperAngry || s.Difficulty != edu.DifficultyAdvanced || len(s.Transcript) != 1 {
		t.Fatalf("session = %+v", s)
	}
	at := "/v1/edu/sessions/" + s.ID
	var turn edu.TurnResult
	decodeLoose(t, c.do(http.MethodPost, at+"/turn", `{"reply":"Have you tried turning it off and on?"}`), &turn)
	if turn.TurnCompleted || turn.Hint == "" || turn.Session.Patience >= s.Patience {
		t.Errorf("wrong step = %+v", turn)
	}

	decodeLoose(t, c.do(http.MethodPost, at+"/pause", `{"wbt_id":"wbt_diagnostics"}`), &s)
	frozen := s.ActiveSeconds
	if s.State != edu.StatePausedLearning || s.PausedWBTID != "wbt_diagnostics" {
		t.Fatalf("paused = %+v", s)
	}
	// The step clock moves with every request; the call timer does not.
	decodeLoose(t, c.do(http.MethodGet, at, ""), &s)
	if s.ActiveSeconds != frozen || s.LearningSeconds == 0 {
		t.Errorf("timer ran on: %d s active (was %d), %d s learning", s.ActiveSeconds, frozen, s.LearningSeconds)
	}
	for _, step := range []string{"/turn", "/finish"} {
		b := `{}`
		if step == "/turn" {
			b = `{"reply":"hello"}`
		}
		if rec := c.do(http.MethodPost, at+step, b); rec.Code != http.StatusConflict {
			t.Errorf("%s while paused = %d", step, rec.Code)
		}
	}
	var quiz edu.QuizResult
	decodeLoose(t, c.do(http.MethodPost, at+"/quiz", body(t, map[string]any{"wbt_id": "wbt_diagnostics", "answers": answersOf(t, pack, "wbt_diagnostics")})), &quiz)
	if !quiz.Passed || quiz.Delta.XPAwarded == 0 {
		t.Errorf("quiz = %+v", quiz)
	}
	decodeLoose(t, c.do(http.MethodPost, at+"/resume", `{}`), &s)
	if s.State != edu.StateActive || s.HintCard == nil || s.HintCard.Text == "" || !s.UsedLearningAid {
		t.Errorf("resumed = %+v", s)
	}

	for _, b := range []string{
		`{"reply":"May I verify your postcode and date of birth?","action":"verify_identity"}`,
		`{"reply":"Does the internet still work?"}`,
		`{"reply":"I will restart the box, your recordings stay.","action":"reset_tv_box"}`,
	} {
		if decodeLoose(t, c.do(http.MethodPost, at+"/turn", b), &turn); !turn.TurnCompleted {
			t.Fatalf("%s: %+v", b, turn)
		}
	}
	var fin edu.FinishResult
	decodeLoose(t, c.do(http.MethodPost, at+"/finish", `{}`), &fin)
	if !fin.Scorecard.Passed || !fin.Session.UsedLearningAid || fin.Session.EndReason != edu.EndResolved || fin.Delta.XPAwarded == 0 {
		t.Errorf("finish = %+v", fin)
	}
	var g edu.LearnerProgress
	decodeLoose(t, c.do(http.MethodGet, "/v1/edu/progress?learner=lrn_1&pack="+pack.ID, ""), &g)
	if g.XP != quiz.Delta.XPAwarded+fin.Delta.XPAwarded || g.Streak != 1 || !slices.Contains(g.PassedWBTs, "wbt_diagnostics") {
		t.Errorf("progress = %+v", g)
	}
}

func TestEduStandaloneWBTSubmitAndReset(t *testing.T) {
	s := newService(t, Config{})
	c := rest{t: t, h: s.APIHandler(), user: "kim", persona: telco.AgentSupervisor, role: string(api.PlatformRoleAdmin)}
	pack := edu.HelvetiaTelPack()
	submit := func() (q edu.QuizResult) {
		t.Helper()
		decodeLoose(t, c.do(http.MethodPost, "/v1/edu/wbts/submit", body(t, map[string]any{"learner_id": "lrn_1", "pack_id": pack.ID,
			"wbt_id": "wbt_diagnostics", "answers": answersOf(t, pack, "wbt_diagnostics")})), &q)
		return q
	}
	if q := submit(); !q.Passed || q.Delta.XPAwarded == 0 || len(q.Delta.CompletedSteps) != 1 {
		t.Errorf("first pass = %+v", q)
	}
	if q := submit(); !q.Passed || q.Delta.XPAwarded != 0 {
		t.Errorf("second pass = %+v", q)
	}
	var g edu.LearnerProgress
	progress := "/v1/edu/progress?learner=lrn_1&pack=" + pack.ID
	if decodeLoose(t, c.do(http.MethodGet, progress, ""), &g); g.Mastery["quest_home"] != 30 {
		t.Errorf("mastery = %v", g.Mastery)
	}
	// A demo reset brings back the starter pack and forgets the learners.
	if rec := c.do(http.MethodDelete, eduPack, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if rec := c.do(http.MethodPost, "/v1/demo/reset", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	if decodeLoose(t, c.do(http.MethodGet, progress, ""), &g); g.XP != 0 {
		t.Errorf("progress survived the reset: %+v", g)
	}
}
