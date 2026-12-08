package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/codeview"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/workspace"
)

// codeRoutes mounts the static-analysis reads under /v1/workspaces/{ws}
// (latest extracted snapshot of each source):
//
//	GET symbols?q=&path=&limit=   GET files/{id}/outline   GET routes
//	GET http-calls?unmatched=1    GET tables               GET unseen?kind=&limit=
//	GET callers?target=<source>:<path>[#symbol]   (파일 대상 연결 탭의 "부르는 곳")
//	POST code/views {kind, id, name} → 204        (이어 보기의 "최근 본 코드"; the Witems
//	                                              app refuses it — internal/witems STANDALONE_ONLY)
func codeRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/callers", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := extract.FindCallers(req.Context(), ws.DB(), req.URL.Query().Get("target"))
		respond(w, http.StatusOK, v, err)
	}))
	r.Post("/code/views", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct{ Kind, ID, Name string }
		if !decode(w, req, &body) {
			return
		}
		err := codeview.Record(req.Context(), ws.DB(), body.Kind, body.ID, body.Name, time.Now())
		if errors.Is(err, codeview.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	r.Get("/symbols", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := extract.Symbols(req.Context(), ws.DB(), q.Get("q"), q.Get("path"), limit)
		respond(w, http.StatusOK, map[string]any{"symbols": list}, err)
	}))
	r.Get("/files/{id}/outline", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		fileID, err := strconv.ParseInt(chi.URLParam(req, "id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("file id must be a number"))
			return
		}
		o, err := extract.FileOutline(req.Context(), ws.DB(), fileID)
		if errors.Is(err, extract.ErrFileNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		respond(w, http.StatusOK, o, err)
	}))
	r.Get("/routes", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, err := extract.Routes(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"routes": list}, err)
	}))
	r.Get("/http-calls", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, err := extract.HTTPCalls(req.Context(), ws.DB(), req.URL.Query().Get("unmatched") == "1")
		respond(w, http.StatusOK, map[string]any{"httpCalls": list}, err)
	}))
	r.Get("/tables", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, err := extract.Tables(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"tables": list}, err)
	}))
	r.Get("/unseen", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := extract.Unseen(req.Context(), ws.DB(), req.URL.Query().Get("kind"), limit)
		respond(w, http.StatusOK, list, err)
	}))
}

// limitParam reads the optional limit (0 = default); a non-number is a 400.
func limitParam(w http.ResponseWriter, req *http.Request) (int, bool) {
	v := req.URL.Query().Get("limit")
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("limit must be a number"))
		return 0, false
	}
	return n, true
}
