package crm

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/flowengine"
	"github.com/dyprodg/hotline-platform/internal/integrations"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/rta"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// liveService is a service whose live world has run for a while.
func liveService(t *testing.T, minutes int) (*Service, time.Time) {
	t.Helper()
	s := newService(t, Config{})
	at := s.v4.acd.eng.Now()
	for i := 0; i < minutes*2; i++ {
		at = at.Add(30 * time.Second)
		s.tickV4(at)
	}
	return s, at
}

func decodeLoose(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode: %v\n%s", err, rec.Body)
	}
}

func TestV4ACDSnapshotIsAliveAndRealistic(t *testing.T) {
	s, _ := liveService(t, 40)
	c := rest{t: t, h: s.APIHandler()}
	var snap opsSnapshot
	decodeLoose(t, c.do(http.MethodGet, "/v1/acd/snapshot", ""), &snap)
	if len(snap.Agents) != len(seedAgents) || len(snap.Sites) != 4 || len(snap.Queues) < 8 {
		t.Fatalf("agents %d sites %d queues %d", len(snap.Agents), len(snap.Sites), len(snap.Queues))
	}
	onQueue := 0
	for _, a := range snap.Agents {
		if a.Presence == opsapi.PresenceOnQueue {
			onQueue++
		}
	}
	if onQueue < 6 {
		t.Fatalf("only %d agents on queue", onQueue)
	}
	var offered, answered int
	for _, k := range snap.QueueKPIs {
		offered += k.Offered
		answered += k.Answered
	}
	if offered < 50 || answered == 0 {
		t.Fatalf("no traffic after 40 minutes: offered %d answered %d", offered, answered)
	}
	var wrapped, sip bool
	for _, ix := range snap.Interactions {
		wrapped = wrapped || strings.HasPrefix(ix.Attributes["wrapup.code"], "WU_")
		sip = sip || ix.Attributes["sip.transport"] == "TLS"
	}
	if !wrapped || !sip {
		t.Fatalf("wrap-up %v, SIP metadata %v", wrapped, sip)
	}
}

