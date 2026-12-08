package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/workspace"
)

// noiseView is what the settings screen shows: the built-in file roles, the
// workspace's own excluded paths and each repository's role.
type noiseView struct {
	Settings filerole.Settings `json:"settings"`
	Repos    []filerole.Repo   `json:"repos"`
	Rules    []filerole.Rule   `json:"rules"`
}

// noiseRoutes mounts the noise settings under /v1/workspaces/{ws} (DESIGN §12.1 "노이즈 빼기"):
//
//	GET /noise → {settings, repos, rules}
//	PUT /noise {excludePaths, repoRoles} → the same, after saving
func noiseRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/noise", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := readNoise(req, ws)
		respond(w, http.StatusOK, v, err)
	}))
	r.Put("/noise", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body filerole.Settings
		if !decode(w, req, &body) {
			return
		}
		if _, err := filerole.SaveSettings(req.Context(), ws.DB(), body); err != nil {
			if errors.Is(err, filerole.ErrBadSettings) {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			respond(w, 0, nil, err)
			return
		}
		v, err := readNoise(req, ws)
		respond(w, http.StatusOK, v, err)
	}))
}

func readNoise(req *http.Request, ws *workspace.Workspace) (noiseView, error) {
	nf, err := filerole.LoadFilter(req.Context(), ws.DB())
	if err != nil {
		return noiseView{}, err
	}
	return noiseView{Settings: nf.Settings(), Repos: nf.Repos(), Rules: filerole.Rules}, nil
}
