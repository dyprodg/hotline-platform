package crm

// /v1/flows/*: Flow Studio. Drafts, validation, immutable published
// versions with SHA-256, rollback, diff and a step-by-step debugger that
// runs against the mock Data Actions and the live routing configuration
// (schedules, emergency groups).

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/flowengine"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	maxDebugSessions = 64
	debugSessionTTL  = 15 * time.Minute
	maxFlowNodes     = 120
)

var flowIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)

type debugSession struct {
	flowID  string
	version int
	sess    *flowengine.Session
	created time.Time
}

type flowsModule struct {
	store   *flowengine.Store
	engine  *flowengine.Engine
	routing *routingModule
	integ   *integrationsModule
	now     func() time.Time

	mu       sync.Mutex
	sessions map[string]*debugSession
}

func newFlowsModule(now func() time.Time, routing *routingModule, integ *integrationsModule) (*flowsModule, error) {
	m := &flowsModule{
		store: flowengine.NewStore(now),
		engine: &flowengine.Engine{
			ActionInvoker:   integ.exec,
			ScheduleSource:  routing.store,
			EmergencyActive: routing.store.EmergencyActive,
			Clock:           now,
		},
		routing:  routing,
		integ:    integ,
		now:      now,
		sessions: map[string]*debugSession{},
	}
	seed := flowengine.SeedInboundMain()
	// The seed's emergency check points at the fiber outage group of the
	// published routing configuration.
	for i, n := range seed.Nodes {
		if n.Type == flowengine.NodeEmergencyCheck {
			seed.Nodes[i].Config["group"] = "eg_fiber_outage"
		}
	}
	if _, err := m.store.SaveDraft(seed); err != nil {
		return nil, err
	}
	if _, err := m.store.Publish(seed.ID, m.references()); err != nil {
		return nil, err
	}
	return m, nil
}

// references are the entities a flow may point at: the published routing
// configuration, the registered Data Actions and the seed prompts.
func (m *flowsModule) references() flowengine.References {
	refs := flowengine.SeedReferences()
	cfg := m.routing.store.Active().Config
	add := func(dst map[string]bool, id string) { dst[id] = true }
	for _, q := range cfg.Queues {
		add(refs.Queues, q.ID)
	}
	for _, sk := range cfg.Skills {
		add(refs.Skills, sk.ID)
	}
	for _, sg := range cfg.ScheduleGroups {
		add(refs.Schedules, sg.ID)
	}
	for _, eg := range cfg.EmergencyGroups {
		add(refs.EmergencyGroups, eg.ID)
	}
	for _, a := range m.integ.exec.List() {
		add(refs.Actions, a.ID)
	}
	return refs
}

func keys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (s *Service) routesFlows(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/flows", s.flowList)
	mux.HandleFunc("GET /v1/flows/meta", s.flowMeta)
	mux.HandleFunc("GET /v1/flows/journal", s.flowJournal)
	mux.HandleFunc("GET /v1/flows/{id}", s.flowGet)
	mux.HandleFunc("PUT /v1/flows/{id}", s.flowSave)
	mux.HandleFunc("POST /v1/flows/{id}/validate", s.flowValidate)
	mux.HandleFunc("POST /v1/flows/{id}/publish", s.flowPublish)
	mux.HandleFunc("POST /v1/flows/{id}/rollback", s.flowRollback)
	mux.HandleFunc("GET /v1/flows/{id}/diff", s.flowDiff)
	mux.HandleFunc("POST /v1/flows/{id}/debug/start", s.flowDebugStart)
	mux.HandleFunc("POST /v1/flows/{id}/debug/step", s.flowDebugStep)
}

func (s *Service) flowList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.flows.store.ListFlows())
}

