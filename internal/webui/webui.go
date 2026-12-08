// Package webui serves the built frontend (web/ → internal/webui/dist,
// produced by `make web`) embedded into the binary.
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
)

//go:embed all:dist
var dist embed.FS

const placeholder = `<!doctype html><html lang="en"><meta charset="utf-8"><title>atlas</title>
<body style="font-family:system-ui;padding:2rem">
<h1>This build has no frontend</h1>
<p>Build again with <code>make build</code> (the web/ build goes into the binary).</p></body></html>`

// Handler serves static assets and falls back to index.html for client-side
// routes (React Router). Hashed assets are cached; index.html is not.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return handler(sub)
}

func handler(sub fs.FS) http.Handler {
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if fi, err := fs.Stat(sub, name); err == nil && !fi.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if staticPath(name) {
				http.NotFound(w, r)
				return
			}
		}
		index, err := fs.ReadFile(sub, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if err != nil {
			_, _ = w.Write([]byte(placeholder))
			return
		}
		_, _ = w.Write(withLang(index))
	})
}

// withLang sets <html lang> and the static <title> to the server language: the
// built page is English with lang="ko" and the app only fixes both once its
// script runs, so crawlers, link previews, screen readers and translators saw
// the wrong language (oss-r4 U1; oss-r5 S3: a Korean <title> on an English server).
func withLang(index []byte) []byte {
	lang := i18n.Current()
	out := bytes.Replace(index, []byte(`<html lang="ko">`), []byte(`<html lang="`+string(lang)+`">`), 1)
	if lang == i18n.Korean {
		out = reTitle.ReplaceAll(out, []byte("<title>"+titleKO+"</title>"))
	}
	return out
}

// titleKO is the static <title> in Korean; web/index.html holds the English one.
const titleKO = "atlas — 회사 지식 지도"

var reTitle = regexp.MustCompile(`<title>[^<]*</title>`)

// staticPath reports whether a missing name was a static file, so it gets a
// 404 instead of the app. The build puts files in only two places: hashed
// bundles under assets/ and a few files at the root (favicon…). So a miss
// there with an extension is a missing file; anything deeper is an app route,
// even with a dot in it — a file screen's address ends in the file's own name
// (/code/file/src%2Fauth.ts) and must reload as the app (oss-r1). Deciding by
// place rather than by a list of route prefixes keeps new screens working
// without touching this file.
func staticPath(name string) bool {
	if strings.HasPrefix(name, "assets/") {
		return true
	}
	return !strings.Contains(name, "/") && path.Ext(name) != ""
}
