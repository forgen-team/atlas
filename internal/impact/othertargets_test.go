package impact

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
)

// Extra sources of the outside-target and service-caller tests: a back end
// of its own (it serves a route) and a worker repository that serves none.
const (
	srcOps    = "SRC_OPS"
	srcWorker = "SRC_WK"

	fileOpsJob    = 51 // OPS src/jobs/settle.ts — settleJob calls payRoute over HTTP
	fileOpsErrors = 52 // OPS src/lib/partner-errors.ts — mapError, used by two files
	fileOpsOther  = 53 // OPS src/jobs/refund.ts — the second user of partner-errors.ts
	fileOpsParse  = 54 // OPS src/jobs/settle-parse.ts — parseSettle, used by settle.ts only
	fileOpsRoutes = 55 // OPS src/routes.ts — a route of its own (a back end)
	fileWkSender  = 61 // WK src/notify/sender.ts — sendNotice holds the repo's target key
	fileWkSpec    = 62 // WK src/notify/sender.spec.ts — tests sendNotice
	fileWkHTTP    = 63 // WK src/notify/partner.ts — postPartner calls the address repo.ts calls
	fileBeTwin    = 64 // BE src/pay/twin.ts — the same key in the seed's own repository
	fileBeClient  = 65 // BE src/pay/client.ts — calls payRoute over HTTP from its own repository

	symOpsJob    = 501
	symOpsErrors = 502
	symOpsOther  = 503
	symOpsParse  = 504
	symOpsRoute  = 505
	symWkSender  = 601
	symWkSpec    = 602
	symWkHTTP    = 603
	symBeTwin    = 641
	symBeClient  = 651
)

func addSource(t *testing.T, db *sql.DB, id, name string) {
	t.Helper()
	cfg, _ := json.Marshal(map[string]string{"path": "/nowhere/" + name})
	run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, ?)`, id, wsID, name, string(cfg))
	run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status, submodules_json)
		VALUES (?, ?, 'abc', '2026-01-02T00:00:00Z', '1', 'done', '[]')`, "SNAP_"+id, id)
	run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, "SNAP_"+id, extract.Version)
}

func addSymFile(t *testing.T, db *sql.DB, src string, id int64, path string, sym int64, name string) {
	t.Helper()
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 20, ?)`, id, "SNAP_"+src, path, fmt.Sprint("h", id))
	run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, 'x')`, fmt.Sprint("h", id))
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, 'function', ?, ?, 1, 20, 1, 'x')`,
		sym, id, name, path+"#"+name)
}

func symEdge(t *testing.T, db *sql.DB, fromFile, fromSym, toFile, toSym any, kind, certainty string, line int) {
	t.Helper()
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, ?, ?, '{}')`,
		fromSym, fromFile, toSym, toFile, kind, certainty, line)
}

