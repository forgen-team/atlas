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

// TestQuestionNames: two adjacent question words written together ("배송
// 주기" → 배송주기) are a name when code (not a test, not a comment) uses it
// in a few files; each file is targeted at the symbol holding the name,
// the file naming it most first. A name in many files is a common word.
func TestQuestionNames(t *testing.T) {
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
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'shop', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, extract.Version)
	id := 0
	file := func(path, content string, syms ...string) {
		id++
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'typescript', 9, ?)`, id, path, fmt.Sprint("h", id))
		exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
		for i, s := range syms {
			exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', ?, ?, ?, ?, 'x')`, id, s, s, 1+3*i, 3+3*i)
		}
	}
	file("src/sub/build.ts", "export function build(d) {\n  return { 배송주기: d.배송주기, 메모: d.메모 }\n}\nexport function other() {\n  return 1\n}\n", "build", "other")
	file("src/sub/view.ts", "export function show(d) {\n  return d.배송주기\n}\n", "show")
	file("src/sub/view.spec.ts", "it('x', () => expect(d.배송주기).toBe(1))\n")
	file("src/sub/doc.ts", "// 배송주기 는 여기서 정하지 않는다\nexport const a = 1\n")
	for i := range nameMaxFiles + 1 {
		file(fmt.Sprintf("src/common/c%d.ts", i), "export const 상품이름 = 1\n")
	}
	got, err := questionNames(ctx, db, "주문에 배송 주기 를 넣고 상품 이름 도 바꾸면")
	if err != nil {
		t.Fatal(err)
	}
	want := []heldName{{name: "배송주기", files: []string{"shop:build", "shop:show"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("questionNames = %+v, want %+v", got, want)
	}
	// one word written as a compound (현금영수증) is a name by itself, in
	// more files than a pair: it is the thing the question is about
	for i := range nameMaxFiles + 2 {
		file(fmt.Sprintf("src/pay/p%d.ts", i), "export function f(d) {\n  return d.현금영수증\n}\n", fmt.Sprint("pay", i))
	}
	// a verb or adverb form (삭제하면, 지금처럼) is no name, though UI text says it
	for i := range 3 {
		file(fmt.Sprintf("src/ui/u%d.ts", i), "export const a = d.삭제하면 + d.지금처럼\n", fmt.Sprint("ui", i))
	}
	got, err = questionNames(ctx, db, "현금영수증 발급 을 지금처럼 삭제하면")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "현금영수증" || len(got[0].files) != nameMaxFiles+2 {
		t.Errorf("questionNames(현금영수증) = %+v", got)
	}
}
