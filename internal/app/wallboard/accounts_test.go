package wallboard

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dyprodg/hotline-platform/internal/app/crm"
	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const crmPassword = "crm-test-passphrase-1"

// crmEnv is the login with the real crm-service behind it: the users file
// holds the bootstrap administrator "dispo", crm-service the other accounts.
type crmEnv struct {
	*authEnv
	upstream *httptest.Server
	admin    *http.Cookie
}

func newCRMEnv(t *testing.T) *crmEnv {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	crmSvc, err := crm.New(crm.Config{}, quiet, prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(crmSvc.APIHandler())
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	e := &authEnv{t: t, dir: dir, clock: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)}
	e.cfg = AuthConfig{
		UsersFile:      filepath.Join(dir, "users"),
		SessionKeyFile: filepath.Join(dir, "session-key"),
		SessionTTL:     time.Hour,
		SecureCookie:   true,
		LoginBurst:     100,
		LoginEvery:     time.Second,
	}
	writeFile(t, e.cfg.UsersFile, usersFile(t, testPassword))
	writeFile(t, e.cfg.SessionKeyFile, keyA+"\n")
	svc, err := New(Config{MaxClients: 2, WebDir: webDir(t), Auth: e.cfg, CRMAddr: strings.TrimPrefix(upstream.URL, "http://")},
		quiet, prometheus.NewRegistry(), platform.NewReady("test"))
	if err != nil {
		t.Fatal(err)
	}
	svc.auth.now = func() time.Time { return e.clock }
	svc.auth.crm.now = func() time.Time { return e.clock }
	svc.publish([]byte(`{"events":"1"}`))
	e.svc, e.h = svc, svc.Handler()
	env := &crmEnv{authEnv: e, upstream: upstream}
	env.admin = e.sessionCookie()
	return env
}

// call sends a same-origin JSON request with a session, as the front end does.
func (e *crmEnv) call(c *http.Cookie, method, path, body string, header ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	h := map[string]string{"Sec-Fetch-Site": "same-origin"}
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	for i := 0; i+1 < len(header); i += 2 {
		h[header[i]] = header[i+1]
	}
	return e.do(req{method: method, path: path, body: body, header: h, cookie: c})
}

type sessionBody struct {
	Auth          bool     `json:"auth"`
	User          string   `json:"user"`
	Role          string   `json:"role"`
	EffectiveRole string   `json:"effective_role"`
	DisplayName   string   `json:"display_name"`
	AllowedRoutes []string `json:"allowed_routes"`
}

func (e *crmEnv) session(c *http.Cookie, header ...string) (sessionBody, int) {
	e.t.Helper()
	rec := e.call(c, http.MethodGet, "/api/v1/session", "", header...)
	var s sessionBody
	if rec.Code == http.StatusOK {
		dec := json.NewDecoder(rec.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			e.t.Fatalf("session body: %v", err)
		}
	}
	return s, rec.Code
}

// account creates a CRM account as the administrator and signs it in.
func (e *crmEnv) account(name, role string) *http.Cookie {
	e.t.Helper()
	body := `{"username":"` + name + `","display_name":"Test ` + name + `","role":"` + role + `","password":"` + crmPassword + `"}`
	if rec := e.call(e.admin, http.MethodPost, "/api/v1/crm/users", body); rec.Code != http.StatusCreated {
		e.t.Fatalf("create %s = %d %s", name, rec.Code, rec.Body)
	}
	rec := e.login(name, crmPassword)
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("login %s = %d %s", name, rec.Code, rec.Body)
	}
	return sessionOf(e.t, rec)
}

// tick moves the clock past the freshness of a cached account lookup.
func (e *crmEnv) tick() { e.clock = e.clock.Add(crmStatusFresh + time.Second) }