func TestV4CommandsDryRunAndRoles(t *testing.T) {
	s, _ := liveService(t, 5)
	h := s.APIHandler()
	sup := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	agent := rest{t: t, h: h, user: "ann", role: string(api.PlatformRoleAgentL1)}

	cmd := `{"type":"agent.queue_assign","agent_ids":["a-zh-04","a-zh-05"],"args":{"vq_id":"VQ_FIBER_TECH_DE"}}`
	var preview opsapi.CommandResult
	decodeLoose(t, sup.do(http.MethodPost, "/v1/acd/commands?dry_run=1", cmd), &preview)
	if preview.Impact == nil || len(preview.Impact.Queues) == 0 || len(preview.Applied) != 2 {
		t.Fatalf("dry run without impact: %+v", preview)
	}
	if a, _ := s.v4.acd.eng.Agent("a-zh-04"); containsQueue(a.Queues, "VQ_FIBER_TECH_DE") {
		t.Fatal("dry run changed the live state")
	}
	var applied opsapi.CommandResult
	decodeLoose(t, sup.do(http.MethodPost, "/v1/acd/commands", cmd), &applied)
	if a, _ := s.v4.acd.eng.Agent("a-zh-04"); !containsQueue(a.Queues, "VQ_FIBER_TECH_DE") {
		t.Fatalf("command not applied: %+v", applied)
	}
	agent.code(http.MethodPost, "/v1/acd/commands", cmd, http.StatusForbidden, api.ErrForbidden)
	sup.code(http.MethodPost, "/v1/acd/commands", `{"type":"queue.set_emergency","args":{"vq_id":"VQ_FIBER_TECH_DE","active":true}}`,
		http.StatusForbidden, api.ErrForbidden)
	sup.code(http.MethodPost, "/v1/acd/commands", `{"type":"nope"}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code(http.MethodGet, "/v1/acd/interactions/i-nope/trace", "", http.StatusNotFound, api.ErrNotFound)

	snap := s.v4.acd.eng.Snapshot()
	var tr struct {
		Interaction opsapi.Interaction `json:"interaction"`
		Trace       []opsapi.Decision  `json:"trace"`
	}
	decodeLoose(t, sup.do(http.MethodGet, "/v1/acd/interactions/"+snap.Interactions[0].ID+"/trace", ""), &tr)
	if tr.Interaction.ID != snap.Interactions[0].ID {
		t.Fatalf("trace for the wrong interaction: %+v", tr)
	}
}

func containsQueue(qs []string, q string) bool {
	for _, x := range qs {
		if x == q {
			return true
		}
	}
	return false
}

func TestV4ChaosSiteDown(t *testing.T) {
	s, _ := liveService(t, 5)
	sup := rest{t: t, h: s.APIHandler(), user: "sam", role: string(api.PlatformRoleSupervisor)}
	var out struct {
		Sites []struct {
			ID string `json:"id"`
			Up bool   `json:"up"`
		} `json:"sites"`
	}
	decodeLoose(t, sup.do(http.MethodPost, "/v1/acd/chaos", `{"action":"site_down","site":"site_ge"}`), &out)
	for _, site := range out.Sites {
		if site.ID == "site_ge" && site.Up {
			t.Fatal("site_ge still up")
		}
	}
	if a, _ := s.v4.acd.eng.Agent("a-ge-01"); a.Presence != opsapi.PresenceOffline {
		t.Fatalf("Geneva agent is %s", a.Presence)
	}
	sup.ok(http.MethodPost, "/v1/acd/chaos", `{"action":"surge","vq":"VQ_FIBER_TECH_DE","factor":3,"burst":5}`, nil)
	sup.code(http.MethodPost, "/v1/acd/chaos", `{"action":"surge","vq":"VQ_FIBER_TECH_DE","factor":99}`, http.StatusBadRequest, api.ErrBadRequest)
	sup.code(http.MethodPost, "/v1/acd/chaos", `{"action":"site_down","site":"site_xx"}`, http.StatusNotFound, api.ErrNotFound)
}

func TestV4OpsStreamSnapshotDeltaAndResume(t *testing.T) {
	s, _ := liveService(t, 1)
	srv := httptest.NewServer(s.APIHandler())
	defer srv.Close()

	read := func(lastID string, want int) (events []string, ids []string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/ops/stream?topics=agents,queues,interactions,ops", nil)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
			t.Fatalf("content type %q", ct)
		}
		// Produce traffic while the client listens.
		go func() {
			for i := 0; i < 5; i++ {
				s.v4.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventCommandApplied, ID: "probe"})
			}
		}()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 4<<20)
		for sc.Scan() && len(events) < want {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				events = append(events, strings.TrimPrefix(line, "event: "))
			case strings.HasPrefix(line, "id: "):
				ids = append(ids, strings.TrimPrefix(line, "id: "))
			}
		}
		return events, ids
	}

	events, ids := read("", 4)
	if len(events) < 4 || events[0] != "hello" || events[1] != "snapshot" || events[2] != "delta" {
		t.Fatalf("first connect: %v", events)
	}
	last := ids[len(ids)-1]
	events, _ = read(last, 3)
	if events[0] != "hello" || events[1] != "delta" {
		t.Fatalf("resume must skip the snapshot: %v", events)
	}
	events, _ = read("999999999", 2)
	if events[1] != "snapshot" {
		t.Fatalf("an unknown Last-Event-ID must get a snapshot: %v", events)
	}
	c := rest{t: t, h: s.APIHandler()}
	c.code(http.MethodGet, "/v1/ops/stream?topics=bogus", "", http.StatusBadRequest, api.ErrBadRequest)
}

func TestV4RoutingPublishAndEmergency(t *testing.T) {
	s := newService(t, Config{})
	h := s.APIHandler()
	sup := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	var cfg struct {
		Active struct {
			Version int `json:"version"`
		} `json:"active"`
		Draft json.RawMessage `json:"draft"`
	}
	decodeLoose(t, sup.do(http.MethodGet, "/v1/routing/config", ""), &cfg)
	if cfg.Active.Version != 1 {
		t.Fatalf("active version %d", cfg.Active.Version)
	}
	var res struct {
		Validation validationView `json:"validation"`
	}
	decodeLoose(t, sup.do(http.MethodPut, "/v1/routing/draft", `{"skills":[],"queues":[{"id":"","name":""}]}`), &res)
	if res.Validation.Valid {
		t.Fatal("an empty queue must not validate")
	}
	if rec := sup.do(http.MethodPost, "/v1/routing/publish", `{"note":"bad"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("publish of an invalid draft = %d", rec.Code)
	}
	decodeLoose(t, sup.do(http.MethodPut, "/v1/routing/draft", string(cfg.Draft)), &res)
	if !res.Validation.Valid {
		t.Fatalf("seed must validate: %+v", res.Validation)
	}
	sup.ok(http.MethodPost, "/v1/routing/publish", `{"note":"same again"}`, nil)
	sup.ok(http.MethodPost, "/v1/routing/emergency", `{"group_id":"eg_fiber_outage","active":true,"reason":"Fibre cut Zürich-Altstetten"}`, nil)
	if !s.v4.acd.eng.QueueEmergency("VQ_FIBER_TECH_DE") {
		t.Fatal("emergency did not reach the ACD")
	}
	sup.ok(http.MethodPost, "/v1/routing/rollback", `{"version":1,"note":"back"}`, nil)
	if s.v4.acd.eng.QueueEmergency("VQ_FIBER_TECH_DE") {
		t.Fatal("rollback must clear the emergency in the ACD")
	}
	sup.ok(http.MethodGet, "/v1/routing/schedules", "", nil)
	sup.ok(http.MethodGet, "/v1/routing/holidays?canton=GE&year=2027", "", nil)
	sup.code(http.MethodGet, "/v1/routing/holidays?canton=XX", "", http.StatusBadRequest, api.ErrBadRequest)
	rest{t: t, h: h, user: "ann", role: string(api.PlatformRoleAgentL1)}.code(http.MethodPost, "/v1/routing/publish", `{}`, http.StatusForbidden, api.ErrForbidden)
}

func TestV4FlowsRoundTripPublishDebug(t *testing.T) {
	s := newService(t, Config{})
	sup := rest{t: t, h: s.APIHandler(), user: "sam", role: string(api.PlatformRoleSupervisor)}
	var flow struct {
		Draft opsapi.FlowDocument `json:"draft"`
	}
	decodeLoose(t, sup.do(http.MethodGet, "/v1/flows/flow_inbound_main", ""), &flow)
	body, _ := json.Marshal(flow.Draft)
	var saved struct {
		Validation flowengine.ValidationResult `json:"validation"`
	}
	decodeLoose(t, sup.do(http.MethodPut, "/v1/flows/flow_inbound_main", string(body)), &saved)
	if !saved.Validation.Valid {
		t.Fatalf("seed flow does not survive a JSON round trip: %+v", saved.Validation)
	}
	var pub opsapi.FlowDocument
	decodeLoose(t, sup.do(http.MethodPost, "/v1/flows/flow_inbound_main/publish", `{}`), &pub)
	if pub.Version != 2 || pub.SHA256 == "" {
		t.Fatalf("published %+v", pub)
	}
	sup.ok(http.MethodGet, "/v1/flows/flow_inbound_main/diff?from=1&to=2", "", nil)
	sup.ok(http.MethodGet, "/v1/flows/meta", "", nil)

	var dbg struct {
		SessionID string                 `json:"session_id"`
		Done      bool                   `json:"done"`
		Steps     []flowengine.DebugStep `json:"steps"`
	}
	decodeLoose(t, sup.do(http.MethodPost, "/v1/flows/flow_inbound_main/debug/start", `{}`), &dbg)
	decodeLoose(t, sup.do(http.MethodPost, "/v1/flows/flow_inbound_main/debug/step",
		`{"session_id":"`+dbg.SessionID+`","action":"continue"}`), &dbg)
	var action *flowengine.DebugStep
	for i := range dbg.Steps {
		if dbg.Steps[i].ActionResponse != nil {
			action = &dbg.Steps[i]
		}
	}
	if !dbg.Done || action == nil || action.ActionResponse.Status != http.StatusOK {
		t.Fatalf("debugger did not run the mock data action: %+v", dbg)
	}
	bad := strings.Replace(string(body), `"start":"n1"`, `"start":"n99"`, 1)
	sup.ok(http.MethodPut, "/v1/flows/flow_inbound_main", bad, nil)
	if rec := sup.do(http.MethodPost, "/v1/flows/flow_inbound_main/publish", `{}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid flow published: %d", rec.Code)
	}
	sup.code(http.MethodPut, "/v1/flows/Bad-ID", `{}`, http.StatusBadRequest, api.ErrBadRequest)
}

func TestV4IntegrationsMockOnly(t *testing.T) {
	s := newService(t, Config{})
	sup := rest{t: t, h: s.APIHandler(), user: "sam", role: string(api.PlatformRoleSupervisor)}
	var exec struct {
		Response opsapi.ActionResponse   `json:"response"`
		Calls    []integrations.MockCall `json:"calls"`
	}
	decodeLoose(t, sup.do(http.MethodPost, "/v1/integrations/actions/da_crm_customer_lookup/execute", `{"inputs":{"customer_id":"C-0042"}}`), &exec)
	if exec.Response.Status != http.StatusOK || len(exec.Calls) == 0 || !strings.Contains(exec.Calls[0].URL, opsapi.MockHost) {
		t.Fatalf("execute: %+v", exec)
	}
	rec := sup.do(http.MethodGet, "/v1/integrations/secrets", "")
	var profiles []integrations.AuthProfile
	decodeLoose(t, rec, &profiles)
	if len(profiles) == 0 || !strings.HasPrefix(profiles[0].Fingerprint, "sha256:") {
		t.Fatalf("secrets: %s", rec.Body)
	}
	var rotated integrations.AuthProfile
	decodeLoose(t, sup.do(http.MethodPost, "/v1/integrations/secrets/auth_crm_bearer/rotate", `{}`), &rotated)
	if rotated.Version < 2 {
		t.Fatalf("rotate: %+v", rotated)
	}
	var sent []deliveryView
	decodeLoose(t, sup.do(http.MethodPost, "/v1/integrations/webhooks/test", `{"event":"queue.sla_breach"}`), &sent)
	if len(sent) != len(seedSubscriptions) {
		t.Fatalf("test webhook reached %d subscribers", len(sent))
	}
	var failed, delivered bool
	for _, d := range sent {
		if !strings.HasPrefix(d.SignatureHeader, "v1=") {
			t.Fatalf("unsigned delivery %+v", d)
		}
		failed = failed || (d.SubscriptionID == "sub_legacy_bi" && d.State != string(integrations.DeliveryDelivered))
		delivered = delivered || d.State == string(integrations.DeliveryDelivered)
	}
	if !failed || !delivered {
		t.Fatalf("expected one failing and some delivered: %+v", sent)
	}
	sup.ok(http.MethodPost, "/v1/integrations/faults", `{"path_prefix":"/v1/customers/","status":500}`, nil)
	decodeLoose(t, sup.do(http.MethodPost, "/v1/integrations/actions/da_crm_customer_lookup/execute", `{"inputs":{"customer_id":"C-0042"}}`), &exec)
	if exec.Response.Status == http.StatusOK {
		t.Fatalf("fault not applied: %+v", exec.Response)
	}
	sup.ok(http.MethodGet, "/v1/integrations/overview", "", nil)
	sup.ok(http.MethodGet, "/v1/integrations/dlq", "", nil)
	sup.ok(http.MethodPost, "/v1/integrations/dlq/replay", `{}`, nil)
	sup.ok(http.MethodGet, "/v1/integrations/calls?limit=5", "", nil)
}

func TestV4AdherenceNamedByDefault(t *testing.T) {
	s, _ := liveService(t, 20)
	h := s.APIHandler()
	sup := rest{t: t, h: h, user: "sam", role: string(api.PlatformRoleSupervisor)}
	var snap rta.Snapshot
	decodeLoose(t, sup.do(http.MethodGet, "/v1/rta/snapshot", ""), &snap)
	if snap.Pseudonymized || len(snap.Agents) == 0 {
		t.Fatalf("snapshot: pseudo %v agents %d", snap.Pseudonymized, len(snap.Agents))
	}
	named := false
	for _, a := range snap.Agents {
		named = named || a.Name == "Lena Meier"
	}
	if !named {
		t.Fatal("agents must be named by default")
	}
	var pseudo rta.Snapshot
	decodeLoose(t, sup.do(http.MethodGet, "/v1/rta/snapshot?pseudonymize=1", ""), &pseudo)
	for _, a := range pseudo.Agents {
		if a.Name == "Lena Meier" {
			t.Fatal("pseudonymized snapshot shows a name")
		}
	}
	var exc *rta.Exception
	for _, a := range snap.Agents {
		for i := range a.Exceptions {
			if !a.Exceptions[i].Excused {
				exc = &a.Exceptions[i]
			}
		}
	}
	if exc == nil || snap.OpenExceptions == 0 {
		t.Fatal("the habits should produce at least one exception")
	}
	rest{t: t, h: h, user: "ann", role: string(api.PlatformRoleAgentL1)}.code(http.MethodPost,
		"/v1/rta/exceptions/"+exc.ID+"/excuse", `{"reason_code":"medical"}`, http.StatusForbidden, api.ErrForbidden)
	sup.ok(http.MethodPost, "/v1/rta/exceptions/"+exc.ID+"/excuse", `{"reason_code":"technical_issue","note":"VPN down"}`, nil)
	sup.code(http.MethodPost, "/v1/rta/exceptions/"+exc.ID+"/excuse", `{"reason_code":"technical_issue"}`, http.StatusConflict, api.ErrConflict)
	var audit struct {
		ChainValid bool `json:"chain_valid"`
	}
	decodeLoose(t, sup.do(http.MethodGet, "/v1/rta/audit", ""), &audit)
	if !audit.ChainValid {
		t.Fatal("audit chain broken")
	}
}
