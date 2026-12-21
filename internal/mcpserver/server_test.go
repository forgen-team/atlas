package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/migrations"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const wsID, wsName = "01TESTWS", "demo"

var bg = context.Background()

// fixture is a data folder with one workspace: the flowtest payment app
// (two repositories, area 결제, policy cards, a journey) and the asktest
// auth repository with its code index.
type fixture struct {
	dir    string
	wsPath string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(bg, migrations.Files); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB().Exec(`INSERT INTO workspaces (id, name, db_file, created_at) VALUES (?, ?, ?, '2026-11-30T00:00:00Z')`, wsID, wsName, wsID+".db"); err != nil {
		t.Fatal(err)
	}
	f := fixture{dir: dir, wsPath: filepath.Join(dir, "workspaces", wsID+".db")}
	f.write(t, func(db *sql.DB) {
		flowtest.Seed(t, db, wsID)
		snap := asktest.Seed(t, db, wsID)
		// As the app's extract and card writes would: a current code index and the card search index.
		mustExec(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-11-30T00:00:00Z', '{}')`, snap, extract.Version)
		mustExec(t, db, `INSERT INTO cards_fts (rowid, title, body) SELECT rowid, title, title FROM cards`)
		// A job the atlas app is running right now: the server must leave it alone.
		mustExec(t, db, `INSERT INTO jobs (id, workspace_id, kind, input_json, state, attempts, created_at, started_at)
			VALUES ('J1', ?, 'extract', '{}', 'running', 1, '2026-11-30T00:00:00Z', '2026-11-30T00:00:01Z')`, wsID)
	})
	return f
}

// write opens the workspace database writable (migrated), as the app would.
func (f fixture) write(t *testing.T, fn func(db *sql.DB)) {
	t.Helper()
	st, err := store.Open(f.wsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(bg, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	fn(st.DB())
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (f fixture) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	db, err := openReadOnly(f.wsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// connect starts the server and an in-memory client session.
func connect(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	srv := New(opts)
	t.Cleanup(func() { _ = srv.Close() })
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.MCP().Connect(bg, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(bg, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call runs a tool and returns the summary line and the JSON body.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, map[string]any) {
	t.Helper()
	res, err := cs.CallTool(bg, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s %v: tool error: %s", name, args, text)
	}
	summary, body, ok := strings.Cut(text, "\n")
	if !ok {
		t.Fatalf("%s: no JSON line: %q", name, text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%s: body is not JSON: %v\n%s", name, err, body)
	}
	return summary, out
}

func callErr(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(bg, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s %v: want a tool error, got %v", name, args, res.Content)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

// items returns body[key].items as JSON text (for substring checks).
func items(t *testing.T, body map[string]any, key string) string {
	t.Helper()
	l, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("%s: not a list: %v", key, body[key])
	}
	b, _ := json.Marshal(l["items"])
	return string(b)
}

func TestToolsAreListedReadOnly(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	res, err := cs.ListTools(bg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s: not marked read-only", tool.Name)
		}
	}
	if got := strings.Join(names, ","); got != "ask,business_rules,find_code,impact,journeys,other_repos,read_code,search_code" {
		t.Errorf("tools = %s", got)
	}
}

func TestFindCodeByBusinessWord(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	sum, body := call(t, cs, "find_code", map[string]any{"query": "결제"})
	// 결제 is the area name and maps to payment in code.
	for key, want := range map[string]string{
		"areas": `"name":"결제"`, "files": "orbit-api:src/payment/service.ts", "symbols": "PaymentService",
		"apis": "POST /v1/payments", "tables": `"name":"payments"`,
	} {
		if got := items(t, body, key); !strings.Contains(got, want) {
			t.Errorf("%s: want %s in %s", key, want, got)
		}
	}
	if !strings.Contains(sum, "areas 1") || !strings.Contains(sum, "payment") {
		t.Errorf("summary = %q", sum)
	}
	_, body = call(t, cs, "find_code", map[string]any{"query": "PaymentService", "kinds": []string{"symbol"}})
	if body["files"] != nil || body["symbols"] == nil {
		t.Errorf("kinds=[symbol] should list symbols only: %v", body)
	}
	// The same expansion as the question pack: another spelling of the name.
	_, body = call(t, cs, "find_code", map[string]any{"query": "payment_service", "kinds": []string{"symbol"}})
	if got := items(t, body, "symbols"); !strings.Contains(got, "PaymentService") {
		t.Errorf("payment_service → PaymentService: %s", got)
	}
	if msg := callErr(t, cs, "find_code", map[string]any{"query": "x", "kinds": []string{"bogus"}}); !strings.Contains(msg, "kinds") {
		t.Errorf("bad kind: %s", msg)
	}
}

func TestImpactFromFiles(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	// A path suffix and a symbol target, both resolved in the latest snapshot.
	sum, body := call(t, cs, "impact", map[string]any{"files": []string{"payment/service.ts", "src/schema.ts#visits", "nope/missing.ts"}})
	for key, want := range map[string]string{
		"files": "orbit-api:src/payment/routes.ts", "apis": "POST /v1/payments", "tables": `"name":"payments"`,
		"areas": `"name":"결제"`, "policies": flowtest.CardCap,
	} {
		if got := items(t, body, key); !strings.Contains(got, want) {
			t.Errorf("%s: want %s in %s", key, want, got)
		}
	}
	if body["seedFrom"] != "files" || !strings.Contains(sum, "Start points 2") {
		t.Errorf("seeds: %v / %s", body["seeds"], sum)
	}
	notes, _ := json.Marshal(body["notes"])
	if !strings.Contains(string(notes), "nope/missing.ts") {
		t.Errorf("a missing file should be noted: %s", notes)
	}
	for _, key := range []string{"people", "tests", "unseen", "changedTogether"} {
		if _, ok := body[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	if msg := callErr(t, cs, "impact", map[string]any{}); !strings.Contains(msg, "files") {
		t.Errorf("empty input: %s", msg)
	}
}

func TestImpactFromTask(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "impact", map[string]any{"task": "인증 토큰 만료 시간을 바꾼다"})
	if body["seedFrom"] != "task" || !strings.Contains(strings.Join(toStrings(body["seeds"]), ","), "auth:src/auth/token.ts") {
		t.Errorf("seeds from the sentence: %v", body["seeds"])
	}
	if msg := callErr(t, cs, "impact", map[string]any{"task": "zzqq 없는말"}); !strings.Contains(msg, "find_code") {
		t.Errorf("no match: %s", msg)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestBusinessRules(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	sum, body := call(t, cs, "business_rules", map[string]any{})
	got := items(t, body, "cards")
	if !strings.Contains(got, flowtest.CardCap) || !strings.Contains(got, flowtest.CardComp) || strings.Contains(got, flowtest.CardRejected) {
		t.Errorf("default: confirmed and unreviewed, not rejected: %s", got)
	}
	if !strings.Contains(got, `"gradeLabel":"confirmed by code"`) || !strings.Contains(sum, "2 policy cards") {
		t.Errorf("grades: %s / %s", got, sum)
	}
	_, body = call(t, cs, "business_rules", map[string]any{"query": "할인"})
	if got := items(t, body, "cards"); !strings.Contains(got, flowtest.CardCap) || strings.Contains(got, flowtest.CardComp) {
		t.Errorf("query: %s", got)
	}
	_, body = call(t, cs, "business_rules", map[string]any{"status": "rejected"})
	if got := items(t, body, "cards"); !strings.Contains(got, flowtest.CardRejected) {
		t.Errorf("status=rejected: %s", got)
	}
	_, body = call(t, cs, "business_rules", map[string]any{"id": flowtest.CardCap})
	if got := items(t, body, "cards"); !strings.Contains(got, "초과분은 0원이에요") {
		t.Errorf("detail: %s", got)
	}
	if msg := callErr(t, cs, "business_rules", map[string]any{"id": "NOPE"}); !strings.Contains(msg, "NOPE") {
		t.Errorf("unknown id: %s", msg)
	}
}

const tokenQ = "인증 토큰은 어디서 만들어지나"

func TestAskFollowsEgressSettings(t *testing.T) {
	f := newFixture(t)
	fake := asktest.NewFake(t, func(user string) string {
		b, _ := json.Marshal(map[string]any{"answer": []any{map[string]any{"text": "`createAuthToken` 은 `ttl` 을 30 으로 둔다.",
			"evidenceIds": []string{asktest.Ref(user, "token.ts")}}}, "unknowns": []any{}, "unseen": []string{}})
		return string(b)
	})
	var base llm.Config
	ask := func() (string, map[string]any) {
		cs := connect(t, Options{DataDir: f.dir, LLMBase: &base})
		return call(t, cs, "ask", map[string]any{"question": tokenQ})
	}

	// Default settings: AI is off → the evidence pack only, nothing sent.
	sum, body := ask()
	if body["mode"] != "pack_only" || !strings.Contains(sum, "is off") || !strings.Contains(items(t, body, "evidence"), "token.ts") {
		t.Errorf("AI off: %s %v", sum, body)
	}
	// Provider set but nobody consented → still no call.
	f.write(t, func(db *sql.DB) { base = fake.Use(t, db, false) })
	if sum, body = ask(); body["mode"] != "pack_only" || !strings.Contains(sum, "consent") {
		t.Errorf("no consent: %s", sum)
	}
	if fake.Hits.Load() != 0 {
		t.Fatalf("sent without consent: %d", fake.Hits.Load())
	}
	// Consent given → a verified AI answer citing the pack; the egress record is kept, the thread is not.
	f.write(t, func(db *sql.DB) { base = fake.Use(t, db, true) })
	sum, body = ask()
	claims, _ := json.Marshal(body["claims"])
	if body["mode"] != "llm" || !strings.Contains(string(claims), "createAuthToken") || !strings.Contains(sum, "AI answer") {
		t.Errorf("AI on: %s %s", sum, claims)
	}
	if fake.Hits.Load() != 1 || f.count(t, `SELECT COUNT(*) FROM egress_log`) != 1 || f.count(t, `SELECT COUNT(*) FROM ask_turns`) != 0 {
		t.Errorf("hits %d, egress_log %d, ask_turns %d", fake.Hits.Load(), f.count(t, `SELECT COUNT(*) FROM egress_log`), f.count(t, `SELECT COUNT(*) FROM ask_turns`))
	}
	// ai=false never sends, even when allowed.
	cs := connect(t, Options{DataDir: f.dir, LLMBase: &base})
	if _, body = call(t, cs, "ask", map[string]any{"question": tokenQ, "ai": false}); body["mode"] != "pack_only" || fake.Hits.Load() != 1 {
		t.Errorf("ai=false: %v, hits %d", body["mode"], fake.Hits.Load())
	}
}

func TestJourneys(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "journeys", map[string]any{"query": "onPay"})
	got := items(t, body, "journeys")
	if !strings.Contains(got, "PaymentPage.vue") || !strings.Contains(got, `"area":"결제"`) {
		t.Fatalf("search: %s", got)
	}
	var list []map[string]any
	_ = json.Unmarshal([]byte(got), &list)
	sum, body := call(t, cs, "journeys", map[string]any{"id": list[0]["id"]})
	if trace := items(t, body, "trace"); !strings.Contains(trace, "/v1/payments") || !strings.Contains(sum, "code-flow") {
		t.Errorf("detail: %s / %s", sum, trace)
	}
	if _, body = call(t, cs, "journeys", map[string]any{"area": "없는영역"}); !strings.Contains(items(t, body, "journeys"), "[]") {
		t.Errorf("area filter: %v", body)
	}
}

// The server reads only: the app's running job stays running, the workspace
// database is unchanged, and the connection itself refuses writes.
func TestReadOnly(t *testing.T) {
	f := newFixture(t)
	before := fileSum(t, f.wsPath)
	cs := connect(t, Options{DataDir: f.dir})
	call(t, cs, "find_code", map[string]any{"query": "payment"})
	call(t, cs, "impact", map[string]any{"files": []string{"src/payment/service.ts"}})
	call(t, cs, "impact", map[string]any{"task": "인증 토큰 만료"})
	call(t, cs, "business_rules", map[string]any{"query": "결제"})
	call(t, cs, "ask", map[string]any{"question": tokenQ})
	call(t, cs, "journeys", map[string]any{"query": "결제"})
	if n := f.count(t, `SELECT COUNT(*) FROM jobs WHERE id = 'J1' AND state = 'running'`); n != 1 {
		t.Error("the app's running job was touched")
	}
	if after := fileSum(t, f.wsPath); after != before {
		t.Error("the workspace database changed")
	}
	db, err := openReadOnly(f.wsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM cards`); err == nil {
		t.Error("a query_only connection accepted a write")
	}
}

// fileSum is the database file and its -wal (nothing may be written to either).
func fileSum(t *testing.T, path string) string {
	t.Helper()
	var b strings.Builder
	for _, p := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		b.WriteString(string(data))
	}
	return b.String()
}

func TestWorkspaceChoice(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	if msg := callErr(t, cs, "find_code", map[string]any{"query": "x", "workspace": "other"}); !strings.Contains(msg, wsName) {
		t.Errorf("unknown workspace should list the names: %s", msg)
	}
	call(t, cs, "find_code", map[string]any{"query": "x", "workspace": wsID})

	// A second workspace: a call must name one, or the server default picks it.
	app, err := store.Open(filepath.Join(f.dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, app.DB(), `INSERT INTO workspaces (id, name, db_file, created_at) VALUES ('W2', 'second', 'W2.db', '2026-11-30T01:00:00Z')`)
	_ = app.Close()
	cs = connect(t, Options{DataDir: f.dir})
	if msg := callErr(t, cs, "find_code", map[string]any{"query": "x"}); !strings.Contains(msg, "several workspaces") {
		t.Errorf("ambiguous: %s", msg)
	}
	cs = connect(t, Options{DataDir: f.dir, Workspace: wsName})
	call(t, cs, "find_code", map[string]any{"query": "x"})

	if msg := callErr(t, connect(t, Options{DataDir: t.TempDir()}), "find_code", map[string]any{"query": "x"}); !strings.Contains(msg, "atlas.db") {
		t.Errorf("no data folder: %s", msg)
	}
}

func TestOlderSchemaIsRefused(t *testing.T) {
	f := newFixture(t)
	db, err := openWritable(f.wsPath)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `DELETE FROM schema_migrations WHERE version = (SELECT MAX(version) FROM schema_migrations)`)
	_ = db.Close()
	msg := callErr(t, connect(t, Options{DataDir: f.dir}), "business_rules", map[string]any{})
	if !strings.Contains(msg, "older than this atlas") {
		t.Errorf("older schema: %s", msg)
	}
}

func TestFitHalvesLongLists(t *testing.T) {
	big := make([]string, 400)
	for i := range big {
		big[i] = strings.Repeat("x", 1000)
	}
	var used []int
	res, err := fit(maxLimit, func(n int) (rendered, error) {
		used = append(used, n)
		return rendered{summary: "s", body: topN(big, n)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes+10 || len(used) < 2 || !strings.Contains(text, `"total":400`) {
		t.Errorf("size %d after limits %v", len(text), used)
	}
}
