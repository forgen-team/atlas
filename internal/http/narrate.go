package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/workspace"
)

// narrateRoutes mounts the narration pipeline under /v1/workspaces/{ws}:
//
//	POST /narrate          {points[], limit?} → a narrate job (202)
//	POST /narrate/preview  {points[], limit?} → targets, estimated tokens and cost per point [추정]
//	GET  /narrate/runs     per point: targets, done, failed, removed by the check, real tokens and cost [실측]
func narrateRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/narrate", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		in, ok := narrateBody(w, req)
		if !ok {
			return
		}
		job, _, err := ws.Jobs.Enqueue(req.Context(), narrate.JobKind, ws.ID,
			narrate.JobInput{WorkspaceID: ws.ID, Points: pointStrings(in.Points), Limit: in.Limit}, "narrate:"+id.New())
		respond(w, http.StatusAccepted, map[string]any{"job": job}, err)
	}))
	r.Post("/narrate/preview", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		in, ok := narrateBody(w, req)
		if !ok {
			return
		}
		res, err := narrate.Preview(req.Context(), ws.DB(), in)
		respond(w, http.StatusOK, res, err)
	}))
	r.Get("/narrate/runs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		runs, err := narrate.Runs(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"points": runs}, err)
	}))
}

// narrateBody decodes and validates {points[], limit?}; it writes the 400 itself.
func narrateBody(w http.ResponseWriter, req *http.Request) (narrate.Options, bool) {
	var body struct {
		Points []string `json:"points"`
		Limit  int      `json:"limit"`
	}
	if !decode(w, req, &body) {
		return narrate.Options{}, false
	}
	points, err := narrate.ParsePoints(body.Points)
	if err == nil && body.Limit < 0 {
		err = errors.New("limit must not be negative")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return narrate.Options{}, false
	}
	return narrate.Options{Points: points, Limit: body.Limit}, true
}

func pointStrings(ps []llm.Point) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}
