package impactask

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestValueList: a parenthesized list of three short words or more is the
// values; phrases or fewer values are not.
func TestValueList(t *testing.T) {
	vals, rest := valueList("환자 상태를 지금(대기·정비·수금·수금완료)에 더해 '상담' 단계를 넣으면?")
	if !slices.Equal(vals, []string{"대기", "정비", "수금", "수금완료"}) || rest != "환자 상태를 지금 에 더해 '상담' 단계를 넣으면?" {
		t.Errorf("got %q %q", vals, rest)
	}
	for _, q := range []string{
		"빠진 경우(일반 보험구분·비공제만 있는 수리·보험구분이 없는 수리)도 막으면?",
		"상태(대기·정비)를 바꾸면?",
		"상태를 바꾸면?",
	} {
		if vals, rest := valueList(q); vals != nil || rest != q {
			t.Errorf("%s: got %q", q, vals)
		}
	}
}

// TestValueListTargets: the type and the constant quoting every value on one
// line are the targets, the type first; a line quoting some of the values, a
// test file, or a line outside any declaration are not.
func TestValueListTargets(t *testing.T) {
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
	files := map[string]string{
		"src/types/desk.ts": "export type Note = string\nexport type DeskStatus = '대기' | '정비' | '수금'\n",
		"src/rules.ts":      "// 상태\nexport const ORDER = ['수금', '대기', '정비']\nexport const SOME = ['대기', '정비']\nfoo('대기', '정비', '수금')\n",
		"src/rules.test.ts": "export const CASES = ['대기', '정비', '수금']\n",
	}
	stmts := []string{
		`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'erp', '{}')`,
		`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`,
		`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', '1', '2026-01-02', '{}')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/types/desk.ts', 'typescript', 2, 'a')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (2, 'N', 'src/rules.ts', 'typescript', 4, 'b')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (3, 'N', 'src/rules.test.ts', 'typescript', 1, 'c')`,
		`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (1, 'type', 'Note', 'src/types/desk.ts#Note', 1, 1, 'x')`,
		`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (1, 'type', 'DeskStatus', 'src/types/desk.ts#DeskStatus', 2, 2, 'x')`,
		`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (2, 'const', 'ORDER', 'src/rules.ts#ORDER', 2, 2, 'x')`,
		`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (2, 'const', 'SOME', 'src/rules.ts#SOME', 3, 3, 'x')`,
		`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (3, 'const', 'CASES', 'src/rules.test.ts#CASES', 1, 1, 'x')`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for path, body := range files {
		if _, err := db.Exec(`INSERT INTO code_fts (rowid, path, content) SELECT id, path, ? FROM files WHERE path = ?`, body, path); err != nil {
			t.Fatal(err)
		}
	}
	got, err := valueListTargets(ctx, db, []string{"대기", "정비", "수금"})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, tg := range got {
		keys = append(keys, tg.Key)
	}
	if want := []string{"erp:src/types/desk.ts#DeskStatus", "erp:src/rules.ts#ORDER"}; !slices.Equal(keys, want) {
		t.Errorf("got %v want %v", keys, want)
	}
}
