package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

type fakeStore struct{ err error }

func (f fakeStore) Ping(context.Context) error { return f.err }

func do(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "127.0.0.1:4720" // httptest defaults to example.com
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
			continue
		}
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	h := NewRouter(RouterDependencies{Store: fakeStore{}})
	rec := do(h, http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("healthz %d %q", rec.Code, rec.Body.String())
	}
	down := NewRouter(RouterDependencies{Store: fakeStore{err: errors.New("db gone")}})
	if rec := do(down, http.MethodGet, "/healthz"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unhealthy store: %d, want 503", rec.Code)
	}
}

func TestVersion(t *testing.T) {
	h := NewRouter(RouterDependencies{Store: fakeStore{}, AppVersion: "9.9.9"})
	rec := do(h, http.MethodGet, "/v1/version")
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["name"] != "atlas" || body["version"] != "9.9.9" || body["lang"] != string(i18n.Current()) {
		t.Fatalf("version %d %v %v", rec.Code, body, err)
	}
	defer i18n.SetLang(i18n.Current())
	i18n.SetLang(i18n.Korean)
	if err := json.Unmarshal(do(h, http.MethodGet, "/v1/version").Body.Bytes(), &body); err != nil || body["lang"] != "ko" {
		t.Fatalf("version lang after SetLang(ko): %v %v", body, err)
	}
}

func TestUIFallback(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ui")) })
	h := NewRouter(RouterDependencies{Store: fakeStore{}, UI: ui})
	if rec := do(h, http.MethodGet, "/cards"); rec.Body.String() != "ui" {
		t.Fatalf("unknown path should reach the UI, got %q", rec.Body.String())
	}
}

func TestLocalOnly(t *testing.T) {
	h := NewRouter(RouterDependencies{Store: fakeStore{}})
	cases := []struct {
		name   string
		header []string
		want   int
	}{
		{"loopback ip", []string{"Host", "127.0.0.1:4720"}, http.StatusOK},
		{"localhost", []string{"Host", "localhost:4720"}, http.StatusOK},
		{"loopback origin", []string{"Host", "127.0.0.1:4720", "Origin", "http://127.0.0.1:4720"}, http.StatusOK},
		{"DNS rebinding host", []string{"Host", "evil.example"}, http.StatusForbidden},
		{"foreign origin", []string{"Host", "127.0.0.1:4720", "Origin", "https://evil.example"}, http.StatusForbidden},
		{"proxied loopback host", []string{"Host", "127.0.0.1:4720", "X-Forwarded-For", "1.2.3.4"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if rec := do(h, http.MethodGet, "/v1/version", tc.header...); rec.Code != tc.want {
				t.Fatalf("got %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestWitemsModeSkipsLocalOnlyAndRoutesAppPaths(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app:" + r.URL.Path)) })
	h := NewRouter(RouterDependencies{Store: fakeStore{}, App: app, AppVersion: "1"})
	for _, p := range []string{"/healthz", "/manifest.json", "/static/remoteEntry.js"} {
		if rec := do(h, http.MethodGet, p, "Host", "witems-app-atlas:8080"); rec.Body.String() != "app:"+p {
			t.Errorf("%s → %q, want it served by the app handler", p, rec.Body.String())
		}
	}
	if rec := do(h, http.MethodGet, "/v1/version", "Host", "witems-app-atlas:8080"); rec.Code != http.StatusOK {
		t.Errorf("/v1/version in Witems mode: %d", rec.Code)
	}
}
