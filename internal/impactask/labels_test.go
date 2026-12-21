package impactask

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestLabelColumn: a question adding a field the code has no word for
// ("담당 정비사") gets, next to the table's row shape, the column the code
// about the table labels with the question's words ("담당" on the lines of
// 수리의_pk) — a word on every column's lines ("지정") names none.
func TestLabelColumn(t *testing.T) {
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
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'clinic', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, extract.Version)
	exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 10, 'h')`)
	exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, '예약', '[{"name":"pk"},{"name":"수리의_pk"},{"name":"예약일자"},{"name":"예약시간"},{"name":"소요시간"},{"name":"메모"}]', 1)`)
	for i := range 10 {
		exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, ?, ?, 2)`, fmt.Sprint("other", i), fmt.Sprintf(`[{"name":"pk"},{"name":"col%d"}]`, i))
	}
	for i := range labelMinFiles + 1 {
		id := 10 + i
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'typescript', 5, ?)`, id, fmt.Sprintf("src/desk/a%d.ts", i), fmt.Sprint("h", id))
		exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id,
			"const d = 예약.수리의_pk // 담당 수리의를 지정\nconst t = 예약.예약일자 + 예약.예약시간 // 시간 지정\nconst m = 예약.소요시간 // 지정한 길이\n")
	}
	for question, want := range map[string][]string{
		"예약에 담당 정비사를 지정하는 필드를 추가하면": {"column:예약.수리의_pk", "column:예약"},
		"예약에 새 필드를 지정하면":            {"column:예약"},
	} {
		refs, err := questionColumns(ctx, db, question)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range refs {
			got = append(got, r.target().Key)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q → %v, want %v", question, got, want)
		}
		if len(refs) == 2 && (!refs[0].precedent || refs[1].precedent) {
			t.Errorf("%q: the label column is not the precedent: %+v", question, refs)
		}
	}
}

func TestHangulWords(t *testing.T) {
	got := hangulWords("const d = x // 담당의를 지정, ok 수리")
	want := []string{"담당의", "지정", "수리"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("words = %v, want %v", got, want)
	}
}
