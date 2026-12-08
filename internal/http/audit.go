package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/audit"
	"github.com/forgen-team/atlas/internal/workspace"
)

// auditRoutes mounts the automatic self-check under /v1/workspaces/{ws}:
//
//	POST /audit {params?} → 202 run (queued; a run already queued or running is returned)
//	GET  /audit/runs → {runs} newest first, at most 30, with their metrics
//	GET|PUT /audit/settings {daily} — the once-a-day run switch (default on)
func auditRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/audit", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var p audit.Params
		if req.ContentLength != 0 && !decode(w, req, &p) {
			return
		}
		run, err := audit.Start(req.Context(), ws.DB(), ws.Jobs, ws.ID, p, audit.TriggerManual)
		respond(w, http.StatusAccepted, run, err)
	}))
	r.Get("/audit/runs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := audit.List(req.Context(), ws.DB(), ws.ID, limit)
		respond(w, http.StatusOK, map[string]any{"runs": list}, err)
	}))
	r.Get("/audit/settings", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		on, err := audit.Daily(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]bool{"daily": on}, err)
	}))
	r.Put("/audit/settings", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			Daily *bool `json:"daily"`
		}
		if !decode(w, req, &body) {
			return
		}
		if body.Daily == nil {
			writeError(w, http.StatusBadRequest, errors.New("daily is required"))
			return
		}
		err := audit.SetDaily(req.Context(), ws.DB(), *body.Daily)
		respond(w, http.StatusOK, map[string]bool{"daily": *body.Daily}, err)
	}))
}
