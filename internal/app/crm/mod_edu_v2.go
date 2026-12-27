package crm

// The second half of the edu suite: sandboxes, recorded calls, missions,
// aptitude questions, the suitability board, campaigns, the workspace and
// the quiz guard. Transport only, like mod_edu.go.
//
//	POST /v1/edu/sandboxes, GET .../{id}, POST .../{id}/reset
//	GET  /v1/edu/recordings?learner=&pack=, GET .../{id}
//	GET  /v1/edu/missions?learner=&pack=, POST .../{id}/complete
//	POST /v1/edu/sessions/{id}/break          the call timer stands still
//	POST /v1/edu/sessions/{id}/silence        the agent has said nothing for so long
//	GET  /v1/edu/aptitude/next, POST /v1/edu/aptitude/answer
//	GET  /v1/edu/board?pack=                  team leaders only
//	GET  /v1/edu/board?pack=&learner=         the own row, for everyone
//	GET  /v1/edu/campaigns, POST              mandatory modules
//	GET  /v1/edu/workspace, POST .../presence, POST .../offer
//	GET  /v1/edu/guard/status, GET .../stream
//	POST /v1/edu/guard/quiz-start, POST .../quiz-end
//
// The board never contains a pseudonym: a pseudonym is the key to the own
// recordings, so a team leader must not learn it.

import (
	"io"
	"net/http"
	"time"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// eduGuardHeartbeat keeps proxies from closing a quiet stream. It is also
// when a lock that has run out is noticed.
const eduGuardHeartbeat = 15 * time.Second

// rolesEduLead may see the suitability board of the team.
var rolesEduLead = []api.PlatformRole{api.PlatformRoleSupervisor, api.PlatformRoleAdmin}

// eduLearnerReq names a learner and a pack.
type eduLearnerReq struct {
	LearnerID string `json:"learner_id"`
	PackID    string `json:"pack_id"`
}

// eduPost registers a POST route that decodes Req and answers with what
// the engine returns.
func eduPost[Req, Res any](s *Service, mux *http.ServeMux, path string, f func(r *http.Request, req Req) (Res, error)) {
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		var req Req
		if !decode(w, r, &req) {
			return
		}
		res, err := f(r, req)
		s.eduAnswer(w, res, err)
	})
}

// eduGet registers a GET route.
func eduGet[Res any](s *Service, mux *http.ServeMux, path string, f func(r *http.Request) (Res, error)) {
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		res, err := f(r)
		s.eduAnswer(w, res, err)
	})
}

// eduPage wraps a list as every list of the API is wrapped.
func eduPage[T any](items []T, err error) (api.Page[T], error) {
	return api.Page[T]{Items: items}, err
}

