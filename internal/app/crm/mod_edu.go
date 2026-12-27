package crm

// Agent edu suite (/edu): training packs in the edu-pack.v1 format, their
// authoring, and practice calls against a scripted caller. The domain is
// internal/edu; this file is transport only.
//
//	GET    /v1/edu/schema                     JSON Schema of a pack
//	GET    /v1/edu/packs[/{id}[/export]]      list, read, download
//	POST   /v1/edu/packs, .../import          add or replace a whole pack
//	POST   /v1/edu/packs/validate             every issue, saves nothing
//	PUT    /v1/edu/packs/{id}/{part}          add or replace one product,
//	                                          persona, scenario, wbt, quest
//	DELETE /v1/edu/packs/{id}
//	GET    /v1/edu/progress                   what a learner has reached
//	POST   /v1/edu/wbts/submit                a quiz outside a call
//	*      /v1/edu/sessions...                a practice call
//
// Learners are known by the pseudonym the browser invents. The account a
// request comes from is neither stored with it nor logged here, and no route
// lists pseudonyms: the board of mod_edu_v2.go shows aliases made for it.
// Session ids are random and unguessable.

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const eduPacksPath = "/v1/edu/packs"

// rolesEduAuthor may change training packs. Everyone may practise.
var rolesEduAuthor = []api.PlatformRole{api.PlatformRoleProductManager, api.PlatformRoleSupervisor, api.PlatformRoleAdmin}

// eduState is the store with the engine that plays its packs.
type eduState struct {
	store  *edu.Store
	engine *edu.Engine
}

// eduModule swaps the whole state on a demo reset.
type eduModule struct {
	clock edu.Clock
	guard *edu.Guard // outlives a reset, because open pages listen to it
	state atomic.Pointer[eduState]
}

func newEduModule(clock edu.Clock) *eduModule {
	m := &eduModule{clock: clock, guard: edu.NewGuard(clock)}
	m.reset()
	return m
}

// reset goes back to the starter pack and forgets every call and learner.
func (m *eduModule) reset() {
	store := edu.NewStore()
	m.state.Store(&eduState{store: store, engine: edu.NewEngine(store, m.clock)})
	m.guard.Reset()
}

func (m *eduModule) store() *edu.Store   { return m.state.Load().store }
func (m *eduModule) engine() *edu.Engine { return m.state.Load().engine }

func (s *Service) routesEdu(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/edu/schema", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, edu.JSONSchema())
	})
	mux.HandleFunc("GET /v1/edu/packs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, api.Page[edu.PackInfo]{Items: s.edu.store().ListPacks()})
	})
	mux.HandleFunc("GET /v1/edu/packs/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.edu.store().GetPack(r.PathValue("id"))
		s.eduAnswer(w, p, err)
	})
	mux.HandleFunc("GET /v1/edu/packs/{id}/export", s.eduExport)
	mux.HandleFunc("POST /v1/edu/packs", s.eduSavePack)
	mux.HandleFunc("POST /v1/edu/packs/import", s.eduSavePack)
	mux.HandleFunc("POST /v1/edu/packs/validate", s.eduValidate)
	mux.HandleFunc("DELETE /v1/edu/packs/{id}", s.eduDeletePack)
	mux.HandleFunc("PUT /v1/edu/packs/{id}/products", eduUpsert(s, (*edu.Store).UpsertProduct))
	mux.HandleFunc("PUT /v1/edu/packs/{id}/personas", eduUpsert(s, (*edu.Store).UpsertPersona))
	mux.HandleFunc("PUT /v1/edu/packs/{id}/scenarios", eduUpsert(s, (*edu.Store).UpsertScenario))
	mux.HandleFunc("PUT /v1/edu/packs/{id}/wbts", eduUpsert(s, (*edu.Store).UpsertWBT))
	mux.HandleFunc("PUT /v1/edu/packs/{id}/quests", eduUpsert(s, (*edu.Store).UpsertQuest))

	mux.HandleFunc("GET /v1/edu/progress", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p, err := s.edu.engine().Progress(q.Get("learner"), q.Get("pack"))
		s.eduAnswer(w, p, err)
	})
	mux.HandleFunc("POST /v1/edu/wbts/submit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LearnerID string `json:"learner_id"`
			PackID    string `json:"pack_id"`
			WBTID     string `json:"wbt_id"`
			Answers   []int  `json:"answers"`
		}
		if !decode(w, r, &req) {
			return
		}
		res, err := s.edu.engine().SubmitStandaloneWBT(req.LearnerID, req.PackID, req.WBTID, req.Answers)
		s.eduAnswer(w, res, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions", s.eduStart)
	mux.HandleFunc("GET /v1/edu/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.edu.engine().GetSession(r.PathValue("id"))
		s.eduAnswer(w, p, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions/{id}/turn", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Reply  string `json:"reply"`
			Action string `json:"action"`
			// Mode is "live" for a spoken step.
			Mode edu.CallMode `json:"mode"`
		}
		if !decode(w, r, &req) {
			return
		}
		res, err := s.edu.engine().SendTurnIn(r.PathValue("id"), req.Reply, req.Action, req.Mode)
		s.eduAnswer(w, res, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions/{id}/pause", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WBTID string `json:"wbt_id"`
		}
		if !decode(w, r, &req) {
			return
		}
		p, err := s.edu.engine().PauseForLearning(r.PathValue("id"), req.WBTID)
		s.eduAnswer(w, p, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions/{id}/quiz", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WBTID   string `json:"wbt_id"`
			Answers []int  `json:"answers"`
		}
		if !decode(w, r, &req) {
			return
		}
		res, err := s.edu.engine().SubmitWBTQuiz(r.PathValue("id"), req.WBTID, req.Answers)
		s.eduAnswer(w, res, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions/{id}/resume", func(w http.ResponseWriter, r *http.Request) {
		if !decode(w, r, &struct{}{}) {
			return
		}
		p, err := s.edu.engine().ResumeSession(r.PathValue("id"))
		s.eduAnswer(w, p, err)
	})
	mux.HandleFunc("POST /v1/edu/sessions/{id}/finish", func(w http.ResponseWriter, r *http.Request) {
		if !decode(w, r, &struct{}{}) {
			return
		}
		res, err := s.edu.engine().FinishSession(r.PathValue("id"))
		s.eduAnswer(w, res, err)
	})
	s.routesEduV2(mux)
}

