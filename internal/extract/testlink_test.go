package extract_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	. "github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// A server repository whose routes plugin is mounted under a prefix the
// extractor does not read, and whose tests call it with app.inject.
var serverTestFiles = map[string]string{
	"package.json": `{"name": "desk", "dependencies": {"fastify": "^4"}}`,
	"src/desk/routes/v2/receipts.ts": "import { FastifyInstance } from 'fastify'\n" +
		"export async function receiptsV2(fastify: FastifyInstance) {\n" +
		"  fastify.post('/v2/receipts', async () => ({}))\n}\n",
	"src/app.ts": "import Fastify from 'fastify'\nimport { receiptsV2 } from './desk/routes/v2/receipts'\n" +
		"const app = Fastify()\napp.register(receiptsV2, { prefix: deskPrefix() })\nexport default app\n",
	"test/integration/receipts/create-receipts.spec.ts": "import app from '../../../src/app'\n" +
		"it('creates', async () => {\n  const res = await app.inject({\n    method: 'POST',\n    url: '/desk/v2/receipts',\n  })\n" +
		"  await app.inject({ method: 'GET', url: '/nowhere/at/all' })\n})\n",
}

// The extraction keeps a test's requests as test HTTP calls linked to the
// routes they reach (test_http_links) — not as http edges (the app's call
// graph, feature chains and route caller counts) and not as unmatched calls.
func TestExtractTestHTTPCalls(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "desk")
	newRepo(t, dir, serverTestFiles)
	gitRun(t, dir, "commit", "-q", "-m", "init")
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
	src, _, err := git.Register(ctx, db, "ws", dir)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(ctx, db, snap.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if res.TestHTTPCalls != 2 || res.HTTPCalls != 0 {
		t.Errorf("result: test http calls %d, http calls %d", res.TestHTTPCalls, res.HTTPCalls)
	}
	contains(t, "test http calls", query(t, db, `SELECT f.path, h.method, h.url_pattern, h.test FROM http_calls h JOIN files f ON f.id = h.file_id`),
		"test/integration/receipts/create-receipts.spec.ts | POST | /desk/v2/receipts | 1")
	links := query(t, db, `SELECT h.url_pattern, r.path_pattern, json_extract(l.detail_json, '$.prefix') FROM test_http_links l
		JOIN http_calls h ON h.id = l.call_id JOIN routes r ON r.id = l.route_id`)
	if len(links) != 1 || links[0] != "/desk/v2/receipts | /v2/receipts | /desk" {
		t.Errorf("links = %q", links)
	}
	if got := query(t, db, `SELECT COUNT(*) FROM edges WHERE kind = 'http'`); got[0] != "0" {
		t.Errorf("http edges from a test: %v", got)
	}
	if got := query(t, db, `SELECT COUNT(*) FROM unseen WHERE kind = ?`, UnseenHTTPUnmatched); got[0] != "0" {
		t.Errorf("a test's unmatched request is not an unseen app call: %v", got)
	}
	calls, err := HTTPCalls(ctx, db, false)
	if err != nil || len(calls) != 0 {
		t.Errorf("app call list holds test calls: %+v %v", calls, err)
	}
}
