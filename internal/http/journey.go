package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

// journeyClient builds the LLM client of a journey narration (tests swap it).
var journeyClient = func(db *sql.DB, store *secrets.Store) *egress.Client { return egress.New(db, store) }

// journeyRoutes mounts the user journeys (사용자 여정, atlas.md §3-7-4·§3-7-5)
// under /v1/workspaces/{ws}:
//
//	GET  /flow/journeys?area=&file=&route=   list (business name, screen, generated at) and
//	                                         autoNarrate (journeys without a narration get one after collection)
//	GET  /flow/journeys/{id}                 trace + cached narration (stale when its input changed)
//	POST /flow/journeys/{id}/narrate         make the narration (200, synchronous; the same input is not sent again)
//	POST /flow/journeys/{id}/report          {step, text} → a question card (201) for 지식 › 물어볼 것
//
// The two POSTs are the standalone app's: a copy received from the Mac
// answers 403 STANDALONE_ONLY.
func journeyRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/flow/journeys", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		list, err := narrate.ListJourneys(req.Context(), ws.DB(), flow.JourneyFilter{Area: q.Get("area"), File: q.Get("file"), Route: q.Get("route")})
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		auto, err := narrate.AutoNarrate(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"journeys": list, "autoNarrate": auto}, err)
	}))
	r.Get("/flow/journeys/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		d, err := narrate.GetJourney(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		respondFlow(w, d, err)
	}))
	r.Post("/flow/journeys/{id}/narrate", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		store, err := llmSecrets(ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		d, err := narrate.NarrateJourney(req.Context(), ws.DB(), journeyClient(ws.DB(), store), chi.URLParam(req, "id"))
		switch {
		case err == nil || errors.Is(err, flow.ErrNotFound):
			respondFlow(w, d, err)
		case errors.Is(err, narrate.ErrNoSteps):
			writeErrorBody(w, http.StatusBadGateway, "GEN_NO_STEPS", "could not write a journey description with evidence", nil)
		default:
			writeLLMError(w, req, err)
		}
	}))
	r.Post("/flow/journeys/{id}/report", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		var body struct {
			Step int    `json:"step"`
			Text string `json:"text"`
		}
		if !decode(w, req, &body) {
			return
		}
		qid, err := narrate.ReportJourney(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"), body.Step, body.Text)
		if errors.Is(err, narrate.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		respondFlow201(w, map[string]any{"question": map[string]string{"id": qid}}, err)
	}))
}

// standaloneOnly refuses a write on a copy received from the Mac (the Witems
// app) with 403 STANDALONE_ONLY, the shape of internal/witems' refusals.
func standaloneOnly(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) bool {
	full, err := fullcopy.IsFull(req.Context(), ws.DB())
	if err != nil {
		respond(w, 0, nil, err)
		return false
	}
	if full {
		writeErrorBody(w, http.StatusForbidden, "STANDALONE_ONLY",
			"this is a copy uploaded from the Mac: write or fix journey descriptions in the Mac app", nil)
		return false
	}
	return true
}

func respondFlow201(w http.ResponseWriter, body any, err error) {
	if errors.Is(err, flow.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	respond(w, http.StatusCreated, body, err)
}
