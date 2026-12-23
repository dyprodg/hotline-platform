package crm

// /v1/routing/*: the routing configuration hub (skills, Ring-Routing
// queues, Swiss cantonal schedules, capacity matrix, emergency groups).
// Every change is a draft first; publish, rollback and the emergency switch
// produce immutable versions and reach the live ACD at once.

import (
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/acd"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/routingcfg"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

type routingModule struct {
	store *routingcfg.Store
	now   func() time.Time
	mu    sync.Mutex
	// onPublish is called with every newly active version.
	onPublish []func(routingcfg.VersionRecord)
}

func newRoutingModule(now func() time.Time) (*routingModule, error) {
	st, err := routingcfg.NewStore(routingcfg.HelvetiaTelSeed(), now)
	if err != nil {
		return nil, err
	}
	return &routingModule{store: st, now: now}, nil
}

func (m *routingModule) published(rec routingcfg.VersionRecord) {
	m.mu.Lock()
	hooks := append([]func(routingcfg.VersionRecord){}, m.onPublish...)
	m.mu.Unlock()
	for _, h := range hooks {
		h(rec)
	}
}

// queueSpecs converts the active queues into ACD specs: ring thresholds
// and proficiency floors come from the published configuration.
func queueSpecs(cfg routingcfg.Config) []acd.QueueSpec {
	out := make([]acd.QueueSpec, 0, len(cfg.Queues))
	for _, q := range cfg.Queues {
		spec := acd.QueueSpec{
			QueueConfig:    q.ToAPIQueueConfig(),
			RequiredSkills: append([]string(nil), q.RequiredSkills...),
			AHTSec:         ahtFor(q.Channel),
			OfferedPerHour: offeredPerHour[q.ID],
		}
		for _, r := range q.Rings {
			spec.RingRules = append(spec.RingRules, acd.RingRule{Ring: r.Ring, AfterWaitSec: r.WaitThresholdSec, MinSkill: r.MinProficiency})
		}
		out = append(out, spec)
	}
	return out
}

func ahtFor(ch opsapi.Channel) int {
	switch ch {
	case opsapi.ChannelChat:
		return 420
	case opsapi.ChannelMail, opsapi.ChannelPortal:
		return 540
	default:
		return 270
	}
}

// emergencyQueues are the queues an active emergency group covers.
func emergencyQueues(cfg routingcfg.Config) map[string]bool {
	out := map[string]bool{}
	for _, g := range cfg.EmergencyGroups {
		if !g.Active {
			continue
		}
		if g.Scope == "global" {
			for _, q := range cfg.Queues {
				out[q.ID] = true
			}
			continue
		}
		for _, id := range g.QueueIDs {
			out[id] = true
		}
	}
	return out
}

func (s *Service) routesRouting(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/routing/config", s.routingConfig)
	mux.HandleFunc("GET /v1/routing/draft", s.routingDraft)
	mux.HandleFunc("PUT /v1/routing/draft", s.routingPutDraft)
	mux.HandleFunc("POST /v1/routing/validate", s.routingValidate)
	mux.HandleFunc("POST /v1/routing/publish", s.routingPublish)
	mux.HandleFunc("POST /v1/routing/rollback", s.routingRollback)
	mux.HandleFunc("POST /v1/routing/emergency", s.routingEmergency)
	mux.HandleFunc("GET /v1/routing/versions", s.routingVersions)
	mux.HandleFunc("GET /v1/routing/schedules", s.routingSchedules)
	mux.HandleFunc("GET /v1/routing/holidays", s.routingHolidays)
}

type versionSummary struct {
	Version     int       `json:"version"`
	SHA256      string    `json:"sha256"`
	Author      string    `json:"author"`
	Note        string    `json:"note,omitempty"`
	PublishedAt time.Time `json:"published_at"`
}

func summarize(recs []routingcfg.VersionRecord) []versionSummary {
	out := make([]versionSummary, 0, len(recs))
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		out = append(out, versionSummary{Version: r.Version, SHA256: r.SHA256, Author: r.Author, Note: r.Note, PublishedAt: r.PublishedAt})
	}
	return out
}