func (s *Service) routesEduV2(mux *http.ServeMux) {
	query := func(r *http.Request, key string) string { return r.URL.Query().Get(key) }

	eduPost(s, mux, "/v1/edu/sandboxes", func(_ *http.Request, q eduLearnerReq) (edu.Sandbox, error) {
		return s.edu.engine().CreateSandbox(q.LearnerID, q.PackID)
	})
	eduGet(s, mux, "/v1/edu/sandboxes/{id}", func(r *http.Request) (edu.Sandbox, error) {
		return s.edu.engine().GetSandbox(r.PathValue("id"))
	})
	eduPost(s, mux, "/v1/edu/sandboxes/{id}/reset", func(r *http.Request, _ struct{}) (edu.Sandbox, error) {
		return s.edu.engine().ResetSandbox(r.PathValue("id"))
	})

	eduGet(s, mux, "/v1/edu/recordings", func(r *http.Request) (api.Page[edu.RecordingInfo], error) {
		return eduPage(s.edu.engine().Recordings(query(r, "learner"), query(r, "pack")))
	})
	eduGet(s, mux, "/v1/edu/recordings/{id}", func(r *http.Request) (edu.Recording, error) {
		return s.edu.engine().GetRecording(r.PathValue("id"))
	})
	eduGet(s, mux, "/v1/edu/missions", func(r *http.Request) (api.Page[edu.AssignedMission], error) {
		return eduPage(s.edu.engine().Missions(query(r, "learner"), query(r, "pack")))
	})
	eduPost(s, mux, "/v1/edu/missions/{id}/complete", func(r *http.Request, q struct {
		LearnerID string `json:"learner_id"`
	}) (edu.AssignedMission, error) {
		return s.edu.engine().CompleteMission(q.LearnerID, r.PathValue("id"))
	})

	eduPost(s, mux, "/v1/edu/sessions/{id}/break", func(r *http.Request, q struct {
		On bool `json:"on"`
	}) (edu.PracticeSession, error) {
		return s.edu.engine().TakeBreak(r.PathValue("id"), q.On)
	})
	eduPost(s, mux, "/v1/edu/sessions/{id}/silence", func(r *http.Request, q struct {
		SilentSeconds int `json:"silent_seconds"`
	}) (edu.SilenceResult, error) {
		return s.edu.engine().SilenceNudge(r.PathValue("id"), q.SilentSeconds)
	})
	eduGet(s, mux, "/v1/edu/aptitude/next", func(r *http.Request) (edu.AptitudeQuestion, error) {
		return s.edu.engine().NextAptitude(query(r, "learner"), edu.Mandate(query(r, "mandate")), edu.Language(query(r, "lang")))
	})
	eduPost(s, mux, "/v1/edu/aptitude/answer", func(_ *http.Request, q struct {
		LearnerID  string       `json:"learner_id"`
		QuestionID string       `json:"question_id"`
		Answer     *int         `json:"answer"`
		Language   edu.Language `json:"language"`
	}) (edu.AptitudeResult, error) {
		answer := -1 // a missing answer is not the first option
		if q.Answer != nil {
			answer = *q.Answer
		}
		return s.edu.engine().AnswerAptitude(q.LearnerID, q.QuestionID, answer, q.Language)
	})

	mux.HandleFunc("GET /v1/edu/board", func(w http.ResponseWriter, r *http.Request) {
		if learner := query(r, "learner"); learner != "" {
			b, err := s.edu.engine().OwnBoard(learner, query(r, "pack"))
			s.eduAnswer(w, b, err)
			return
		}
		if !allow(w, r, rolesEduLead) {
			return
		}
		b, err := s.edu.engine().Board(query(r, "pack"))
		s.eduAnswer(w, b, err)
	})

	eduGet(s, mux, "/v1/edu/campaigns", func(r *http.Request) (api.Page[edu.CampaignView], error) {
		return eduPage(s.edu.engine().Campaigns(query(r, "learner"), query(r, "pack")))
	})
	mux.HandleFunc("POST /v1/edu/campaigns", func(w http.ResponseWriter, r *http.Request) {
		if !allow(w, r, rolesEduAuthor) {
			return
		}
		var q struct {
			PackID string     `json:"pack_id"`
			WBTID  string     `json:"wbt_id"`
			Title  string     `json:"title"`
			DueAt  *time.Time `json:"due_at"`
		}
		if !decode(w, r, &q) {
			return
		}
		c, err := s.edu.engine().CreateCampaign(q.PackID, q.WBTID, q.Title, q.DueAt)
		s.eduAnswer(w, c, err)
	})

	eduGet(s, mux, "/v1/edu/workspace", func(r *http.Request) (edu.Workspace, error) {
		return s.edu.engine().Workspace(query(r, "learner"), query(r, "pack"))
	})
	eduPost(s, mux, "/v1/edu/workspace/presence", func(_ *http.Request, q struct {
		eduLearnerReq
		Presence edu.Presence `json:"presence"`
	}) (edu.Workspace, error) {
		return s.edu.engine().SetPresence(q.LearnerID, q.PackID, q.Presence)
	})
	eduPost(s, mux, "/v1/edu/workspace/offer", func(_ *http.Request, q struct {
		eduLearnerReq
		OfferID string `json:"offer_id"`
		Accept  bool   `json:"accept"`
	}) (edu.Workspace, error) {
		return s.edu.engine().AnswerOffer(q.LearnerID, q.PackID, q.OfferID, q.Accept)
	})

	type quizReq struct {
		Session string `json:"session"`
		Tab     string `json:"tab"`
		WBTID   string `json:"wbt_id"`
	}
	eduGet(s, mux, "/v1/edu/guard/status", func(r *http.Request) (edu.GuardStatus, error) {
		return s.edu.guard.Status(query(r, "session"))
	})
	eduPost(s, mux, "/v1/edu/guard/quiz-start", func(_ *http.Request, q quizReq) (edu.GuardStatus, error) {
		return s.edu.guard.StartQuiz(q.Session, q.Tab, q.WBTID)
	})
	eduPost(s, mux, "/v1/edu/guard/quiz-end", func(_ *http.Request, q quizReq) (edu.GuardStatus, error) {
		return s.edu.guard.EndQuiz(q.Session, q.Tab)
	})
	mux.HandleFunc("GET /v1/edu/guard/stream", s.eduGuardStream)
}

// eduGuardStream sends the state of a session at once and after every
// change, as server-sent events (event: guard).
func (s *Service) eduGuardStream(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	changed, stop, err := s.edu.guard.Watch(session)
	if err != nil {
		s.eduAnswer(w, nil, err)
		return
	}
	defer stop()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	hb := time.NewTicker(eduGuardHeartbeat)
	defer hb.Stop()
	sent := -1 // quizzes in the last message
	for first := true; ; first = false {
		beat := false
		if !first {
			select {
			case <-r.Context().Done():
				return
			case <-hb.C:
				beat = true
			case <-changed:
			}
		}
		st, err := s.edu.guard.Status(session)
		if err != nil {
			return
		}
		if beat && len(st.Quizzes) == sent {
			if _, err := io.WriteString(w, ": hb\n\n"); err != nil {
				return
			}
		} else if !sseWrite(w, "guard", "", st, "") {
			return
		}
		sent = len(st.Quizzes)
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
