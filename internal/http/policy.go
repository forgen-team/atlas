package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/workspace"
)

// policyRoutes mounts the policy candidate reads under /v1/workspaces/{ws}:
// policy-candidates?limit=&min_score=&kind=policy|term|question&all=1, policy-candidates/{id}.
func policyRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/policy-candidates", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		f := policy.Filter{Kind: q.Get("kind"), All: q.Get("all") == "1"}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				writeError(w, http.StatusBadRequest, errors.New("limit must be 1..1000"))
				return
			}
			f.Limit = n
		}
		if v := q.Get("min_score"); v != "" {
			s, err := strconv.ParseFloat(v, 64)
			if err != nil {
				writeError(w, http.StatusBadRequest, errors.New("min_score must be a number"))
				return
			}
			f.MinScore = s
		}
		if f.Kind != "" && f.Kind != policy.KindPolicy && f.Kind != policy.KindTerm && f.Kind != policy.KindQuestion {
			writeError(w, http.StatusBadRequest, errors.New("kind must be policy, term or question"))
			return
		}
		list, err := policy.List(req.Context(), ws.DB(), ws.ID, f)
		respond(w, http.StatusOK, map[string]any{"candidates": list}, err)
	}))
	r.Get("/policy-candidates/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		d, err := policy.Get(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		respond(w, http.StatusOK, d, err)
	}))
}
