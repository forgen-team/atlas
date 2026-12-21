package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impactask"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/workspace"
)

// workspaceRoutes mounts /v1/workspaces.
func workspaceRoutes(r chi.Router, m *workspace.Manager, link Link, now *collectnow.Runner, mac impactask.Mac) {
	impactAsk := &impactask.Service{M: m, Client: impactAskClient, Mac: mac}
	r.Get("/workspaces", func(w http.ResponseWriter, req *http.Request) {
		list, err := m.List(req.Context())
		respond(w, http.StatusOK, map[string]any{"workspaces": list}, err)
	})
	r.Post("/workspaces", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if !decode(w, req, &body) {
			return
		}
		info, err := m.Create(req.Context(), body.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, info)
	})
	r.Route("/workspaces/{ws}", func(r chi.Router) {
		codeRoutes(r, m)
		r.Get("/sources", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
			list, err := connector.ListAll(req.Context(), ws.DB())
			respond(w, http.StatusOK, map[string]any{"sources": list}, err)
		}))
		r.Post("/sources", withWorkspace(m, addSource))
		extSourceRoutes(r, m)
		r.Post("/sync", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
			js, err := snapshot.Sync(req.Context(), ws.DB(), ws.Jobs, ws.ID)
			var skipped *snapshot.SkippedError
			if errors.As(err, &skipped) { // the others were queued; the skipped ones carry last_error
				respond(w, http.StatusAccepted, map[string]any{"jobs": js, "skipped": skipped.Sources}, nil)
				return
			}
			respond(w, http.StatusAccepted, map[string]any{"jobs": js}, err)
		}))
		r.Get("/jobs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
			list, err := jobs.List(req.Context(), ws.DB(), 100)
			respond(w, http.StatusOK, map[string]any{"jobs": list}, err)
		}))
		r.Get("/snapshots", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
			list, err := snapshot.List(req.Context(), ws.DB())
			respond(w, http.StatusOK, map[string]any{"snapshots": list}, err)
		}))
		historyRoutes(r, m)
		cardRoutes(r, m)
		reviewRoutes(r, m)
		ruleChangesRoutes(r, m)
		settingsRoutes(r, m)
		graphRoutes(r, m)
		flowRoutes(r, m)
		policyRoutes(r, m)
		askRoutes(r, m)
		impactRoutes(r, m)
		impactAskRoutes(r, impactAsk)
		narrateRoutes(r, m)
		evalRoutes(r, m)
		auditRoutes(r, m)
		goldenRoutes(r, m)
		noiseRoutes(r, m)
		for _, mount := range workspaceMounts {
			mount(r, m)
		}
		if link != nil {
			link.Workspace(r, m)
		}
		if now != nil {
			collectNowRoutes(r, m, now)
		}
	})
}

// addSource registers a local git folder: {"kind":"git","path":"/abs/path"}.
func addSource(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	if !decode(w, req, &body) {
		return
	}
	if body.Kind != "" && body.Kind != "git" {
		writeError(w, http.StatusBadRequest, errors.New("only kind git is supported"))
		return
	}
	if body.Path == "" {
		writeError(w, http.StatusBadRequest, errors.New("path is required"))
		return
	}
	src, created, err := git.Register(req.Context(), ws.DB(), ws.ID, body.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, addSourceError(err))
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, src)
}

func withWorkspace(m *workspace.Manager, h func(http.ResponseWriter, *http.Request, *workspace.Workspace)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		ws, err := m.Open(req.Context(), chi.URLParam(req, "ws"))
		if errors.Is(err, workspace.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		// ?noise=1 asks every read for the noise too ("테스트·생성 파일 포함", internal/filerole)
		if req.URL.Query().Get("noise") == "1" {
			req = req.WithContext(filerole.WithNoise(req.Context(), true))
		}
		h(w, req, ws)
	}
}

func decode(w http.ResponseWriter, req *http.Request, into any) bool {
	req.Body = http.MaxBytesReader(w, req.Body, 1<<20)
	if err := json.NewDecoder(req.Body).Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, apiError(CodeInvalidBody, "invalid JSON body"))
		return false
	}
	return true
}

// respond writes body with status, or a 500 when err is set.
func respond(w http.ResponseWriter, status int, body any, err error) {
	if err != nil {
		log.Printf("api: %v", err)
		writeError(w, http.StatusInternalServerError, apiError(CodeInternal, "internal error"))
		return
	}
	writeJSON(w, status, body)
}
