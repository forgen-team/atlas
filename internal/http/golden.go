package httpapi

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/golden"
	"github.com/forgen-team/atlas/internal/workspace"
)

// goldenRoutes mounts the golden-set judgment queue under /v1/workspaces/{ws}
// (plan §2-1). Writes are standalone-app only (internal/witems refuses them):
//
//	GET  /golden/queue?seed=&policy=&impact=&answer= → queue (samples, progress, summary)
//	PUT  /golden/judgments {kind, key, ref, verdict, note} → judgment
//	POST /golden/judgments/undo {kind, key} → {judgment|null} | 404 nothing to undo
//	GET  /golden/export → JSON file (ids, locations, verdicts)
//	POST /golden/import?anyWorkspace=1 (raw file body) → {added, skipped, failed}
func goldenRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/golden/queue", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		p := golden.Params{Seed: q.Get("seed")}
		for _, f := range []struct {
			name string
			into *int
		}{{"policy", &p.Policy}, {"impact", &p.Impact}, {"answer", &p.Answer}} {
			if v := q.Get(f.name); v != "" {
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					writeError(w, http.StatusBadRequest, errors.New(f.name+" must be a positive number"))
					return
				}
				*f.into = n
			}
		}
		queue, err := golden.Draw(req.Context(), ws.DB(), ws.ID, p)
		goldenRespond(w, http.StatusOK, queue, err)
	}))
	r.Put("/golden/judgments", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var j golden.Judgment
		if !decode(w, req, &j) {
			return
		}
		got, err := golden.Judge(req.Context(), ws.DB(), ws.ID, j)
		goldenRespond(w, http.StatusOK, got, err)
	}))
	r.Post("/golden/judgments/undo", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct{ Kind, Key string }
		if !decode(w, req, &body) {
			return
		}
		got, err := golden.Undo(req.Context(), ws.DB(), ws.ID, body.Kind, body.Key)
		goldenRespond(w, http.StatusOK, map[string]any{"judgment": got}, err)
	}))
	r.Get("/golden/export", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		data, err := golden.Export(req.Context(), ws.DB(), ws.ID, ws.Name)
		if err != nil {
			goldenRespond(w, 0, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="atlas-golden-judgments.json"`)
		w.Header().Set("Cache-Control", "no-store")
		if _, err := w.Write(data); err != nil {
			log.Printf("api: write golden export: %v", err)
		}
	}))
	r.Post("/golden/import", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		data, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxImportBytes))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, errors.New("file is too large (2 MB max)"))
			return
		}
		res, err := golden.Import(req.Context(), ws.DB(), ws.ID, data, golden.ImportOptions{AnyWorkspace: req.URL.Query().Get("anyWorkspace") == "1"})
		goldenRespond(w, http.StatusOK, res, err)
	}))
}

func goldenRespond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case errors.Is(err, golden.ErrInvalid):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, golden.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	default:
		respond(w, status, body, err)
	}
}