func TestBootstrapUsersAreAdministrators(t *testing.T) {
	e := newCRMEnv(t)
	s, code := e.session(e.admin)
	if code != http.StatusOK || !s.Auth || s.User != testUser || s.Role != "admin" || s.EffectiveRole != "admin" || s.DisplayName != testUser ||
		!slices.Equal(s.AllowedRoutes, pages) {
		t.Fatalf("session of the bootstrap administrator: %+v (%d)", s, code)
	}
	// An administrator may look at the dashboard as another role.
	s, _ = e.session(e.admin, viewAsHeader, "agent_l1")
	if s.Role != "admin" || s.EffectiveRole != "agent_l1" || slices.Contains(s.AllowedRoutes, "/admin/users") || !slices.Contains(s.AllowedRoutes, "/crm") {
		t.Errorf("view as level 1: %+v", s)
	}
	if s, _ = e.session(e.admin, viewAsHeader, "root"); s.EffectiveRole != "admin" {
		t.Errorf("an unknown role to view as: %+v", s)
	}
	// The account list shows the users file next to the CRM accounts.
	rec := e.call(e.admin, http.MethodGet, "/api/v1/crm/users", "")
	var list api.Page[api.UserAccount]
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Items) != 6 ||
		list.Items[0].Username != testUser || list.Items[0].Source != api.UserSourceBootstrap || list.Items[0].Role != api.PlatformRoleAdmin {
		t.Fatalf("accounts = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "argon2") {
		t.Error("the account list carries a hash")
	}
	// Viewing as another role takes the administrator's rights away, too.
	if rec := e.call(e.admin, http.MethodGet, "/api/v1/crm/users", "", viewAsHeader, "supervisor"); rec.Code != http.StatusForbidden {
		t.Errorf("accounts while viewing as supervisor = %d", rec.Code)
	}
	// Nobody takes the name of a bootstrap administrator, and nothing here
	// changes one.
	body := `{"username":"` + testUser + `","role":"agent_l1","password":"` + crmPassword + `"}`
	if rec := e.call(e.admin, http.MethodPost, "/api/v1/crm/users", body); rec.Code != http.StatusConflict {
		t.Errorf("an account named like the administrator = %d %s", rec.Code, rec.Body)
	}
	if rec := e.call(e.admin, http.MethodDelete, "/api/v1/crm/users/"+testUser, ""); rec.Code != http.StatusConflict {
		t.Errorf("deleting the administrator = %d %s", rec.Code, rec.Body)
	}
}

