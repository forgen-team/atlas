package ask

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// storeDB is a workspace with one backend snapshot "N" of source "be".
func storeDB(t *testing.T) (*sql.DB, func(string, ...any)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background(), wsmigrations.Files); err != nil {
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
	return db, exec
}

// TestSubjectTypes: the main function's file lists the files it imports
// types and constants from under the subject's word; a function carrying
// the word, or names without it, do not count.
func TestSubjectTypes(t *testing.T) {
	db, exec := storeDB(t)
	files := []string{"src/record/service.ts", "types/overhaulTypes.ts", "types/categoryCodes.ts", "lib/growth.ts", "lib/schemaType.ts"}
	for i, p := range files {
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'ts', 10, ?)`, i+1, p, fmt.Sprint("h", i))
	}
	sym := func(file int, name, kind string) {
		exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, ?, ?, ?, 3, 9, 'x')`, file, kind, name, name)
	}
	sym(2, "단보부속견적데이터타입", "type")
	sym(2, "책보부속견적데이터타입", "type")
	sym(3, "견적카테고리", "const")
	sym(4, "고객첫방문성장견적여부", "function")
	sym(5, "세부항목Type", "type")
	imp := func(to int, names string) {
		exec(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json) VALUES ('g', 1, ?, 'import', 'static', ?)`, to, `{"names":`+names+`}`)
	}
	imp(2, `["단보부속견적데이터타입","책보부속견적데이터타입"]`)
	imp(3, `["견적카테고리"]`)
	imp(4, `["고객첫방문성장견적여부"]`)
	imp(5, `["세부항목Type"]`)
	tr := flow.Trace{Steps: []flow.Step{
		{ID: "h", Kind: "handler", Label: "record", Source: "be"},
		{ID: "m", Parent: "h", Kind: "function", Label: "RecordService.save", Sub: "src/record/service.ts:5", Source: "be"},
	}}
	s := searcher{db: db, snapshots: []string{"N"}}
	got, err := s.subjectTypes(context.Background(), map[string]string{"be": "N"}, tr, "견적")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range got {
		paths = append(paths, p.Path+"#"+p.Label)
	}
	if strings.Join(paths, " ") != "types/overhaulTypes.ts#단보부속견적데이터타입 types/categoryCodes.ts#견적카테고리" {
		t.Errorf("types %v", paths)
	}
}

// TestTableReaders: a file reading the subject table that names half of
// its telling columns or more reads the row back; one naming fewer, a test
// and a known file do not count; most columns first.
func TestTableReaders(t *testing.T) {
	db, exec := storeDB(t)
	cols := []string{"일투여량", "투약일수", "단가", "금액", "견적명", "수가코드"}
	add := func(id int, path, code, op string) {
		exec(`INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", id), code)
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'ts', 10, ?)`, id, path, fmt.Sprint("h", id))
		exec(`INSERT INTO edges (snapshot_group, from_file, kind, certainty, detail_json) VALUES ('g', ?, 'db', 'static', ?)`, id, `{"op":"`+op+`","table":"수리견적"}`)
	}
	add(1, "src/claims/sam.ts", "일투여량 투약일수 단가", "select")
	add(2, "src/documents/patients.ts", "일투여량 투약일수 단가 금액 견적명", "select")
	add(3, "src/bi/revenue.ts", "금액 단가", "select")
	add(4, "test/record.spec.ts", "일투여량 투약일수 단가 금액 견적명 수가코드", "select")
	add(5, "src/record/service.ts", "일투여량 투약일수 단가 금액 견적명 수가코드", "select")
	add(6, "src/record/writer.ts", "일투여량 투약일수 단가 금액 견적명 수가코드", "insert")
	s := searcher{db: db, snapshots: []string{"N"}}
	got, err := s.tableReaders(context.Background(), map[string]string{"N": "be"}, "수리견적", cols, map[string]bool{"N:src/record/service.ts": true})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range got {
		paths = append(paths, p.Path)
	}
	if strings.Join(paths, " ") != "src/documents/patients.ts src/claims/sam.ts" {
		t.Errorf("readers %v", paths)
	}
	if got, _ := s.tableReaders(context.Background(), map[string]string{"N": "be"}, "수리견적", cols[:readerMinColumns-1], nil); len(got) != 0 {
		t.Errorf("too few columns to tell: %v", got)
	}
}

// TestBranchOf: the other chain's path saying a word of the question the
// picked chain's path and subject table leave out, writing a table of its
// own, is the branch; a read, a chain writing only the picked one's tables
// and a question with no subject table have none.
func TestBranchOf(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "견적", Terms: []string{"quotation", "견적"}}, {Key: "도장", Terms: []string{"dojang", "도장"}}}
	writes := func(tables ...string) flow.Trace {
		var tr flow.Trace
		for _, tb := range tables {
			tr.Steps = append(tr.Steps, flow.Step{Kind: "table", Label: tb, Op: "insert"})
		}
		return tr
	}
	best := traced{key: "save", path: "POST /record/:rid/save", tr: writes("수리견적", "도장견적")}
	subject := flowSubject{table: "수리견적", word: "견적"}
	others := []traced{
		{key: "list", seed: flow.Seed{Label: "GET /quotations"}, path: "GET /dojang/quotations"},
		{key: "same", seed: flow.Seed{Label: "PATCH /quotations/:id"}, path: "PATCH /dojang/quotations/:id", tr: writes("도장견적")},
		{key: "hira", seed: flow.Seed{Label: "POST /hira/approval"}, path: "POST /hira/approval", tr: writes("승인")},
		{key: "create", seed: flow.Seed{Label: "POST /quotations"}, path: "POST /dojang/quotations", tr: writes("도장견적", "도장견적자재")},
	}
	if b := branchOf(best, others, terms, subject, ""); b == nil || b.key != "create" {
		t.Errorf("branch %+v, want create", b)
	}
	if b := branchOf(best, others, terms, flowSubject{}, ""); b != nil {
		t.Errorf("no subject table: branch %s", b.key)
	}
	best.path = "POST /dojang/record/quotations/save"
	if b := branchOf(best, others, terms, subject, ""); b != nil {
		t.Errorf("the picked path says it all: branch %s", b.key)
	}
}

// TestSharedDirs counts the leading folders two files share.
func TestSharedDirs(t *testing.T) {
	root := "apps/erp/src/features/dojang/components/create/Content.vue"
	if n := sharedDirs("apps/erp/src/features/dojang/views/CreateView.vue", root); n != 5 {
		t.Errorf("same feature %d", n)
	}
	if n := sharedDirs("apps/erp/src/views/overhaul/board/Info.vue", root); n != 3 {
		t.Errorf("other feature %d", n)
	}
	for _, name := range []string{"use견적작성폼.ts", "useForm.ts"} {
		if !hookFile.MatchString(name) {
			t.Errorf("%s is a hook file", name)
		}
	}
	if hookFile.MatchString("user.ts") {
		t.Error("user.ts is not a hook file")
	}
}
