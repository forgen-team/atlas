package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/workspace"
)

// collectNowRoutes mounts the standalone 지금 모으기 under /v1/workspaces/{ws}
// (the Witems app refuses it, witems.StandaloneOnly):
//
//	GET  /collect/now → {run: collectnow.Run|null}
//	POST /collect/now → 202 {run} (409 while one runs)
func collectNowRoutes(r chi.Router, m *workspace.Manager, c *collectnow.Runner) {
	r.Get("/collect/now", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		writeJSON(w, http.StatusOK, map[string]any{"run": c.Current(ws.ID)})
	}))
	r.Post("/collect/now", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		run, err := c.Start(ws)
		if errors.Is(err, collectnow.ErrBusy) {
			writeError(w, http.StatusConflict, err)
			return
		}
		respond(w, http.StatusAccepted, map[string]any{"run": run}, err)
	}))
}