func TestCRMAccountSignsInWithItsRole(t *testing.T) {
	e := newCRMEnv(t)
	pm := e.account("petra.pm", "product_manager")
	if pm.Name != "__Host-hotline_session" || !pm.HttpOnly || !pm.Secure {
		t.Errorf("cookie = %+v", pm)
	}
	s, code := e.session(pm)
	if code != http.StatusOK || s.User != "petra.pm" || s.Role != "product_manager" || s.EffectiveRole != "product_manager" ||
		s.DisplayName != "Test petra.pm" || !slices.Equal(s.AllowedRoutes, api.AllowedRoutesFor(api.PlatformRoleProductManager)) {
		t.Fatalf("session: %+v (%d)", s, code)
	}
	// Only an administrator views as somebody else.
	if s, _ = e.session(pm, viewAsHeader, "admin"); s.EffectiveRole != "product_manager" || slices.Contains(s.AllowedRoutes, "/admin/users") {
		t.Errorf("a product manager viewing as administrator: %+v", s)
	}
	for _, path := range []string{"/api/v1/snapshot", "/", "/catalog", "/admin/users"} {
		if rec := e.do(req{path: path, cookie: pm}); rec.Code != http.StatusOK {
			t.Errorf("%s with a CRM session = %d", path, rec.Code)
		}
	}
	// The role reaches crm-service: the catalog is hers, the accounts are not.
	if rec := e.call(pm, http.MethodPatch, "/api/v1/crm/catalog/products/landline", `{"description":"Flat rate."}`); rec.Code != http.StatusOK {
		t.Errorf("catalog edit by the product manager = %d %s", rec.Code, rec.Body)
	}
	if rec := e.call(pm, http.MethodPatch, "/api/v1/crm/catalog/products/landline", `{"description":"x"}`, viewAsHeader, "admin", effectiveRoleHeader, "admin"); rec.Code != http.StatusOK {
		t.Errorf("forged headers broke the request: %d", rec.Code)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/crm/users", ""},
		{http.MethodPost, "/api/v1/crm/users", `{"username":"friend","role":"admin","password":"` + crmPassword + `"}`},
		{http.MethodDelete, "/api/v1/crm/users/lea.muster", ""},
		{http.MethodPost, "/api/v1/crm/lifecycle/advance", `{"days":1}`},
	} {
		// Forged role headers from the browser change nothing.
		rec := e.call(pm, c.method, c.path, c.body, viewAsHeader, "admin", effectiveRoleHeader, "admin", roleHeader, "admin")
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by the product manager = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	// Wrong passwords, directory accounts without one and unknown names all
	// fail the same way.
	for _, tc := range [][2]string{{"petra.pm", "wrong-password-1"}, {"lea.muster", crmPassword}, {"lea.muster", ""}, {"nobody", crmPassword}} {
		rec := e.login(tc[0], tc[1])
		if (rec.Code != http.StatusUnauthorized && rec.Code != http.StatusBadRequest) || len(rec.Result().Cookies()) != 0 {
			t.Errorf("login %s = %d", tc[0], rec.Code)
		}
	}
	// A CRM password never opens a name of the users file.
	if rec := e.login(testUser, crmPassword); rec.Code != http.StatusUnauthorized {
		t.Errorf("the administrator's name with a CRM password = %d", rec.Code)
	}
}

func TestCRMSessionFollowsTheAccount(t *testing.T) {
	e := newCRMEnv(t)
	c := e.account("marco.l2", "agent_l2")
	ok := func(c *http.Cookie) bool { return e.do(req{path: "/api/v1/snapshot", cookie: c}).Code == http.StatusOK }
	patch := func(body string) {
		t.Helper()
		if rec := e.call(e.admin, http.MethodPatch, "/api/v1/crm/users/marco.l2", body); rec.Code != http.StatusOK {
			t.Fatalf("patch = %d %s", rec.Code, rec.Body)
		}
	}
	if !ok(c) {
		t.Fatal("a fresh CRM session was rejected")
	}
	// A new role applies as soon as the cached lookup is ten seconds old.
	patch(`{"role":"supervisor"}`)
	if s, _ := e.session(c); s.Role != "agent_l2" {
		t.Errorf("the lookup was not cached: %+v", s)
	}
	e.tick()
	if s, _ := e.session(c); s.Role != "supervisor" || !slices.Contains(s.AllowedRoutes, "/agents") {
		t.Errorf("role after the change: %+v", s)
	}
	// Deactivated: the session ends; activated again: it is back.
	patch(`{"active":false}`)
	e.tick()
	if ok(c) {
		t.Fatal("the session of a deactivated account is still accepted")
	}
	if rec := e.login("marco.l2", crmPassword); rec.Code != http.StatusUnauthorized {
		t.Errorf("login of a deactivated account = %d", rec.Code)
	}
	patch(`{"active":true}`)
	e.tick()
	if !ok(c) {
		t.Fatal("the session did not come back with the account")
	}
	// A new password ends every session of the account.
	if rec := e.call(e.admin, http.MethodPost, "/api/v1/crm/users/marco.l2/password", `{"password":"another-passphrase-2"}`); rec.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	e.tick()
	if ok(c) {
		t.Fatal("a session from before the password reset is still accepted")
	}
	rec := e.login("marco.l2", "another-passphrase-2")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login with the new password = %d", rec.Code)
	}
	c = sessionOf(t, rec)
	// Deleted: gone.
	if rec := e.call(e.admin, http.MethodDelete, "/api/v1/crm/users/marco.l2", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	e.tick()
	if ok(c) {
		t.Fatal("the session of a deleted account is still accepted")
	}
	// The administrator of the users file never depended on any of it.
	if !ok(e.admin) {
		t.Fatal("the bootstrap session was rejected")
	}
}

func TestCRMOutageKeepsRecentSessionsOnly(t *testing.T) {
	e := newCRMEnv(t)
	c := e.account("nina.wfm", "wfm_planner")
	ok := func(c *http.Cookie) bool { return e.do(req{path: "/api/v1/snapshot", cookie: c}).Code == http.StatusOK }
	if !ok(c) {
		t.Fatal("a fresh session was rejected")
	}
	e.upstream.Close()
	e.tick()
	if !ok(c) {
		t.Fatal("a short crm-service outage signed the user out")
	}
	e.clock = e.clock.Add(crmStatusStale)
	if ok(c) {
		t.Fatal("a session was accepted long after crm-service answered last")
	}
	// The users file still works, and a CRM login fails closed.
	if rec := e.login(testUser, testPassword); rec.Code != http.StatusNoContent {
		t.Errorf("bootstrap login during the outage = %d", rec.Code)
	}
	if rec := e.login("nina.wfm", crmPassword); rec.Code != http.StatusUnauthorized {
		t.Errorf("CRM login during the outage = %d", rec.Code)
	}
}

// A cookie is only as good as its source: a signed session that claims a
// CRM account under the administrator's name, or without a tag, is refused.
func TestForgedSessionSources(t *testing.T) {
	e := newCRMEnv(t)
	c := e.account("lea.l1", "agent_l1")
	mint := func(s session) *http.Cookie {
		s.Issued, s.Expires = e.clock.Unix(), e.clock.Add(time.Hour).Unix()
		b, _ := json.Marshal(s)
		payload := base64.RawURLEncoding.EncodeToString(b)
		forged := *c
		forged.Value = payload + "." + sign([]byte(keyA), payload)
		return &forged
	}
	for name, s := range map[string]session{
		"the administrator's name as a CRM account": {User: testUser, Source: sourceCRM, Tag: "x", Role: "admin"},
		"a CRM account without a tag":               {User: "lea.l1", Source: sourceCRM, Role: "admin"},
		"a CRM account with a wrong tag":            {User: "lea.l1", Source: sourceCRM, Tag: "AAAAAAAAAAAA", Role: "admin"},
		"a directory account without a password":    {User: "lea.muster", Source: sourceCRM, Tag: "", Role: "admin"},
		"an unknown CRM account":                    {User: "ghost", Source: sourceCRM, Tag: "AAAAAAAAAAAA", Role: "admin"},
		"a CRM account as a file user":              {User: "lea.l1", Source: sourceFile, Tag: "AAAAAAAAAAAA", Role: "admin"},
	} {
		if rec := e.do(req{path: "/api/v1/session", cookie: mint(s)}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
		}
	}
	// The role of a session comes from crm-service, not from the cookie.
	var real session
	payload, _, _ := strings.Cut(c.Value, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	_ = json.Unmarshal(raw, &real)
	if real.Source != sourceCRM || real.Role != "agent_l1" || real.Tag == "" {
		t.Fatalf("issued session: %+v", real)
	}
	real.Role = "admin"
	if s, code := e.session(mint(real)); code != http.StatusOK || s.Role != "agent_l1" {
		t.Errorf("a cookie raised its own role: %+v (%d)", s, code)
	}
	// A session issued before v3 (no role, no source) is the users file's.
	if s, code := e.session(mint(session{User: testUser, Tag: e.svc.auth.creds.Load().tags[testUser]})); code != http.StatusOK || s.Role != "admin" {
		t.Errorf("a v2 session: %+v (%d)", s, code)
	}
}

// What the proxy tells crm-service about the caller, and what it keeps away
// from it.
func TestCRMProxyRolesAndInternalRoutes(t *testing.T) {
	got := make(chan seen, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- seen{r.Method + " " + r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Clone(), 0}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer upstream.Close()
	// Without a login every visitor is an administrator who may view as
	// another role; crm-service keeps anonymous visitors read-only.
	h := crmService(t, strings.TrimPrefix(upstream.URL, "http://")).Handler()
	for _, tc := range []struct{ viewAs, role, effective string }{
		{"", "admin", "admin"}, {"product_manager", "admin", "product_manager"}, {"root", "admin", "admin"}, {"agent_l1\r\nX: 1", "admin", "admin"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/crm/users", nil)
		r.Header.Set(roleHeader, "supervisor")
		r.Header.Set(effectiveRoleHeader, "supervisor")
		r.Header.Set(bootstrapHeader, "mallory")
		if tc.viewAs != "" {
			r.Header.Set(viewAsHeader, tc.viewAs)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		s := <-got
		if s.header.Get(roleHeader) != tc.role || s.header.Get(effectiveRoleHeader) != tc.effective || s.header.Get(viewAsHeader) != "" ||
			s.header.Get(bootstrapHeader) != "" || s.header.Get(userHeader) != "anonymous" {
			t.Errorf("view as %q: forwarded %v", tc.viewAs, s.header)
		}
	}
	// PUT and DELETE pass, as GET, POST and PATCH always did.
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodPost} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/api/v1/crm/catalog/products/landline", strings.NewReader(`{}`)))
		if s := <-got; rec.Code != http.StatusOK || s.path != m+" /v1/catalog/products/landline" {
			t.Errorf("%s forwarded as %q (%d)", m, s.path, rec.Code)
		}
	}
	// crm-service's internal routes are not for browsers.
	for _, c := range [][2]string{{http.MethodGet, "/api/v1/crm/internal/auth/user/lea.muster"}, {http.MethodPost, "/api/v1/crm/internal/auth/verify"},
		{http.MethodGet, "/api/v1/crm/internal"}, {http.MethodDelete, "/api/v1/crm/internal/anything"}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c[0], c[1], strings.NewReader(`{}`)))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d", c[0], c[1], rec.Code)
		}
		select {
		case s := <-got:
			t.Errorf("%s reached crm-service as %s", c[1], s.path)
		default:
		}
	}
	// A path that only starts like it is an ordinary route.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/crm/internals", nil))
	if s := <-got; s.path != "GET /v1/internals" {
		t.Errorf("forwarded as %q", s.path)
	}

	// With the login the names of the users file go to the account routes
	// only.
	e := newAuthEnv(t)
	e.svc.cfg.CRMAddr = strings.TrimPrefix(upstream.URL, "http://")
	e.h = e.svc.Handler()
	c := e.sessionCookie()
	for path, want := range map[string]string{"/api/v1/crm/users": testUser, "/api/v1/crm/customers": ""} {
		if rec := e.do(req{path: path, cookie: c, header: map[string]string{bootstrapHeader: "mallory", viewAsHeader: "wfm_planner"}}); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		s := <-got
		if s.header.Get(bootstrapHeader) != want || s.header.Get(roleHeader) != "admin" || s.header.Get(effectiveRoleHeader) != "wfm_planner" ||
			s.header.Get(userHeader) != testUser {
			t.Errorf("%s: forwarded %v", path, s.header)
		}
	}
}