// flowMeta lists node types and the entities a flow may reference, for the
// designer's palette and inspector.
func (s *Service) flowMeta(w http.ResponseWriter, _ *http.Request) {
	refs := s.v4.flows.references()
	writeJSON(w, http.StatusOK, map[string]any{
		"node_types": flowengine.AllNodeTypes,
		"references": map[string][]string{
			"queues": keys(refs.Queues), "skills": keys(refs.Skills), "actions": keys(refs.Actions),
			"prompts": keys(refs.Prompts), "modules": keys(refs.Modules), "schedules": keys(refs.Schedules),
			"emergency_groups": keys(refs.EmergencyGroups), "data_tables": keys(refs.DataTables),
		},
	})
}

func (s *Service) flowJournal(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.flows.store.Journal())
}

func (s *Service) flowGet(w http.ResponseWriter, r *http.Request) {
	st := s.v4.flows.store
	id := r.PathValue("id")
	draft, hasDraft := st.GetDraft(id)
	pub, hasPub := st.GetPublished(id)
	if !hasDraft && !hasPub {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such flow")
		return
	}
	versions := st.ListVersions(id)
	summary := make([]map[string]any, 0, len(versions))
	for _, v := range versions {
		summary = append(summary, map[string]any{"version": v.Version, "sha256": v.SHA256, "state": v.State})
	}
	out := map[string]any{"id": id, "versions": summary}
	if hasDraft {
		out["draft"] = draft
	}
	if hasPub {
		out["published"] = pub
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) flowSave(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	id := r.PathValue("id")
	if !flowIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "flow id must match ^[a-z][a-z0-9_]{2,63}$")
		return
	}
	var doc opsapi.FlowDocument
	if !decode(w, r, &doc) {
		return
	}
	if doc.ID == "" {
		doc.ID = id
	}
	if doc.ID != id || len(doc.Nodes) > maxFlowNodes {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "flow id mismatch or too many nodes")
		return
	}
	saved, err := s.v4.flows.store.SaveDraft(doc)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "flow cannot be saved")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": saved, "validation": flowengine.Validate(saved, s.v4.flows.references())})
}

func (s *Service) flowValidate(w http.ResponseWriter, r *http.Request) {
	res, err := s.v4.flows.store.Validate(r.PathValue("id"), s.v4.flows.references())
	if err != nil {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no draft for this flow")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) flowPublish(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	doc, err := s.v4.flows.store.Publish(r.PathValue("id"), s.v4.flows.references())
	var ve *flowengine.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "flow is invalid", "code": api.ErrBadRequest, "validation": ve.Result})
		return
	case err != nil:
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no draft for this flow")
		return
	}
	s.v4.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventConfigPublished, ID: doc.ID,
		Why:  "flow " + doc.ID + " v" + strconv.Itoa(doc.Version) + " published by " + actorName(r),
		Data: map[string]any{"kind": "flow", "version": doc.Version, "sha256": doc.SHA256}})
	writeJSON(w, http.StatusOK, doc)
}

func (s *Service) flowRollback(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if !decode(w, r, &body) {
		return
	}
	doc, err := s.v4.flows.store.Rollback(r.PathValue("id"), body.Version)
	if err != nil {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such flow version")
		return
	}
	s.v4.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventConfigPublished, ID: doc.ID,
		Why:  "flow " + doc.ID + " rolled back to v" + strconv.Itoa(doc.Version) + " by " + actorName(r),
		Data: map[string]any{"kind": "flow", "version": doc.Version, "sha256": doc.SHA256, "rollback": true}})
	writeJSON(w, http.StatusOK, doc)
}

