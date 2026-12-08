package extract_test

import (
	"context"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph"
)

// TestNextPrismaApp extracts testdata/nextprisma, a small umami-shaped
// Next.js app in one repository: App Router route handlers (export async
// function GET, export const POST), a page in a route group, Prisma calls
// through prisma.client.<model> and a $transaction tx, and a client that
// takes its verbs from a useApi() hook which puts /api before the path.
// The calls reach the route handlers, the repository's screen components
// are front end while its API is back end, and the screen is a journey.
func TestNextPrismaApp(t *testing.T) {
	db := extractTestdata(t, "testdata/nextprisma")
	contains(t, "routes", query(t, db, `SELECT COALESCE(r.method,''), r.path_pattern, r.framework FROM routes r`),
		"GET | /api/websites | next", "POST | /api/websites | next", "DELETE | /api/websites/:websiteId | next", "GET | /websites | next-page")
	contains(t, "db edges", query(t, db, `SELECT COALESCE(s.symbol_path, f.path), json_extract(e.detail_json, '$.table'), json_extract(e.detail_json, '$.op')
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols s ON s.id = e.from_symbol WHERE e.kind = 'db'`),
		"src/queries/prisma/website.ts#getWebsites | website | select",
		"src/queries/prisma/website.ts#createWebsite | website | insert",
		"src/queries/prisma/website.ts#deleteWebsite | website | delete")
	http := query(t, db, `SELECT COALESCE(s.symbol_path, f.path), json_extract(e.detail_json, '$.method') || ' ' || json_extract(e.detail_json, '$.url'),
		json_extract(e.detail_json, '$.pattern'), COALESCE(json_extract(e.detail_json, '$.apiPrefix'), 0)
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols s ON s.id = e.from_symbol WHERE e.kind = 'http'`)
	contains(t, "http edges", http,
		"src/components/hooks/queries/useWebsitesQuery.ts#useWebsitesQuery | GET /websites | /api/websites | 1",
		"src/app/(main)/websites/WebsitesPage.tsx#WebsitesPage | DELETE /websites/:param | /api/websites/:websiteId | 1")
	if len(http) != 2 {
		t.Errorf("http edges: %q", http)
	}

	ctx := context.Background()
	if _, err := graph.Run(ctx, db, "ws", time.Now()); err != nil {
		t.Fatal(err)
	}
	roleOf := func(dir string) []string {
		return query(t, db, `SELECT json_extract(detail_json, '$.role') FROM components WHERE EXISTS
			(SELECT 1 FROM json_each(paths_json) WHERE value = ?)`, dir)
	}
	if api, app := roleOf("src/app/api"), roleOf("src/app"); len(api) != 1 || api[0] != "be" || len(app) != 1 || app[0] != "fe" {
		t.Errorf("roles: src/app/api %q (want be), src/app %q (want fe)", api, app)
	}
	js, err := flow.Journeys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range js {
		if j.File == "src/app/(main)/websites/WebsitesPage.tsx" && j.Function == "WebsitesPage" {
			found = true
		}
	}
	if !found {
		t.Errorf("journeys: no WebsitesPage in %+v", js)
	}
}
