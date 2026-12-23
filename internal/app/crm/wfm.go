package crm

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// WFM event kinds emitted onto the shared CRM event hub so /flow reacts live.
const (
	eventWFMIncident api.EventKind = "wfm.incident_toggled"
	eventWFMSchedule api.EventKind = "wfm.schedule_optimized"
	eventWFMReset    api.EventKind = "wfm.reset"
)

func (s *Service) routesWFM(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/wfm/snapshot", s.wfmSnapshot)
	mux.HandleFunc("POST /v1/wfm/schedule/generate", s.wfmGenerateSchedule)
	mux.HandleFunc("PATCH /v1/wfm/agents/{id}/skills", s.wfmUpdateAgentSkills)
	mux.HandleFunc("PATCH /v1/wfm/queues/{id}", s.wfmUpdateVirtualQueue)
	mux.HandleFunc("PATCH /v1/wfm/planning-groups/{id}", s.wfmUpdatePlanningGroup)
	mux.HandleFunc("POST /v1/wfm/intraday/absence", s.wfmMarkAbsence)
	mux.HandleFunc("POST /v1/wfm/intraday/block", s.wfmAddIntradayBlock)
	mux.HandleFunc("POST /v1/wfm/incidents/{id}", s.wfmToggleIncident)
	mux.HandleFunc("POST /v1/wfm/simulate-routing", s.wfmSimulateRouting)
	mux.HandleFunc("POST /v1/wfm/reset", s.wfmReset)
}

func (s *Service) failWFM(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wfm.ErrNotFound):
		writeError(w, http.StatusNotFound, api.ErrNotFound, err.Error())
	case errors.Is(err, wfm.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, err.Error())
	default:
		s.log.Error("wfm request failed", "err", logSafe(err.Error()))
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
	}
}

func (s *Service) publishWFMEvent(actor string, kind api.EventKind, edge api.EdgeID, severity api.Severity, detail string) {
	at := time.Now()
	if s.cfg.Clock != nil {
		at = s.cfg.Clock.Now()
	}
	s.eng.Hub().Publish(api.CRMEvent{
		TS:       at.In(telco.Zurich).Format(time.RFC3339),
		Kind:     kind,
		Actor:    actor,
		CaseID:   detail,
		Edge:     edge,
		Severity: severity,
	})
}

func (s *Service) wfmSnapshot(w http.ResponseWriter, r *http.Request) {
	week := 0
	if raw := r.URL.Query().Get("week"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "week must be an integer")
			return
		}
		week = n
	}
	snap, err := s.wfm.Snapshot(week, r.URL.Query().Get("day"))
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Service) wfmGenerateSchedule(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		WeekOffset int   `json:"week_offset"`
		Optimize   *bool `json:"optimize"`
	}
	if !decode(w, r, &body) {
		return
	}
	optimize := true
	if body.Optimize != nil {
		optimize = *body.Optimize
	}
	sched, err := s.wfm.GenerateSchedule(body.WeekOffset, optimize)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	s.publishWFMEvent(c.Agent, eventWFMSchedule, api.EdgeQueueAgent, api.SeverityNormal, fmt.Sprintf("week-%d", body.WeekOffset+1))
	writeJSON(w, http.StatusOK, sched)
}

func (s *Service) wfmUpdateAgentSkills(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
		return
	}
	var body struct {
		Skills map[string]int `json:"skills"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Skills == nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "skills map is required")
		return
	}
	agent, err := s.wfm.UpdateAgentSkills(r.PathValue("id"), body.Skills)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Service) wfmUpdateVirtualQueue(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
		return
	}
	var patch wfm.VirtualQueuePatch
	if !decode(w, r, &patch) {
		return
	}
	vq, err := s.wfm.UpdateVirtualQueue(r.PathValue("id"), patch)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vq)
}

func (s *Service) wfmUpdatePlanningGroup(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
		return
	}
	var patch wfm.PlanningGroupPatch
	if !decode(w, r, &patch) {
		return
	}
	pg, err := s.wfm.UpdatePlanningGroup(r.PathValue("id"), patch)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pg)
}

func (s *Service) wfmMarkAbsence(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
		return
	}
	var body struct {
		AgentID string `json:"agent_id"`
		Day     string `json:"day"`
		Kind    string `json:"kind"`
		Reason  string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	sched, err := s.wfm.MarkAgentAbsence(body.AgentID, body.Day, body.Kind, body.Reason)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sched)
}

func (s *Service) wfmAddIntradayBlock(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
		return
	}
	var body struct {
		AgentID  string `json:"agent_id"`
		Day      string `json:"day"`
		StartMin int    `json:"start_min"`
		EndMin   int    `json:"end_min"`
		Kind     string `json:"kind"`
		Note     string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	sched, err := s.wfm.AddIntradayBlock(body.AgentID, body.Day, body.StartMin, body.EndMin, body.Kind, body.Note)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sched)
}

func (s *Service) wfmToggleIncident(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		Active *bool `json:"active"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Active == nil {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "active boolean is required")
		return
	}
	res, err := s.wfm.ToggleIncident(r.PathValue("id"), *body.Active)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	sev := api.SeverityNormal
	if *body.Active {
		sev = api.SeverityAnomaly
	}
	s.publishWFMEvent(c.Agent, eventWFMIncident, api.EdgeIVRQueue, sev, res.Incident.ID)
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) wfmSimulateRouting(w http.ResponseWriter, r *http.Request) {
	var req wfm.RoutingSimRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.wfm.SimulateRouting(req)
	if err != nil {
		s.failWFM(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) wfmReset(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct{}
	if !decode(w, r, &body) {
		return
	}
	s.wfm.Reset()
	snap, err := s.wfm.Snapshot(0, "")
	if err != nil {
		s.failWFM(w, err)
		return
	}
	s.publishWFMEvent(c.Agent, eventWFMReset, api.EdgeCRMAudit, api.SeverityNormal, "")
	writeJSON(w, http.StatusOK, snap)
}