// eduInvalid is the 422 answer to an invalid pack: the error of every route
// with the issues that caused it.
type eduInvalid struct {
	api.Error
	Issues []edu.ValidationIssue `json:"issues"`
}

// eduAnswer writes v, or the error of the edu packages when there is one.
func (s *Service) eduAnswer(w http.ResponseWriter, v any, err error) {
	var invalid *edu.ValidationError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, v)
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusUnprocessableEntity,
			eduInvalid{Error: api.Error{Error: err.Error(), Code: api.ErrBadRequest}, Issues: invalid.Issues})
	case errors.Is(err, edu.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
	case errors.Is(err, edu.ErrNotFound):
		writeError(w, http.StatusNotFound, api.ErrNotFound, err.Error())
	case errors.Is(err, edu.ErrConflict), errors.Is(err, edu.ErrLocked):
		writeError(w, http.StatusConflict, api.ErrConflict, err.Error())
	default:
		s.fail(w, err)
	}
}

// eduBody reads a pack document. Unlike decode it names the field that does
// not fit, because authors paste documents written by hand or by a model.
func (s *Service) eduBody(w http.ResponseWriter, r *http.Request) (edu.Pack, bool) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, api.ErrBadRequest, "request body too large")
		return edu.Pack{}, false
	}
	p, err := edu.DecodePack(raw)
	if err != nil {
		s.eduAnswer(w, nil, err)
		return edu.Pack{}, false
	}
	return p, true
}

// eduSaved is the answer to every write: the pack as stored and its
// remaining warnings.
type eduSaved struct {
	Pack   edu.Pack              `json:"pack"`
	Issues []edu.ValidationIssue `json:"issues"`
}

func (s *Service) eduSaved(w http.ResponseWriter, store *edu.Store, id string) {
	p, err := store.GetPack(id)
	if err != nil {
		s.eduAnswer(w, nil, err)
		return
	}
	writeJSON(w, http.StatusOK, eduSaved{Pack: p, Issues: append([]edu.ValidationIssue{}, edu.ValidatePack(p)...)})
}

func (s *Service) eduSavePack(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesEduAuthor) {
		return
	}
	p, ok := s.eduBody(w, r)
	if !ok {
		return
	}
	store := s.edu.store()
	if err := store.SavePack(p); err != nil {
		s.eduAnswer(w, nil, err)
		return
	}
	s.eduSaved(w, store, p.ID)
}

// eduValidate reports every issue of a document. An invalid pack is a
// normal answer here, not an error.
func (s *Service) eduValidate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.eduBody(w, r)
	if !ok {
		return
	}
	issues := append([]edu.ValidationIssue{}, edu.ValidatePack(p)...)
	valid := true
	for _, i := range issues {
		valid = valid && i.Severity != edu.IssueError
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": valid, "issues": issues})
}

func (s *Service) eduExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	raw, err := s.edu.store().ExportJSON(id)
	if err != nil {
		s.eduAnswer(w, nil, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Content-Disposition", `attachment; filename="`+id+`.json"`) // the id of a stored pack is [a-z0-9_]
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(raw) //nolint:gosec // a JSON download, never rendered
}

func (s *Service) eduDeletePack(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesEduAuthor) {
		return
	}
	if err := s.edu.store().DeletePack(r.PathValue("id")); err != nil {
		s.eduAnswer(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// eduUpsert adds or replaces one part of a pack. The body is the part.
func eduUpsert[T any](s *Service, save func(*edu.Store, string, T) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allow(w, r, rolesEduAuthor) {
			return
		}
		var part T
		if !decode(w, r, &part) {
			return
		}
		store, id := s.edu.store(), r.PathValue("id")
		if err := save(store, id, part); err != nil {
			s.eduAnswer(w, nil, err)
			return
		}
		s.eduSaved(w, store, id)
	}
}

func (s *Service) eduStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LearnerID  string         `json:"learner_id"`
		PackID     string         `json:"pack_id"`
		ScenarioID string         `json:"scenario_id"`
		Temper     edu.Temper     `json:"temper"`
		Language   edu.Language   `json:"language"`
		Difficulty edu.Difficulty `json:"difficulty"`
		SandboxID  string         `json:"sandbox_id"`
		Mode       edu.CallMode   `json:"mode"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, err := s.edu.engine().StartSessionWith(req.LearnerID, req.PackID, req.ScenarioID,
		edu.StartOptions{Temper: req.Temper, Language: req.Language, Difficulty: req.Difficulty, SandboxID: req.SandboxID, Mode: req.Mode})
	s.eduAnswer(w, p, err)
}

// eduPackRequest reports the routes that take a whole pack.
func eduPackRequest(path string) bool {
	return path == eduPacksPath || strings.HasPrefix(path, eduPacksPath+"/")
}
