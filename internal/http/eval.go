package httpapi

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/workspace"
)

// maxImportBytes bounds an uploaded golden-set file.
const maxImportBytes = 2 << 20

// evalRoutes mounts the golden-set evaluation API under /v1/workspaces/{ws}
// (DESIGN §3 S9, §10 S21). A run asks every question as a job:
//
//	GET  /eval/items → {items, distribution}       POST /eval/items → 201 item
//	PUT  /eval/items/{itemId}                       DELETE /eval/items/{itemId} → 204
//	POST /eval/items/import?format=json|csv (raw file body) → {created, skipped} | 400 {error, lines}
//	GET  /eval/items/export?format=json|csv
//	POST /eval/runs {pilot?, repeat?, noLlm?} → 202 run   GET /eval/runs   GET /eval/runs/{id}
//	PUT  /eval/runs/{id}/items/{itemId}/judgment
//	GET  /eval/runs/{id}/metrics → {run, metrics}   GET /eval/runs/{id}/report?format=md
//	POST /eval/draft {from?, max?} → 202 {jobId} | 400 (unknown kind, provider none / no consent)
func evalRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/eval/items", withWorkspace(m, listEvalItems))
	r.Post("/eval/items", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var it eval.Item
		if !decode(w, req, &it) {
			return
		}
		got, err := eval.CreateItem(req.Context(), ws.DB(), ws.ID, it)
		evalRespond(w, http.StatusCreated, got, err)
	}))
	r.Put("/eval/items/{itemId}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var it eval.Item
		if !decode(w, req, &it) {
			return
		}
		got, err := eval.UpdateItem(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "itemId"), it)
		evalRespond(w, http.StatusOK, got, err)
	}))
	r.Delete("/eval/items/{itemId}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if err := eval.DeleteItem(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "itemId")); err != nil {
			evalRespond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	r.Post("/eval/items/import", withWorkspace(m, importEvalItems))
	r.Get("/eval/items/export", withWorkspace(m, exportEvalItems))
	r.Post("/eval/draft", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var opt eval.DraftOptions
		if !decode(w, req, &opt) {
			return
		}
		j, err := eval.StartDraft(req.Context(), ws.DB(), ws.Jobs, ws.ID, opt)
		evalRespond(w, http.StatusAccepted, map[string]string{"jobId": j.ID}, err)
	}))
	evalRunRoutes(r, m)
}

func evalRunRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/eval/runs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var opt eval.Options
		if !decode(w, req, &opt) {
			return
		}
		run, err := eval.Start(req.Context(), ws.DB(), ws.Jobs, ws.ID, opt)
		evalRespond(w, http.StatusAccepted, run, err)
	}))
	r.Get("/eval/runs", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		limit, ok := limitParam(w, req)
		if !ok {
			return
		}
		list, err := eval.List(req.Context(), ws.DB(), ws.ID, limit)
		respond(w, http.StatusOK, map[string]any{"runs": list}, err)
	}))
	r.Get("/eval/runs/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		d, err := eval.GetDetail(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
		evalRespond(w, http.StatusOK, d, err)
	}))
	r.Put("/eval/runs/{id}/items/{itemId}/judgment", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var j eval.Judgment
		if !decode(w, req, &j) {
			return
		}
		got, err := eval.SaveJudgment(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"), chi.URLParam(req, "itemId"), j)
		evalRespond(w, http.StatusOK, got, err)
	}))
	r.Get("/eval/runs/{id}/metrics", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		run, metrics, err := eval.RunMetrics(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
		evalRespond(w, http.StatusOK, map[string]any{"run": run, "metrics": metrics}, err)
	}))
	r.Get("/eval/runs/{id}/report", withWorkspace(m, evalReport))
}

func listEvalItems(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	items, err := eval.ListItems(req.Context(), ws.DB(), ws.ID)
	respond(w, http.StatusOK, map[string]any{"items": items, "distribution": eval.Distribute(items)}, err)
}

func importEvalItems(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	data, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxImportBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("file is too large (2 MB max)"))
		return
	}
	res, err := eval.Import(req.Context(), ws.DB(), ws.ID, req.URL.Query().Get("format"), data)
	var ie *eval.ImportError
	if errors.As(err, &ie) {
		writeErrorBody(w, http.StatusBadRequest, "INVALID_ITEMS", "some items are invalid; nothing was imported", map[string]any{"lines": ie.Lines})
		return
	}
	evalRespond(w, http.StatusOK, res, err)
}

func exportEvalItems(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	format := req.URL.Query().Get("format")
	if format == "" {
		format = eval.FormatJSON
	}
	var buf bytes.Buffer
	if err := eval.Export(req.Context(), ws.DB(), ws.ID, format, &buf); err != nil {
		evalRespond(w, 0, nil, err)
		return
	}
	ctype := "application/json"
	if format == eval.FormatCSV {
		ctype = "text/csv; charset=utf-8"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-golden-set.`+format+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(buf.Bytes()); err != nil {
		log.Printf("api: write eval export: %v", err)
	}
}

func evalReport(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	if f := req.URL.Query().Get("format"); f != "" && f != "md" {
		writeError(w, http.StatusBadRequest, errors.New("format must be md"))
		return
	}
	run, rows, err := eval.Rows(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
	if err != nil {
		evalRespond(w, 0, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(eval.Markdown(run, eval.Compute(rows), rows))); err != nil {
		log.Printf("api: write eval report: %v", err)
	}
}

// evalRespond maps input errors to 400 and unknown ids to 404.
func evalRespond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case errors.Is(err, eval.ErrInvalid), errors.Is(err, eval.ErrNeedsLLM):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, eval.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	default:
		respond(w, status, body, err)
	}
}
