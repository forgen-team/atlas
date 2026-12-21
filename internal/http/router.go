// Package httpapi is the HTTP surface: /healthz, the /v1 API and the embedded UI.
package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impactask"
	"github.com/forgen-team/atlas/internal/jsonx"
	"github.com/forgen-team/atlas/internal/workspace"
)

// Pinger is the subset of the store the health check needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

type RouterDependencies struct {
	Store Pinger
	// AppVersion is reported by GET /v1/version.
	AppVersion string
	// UI serves the embedded web app for every non-API path (may be nil in tests).
	UI http.Handler
	// App serves /static/*, /manifest.json and /healthz without a login (the
	// Witems app mode); nil in the standalone app, which is loopback-only instead.
	App http.Handler
	// Workspaces serves /v1/workspaces (nil in tests that do not need it).
	Workspaces *workspace.Manager
	// Guard wraps the whole /v1 API in the Witems app mode (owner check, D6
	// limits); nil in the standalone app.
	Guard func(http.Handler) http.Handler
	// Mode is GET /v1/mode; nil means {"mode":"standalone"}.
	Mode map[string]any
	// Import serves /v1/collect/… (the Mac's uploads, link token), /v1/import…
	// (what was received), /v1/collector-token and /v1/collection (the plan) —
	// Witems app mode only; nil otherwise.
	Import http.Handler
	// Link is the standalone app's link to the Witems app (sending the whole
	// workspace, the link status, the 오늘 hint): WitemsLink in a build with
	// the witems tag (witems_link.go), nil otherwise and in the Witems app.
	Link Link
	// CollectNow is 지금 모으기 (standalone only; nil otherwise).
	CollectNow *collectnow.Runner
	// Setup tells GET /v1/today-cards first-use steps ① ② in the Witems app;
	// nil takes it from Import when Import implements CollectionSetup.
	Setup CollectionSetup
	// ImpactMac sends the branch and PR analyses of 변경 영향 묻기 to the Mac
	// (the Witems app: a full copy has no repository); nil otherwise.
	ImpactMac impactask.Mac
}

// Link is a build-tagged feature that mounts its own routes, so a build
// without the tag has neither the routes nor their code.
type Link interface {
	// V1 mounts its routes under /v1.
	V1(r chi.Router)
	// Workspace mounts its routes under /v1/workspaces/{ws}.
	Workspace(r chi.Router, m *workspace.Manager)
	// TodayHint is a one-line 오늘 card of the app's own 오늘 screen, nil when none is due.
	TodayHint(now time.Time) *TodayCard
}

// mountImport mounts RouterDependencies.Import (import_witems.go, witems tag).
var mountImport func(r chi.Router, h http.Handler)

// workspaceMounts are added from init by build-tagged files (export.go with
// the punisher tag) and mounted under /v1/workspaces/{ws}.
var workspaceMounts []func(r chi.Router, m *workspace.Manager)

func NewRouter(deps RouterDependencies) http.Handler {
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.Recoverer)
	if deps.App == nil {
		router.Use(localOnly)
	}

	mode := deps.Mode
	if mode == nil {
		mode = map[string]any{"mode": "standalone"}
	}
	router.Route("/v1", func(r chi.Router) {
		if deps.Guard != nil {
			r.Use(deps.Guard)
		}
		// Unknown paths and methods answer the same error shape as the handlers —
		// a 404, not the UI's index.html (a path of a feature this build leaves
		// out, such as /v1/witems-link, included).
		r.NotFound(func(w http.ResponseWriter, req *http.Request) {
			writeErrorBody(w, http.StatusNotFound, "ROUTE_NOT_FOUND", "no such API path: "+req.URL.Path, nil)
		})
		r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
			writeErrorBody(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", req.Method+" is not allowed on "+req.URL.Path, nil)
		})
		// lang is the server's language (the CLI rule: --lang > ATLAS_LANG > LC_ALL >
		// LC_MESSAGES > LANG > English); the web screens follow it.
		r.Get("/version", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"name": "atlas", "version": deps.AppVersion, "lang": string(i18n.Current())})
		})
		r.Get("/mode", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, mode) })
		if deps.Import != nil && mountImport != nil {
			mountImport(r, deps.Import)
		}
		r.Get("/llm/status", llmStatus)
		if deps.Link != nil {
			deps.Link.V1(r)
		}
		if deps.Workspaces != nil {
			setup := deps.Setup
			if s, ok := deps.Import.(CollectionSetup); ok && setup == nil {
				setup = s
			}
			today := newTodayAPI(deps.Workspaces, mode, setup)
			if deps.Link != nil {
				today.hint = deps.Link.TodayHint
			}
			r.Get("/today-cards", today.serve)
			workspaceRoutes(r, deps.Workspaces, deps.Link, deps.CollectNow, deps.ImpactMac)
		}
	})

	if deps.App != nil {
		router.Handle("/static/*", deps.App)
		router.Handle("/manifest.json", deps.App)
		router.Handle("/healthz", deps.App)
	} else {
		router.Get("/healthz", healthz(deps.Store))
	}
	if deps.UI != nil {
		router.NotFound(deps.UI.ServeHTTP)
	}
	return router
}

func healthz(store Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := store.Ping(ctx); err != nil {
			log.Printf("healthz: database ping: %v", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]bool{"ok": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(jsonx.EmptySlices(body)); err != nil {
		log.Printf("write response: %v", err)
	}
}

// localOnly rejects requests that did not come from this machine's own UI.
// The server binds 127.0.0.1 and has no login, so this check fails closed:
//   - the Host must be loopback (blocks DNS rebinding);
//   - a loopback Host must carry no proxy headers (a proxied client picks its
//     own Host, so a loopback Host proves nothing about where it came from);
//   - a browser Origin must be loopback too (blocks other web pages driving the API).
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reason := refuseReason(r); reason != "" {
			http.Error(w, reason, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func refuseReason(r *http.Request) string {
	if !isLoopbackHost(r.Host) || looksProxied(r.Header) {
		return "forbidden host"
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !isLoopbackHost(u.Host) {
			return "forbidden origin"
		}
	}
	return ""
}

func looksProxied(h http.Header) bool {
	for name := range h {
		if strings.HasPrefix(name, "Tailscale-") || strings.HasPrefix(name, "X-Forwarded-") {
			return true
		}
	}
	return h.Get("Forwarded") != "" || h.Get("X-Real-Ip") != "" || h.Get("Via") != ""
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