// The seed calls repo.ts, which invokes an outside function by its
// deployment name and calls an address a route of the workspace serves.
// Another repository invoking the same name is another path (다른 경로) at
// depth 0, from the seed; its test (calling it, or sending its route a
// request) is not listed, nor taken for another path when it holds the key
// too. The seed's own repository
// holding the key is no other path, nor is the address a route answered.
func TestOtherPathsBySameTarget(t *testing.T) {
	db := fixture(t, "")
	addSource(t, db, srcWorker, "shop-worker")
	addSymFile(t, db, srcWorker, fileWkSender, "src/notify/sender.ts", symWkSender, "sendNotice")
	addSymFile(t, db, srcWorker, fileWkSpec, "src/notify/sender.spec.ts", symWkSpec, "suite")
	addSymFile(t, db, srcWorker, fileWkHTTP, "src/notify/partner.ts", symWkHTTP, "postPartner")
	addSymFile(t, db, srcBE, fileBeTwin, "src/pay/twin.ts", symBeTwin, "twinSend")
	symEdge(t, db, fileWkSpec, symWkSpec, fileWkSender, symWkSender, "call_resolved", "static", 3)
	symEdge(t, db, fileRepo, symWrite, fileRoutes, symRoute, "http", "string_match", 7)
	const key, addr = "name:acme-notices-*-post", "addr:partner"
	for _, r := range []struct {
		file, sym int64
		line      int
		key, via  string
	}{
		{fileRepo, symWrite, 5, key, "invoke"},
		{fileRepo, symWrite, 7, addr, "http"}, // answered by a route: no outside target
		{fileWkSender, symWkSender, 4, key, "invoke"},
		{fileWkHTTP, symWkHTTP, 4, addr, "http"},
		{fileBeTwin, symBeTwin, 4, key, "invoke"},
		{fileWkSpec, symWkSpec, 5, key, "invoke"},
	} {
		run(t, db, `INSERT INTO external_targets (file_id, symbol, line, key, via) VALUES (?, ?, ?, ?, ?)`, r.file, r.sym, r.line, r.key, r.via)
	}
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (9, ?, 'POST', '/notices', ?, 'fastify')`, fileWkSender, symWkSender)
	run(t, db, `INSERT INTO http_calls (id, file_id, method, url_pattern, line, test) VALUES (9, ?, 'POST', '/notices', 8, 1)`, fileWkSpec)
	run(t, db, `INSERT INTO test_http_links (call_id, route_id, detail_json) VALUES (9, 9, '{"method":"POST","url":"/notices","pattern":"/notices"}')`)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	n, ok := nodes[sid(symWkSender)]
	if !ok {
		t.Fatalf("other path missing: %v", g.Nodes)
	}
	if n.Via == nil || n.Via.Kind != ViaSameTarget || n.Via.Detail != key || n.Via.From != sid(symCalc) || !n.Via.Cross || n.Depth != 0 {
		t.Errorf("other path via %+v depth %d", n.Via, n.Depth)
	}
	for _, id := range []string{sid(symWkHTTP), sid(symBeTwin), sid(symWkSpec)} {
		if _, ok := nodes[id]; ok {
			t.Errorf("%s is no other path", id)
		}
	}
	for _, f := range g.Tests.Files {
		if f.Path == "src/notify/sender.spec.ts" {
			t.Errorf("the other path's test is listed: %+v", f)
		}
	}
}

// A route at the walk's last depth has its back-end callers in other
// repositories added one hop past it (a front end's client is not, nor a
// caller in the route's own repository), each
// with the shared helpers (two user files or more) its calling function uses.
func TestServiceCallersPastDepth(t *testing.T) {
	db := fixture(t, "")
	addSource(t, db, srcOps, "shop-ops")
	addSymFile(t, db, srcOps, fileOpsJob, "src/jobs/settle.ts", symOpsJob, "settleJob")
	addSymFile(t, db, srcOps, fileOpsErrors, "src/lib/partner-errors.ts", symOpsErrors, "mapError")
	addSymFile(t, db, srcOps, fileOpsOther, "src/jobs/refund.ts", symOpsOther, "refundJob")
	addSymFile(t, db, srcOps, fileOpsParse, "src/jobs/settle-parse.ts", symOpsParse, "parseSettle")
	addSymFile(t, db, srcOps, fileOpsRoutes, "src/routes.ts", symOpsRoute, "opsRoute")
	run(t, db, `INSERT INTO routes (file_id, method, path_pattern, handler_symbol, framework) VALUES (?, 'GET', '/v1/settlements', ?, 'fastify')`, fileOpsRoutes, symOpsRoute)
	run(t, db, `INSERT INTO routes (file_id, method, path_pattern, handler_symbol, framework) VALUES (?, 'POST', '/v1/payments/:id', ?, 'fastify')`, fileRoutes, symRoute)
	symEdge(t, db, fileOpsJob, symOpsJob, fileRoutes, symRoute, "http", "string_match", 9)
	addSymFile(t, db, srcBE, fileBeClient, "src/pay/client.ts", symBeClient, "callPay")
	symEdge(t, db, fileBeClient, symBeClient, fileRoutes, symRoute, "http", "string_match", 4)
	symEdge(t, db, fileOpsJob, symOpsJob, fileOpsErrors, symOpsErrors, "call_resolved", "static", 10)
	symEdge(t, db, fileOpsJob, symOpsJob, fileOpsParse, symOpsParse, "call_resolved", "static", 11)
	symEdge(t, db, fileOpsJob, nil, fileOpsErrors, nil, "import", "static", 1)
	symEdge(t, db, fileOpsOther, nil, fileOpsErrors, nil, "import", "static", 1)
	symEdge(t, db, fileOpsJob, nil, fileOpsParse, nil, "import", "static", 1)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	job, ok := nodes[sid(symOpsJob)]
	if !ok || job.Via == nil || job.Via.Kind != "http" || job.Via.From != sid(symRoute) || job.Depth != 2 {
		t.Fatalf("service caller: %+v (present %v)", job, ok)
	}
	if h, ok := nodes[sid(symOpsErrors)]; !ok || h.Via == nil || h.Via.Kind != ViaHelper || h.Via.From != sid(symOpsJob) {
		t.Errorf("shared helper: %+v (present %v)", h, ok)
	}
	if _, ok := nodes[sid(symOpsParse)]; ok {
		t.Error("a helper of one user file is not added")
	}
	if _, ok := nodes[sid(symFetch)]; ok {
		t.Error("a front end's client is not a service caller")
	}
	if _, ok := nodes[sid(symBeClient)]; ok {
		t.Error("a caller in the route's own repository is not a service caller")
	}
}
