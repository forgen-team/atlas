package httpapi

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/workspace"
)

// impactRoutes mounts the change-impact API under /v1/workspaces/{ws}
// (DESIGN §9.5). An analysis runs as a job (responses are cut at 60 s):
//
//	POST /impact {kind: symbols|diff|pr, …} → 202 run (state queued; poll GET runs/{id})
//	GET  /impact/runs                       GET  /impact/runs/{id}
//	POST /impact/runs/{id}/rerun → 202 run  GET  /impact/runs/{id}/export?format=md
//	GET  /impact/branches?source=           GET  /impact/prs?q=   (input pickers)
func impactRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/impact", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var in impact.Input
		if !decode(w, req, &in) {
			return
		}
		run, err := impact.Start(req.Context(), ws.DB(), ws.Jobs, ws.ID, in)
		impactRespond(w, http.StatusAccepted, run, err)
	}))
	r.Get("/impact/runs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := impact.List(req.Context(), ws.DB(), limit)
		respond(w, http.StatusOK, map[string]any{"runs": list}, err)
	}))
	r.Get("/impact/runs/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		run, err := impact.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		impactRespond(w, http.StatusOK, run, err)
	}))
	r.Post("/impact/runs/{id}/rerun", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		run, err := rerunImpact(req, ws)
		impactRespond(w, http.StatusAccepted, run, err)
	}))
	r.Get("/impact/runs/{id}/export", withWorkspace(m, exportImpact))
	r.Get("/impact/branches", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, def, err := impact.Branches(req.Context(), ws.DB(), req.URL.Query().Get("source"), 200)
		impactRespond(w, http.StatusOK, map[string]any{"branches": list, "default": def}, err)
	}))
	r.Get("/impact/prs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := impact.PRs(req.Context(), ws.DB(), req.URL.Query().Get("q"), limit)
		respond(w, http.StatusOK, map[string]any{"prs": list}, err)
	}))
}

func rerunImpact(req *http.Request, ws *workspace.Workspace) (impact.Run, error) {
	old, err := impact.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
	if err != nil {
		return old, err
	}
	return impact.Start(req.Context(), ws.DB(), ws.Jobs, ws.ID, old.Input)
}

func exportImpact(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	if f := req.URL.Query().Get("format"); f != "" && f != "md" {
		writeError(w, http.StatusBadRequest, errors.New("format must be md"))
		return
	}
	run, err := impact.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
	if err != nil {
		impactRespond(w, 0, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="impact-`+run.ID+`.md"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(impact.Markdown(run))); err != nil {
		log.Printf("api: write impact export: %v", err)
	}
}

// impactRespond maps input errors to 400 {error: {code, message}} (a plain
// line in the server language, impact.DescribeError) and unknown runs to 404.
func impactRespond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case errors.Is(err, impact.ErrBadInput), errors.Is(err, impact.ErrNoSnapshot):
		code, msg := impact.DescribeError(err.Error())
		writeErrorBody(w, http.StatusBadRequest, code, msg, nil) // msg is the screen line (impact.DescribeError)
	case errors.Is(err, impact.ErrNotFound), errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, err)
	default:
		respond(w, status, body, err)
	}
}
