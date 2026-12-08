package extract_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// testdataRepo reads a testdata folder into a git repository's file map.
func testdataRepo(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestFileRoutesNextNuxt extracts testdata/fileroutes: a Next.js app (app
// router pages and route handlers, pages router pages and API routes) and a
// Nuxt app (pages, server/api, server/routes).
func TestFileRoutesNextNuxt(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "shop")
	newRepo(t, repo, testdataRepo(t, "testdata/fileroutes"))
	gitRun(t, repo, "commit", "-q", "-m", "init")
	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	src, _, err := git.Register(ctx, db, "ws", repo)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extract.Run(ctx, db, snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	routes := query(t, db, `SELECT r.framework, r.method, r.path_pattern, f.path, COALESCE(s.name, '-') FROM routes r
		JOIN files f ON f.id = r.file_id LEFT JOIN symbols s ON s.id = r.handler_symbol`)
	want := []string{
		"next-page | GET | / | apps/web/app/page.tsx | Home",
		"next-page | GET | /products/:id | apps/web/app/(shop)/products/[id]/page.tsx | ProductPage",
		"next-page | GET | /docs/:slug* | apps/web/app/docs/[...slug]/page.tsx | Docs",
		"next-page | GET | /login | apps/web/app/@modal/login/page.tsx | LoginModal",
		"next | GET | /api/products/:id | apps/web/app/api/products/[id]/route.ts | GET",
		"next | PATCH | /api/products/:id | apps/web/app/api/products/[id]/route.ts | update",
		"next | POST | /api/orders | apps/web/app/api/orders/route.ts | POST",
		"next-page | GET | /legacy | apps/web/pages/legacy/index.tsx | LegacyHome",
		"next-page | GET | /legacy/:rest* | apps/web/pages/legacy/[[...rest]].tsx | LegacyRest",
		"next | ALL | /api/health | apps/web/pages/api/health.ts | handler",
		"nuxt-page | GET | / | apps/admin/pages/index.vue | index",
		"nuxt-page | GET | /users/:id | apps/admin/pages/users/[id].vue | [id]",
		"nuxt-page | GET | /files/:path* | apps/admin/pages/files/[...path].vue | [...path]",
		"nuxt | GET | /api/users | apps/admin/server/api/users/index.get.ts | -",
		"nuxt | POST | /api/users | apps/admin/server/api/users/index.post.ts | -",
		"nuxt | GET | /api/users/:id | apps/admin/server/api/users/[id].get.ts | -",
		"nuxt | ALL | /sitemap.xml | apps/admin/server/routes/sitemap.xml.ts | -",
		"nuxt | ALL | /healthz | apps/admin/server/routes/healthz.ts | -",
	}
	contains(t, "routes", routes, want...)
	if len(routes) != len(want) {
		t.Errorf("routes: %d, want %d (layout, _app, _components are not routes)", len(routes), len(want))
	}
	// Front-end calls link to the file-based server routes.
	contains(t, "http edges", query(t, db, `SELECT json_extract(e.detail_json, '$.method') || ' ' || json_extract(e.detail_json, '$.url') || ' → ' || json_extract(e.detail_json, '$.pattern')
		FROM edges e WHERE e.kind = 'http'`),
		"GET /api/products/:param → /api/products/:id",
		"POST /api/orders → /api/orders",
		"GET /api/users/:param → /api/users/:id")
	for _, fw := range []string{"next", "nuxt"} {
		if !rulepack.IsServerFramework(fw) {
			t.Errorf("%s is not a server framework", fw)
		}
	}
	if got := rulepack.ScreenFrameworksSQL(); got != "('next-page','nuxt-page','react-router','vue-router')" {
		t.Errorf("screen frameworks = %s", got)
	}
}
