package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/impactask"
	"github.com/forgen-team/atlas/internal/workspace"
)

// impactAskRoutes mounts 변경 영향 묻기 under /v1/workspaces/{ws}: one question
// in plain words, a branch or PR attached or not (internal/impactask). The
// turn is worked on in the background; the screen reads the thread.
//
//	POST /impact/ask {threadId?, question, prediction?, attach?, targets?} → 202 {turn}
//	GET  /impact/threads           recent conversations
//	POST /impact/turns/{id}/retry  → 202 {turn}: a turn that could not finish, worked on again
//	GET  /impact/threads/{id}      a conversation with its turns (a turn waiting for the Mac moves on here)
func impactAskRoutes(r chi.Router, svc *impactask.Service) {
	r.Post("/impact/ask", withWorkspace(svc.M, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var in impactask.Input
		if !decode(w, req, &in) {
			return
		}
		turn, err := svc.Ask(req.Context(), ws, in)
		impactAskRespond(w, http.StatusAccepted, map[string]any{"turn": turn}, err)
	}))
	r.Post("/impact/turns/{id}/retry", withWorkspace(svc.M, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		turn, err := svc.Retry(req.Context(), ws, chi.URLParam(req, "id"))
		impactAskRespond(w, http.StatusAccepted, map[string]any{"turn": turn}, err)
	}))
	r.Get("/impact/threads", withWorkspace(svc.M, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := svc.Threads(req.Context(), ws, limit)
		impactAskRespond(w, http.StatusOK, map[string]any{"threads": list}, err)
	}))
	r.Get("/impact/threads/{id}", withWorkspace(svc.M, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		th, err := svc.Thread(req.Context(), ws, chi.URLParam(req, "id"))
		impactAskRespond(w, http.StatusOK, th, err)
	}))
}

// impactAskClient is the workspace's model client, the same as 묻기's
// (llmSecrets and askClient, both replaced in tests).
func impactAskClient(ws *workspace.Workspace) (*egress.Client, error) {
	store, err := llmSecrets(ws.DB())
	if err != nil {
		return nil, err
	}
	return askClient(ws.DB(), store), nil
}

// impactAskRespond: a question the service does not take is 400 with its
// screen line, [다시 시도] on a turn already started again 409 with its line,
// an unknown thread 404; analysis input errors as impactRespond.
func impactAskRespond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case errors.Is(err, impactask.ErrBadInput):
		writeErrorBody(w, http.StatusBadRequest, "BAD_INPUT", strings.TrimPrefix(err.Error(), impactask.ErrBadInput.Error()+": "), nil)
	case errors.Is(err, impactask.ErrTurnBusy):
		writeErrorBody(w, http.StatusConflict, CodeConflict, strings.TrimPrefix(err.Error(), impactask.ErrTurnBusy.Error()+": "), nil)
	case errors.Is(err, impactask.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, impact.ErrBadInput), errors.Is(err, impact.ErrNoSnapshot):
		impactRespond(w, 0, nil, err)
	default:
		respond(w, status, body, err)
	}
}
