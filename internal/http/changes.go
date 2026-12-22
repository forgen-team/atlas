package httpapi

import (
	"errors"
	"github.com/forgen-team/atlas/internal/changes/story"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

// changeRoutes: the change log of each repository's base branch (변경 기록, internal/changes).
//
//	GET /changes       → {items: changes.Summary[]}, newest first
//	GET /changes/weeks?repo= → {weeks: changes.Week[], repos}: the same rows
//	    (of one repository, or all) by week in the workspace time zone, each
//	    with its counts and main feature names; repos: of all rows
//	GET /changes/weeks/{start} → changes.WeekNote: the week of that Monday
//	    (YYYY-MM-DD; 400 when not a date, 404 when no row is in it) over every
//	    repository, breaking changes judged against the code as it is now
//	GET /changes/{id}  → changes.Change (a changed feature with its changed
//	    symbols, their lines before and now, and the places that use them)
//	GET /sources/{id}/branches → {branches, default, base}: the picker of a
//	    git source's base on the Mac's own screen (Witems plans set it from
//	    the inventory instead)
//	PUT /sources/{id}/base {base} → {base} ("" = none: no change log)
func changeRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/sources/{id}/branches", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		src, ok := gitSource(w, req, ws)
		if !ok {
			return
		}
		seen := map[string]bool{}
		names := []string{}
		for _, b := range collector.Branches(req.Context(), src.Path, collector.InventoryBranches) {
			b = strings.TrimPrefix(b, "origin/")
			if b != "" && b != "HEAD" && !seen[b] {
				seen[b] = true
				names = append(names, b)
			}
		}
		def := strings.TrimPrefix(git.DefaultBranch(req.Context(), src.Path), "origin/")
		writeJSON(w, http.StatusOK, map[string]any{"branches": names, "default": def, "base": src.Base})
	}))
	r.Put("/sources/{id}/base", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		src, ok := gitSource(w, req, ws)
		if !ok {
			return
		}
		var body struct {
			Base string `json:"base"`
		}
		if !decode(w, req, &body) {
			return
		}
		base := strings.TrimPrefix(strings.TrimSpace(body.Base), "origin/")
		if base != "" && !git.ValidBranch(base) {
			writeError(w, http.StatusBadRequest, errors.New("not a branch name"))
			return
		}
		if _, err := git.SetBase(req.Context(), ws.DB(), src.ID, base); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"base": base})
	}))
	r.Get("/changes", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, err := changes.List(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"items": list}, err)
	}))
	r.Get("/changes/weeks", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		weeks, repos, err := changes.Weeks(req.Context(), ws.DB(), review.WorkspaceLocation(req.Context(), ws.DB()), req.URL.Query().Get("repo"))
		respond(w, http.StatusOK, map[string]any{"weeks": weeks, "repos": repos}, err)
	}))
	r.Get("/changes/weeks/{start}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		loc := review.WorkspaceLocation(req.Context(), ws.DB())
		n, err := changes.Note(req.Context(), ws.DB(), loc, chi.URLParam(req, "start"))
		if err == nil {
			// the narration the Mac wrote after the week ended, stale when the facts moved since
			err = story.AttachStory(req.Context(), ws.DB(), loc, &n)
		}
		switch {
		case errors.Is(err, changes.ErrBadWeek):
			writeError(w, http.StatusBadRequest, err)
		case errors.Is(err, changes.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		default:
			respond(w, http.StatusOK, n, err)
		}
	}))
	r.Get("/changes/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		c, err := changes.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		if errors.Is(err, changes.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		respond(w, http.StatusOK, c, err)
	}))
}

// gitSource is the git source of the path's {id}, or a 404.
func gitSource(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) (git.Source, bool) {
	list, err := git.List(req.Context(), ws.DB())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return git.Source{}, false
	}
	id := chi.URLParam(req, "id")
	for _, s := range list {
		if s.ID == id {
			return s, true
		}
	}
	writeError(w, http.StatusNotFound, errors.New("git source not found"))
	return git.Source{}, false
}
