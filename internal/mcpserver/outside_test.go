package mcpserver

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
)

// twoRepos adds an API repository and a web repository tied by one route and
// one table, with real text, the way extract writes them.
func twoRepos(t *testing.T) fixture {
	f := newFixture(t)
	f.write(t, func(db *sql.DB) {
		files := []struct{ snap, path, text string }{
			{"SA", "src/orders/service.ts", "export class OrderService {\n  list(day) {\n    return db.selectFrom('order_lines').execute();\n  }\n  drop(id) {\n    return id;\n  }\n}\n"},
			{"SA", "src/orders/routes.ts", "import { OrderService } from './service';\nconst orders = async (app) => {\n  const svc = new OrderService();\n  app.get(\n    '',\n    { schema: orderSchemas.list },\n    async (req) => svc.list(req.query.day),\n  );\n  app.delete('/:id', async (req) => svc.drop(req.params.id));\n};\nexport default orders;\n"},
			{"SA", "src/orders/schemas.ts", "export const orderSchemas = {\n  list: { total: 'number' },\n};\n"},
			{"SB", "src/api/orders.ts", "export const getOrders = (day) => api.get('/orders?day=' + day);\nexport const dropOrder = (id) => api.delete(`/orders/${id}`);\n"},
			{"SB", "src/pages/Orders.tsx", "import { getOrders } from '../api/orders';\nexport function Orders() {\n  const rows = useQuery({ queryFn: getOrders });\n  return rows.total;\n}\n"},
			{"SB", "src/jobs/report.ts", "export function report() {\n  return db.selectFrom('order_lines').execute();\n}\n"},
			{"SB", ".env.keep.ts", "export const secret = 1;\n"},
		}
		mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('RA', ?, 'git', 'orders-api', '{}'), ('RB', ?, 'git', 'orders-web', '{}')`, wsID, wsID)
		for _, s := range [][2]string{{"SA", "RA"}, {"SB", "RB"}} {
			mustExec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'abcdef1234567890', '2026-12-01T00:00:00Z', 't', 'done')`, s[0], s[1])
			mustExec(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-12-01T00:00:00Z', '{}')`, s[0], extract.Version)
		}
		for i, x := range files {
			var excluded any
			if strings.HasPrefix(x.path, ".env") {
				excluded = "secret_file"
			}
			mustExec(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, x.path, x.text)
			mustExec(t, db, `INSERT INTO files (id, snapshot_id, path, lang, content_hash, excluded_reason) VALUES (?, ?, ?, 'ts', ?, ?)`, 9001+i, x.snap, x.path, x.path, excluded)
			mustExec(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, 9001+i, x.path, x.text)
		}
		for _, s := range []struct {
			id, file       int
			kind, name, in string
			start, end     int
		}{
			{9101, 9001, "class", "OrderService", "src/orders/service.ts#OrderService", 1, 8},
			{9102, 9001, "method", "list", "src/orders/service.ts#OrderService.list", 2, 4},
			{9103, 9001, "method", "drop", "src/orders/service.ts#OrderService.drop", 5, 7},
			{9104, 9002, "function", "orders", "src/orders/routes.ts#orders", 2, 10},
			{9105, 9003, "const", "orderSchemas", "src/orders/schemas.ts#orderSchemas", 1, 3},
			{9106, 9004, "function", "getOrders", "src/api/orders.ts#getOrders", 1, 1},
			{9107, 9004, "function", "dropOrder", "src/api/orders.ts#dropOrder", 2, 2},
			{9108, 9005, "component", "Orders", "src/pages/Orders.tsx#Orders", 2, 5},
			{9109, 9006, "function", "report", "src/jobs/report.ts#report", 1, 3},
		} {
			mustExec(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'h')`, s.id, s.file, s.kind, s.name, s.in, s.start, s.end)
		}
		mustExec(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol) VALUES (9201, 9002, 'GET', '/orders', 9104), (9202, 9002, 'DELETE', '/orders/:id', 9104)`)
		edge := func(fromSym, from, toSym, to any, kind string, line any, detail string) {
			mustExec(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', ?, ?)`, fromSym, from, toSym, to, kind, line, detail)
		}
		edge(9104, 9002, 9102, 9001, "call_resolved", 7, `{}`)
		edge(9104, 9002, 9103, 9001, "call_resolved", 9, `{}`)
		edge(nil, 9002, nil, 9003, "import", nil, `{"names":["orderSchemas"]}`)
		edge(9106, 9004, 9104, 9002, "http", 1, `{"method":"GET","pattern":"/orders","url":"/orders","route":9201}`)
		edge(9107, 9004, 9104, 9002, "http", 2, `{"method":"DELETE","pattern":"/orders/:id","url":"/orders/:param","route":9202}`)
		edge(nil, 9005, nil, 9004, "import", nil, `{"names":["getOrders"]}`)
		edge(9102, 9001, nil, nil, "db", nil, `{"op":"select","table":"order_lines"}`)
		edge(9109, 9006, nil, nil, "db", nil, `{"op":"select","table":"order_lines"}`)
	})
	return f
}

