package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/workspace"
)

// historyRoutes mounts the history analysis reads under /v1/workspaces/{ws}:
// people, hotspots?limit=&window=, owners?path=&source=, couplings?path=&source=&window=.
func historyRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/people", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		win, ok := window(w, req, history.IslandWindow)
		if !ok {
			return
		}
		list, err := history.People(req.Context(), ws.DB(), win)
		respond(w, http.StatusOK, map[string]any{"people": list}, err)
	}))
	r.Get("/hotspots", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		win, ok := window(w, req, history.IslandWindow)
		if !ok {
			return
		}
		limit, err := strconv.Atoi(req.URL.Query().Get("limit"))
		if err != nil || limit < 1 || limit > 1000 {
			limit = 50
		}
		list, err := history.Hotspots(req.Context(), ws.DB(), win, limit)
		respond(w, http.StatusOK, map[string]any{"hotspots": list}, err)
	}))
	r.Get("/owners", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		list, err := history.Owners(req.Context(), ws.DB(), q.Get("source"), q.Get("path"))
		respondPath(w, map[string]any{"owners": list}, err)
	}))
	r.Get("/couplings", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		win, ok := window(w, req, "all")
		if !ok {
			return
		}
		q := req.URL.Query()
		list, err := history.Coupled(req.Context(), ws.DB(), q.Get("source"), q.Get("path"), win)
		respondPath(w, map[string]any{"couplings": list}, err)
	}))
}

// window reads ?window= (90d, 365d, all), writing a 400 for other values.
func window(w http.ResponseWriter, req *http.Request, def string) (string, bool) {
	win := req.URL.Query().Get("window")
	if win == "" {
		return def, true
	}
	if !slices.ContainsFunc(history.Windows, func(x history.Window) bool { return x.Name == win }) {
		writeError(w, http.StatusBadRequest, errors.New("window must be 90d, 365d or all"))
		return "", false
	}
	return win, true
}

// respondPath answers 400 for a missing path or unknown source, otherwise like respond.
func respondPath(w http.ResponseWriter, body any, err error) {
	if errors.Is(err, history.ErrNoPath) || errors.Is(err, history.ErrNoSource) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	respond(w, http.StatusOK, body, err)
}