func (s *Service) routingConfig(w http.ResponseWriter, _ *http.Request) {
	st := s.v4.routing.store
	writeJSON(w, http.StatusOK, map[string]any{
		"active":   st.Active(),
		"draft":    st.Draft(),
		"versions": summarize(st.Versions()),
	})
}

func (s *Service) routingDraft(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.v4.routing.store.Draft())
}

func (s *Service) routingPutDraft(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var cfg routingcfg.Config
	if !decode(w, r, &cfg) {
		return
	}
	st := s.v4.routing.store
	st.SetDraft(cfg)
	writeJSON(w, http.StatusOK, map[string]any{"draft": st.Draft(), "validation": validationOf(st.ValidateDraft())})
}

type validationView struct {
	Valid  bool                         `json:"valid"`
	Errors []routingcfg.ValidationError `json:"errors"`
}

func validationOf(err error) validationView {
	if err == nil {
		return validationView{Valid: true, Errors: []routingcfg.ValidationError{}}
	}
	var ve routingcfg.ValidationErrors
	if errors.As(err, &ve) {
		return validationView{Errors: ve}
	}
	return validationView{Errors: []routingcfg.ValidationError{{Field: "config", Message: err.Error()}}}
}

func (s *Service) routingValidate(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, validationOf(s.v4.routing.store.ValidateDraft()))
}

func (s *Service) routingPublish(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	rec, err := s.v4.routing.store.Publish(actorName(r), body.Note)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "draft is invalid", "code": api.ErrBadRequest, "validation": validationOf(err)})
		return
	}
	s.v4.routing.published(rec)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) routingRollback(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		Version int    `json:"version"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	rec, err := s.v4.routing.store.Rollback(body.Version, actorName(r), body.Note)
	if err != nil {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such version")
		return
	}
	s.v4.routing.published(rec)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) routingEmergency(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesSupervision) {
		return
	}
	var body struct {
		GroupID string `json:"group_id"`
		Active  bool   `json:"active"`
		Reason  string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Reason) > 200 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "reason is too long")
		return
	}
	rec, err := s.v4.routing.store.SetEmergency(body.GroupID, body.Active, body.Reason, actorName(r))
	if err != nil {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such emergency group")
		return
	}
	s.v4.routing.published(rec)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) routingVersions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, summarize(s.v4.routing.store.Versions()))
}

// routingSchedules reports for every schedule group whether it is open now
// (or at ?at=RFC3339) and why: business hours, cantonal holiday, emergency.
func (s *Service) routingSchedules(w http.ResponseWriter, r *http.Request) {
	at := s.now()
	if v := r.URL.Query().Get("at"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "at must be RFC 3339")
			return
		}
		at = t
	}
	st := s.v4.routing.store
	cfg := st.Active().Config
	out := make([]map[string]any, 0, len(cfg.ScheduleGroups))
	for _, g := range cfg.ScheduleGroups {
		out = append(out, map[string]any{"group": g, "status": st.Status(g.ID, at)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"at": at, "groups": out})
}

// routingHolidays lists the public holidays of a canton (?canton=ZH,
// ?year=2027), as the schedule groups use them.
func (s *Service) routingHolidays(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	canton := q.Get("canton")
	if canton == "" {
		canton = "ZH"
	}
	if !routingcfg.IsValidCanton(canton) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown canton")
		return
	}
	year := s.now().Year()
	if v := q.Get("year"); v != "" {
		y, err := strconv.Atoi(v)
		if err != nil || y < 2000 || y > 2100 {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "year must be 2000..2100")
			return
		}
		year = y
	}
	writeJSON(w, http.StatusOK, map[string]any{"canton": canton, "year": year, "holidays": routingcfg.SwissHolidays(year, canton)})
}