func links(t *testing.T, f fixture, args map[string]any) string {
	t.Helper()
	_, body := call(t, connect(t, Options{DataDir: f.dir}), "other_repos", args)
	return items(t, body, "links")
}

// A changed service method leads to the request the other repository sends to
// its route and to the page that reads the answer — and not to the route next
// to it in the same function.
func TestOtherReposFromServerChange(t *testing.T) {
	got := links(t, twoRepos(t), map[string]any{"repo": "/home/me/orders-api", "files": []string{"src/orders/service.ts:3"}})
	for _, want := range []string{`"what":"GET /orders"`, "orders-web:src/api/orders.ts:1", "orders-api:src/orders/routes.ts:4", "orders-web:src/pages/Orders.tsx:3", "same_table", "orders-web:src/jobs/report.ts:2"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if strings.Contains(got, "DELETE") {
		t.Errorf("the change does not touch DELETE: %s", got)
	}
}

// A schema is never called: it reaches the route that names it.
func TestOtherReposFromSchemaChange(t *testing.T) {
	got := links(t, twoRepos(t), map[string]any{"repo": "orders-api", "files": []string{"src/orders/schemas.ts:2"}})
	if !strings.Contains(got, `"what":"GET /orders"`) || strings.Contains(got, "DELETE") {
		t.Errorf("want GET /orders only: %s", got)
	}
}

// A changed request leads to the route that answers it, with its code.
func TestOtherReposFromClientChange(t *testing.T) {
	got := links(t, twoRepos(t), map[string]any{"repo": "orders-web", "files": []string{"src/api/orders.ts:2"}})
	if !strings.Contains(got, "orders-api:src/orders/routes.ts:9") || !strings.Contains(got, "svc.drop(req.params.id)") || strings.Contains(got, "routes.ts:4") {
		t.Errorf("want the DELETE route and its code only: %s", got)
	}
}

func TestSearchAndReadCode(t *testing.T) {
	f := twoRepos(t)
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "search_code", map[string]any{"text": "rows.total"})
	if got := items(t, body, "files"); !strings.Contains(got, "orders-web:src/pages/Orders.tsx") || !strings.Contains(got, `"line":4`) {
		t.Errorf("search: %s", got)
	}
	summary, _, _ := strings.Cut(callText(t, cs, "read_code", map[string]any{"file": "orders-web:src/pages/Orders.tsx:2-4"}), "\n")
	if !strings.Contains(summary, "2-4 of 6 lines (commit abcdef1234)") {
		t.Errorf("read: %s", summary)
	}
	if msg := callErr(t, cs, "read_code", map[string]any{"file": "orders-web:.env.keep.ts"}); !strings.Contains(msg, "excluded") {
		t.Errorf("an excluded file was read: %s", msg)
	}
}

func TestFindCodeExactNameFirst(t *testing.T) {
	_, body := call(t, connect(t, Options{DataDir: twoRepos(t).dir}), "find_code", map[string]any{"query": "getOrders", "kinds": []string{"symbol"}, "limit": 1})
	if got := items(t, body, "symbols"); !strings.Contains(got, `"getOrders"`) {
		t.Errorf("the asked name is not first: %s", got)
	}
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(bg, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("%s: %v %v", name, err, res)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

// Paths on the workspace's do-not-send list keep their name in a tie but no
// tool hands their code to the agent.
func TestCodeToolsHoldBackDeniedPaths(t *testing.T) {
	f := twoRepos(t)
	f.write(t, func(db *sql.DB) {
		st := egress.Defaults()
		st.Deny.Paths = []string{"src/jobs/", "orders-web/src/pages"}
		if err := egress.Save(context.Background(), db, st); err != nil {
			t.Fatal(err)
		}
	})
	s := connect(t, Options{DataDir: f.dir})
	for _, file := range []string{"orders-web:src/jobs/report.ts", "src/pages/Orders.tsx"} {
		res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "read_code", Arguments: map[string]any{"file": file}})
		if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "do-not-send") {
			t.Errorf("read_code %s = %+v, %v", file, res, err)
		}
	}
	_, body := call(t, s, "search_code", map[string]any{"text": "order_lines"})
	if got := items(t, body, "files"); strings.Contains(got, "src/jobs") || !strings.Contains(got, "src/orders/service.ts") {
		t.Errorf("search_code files = %s", got)
	}
	got := links(t, f, map[string]any{"files": []string{"src/orders/service.ts:2-4"}, "repo": "orders-api"})
	if !strings.Contains(got, "src/jobs/report.ts") || strings.Contains(got, "report() {") || strings.Contains(got, "rows.total") {
		t.Errorf("other_repos links = %s", got)
	}
}
