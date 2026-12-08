//go:build punisher

package httpapi

import (
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/export"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	workspaceMounts = append(workspaceMounts, exportRoutes)
	knownErrors = append(knownErrors,
		knownError{export.ErrNoTarget, "EXPORT_NO_TARGET", "no punisher address: set export.punisher_url or ATLAS_PUNISHER_URL, or use the copy export (GET …/export/cards?format=json|csv)"},
		knownError{export.ErrNotEligible, "EXPORT_NOT_ELIGIBLE", "only confirmed policy and term cards (and decision cards when enabled) can be exported"})
}

// exportRoutes mounts the card export API under /v1/workspaces/{ws}:
//
//	POST /cards/{id}/export      send one card to punisher (always sent)
//	POST /export/punisher        send every eligible card that changed + pending stale flags
//	GET  /export/cards?format=   copy export (json | csv) when there is no punisher
//	GET|PUT /export/settings     {punisherUrl, includeDecision, atlasUrl}
func exportRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/cards/{id}/export", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		t, ok := exportTarget(w, req, ws)
		if !ok {
			return
		}
		sent, err := export.Send(req.Context(), ws.DB(), t, chi.URLParam(req, "id"), true)
		switch {
		case errors.Is(err, cards.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, export.ErrNotEligible):
			writeError(w, http.StatusUnprocessableEntity, err)
		case err != nil:
			log.Printf("api: export card: %v", err)
			writeError(w, http.StatusBadGateway, err)
		default:
			writeJSON(w, http.StatusOK, sent)
		}
	}))
	r.Post("/export/punisher", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		t, ok := exportTarget(w, req, ws)
		if !ok {
			return
		}
		res, err := export.ExportAll(req.Context(), ws.DB(), t)
		respond(w, http.StatusOK, res, err)
	}))
	r.Get("/export/cards", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		format := req.URL.Query().Get("format")
		if format == "" {
			format = export.FormatJSON
		}
		if format != export.FormatJSON && format != export.FormatCSV {
			writeError(w, http.StatusBadRequest, errors.New("format must be json or csv"))
			return
		}
		contentType := "application/json; charset=utf-8"
		if format == export.FormatCSV {
			contentType = "text/csv; charset=utf-8"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", `attachment; filename="atlas-cards.`+format+`"`)
		if err := export.WriteCopy(req.Context(), ws.DB(), format, w); err != nil {
			log.Printf("api: copy export: %v", err)
		}
	}))
	r.Get("/export/settings", withWorkspace(m, getExportSettings))
	r.Put("/export/settings", withWorkspace(m, putExportSettings))
}

// exportTarget resolves the punisher address or writes 409 (none: use the copy export) / 500.
func exportTarget(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) (export.Target, bool) {
	t, err := export.ResolveTarget(req.Context(), ws.DB())
	if errors.Is(err, export.ErrNoTarget) {
		writeError(w, http.StatusConflict, err)
		return t, false
	}
	if err != nil {
		respond(w, 0, nil, err)
		return t, false
	}
	return t, true
}

type exportSettings struct {
	PunisherURL     string `json:"punisherUrl"`
	IncludeDecision bool   `json:"includeDecision"`
	AtlasURL        string `json:"atlasUrl"`
}

func getExportSettings(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	ctx := req.Context()
	u, err := export.Setting(ctx, ws.DB(), export.SettingPunisherURL)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	o, err := export.LoadOptions(ctx, ws.DB())
	respond(w, http.StatusOK, exportSettings{PunisherURL: u, IncludeDecision: o.IncludeDecision, AtlasURL: o.AtlasURL}, err)
}

func putExportSettings(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body exportSettings
	if !decode(w, req, &body) {
		return
	}
	for _, u := range []string{body.PunisherURL, body.AtlasURL} {
		if !httpURL(u) {
			writeError(w, http.StatusBadRequest, errors.New("punisherUrl and atlasUrl must be empty or http(s) URLs"))
			return
		}
	}
	ctx, db := req.Context(), ws.DB()
	dec := ""
	if body.IncludeDecision {
		dec = "true"
	}
	for key, value := range map[string]string{export.SettingPunisherURL: body.PunisherURL,
		export.SettingIncludeDecision: dec, export.SettingAtlasURL: body.AtlasURL} {
		if err := export.SetSetting(ctx, db, key, value); err != nil {
			respond(w, 0, nil, err)
			return
		}
	}
	getExportSettings(w, req, ws)
}

func httpURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