// flowDiff compares two versions (?from=1&to=2); "draft" names the draft.
// Defaults: the active version against the draft.
func (s *Service) flowDiff(w http.ResponseWriter, r *http.Request) {
	st := s.v4.flows.store
	id := r.PathValue("id")
	get := func(ref string) (opsapi.FlowDocument, bool) {
		switch ref {
		case "draft":
			return st.GetDraft(id)
		case "", "active":
			return st.GetPublished(id)
		}
		v, err := strconv.Atoi(ref)
		if err != nil {
			return opsapi.FlowDocument{}, false
		}
		return st.GetVersion(id, v)
	}
	q := r.URL.Query()
	to := q.Get("to")
	if to == "" {
		to = "draft"
	}
	a, okA := get(q.Get("from"))
	b, okB := get(to)
	if !okA || !okB {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such flow version")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": a.Version, "to": b.Version, "diff": flowengine.Diff(a, b)})
}

func newSessionID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return "dbg_" + hex.EncodeToString(b)
}

// flowDebugStart opens a debugger session on the draft (default) or the
// published flow with caller variables (number, customer, language).
func (s *Service) flowDebugStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string         `json:"source"` // draft | published
		Vars   map[string]any `json:"vars"`
	}
	if !decode(w, r, &body) {
		return
	}
	m := s.v4.flows
	id := r.PathValue("id")
	var doc opsapi.FlowDocument
	var ok bool
	if body.Source == "published" {
		doc, ok = m.store.GetPublished(id)
	} else {
		doc, ok = m.store.GetDraft(id)
		if !ok {
			doc, ok = m.store.GetPublished(id)
		}
	}
	if !ok {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such flow")
		return
	}
	vars := body.Vars
	if vars == nil {
		vars = map[string]any{"call": map[string]any{"customer_id": "C-0042", "ani": "+41 44 *** ** 12", "language": "de"}}
	}
	sess, err := m.engine.Start(doc, vars)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "flow cannot start: "+err.Error())
		return
	}
	sid := newSessionID()
	now := m.now()
	m.mu.Lock()
	for k, d := range m.sessions {
		if now.Sub(d.created) > debugSessionTTL {
			delete(m.sessions, k)
		}
	}
	if len(m.sessions) >= maxDebugSessions {
		m.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, api.ErrUnavailable, "too many debugger sessions; try again later")
		return
	}
	m.sessions[sid] = &debugSession{flowID: id, version: doc.Version, sess: sess, created: now}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, debugView(sid, doc.Version, sess, nil))
}

func debugView(sid string, version int, sess *flowengine.Session, steps []flowengine.DebugStep) map[string]any {
	if steps == nil {
		steps = []flowengine.DebugStep{}
	}
	return map[string]any{
		"session_id": sid, "version": version, "current_node": sess.CurrentNode(), "done": sess.Done(),
		"vars": sess.Vars(), "steps": steps, "trace": sess.Trace(),
	}
}

// flowDebugStep sends step, continue or input (DTMF / in-queue event).
func (s *Service) flowDebugStep(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		Action    string `json:"action"` // step | continue | input
		Input     string `json:"input"`
	}
	if !decode(w, r, &body) {
		return
	}
	m := s.v4.flows
	m.mu.Lock()
	d, ok := m.sessions[body.SessionID]
	m.mu.Unlock()
	if !ok || d.flowID != r.PathValue("id") {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such debugger session")
		return
	}
	var steps []flowengine.DebugStep
	var err error
	m.mu.Lock() // a session is not safe for concurrent steps
	switch body.Action {
	case "", "step":
		var st flowengine.DebugStep
		if st, err = d.sess.Step(r.Context()); err == nil {
			steps = []flowengine.DebugStep{st}
		}
	case "continue":
		steps, err = d.sess.Continue(r.Context())
	case "input":
		if len(body.Input) > 32 {
			m.mu.Unlock()
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "input is too long")
			return
		}
		var st flowengine.DebugStep
		if st, err = d.sess.SendInput(r.Context(), body.Input); err == nil {
			steps = []flowengine.DebugStep{st}
		}
	default:
		m.mu.Unlock()
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "action must be step, continue or input")
		return
	}
	view := debugView(body.SessionID, d.version, d.sess, steps)
	m.mu.Unlock()
	if err != nil {
		view["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, view)
}
