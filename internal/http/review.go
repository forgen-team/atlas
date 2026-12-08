package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

// reviewRoutes mounts the review queue (확인함, design §3 S7; 맞는지 볼 것,
// atlas.md §9) under /v1/workspaces/{ws}: the board, the tab items, the counts (review.CountAll — the one count), the markdown of the
// questions for senior colleagues, and the related links of a card detail.
func reviewRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/review-queue", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		tab := req.URL.Query().Get("tab")
		if tab == "" {
			tab = review.TabRecheck
		}
		items, err := review.Queue(req.Context(), ws.DB(), tab)
		if errors.Is(err, cards.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		respond(w, http.StatusOK, map[string]any{"tab": tab, "items": items}, err)
	}))
	// 맞는지 볼 것(atlas.md §9-5): sections · groups (?group=file|area) · judge items, and the auto-checked table.
	// Actions are always there; a read-only screen leaves them out.
	r.Get("/review", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		board, err := review.BuildBoard(req.Context(), ws.DB(), req.URL.Query().Get("group"), false)
		if errors.Is(err, cards.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		respond(w, http.StatusOK, board, err)
	}))
	r.Get("/review-queue/counts", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		counts, err := review.CountAll(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"counts": counts, "badge": counts.Badge()}, err)
	}))
	r.Get("/questions/export", withWorkspace(m, exportQuestions))
	r.Get("/cards/{id}/links", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		links, err := review.Related(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		respond(w, http.StatusOK, map[string]any{"links": links}, err)
	}))
}

// exportQuestions: ?format=md (the only format) → text/markdown of the open questions.
func exportQuestions(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	if f := req.URL.Query().Get("format"); f != "" && f != "md" {
		writeError(w, http.StatusBadRequest, errors.New("only format=md is supported"))
		return
	}
	items, err := review.Queue(req.Context(), ws.DB(), review.TabQuestions)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(review.QuestionsMarkdown(items))); err != nil {
		log.Printf("api: write questions export: %v", err)
	}
}
