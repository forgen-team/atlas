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

// graphRoutes mounts the map reads under /v1/workspaces/{ws}: map?group=repo|area,
// map?level=services and map/services/links?from=&to=&kind=http|db (서비스 구조도),
// components/{id}, components/{id}/graph?depth=1, coverage, areas/{id}/cards
// (영역 개요의 규칙 목록); and people's area edits (areaRoutes).
func graphRoutes(r chi.Router, m *workspace.Manager) {
	areaRoutes(r, m)
	r.Get("/areas/{id}/cards", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		id := chi.URLParam(req, "id")
		af, err := flow.Area(req.Context(), ws.DB(), id)
		if errors.Is(err, flow.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		cards, err := graph.AreaCards(req.Context(), ws.DB(), id, af.CardIDs)
		respond(w, http.StatusOK, map[string]any{"cards": cards}, err)
	}))
	r.Get("/map", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if req.URL.Query().Get("level") == "services" {
			v, err := graph.Services(req.Context(), ws.DB())
			respond(w, http.StatusOK, v, err)
			return
		}
		if req.URL.Query().Get("level") == "product" {
			v, err := productMap(req.Context(), ws.DB())
			respond(w, http.StatusOK, v, err)
			return
		}
		v, err := graph.Map(req.Context(), ws.DB(), req.URL.Query().Get("group"))
		if errors.Is(err, graph.ErrBadGroup) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		respond(w, http.StatusOK, v, err)
	}))
	// 구조도의 선 하나: http 는 API(메서드·경로) 전체, db 는 같이 쓰는 표 전체 — 많은 것 먼저.
	r.Get("/map/services/links", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		v, err := graph.ServiceLinkOf(req.Context(), ws.DB(), q.Get("from"), q.Get("to"), q.Get("kind"))
		if errors.Is(err, graph.ErrBadLinkKind) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		respond(w, http.StatusOK, v, err)
	}))
	r.Get("/components/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := graph.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		respondComponent(w, v, err)
	}))
	r.Get("/components/{id}/graph", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		depth, err := strconv.Atoi(req.URL.Query().Get("depth"))
		if err != nil {
			depth = 1
		}
		v, err := graph.Neighbors(req.Context(), ws.DB(), chi.URLParam(req, "id"), depth)
		respondComponent(w, v, err)
	}))
	r.Get("/coverage", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		v, err := graph.Coverage(req.Context(), ws.DB())
		respond(w, http.StatusOK, v, err)
	}))
}

// areaRoutes: people's area decisions, shown at once and kept by graph reruns,
// and the read and AI draft of 영역 정하기 (재설계 atlas.md §8-5):
//
//	GET    /areas                         → graph.Board + draft (the stored L10 draft, null when none)
//	PUT    /components/{id}/area {areaId} → the component (pinned to the area)
//	DELETE /components/{id}/area          → the component (back to the graph's area)
//	POST   /areas {name}                  → 201 the new confirmed area
//	PATCH  /areas/{id} {name?, confirmed?, role?, band?, order?} → the area (name, role, band or order confirms it)
//	PUT    /areas/flow {core, support}     → {areas} — the core flow line people confirmed (결정 18)
//	POST   /areas/draft                   → the L10 draft (S only; the same input sends nothing)
//
// A copy from the Mac refuses the writes (witems.StandaloneOnly 409 READ_ONLY,
// FullCopyReadOnly 403): areas are decided on the Mac.
func areaRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/areas", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		b, err := graph.AreaBoard(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		d, err := narrate.LoadAreaDraft(req.Context(), ws.DB())
		respond(w, http.StatusOK, areaBoardView{Board: b, Draft: d}, err)
	}))
	r.Put("/areas/flow", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body graph.Flow
		if !decode(w, req, &body) {
			return
		}
		areas, err := graph.SetFlow(req.Context(), ws.DB(), body)
		respondArea(w, map[string]any{"areas": areas}, err)
	}))
	r.Post("/areas/draft", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		store, err := llmSecrets(ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		d, err := narrate.DraftAreas(req.Context(), ws.DB(), journeyClient(ws.DB(), store))
		switch {
		case err == nil:
			respond(w, http.StatusOK, d, nil)
		case errors.Is(err, narrate.ErrNoAreas):
			writeError(w, http.StatusConflict, err)
		default:
			writeLLMError(w, req, err)
		}
	}))
	r.Put("/components/{id}/area", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			AreaID string `json:"areaId"`
		}
		if !decode(w, req, &body) {
			return
		}
		cid := chi.URLParam(req, "id")
		if err := graph.PinArea(req.Context(), ws.DB(), cid, body.AreaID); err != nil {
			respondArea(w, nil, err)
			return
		}
		v, err := graph.Get(req.Context(), ws.DB(), cid)
		respondComponent(w, v, err)
	}))
	r.Delete("/components/{id}/area", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		cid := chi.URLParam(req, "id")
		if err := graph.UnpinArea(req.Context(), ws.DB(), cid); err != nil {
			respondArea(w, nil, err)
			return
		}
		v, err := graph.Get(req.Context(), ws.DB(), cid)
		respondComponent(w, v, err)
	}))
	r.Post("/areas", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			Name string `json:"name"`
		}
		if !decode(w, req, &body) {
			return
		}
		a, err := graph.CreateArea(req.Context(), ws.DB(), ws.ID, body.Name)
		if err == nil {
			respond(w, http.StatusCreated, a, nil)
			return
		}
		respondArea(w, nil, err)
	}))
	r.Patch("/areas/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body graph.AreaEdit
		if !decode(w, req, &body) {
			return
		}
		a, err := graph.UpdateArea(req.Context(), ws.DB(), chi.URLParam(req, "id"), body)
		respondArea(w, a, err)
	}))
}

// areaBoardView is GET /areas: the board and the stored AI draft.
type areaBoardView struct {
	graph.Board
	Draft *narrate.AreaDraft `json:"draft"`
}

func respondArea(w http.ResponseWriter, body any, err error) {
	switch {
	case errors.Is(err, graph.ErrNotFound), errors.Is(err, graph.ErrAreaNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, graph.ErrBadAreaName), errors.Is(err, graph.ErrBadAreaField), errors.Is(err, graph.ErrBadFlow):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, graph.ErrAreaNameTaken):
		writeError(w, http.StatusConflict, err)
	default:
		respond(w, http.StatusOK, body, err)
	}
}

func respondComponent(w http.ResponseWriter, body any, err error) {
	if errors.Is(err, graph.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	respond(w, http.StatusOK, body, err)
}
