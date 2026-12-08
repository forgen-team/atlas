package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/internal/i18n"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":             {Data: []byte("<html>app</html>")},
		"assets/app-AbC12345.js": {Data: []byte("x")},
	})
	if rec := get(h, "/cards"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app") || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("client route should fall back to index.html: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, "/assets/app-AbC12345.js"); rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("hashed asset: %d %v", rec.Code, rec.Header())
	}
	if rec := get(h, "/assets/missing.js"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d, want 404", rec.Code)
	}
}

// A file screen's address carries the file path (/code/file/src%2Fauth.ts):
// reloading or opening it directly must get the app, not a plain 404 (oss-r1).
func TestHandlerAppRoutesWithExtension(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":  {Data: []byte("<html>app</html>")},
		"favicon.svg": {Data: []byte("<svg/>")},
	})
	for _, p := range []string{"/code/file/src%2Fauth.ts", "/code/file/src/auth.ts", "/knowledge/docs/readme.md", "/ask/t1.json", "/settings/collect/ws.1"} {
		if rec := get(h, p); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app") {
			t.Errorf("%s: %d %q, want index.html", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get(h, "/favicon.svg"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "svg") {
		t.Errorf("real root file: %d %q", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"/favicon.ico", "/robots.txt", "/assets/gone-123.css", "/assets/x/y.js"} {
		if rec := get(h, p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404 (a missing static file)", p, rec.Code)
		}
	}
}

func TestHandlerPlaceholderWithoutBuild(t *testing.T) {
	rec := get(handler(fstest.MapFS{}), "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "make build") {
		t.Fatalf("empty dist should show the placeholder: %d %q", rec.Code, rec.Body.String())
	}
}

// The served page's <html lang> is the server language, not the build's
// lang="ko" (oss-r4 U1: an English server announced a Korean page).
func TestHandlerHTMLLangFollowsServer(t *testing.T) {
	h := handler(fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html lang="ko"><body>app</body></html>`)}})
	for _, l := range []i18n.Lang{i18n.English, i18n.Korean} {
		i18n.SetLang(l)
		if body := get(h, "/map").Body.String(); !strings.Contains(body, `<html lang="`+string(l)+`">`) {
			t.Errorf("%s: %q", l, body)
		}
	}
	i18n.SetLang(i18n.English)
}

// The static <title> follows the server language too: English stays as built,
// Korean gets the Korean one (oss-r5 S3: an English server sent a Korean title).
func TestHandlerTitleFollowsServer(t *testing.T) {
	h := handler(fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html lang="ko"><head><title>atlas — company knowledge map</title></head><body>app</body></html>`)}})
	defer i18n.SetLang(i18n.English)
	i18n.SetLang(i18n.English)
	if body := get(h, "/").Body.String(); !strings.Contains(body, "<title>atlas — company knowledge map</title>") {
		t.Errorf("en: %q", body)
	}
	i18n.SetLang(i18n.Korean)
	body := get(h, "/").Body.String()
	if !strings.Contains(body, "<title>"+titleKO+"</title>") || strings.Contains(body, "company knowledge map") {
		t.Errorf("ko: %q", body)
	}
}
