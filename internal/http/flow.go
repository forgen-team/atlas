package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/workspace"
)

// flowRoutes mounts the flow reads (흐름 화면) under /v1/workspaces/{ws}:
// flow/system, flow/areas/{id}, flow/trace?file=|route=&depth=, flow/search?q=,
// flow/erd?scope=system|area:<id>|component:<id> (관계도), flow/entry?file=|route=
// (기능 시작점 대상: 위치와 관련 규칙 카드), and the user
// journeys (journey.go). flow/search?scope=journey|erd searches journeys or
// the relation view; without scope it answers the trace starts as before.
// The reads are GETs, so a Witems full copy serves them too.
func flowRoutes(r chi.Router, m *workspace.Manager) {
	journeyRoutes(r, m)
	featureRoutes(r, m)
	changeRoutes(r, m)
	r.Get("/flow/system", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := flow.SystemFlow(req.Context(), ws.DB())
		respond(w, http.StatusOK, v, err)
	}))
	// 구조 지도: the system flow with outside services, event/queue lines and user types.
	r.Get("/flow/structure", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := flow.StructureMap(req.Context(), ws.DB())
		respond(w, http.StatusOK, v, err)
	}))
	// PUT {users: [UserEdit]} replaces people's user type edits; answers the new list.
	r.Put("/flow/structure/users", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			Users []flow.UserEdit `json:"users"`
		}
		if !decode(w, req, &body) {
			return
		}
		if err := flow.SaveUserEdits(req.Context(), ws.DB(), body.Users); err != nil {
			if errors.Is(err, flow.ErrBadUsers) {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			respond(w, 0, nil, err)
			return
		}
		v, err := flow.StructureMap(req.Context(), ws.DB())
		respond(w, http.StatusOK, map[string]any{"users": v.Users}, err)
	}))
	r.Get("/flow/areas/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := flow.Area(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		respondFlow(w, v, err)
	}))
	r.Get("/flow/trace", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		depth, err := strconv.Atoi(q.Get("depth"))
		if err != nil {
			depth = flow.DefaultDepth
		}
		v, err := flow.TraceFeature(req.Context(), ws.DB(), q.Get("file"), q.Get("route"), depth)
		respondFlow(w, v, err)
	}))
	r.Get("/flow/entry", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		e, err := flow.Entry(req.Context(), ws.DB(), q.Get("file"), q.Get("route"))
		if err != nil {
			respondFlow(w, nil, err)
			return
		}
		cards, err := graph.CardRefs(req.Context(), ws.DB(), e.CardIDs)
		respond(w, http.StatusOK, map[string]any{"entry": e, "cards": cards}, err)
	}))
	r.Get("/flow/erd", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := flow.Relation(req.Context(), ws.DB(), req.URL.Query().Get("scope"))
		respondFlow(w, v, err)
	}))
	r.Get("/flow/search", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		switch q.Get("scope") {
		case "":
			hits, err := flow.Search(req.Context(), ws.DB(), q.Get("q"))
			respond(w, http.StatusOK, map[string]any{"hits": hits}, err)
		case "journey":
			hits, err := narrate.SearchJourneys(req.Context(), ws.DB(), q.Get("q"))
			for i := range hits {
				if s := hits[i].Match.Stage; s != nil {
					label := flow.StageLabel(*s)
					hits[i].Match.Stage = &label
				}
			}
			respond(w, http.StatusOK, map[string]any{"journeys": hits}, err)
		case "erd":
			items, err := narrate.SearchRelation(req.Context(), ws.DB(), q.Get("erdScope"), q.Get("q"))
			respondFlow(w, map[string]any{"items": items}, err)
		default:
			writeError(w, http.StatusBadRequest, errors.New("scope must be journey or erd"))
		}
	}))
}

func respondFlow(w http.ResponseWriter, body any, err error) {
	switch {
	case errors.Is(err, flow.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, flow.ErrBadInput), errors.Is(err, flow.ErrBadScope):
		writeError(w, http.StatusBadRequest, err)
	default:
		respond(w, http.StatusOK, body, err)
	}
}