func TestV3PagesAndSessionWithoutLogin(t *testing.T) {
	h := webService(t, site)
	want := []string{"/", "/wallboard", "/flow", "/crm", "/catalog", "/queues", "/agents", "/call-lab",
		"/report", "/wfm", "/inbox", "/portal", "/workspace", "/voice", "/finops", "/admin/users",
		"/monitor", "/routing", "/flows", "/integrations", "/adherence", "/warroom", "/twin"}
	if !slices.Equal(pages, want) || !slices.Equal(api.AllowedRoutesFor(api.PlatformRoleAdmin), pages) {
		t.Fatalf("pages = %v", pages)
	}
	for _, path := range pages {
		if rec := get(h, path); rec.Code != http.StatusOK || rec.Body.String() != "<html>" {
			t.Errorf("%s = %d %q", path, rec.Code, rec.Body)
		}
		if safeNext(path) != path {
			t.Errorf("the login does not return to %s", path)
		}
	}
	for _, r := range api.PlatformRoles {
		routes := api.AllowedRoutesFor(r)
		if len(routes) == 0 || routes[0] != "/" {
			t.Errorf("%s: %v", r, routes)
		}
		for _, p := range routes {
			if !slices.Contains(pages, p) {
				t.Errorf("%s may open %s, which is not a page", r, p)
			}
		}
		if (r == api.PlatformRoleAdmin) != slices.Contains(routes, "/admin/users") {
			t.Errorf("%s and the account page: %v", r, routes)
		}
	}
	if len(api.AllowedRoutesFor("root")) != 0 {
		t.Error("an unknown role opens pages")
	}
	for _, path := range []string{"/admin", "/admin/", "/admin/users/", "/users"} {
		if rec := get(h, path); rec.Code == http.StatusOK {
			t.Errorf("%s is served", path)
		}
	}
	// Without a login there is no account; viewing as a role still works.
	if rec := get(h, "/api/v1/session"); strings.TrimSpace(rec.Body.String()) != `{"auth":false}` {
		t.Errorf("session without login = %s", rec.Body)
	}
	var s sessionBody
	rec := get(h, "/api/v1/session", viewAsHeader, "wfm_planner")
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || s.Auth || s.User != "" || s.Role != "admin" || s.EffectiveRole != "wfm_planner" ||
		!slices.Equal(s.AllowedRoutes, api.AllowedRoutesFor(api.PlatformRoleWFMPlanner)) {
		t.Errorf("session viewed as a planner = %s", rec.Body)
	}
}
