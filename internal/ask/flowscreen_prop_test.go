package ask

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestScreenRootsThroughProperty: a screen that calls the API function kept
// in a schema property (schema.printApiFunction(p), a name-only property
// edge from the extractor) is the screen sending the request; a bare name
// only matched by name (no property) is not climbed.
func TestScreenRootsThroughProperty(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'fe', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	sym := map[string]int64{}
	id := int64(0)
	add := func(path, name string) {
		id++
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'ts', 20, ?)`, id, path, fmt.Sprint("h", id))
		exec(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, ?, 'function', ?, ?, 1, 20, 'x')`, 100+id, id, name, path+"#"+name)
		sym[name] = 100 + id
	}
	edge := func(from, to, kind, detail string) {
		exec(`INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', 5, ?)`,
			sym[from], sym[from]-100, sym[to], sym[to]-100, kind, detail)
	}
	add("src/apis/documents.ts", "postCertificate")
	add("src/views/doc/DocumentIssue.vue", "handlePrint")
	add("src/views/other/Other.vue", "otherScreen")
	edge("handlePrint", "postCertificate", "call_name_only", `{"name":"printApiFunction","property":true,"candidates":20}`)
	edge("otherScreen", "postCertificate", "call_name_only", `{"name":"postCertificate","candidates":2}`)

	s := searcher{db: db}
	roots, err := s.screenRoots(ctx, map[string]string{"fe": "N"}, []flow.Step{{Source: "fe", Sub: "src/apis/documents.ts:3"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range roots {
		got = append(got, r.path)
	}
	if fmt.Sprint(got) != "[src/views/doc/DocumentIssue.vue]" {
		t.Errorf("roots %v", got)
	}
}

// TestScreenScoreNamedPath: a page whose own path is named with the
// question's words (views/documentIssue/…) ranks over a page reached through
// a named function but named after something else (a claim upload button
// issuing the documents it sends), the way a named chain ranks over a
// shortcut.
func TestScreenScoreNamedPath(t *testing.T) {
	s := searcher{concepts: []Concept{{Key: "서류", Terms: []string{"document", "서류"}}, {Key: "발급", Terms: []string{"issue", "발급"}}}}
	own := &screen{path: "src/views/documentIssue/DocumentIssueViewContainer.vue", nums: make([]int, 97)}
	claim := &screen{path: "src/views/desk/visit/ClaimLinkButton.vue", via: 2, nums: make([]int, 60)}
	a, _ := s.screenScore(own, []*screen{own})
	b, _ := s.screenScore(claim, []*screen{claim})
	if a <= b {
		t.Errorf("the screen named with the question's words %d, the claim button reached through a named function %d", a, b)
	}
	short := &screen{path: "src/a/Panel1.vue", nums: make([]int, 60)}
	if c, _ := s.screenScore(short, []*screen{short}); c >= b {
		t.Errorf("an unnamed shortcut %d ranks with the named chain %d", c, b)
	}
}
