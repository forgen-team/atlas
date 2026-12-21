package ask

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestSubjectColumns: a table's telling columns leave out its keys, the
// names most tables share and one-letter names.
func TestSubjectColumns(t *testing.T) {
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
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'be', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'ts', 10, 'h')`)
	exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, '견적', '[{"name":"id"},{"name":"수리_pk"},{"name":"created_at"},{"name":"일투여량"},{"name":"단가"},{"name":"x"}]', 1)`)
	// created_at is in every table: it tells nothing about 견적
	for i := range 12 {
		exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, ?, '[{"name":"id"},{"name":"created_at"}]', 2)`, fmt.Sprint("t", i))
	}
	s := searcher{db: db, snapshots: []string{"N"}}
	got, err := s.subjectColumns(ctx, "견적")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[일투여량 단가]" {
		t.Errorf("columns %v", got)
	}
}

// TestColumnHits: a hangul column counts anywhere in the code, an ASCII one
// only as a whole name.
func TestColumnHits(t *testing.T) {
	lines := []string{`row.일투여량수정 = v`, `const statusText = row.amount`}
	if n := columnHits(lines, []string{"일투여량", "status", "amount", "단가"}); n != 2 {
		t.Errorf("hits %d, want 2 (일투여량, amount)", n)
	}
}

// TestAroundFocusColumns: under focus a part is the form when its code names
// focusColumns of the subject's columns, whatever its name, and not when it
// only has the question's word in its name; the nearer parts are listed
// first, then those naming more columns, up to focusParts.
func TestAroundFocusColumns(t *testing.T) {
	cols := []string{"일투여량", "투약일수", "단가", "견적명"}
	a := &around{s: searcher{concepts: []Concept{{Key: "견적", Terms: []string{"quotation", "견적"}}}}, snaps: map[string]string{}, known: map[string]bool{}, cands: map[string]*aroundCand{}, text: map[int64][]string{}, focus: true, columns: cols}
	part := func(id int64, path string, depth int, code ...string) {
		a.text[id] = code
		a.curDepth = depth
		a.add(prioForm, "part", aroundFile{id, "N", path}, 0, "", "")
	}
	part(1, "src/board/QuotationHeader.vue", 0, "견적명")
	part(2, "src/aside/HerbAside.vue", 1, "일투여량", "투약일수", "단가")
	part(3, "src/board/Memo.vue", 0)
	part(4, "src/rows/RowEditor.vue", 2, "일투여량 투약일수 단가 견적명")
	part(5, "src/rows/RowSmall.vue", 2, "일투여량 투약일수 단가")
	var got []string
	for _, p := range a.places() {
		got = append(got, filepath.Base(p.Path))
	}
	if strings.Join(got, " ") != "HerbAside.vue RowEditor.vue RowSmall.vue" {
		t.Errorf("places %v", got)
	}
	for i := range focusParts {
		part(int64(10+i), fmt.Sprintf("src/more/Part%d.vue", i), 1, "일투여량 투약일수 단가")
	}
	if n := len(a.places()); n != focusParts {
		t.Errorf("parts %d, want focusParts %d", n, focusParts)
	}
}
