package embed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	atlasstore "github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

// words are the dimensions of the fake model: a text's vector counts them.
var words = []string{"discount", "payment", "route", "page", "shared"}

// fakeOllama answers /api/tags with the default model and /api/embed with
// word-count vectors; embedded counts the texts.
func fakeOllama(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var embedded atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":%q},{"name":"bge-m3:latest"}]}`, DefaultModel)
		case "/api/embed":
			var in struct {
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			var out [][]float32
			for _, s := range in.Input {
				v := make([]float32, len(words)+1)
				v[len(words)] = 0.01
				for i, wd := range words {
					v[i] = float32(strings.Count(strings.ToLower(s), wd))
				}
				out = append(out, v)
			}
			embedded.Add(int32(len(in.Input)))
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &embedded
}

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := atlasstore.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

type sym struct {
	id         int64
	kind, path string
	start, end int
	span       string
}

// seed stores source src with one extracted snapshot snap holding a file
// per path with the given content and symbols.
func seed(t *testing.T, db *sql.DB, src, snap, taken string, files map[string]string, syms map[string][]sym) {
	t.Helper()
	exec(t, db, `INSERT OR IGNORE INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'WS', 'git', ?, '{}')`, src, strings.ToLower(src))
	exec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, ?, ?, '1', 'done')`, snap, src, snap, taken)
	exec(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, ?, '{}')`, snap, extract.Version, taken)
	for path, content := range files {
		hash := snap + ":" + path
		exec(t, db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, content)
		res, err := db.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'ts', ?, ?)`, snap, path, strings.Count(content, "\n"), hash)
		if err != nil {
			t.Fatal(err)
		}
		fileID, _ := res.LastInsertId()
		for _, s := range syms[path] {
			exec(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
				s.id, fileID, s.kind, s.path[strings.IndexByte(s.path, '#')+1:], s.path, s.start, s.end, s.span)
		}
	}
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var files1 = map[string]string{
	"src/pay/discount.ts":      "export function calcDiscount() {\n  return discount * discount\n}\n",
	"src/pay/route.ts":         "export function payRoute() {\n  route(payment)\n}\nexport interface RouteArgs {}\n",
	"src/pages/Pay.vue":        "<template>page page</template>\n",
	"src/pay/discount.spec.ts": "it('discount', () => discount)\n",
}

var syms1 = map[string][]sym{
	"src/pay/discount.ts":      {{1, "function", "src/pay/discount.ts#calcDiscount", 1, 3, "h1"}},
	"src/pay/route.ts":         {{2, "function", "src/pay/route.ts#payRoute", 1, 3, "h2"}, {3, "interface", "src/pay/route.ts#RouteArgs", 4, 4, "h3"}},
	"src/pages/Pay.vue":        {{4, "component", "src/pages/Pay.vue#Pay", 1, 1, "h4"}},
	"src/pay/discount.spec.ts": {{5, "function", "src/pay/discount.spec.ts#suite", 1, 1, "h5"}},
}

func TestIndexAndNearest(t *testing.T) {
	srv, embedded := fakeOllama(t)
	c := Config{URL: srv.URL, Model: DefaultModel}
	db := newDB(t)
	seed(t, db, "SRC", "SNAP1", "2026-01-01T00:00:00Z", files1, syms1)

	res, err := Index(ctx, db, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	// calcDiscount, payRoute, Pay: not the interface, not the test file.
	if res.Embedded != 3 || embedded.Load() != 3 {
		t.Fatalf("embedded %d (%d texts), want 3", res.Embedded, embedded.Load())
	}
	if n := count(t, db, `SELECT COUNT(*) FROM symbol_embeddings WHERE model = ?`, c.key()); n != 3 {
		t.Fatalf("rows %d, want 3", n)
	}
	// A second run has nothing to do.
	if res, err := Index(ctx, db, c, 0); err != nil || res.Embedded != 0 || res.Removed != 0 {
		t.Fatalf("second run = %+v, %v", res, err)
	}

	got, err := Nearest(ctx, db, c, "할인 discount 계산", 1)
	if err != nil || len(got) != 1 || got[0] != 1 {
		t.Fatalf("nearest(discount) = %v, %v; want [1]", got, err)
	}
	got, err = Nearest(ctx, db, c, "결제 화면 page", 2)
	if err != nil || len(got) != 2 || got[0] != 4 {
		t.Fatalf("nearest(page) = %v, %v; want 4 first", got, err)
	}

	// A new snapshot: calcDiscount changed (new span hash), payRoute moved
	// (same span hash keeps its row under the new symbol id), Pay is gone.
	files2 := map[string]string{
		"src/pay/discount.ts": "export function calcDiscount() {\n  return discount * payment\n}\n",
		"src/pay/route.ts":    files1["src/pay/route.ts"],
	}
	syms2 := map[string][]sym{
		"src/pay/discount.ts": {{11, "function", "src/pay/discount.ts#calcDiscount", 1, 3, "h1b"}},
		"src/pay/route.ts":    {{12, "function", "src/pay/route.ts#payRoute", 1, 3, "h2"}},
	}
	seed(t, db, "SRC", "SNAP2", "2026-01-02T00:00:00Z", files2, syms2)
	embedded.Store(0)
	res, err = Index(ctx, db, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Embedded != 1 || res.Removed != 2 || embedded.Load() != 1 {
		t.Fatalf("after new snapshot = %+v (%d texts), want 1 embedded, 2 removed", res, embedded.Load())
	}
	got, err = Nearest(ctx, db, c, "route", 1)
	if err != nil || len(got) != 1 || got[0] != 12 {
		t.Fatalf("nearest(route) = %v, %v; want [12]", got, err)
	}
	for _, id := range mustNearest(t, db, c, "page", 5) {
		if id < 10 {
			t.Fatalf("nearest returned an old-snapshot symbol %d", id)
		}
	}

	// Another model makes every piece again and drops the old model's rows.
	res, err = Index(ctx, db, Config{URL: srv.URL, Model: "bge-m3"}, 0)
	if err != nil || res.Embedded != 2 || res.Removed != 2 {
		t.Fatalf("other model = %+v, %v; want 2 embedded, 2 removed", res, err)
	}
	if got := mustNearest(t, db, c, "route", 1); got != nil {
		t.Fatalf("old model still answers: %v", got)
	}
}

func mustNearest(t *testing.T, db *sql.DB, c Config, q string, k int) []int64 {
	t.Helper()
	got, err := Nearest(ctx, db, c, q, k)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Copies of one code (a shared module in two sources) count once.
func TestNearestOnePerCode(t *testing.T) {
	srv, _ := fakeOllama(t)
	c := Config{URL: srv.URL, Model: DefaultModel}
	db := newDB(t)
	f := map[string]string{"utils/shared.ts": "export function shared() { shared }\n"}
	seed(t, db, "A", "SA", "2026-01-01T00:00:00Z", f, map[string][]sym{"utils/shared.ts": {{1, "function", "utils/shared.ts#shared", 1, 1, "same"}}})
	seed(t, db, "B", "SB", "2026-01-01T00:00:00Z", f, map[string][]sym{"utils/shared.ts": {{2, "function", "utils/shared.ts#shared", 1, 1, "same"}}})
	if _, err := Index(ctx, db, c, 0); err != nil {
		t.Fatal(err)
	}
	if got := mustNearest(t, db, c, "shared", 5); len(got) != 1 {
		t.Fatalf("nearest = %v, want one", got)
	}
}

// No server: Index says unavailable; Nearest with no rows does not call it.
func TestUnavailable(t *testing.T) {
	db := newDB(t)
	seed(t, db, "SRC", "SNAP1", "2026-01-01T00:00:00Z", files1, syms1)
	c := Config{URL: "http://127.0.0.1:1", Model: DefaultModel}
	if _, err := Index(ctx, db, c, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("index err = %v, want unavailable", err)
	}
	if got, err := Nearest(ctx, db, c, "discount", 3); err != nil || got != nil {
		t.Fatalf("nearest with no rows = %v, %v", got, err)
	}
	srv, _ := fakeOllama(t)
	missingModel := Config{URL: srv.URL, Model: "other-model"}
	if _, err := Index(ctx, db, missingModel, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing model err = %v", err)
	}
}

// The budget stops after a whole batch and the next run goes on.
func TestIndexBudget(t *testing.T) {
	srv, _ := fakeOllama(t)
	c := Config{URL: srv.URL, Model: DefaultModel}
	db := newDB(t)
	files, syms := map[string]string{}, map[string][]sym{}
	for i := range batchSize + 5 {
		p := fmt.Sprintf("src/f%02d.ts", i)
		files[p] = "export function f() {}\n"
		syms[p] = []sym{{int64(i + 1), "function", p + "#f", 1, 1, fmt.Sprint("h", i)}}
	}
	seed(t, db, "SRC", "SNAP1", "2026-01-01T00:00:00Z", files, syms)
	res, err := Index(ctx, db, c, time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	if res.Embedded != batchSize || res.Remaining != 5 {
		t.Fatalf("budgeted run = %+v, want %d embedded, 5 remaining", res, batchSize)
	}
	if res, err := Index(ctx, db, c, 0); err != nil || res.Embedded != 5 {
		t.Fatalf("next run = %+v, %v", res, err)
	}
}

func TestFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if c := FromEnv(env(nil)); c.URL != DefaultURL || c.Model != DefaultModel {
		t.Errorf("default = %+v", c)
	}
	if c := FromEnv(env(map[string]string{"ATLAS_EMBED_URL": "off"})); c.On() {
		t.Errorf("off = %+v", c)
	}
	if c := FromEnv(env(map[string]string{"ATLAS_EMBED_URL": "http://e:11434/", "ATLAS_EMBED_MODEL": "bge-m3"})); c.URL != "http://e:11434" || c.Model != "bge-m3" || c.queryPrefix() != "" {
		t.Errorf("set = %+v", c)
	}
}

func TestQuantizeDot(t *testing.T) {
	v := []float32{3, 4, 0}
	normalize(v)
	scale, q := quantize(v)
	if d := dot(scale, q, v); d < 0.99 || d > 1.01 {
		t.Fatalf("self dot = %v", d)
	}
	if d := dot(scale, q, []float32{0, 0, 1}); d != 0 {
		t.Fatalf("orthogonal dot = %v", d)
	}
}

func TestPieceTextCutsRunes(t *testing.T) {
	lines := []string{strings.Repeat("가", 2000)}
	s := pieceText(piece{source: "s", path: "p", symbolPath: "p#x", start: 1, end: 1}, lines)
	if n := len([]rune(s)); n != maxChars {
		t.Fatalf("runes = %d, want %d", n, maxChars)
	}
	if !strings.HasPrefix(s, "s/p\np#x\n가") {
		t.Fatalf("head = %q", s[:20])
	}
	long := make([]string, 100)
	for i := range long {
		long[i] = fmt.Sprint("l", i)
	}
	s = pieceText(piece{start: 1, end: 100}, long)
	if !strings.Contains(s, "l39") || strings.Contains(s, "l40") {
		t.Fatalf("body lines: %q", s)
	}
}
