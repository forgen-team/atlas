package impactask

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestQuestionColumns: a column named whole wins over the rest; a word a
// column starts with names it when the table is named too; a table named
// whole with no column is its row shape; keys are never the change.
func TestQuestionColumns(t *testing.T) {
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
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'shop', '{}')`, nil},
		{`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`, nil},
		{`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, []any{extract.Version}},
		{`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 10, 'h')`, nil},
		{`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'orders', '[{"name":"id"},{"name":"customer_id"},{"name":"pay_method"},{"name":"guardian_phone"},{"name":"payment_amount"}]', 1)`, nil},
		{`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'order_items', '[{"name":"id"},{"name":"order_id"},{"name":"qty"}]', 5)`, nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	for question, want := range map[string][]string{
		"pay_method 에 point 를 넣으면":    {"column:orders.pay_method"},
		"orders 에 guardian 연락처를 추가하면": {"column:orders.guardian_phone"},
		"orders 에 새 필드를 추가하면":         {"column:orders"},
		"customer_id 를 바꾸면":           nil,
		// two adjacent words, each in the code's words, spell the column
		"결제 금액 표시 자리수를 늘리면": {"column:orders.payment_amount"},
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
	}
	ref := columnRef{table: "orders", column: "pay_method", source: "shop", path: "src/schema.ts"}
	if l := ref.target().Label; l != "shop:src/schema.ts#orders.pay_method" {
		t.Errorf("label = %q", l)
	}
	ref.column = ""
	if l := ref.target().Label; l != "shop:src/schema.ts#orders" {
		t.Errorf("shape label = %q", l)
	}
}

func TestQuestionWords(t *testing.T) {
	got := questionWords("예약에 정비사를 넣으면 Guardian_Phone")
	want := []string{"예약", "정비사", "넣으면", "guardianphone"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("words = %v, want %v", got, want)
	}
}

// TestQuestionColumnsByConcept: the question names a table inside a
// compound word ("수리데이터" → 수리) and a column by the code word of its
// own word ("마이그레이션한" → migration_id): a marker id, no table of that
// name, is what the change is about. An id naming another table stays a key.
func TestQuestionColumnsByConcept(t *testing.T) {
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
	stmts := []string{
		`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'erp', '{}')`,
		`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 10, 'h')`,
		`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, '수리', '[{"name":"수리_pk"},{"name":"patient_id"},{"name":"migration_id"},{"name":"수리기록"},{"name":"메모"},{"name":"updated_at"}]', 1)`,
		`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'patient', '[{"name":"id"},{"name":"updated_at"}]', 2)`,
	}
	for i := 0; i < 12; i++ {
		stmts = append(stmts, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'filler`+string(rune('a'+i))+`', '[{"name":"id"},{"name":"updated_at"}]', 3)`)
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, extract.Version); err != nil {
		t.Fatal(err)
	}
	for question, want := range map[string][]string{
		"마이그레이션한 수리데이터가 수정이나 삭제가 가능해진다면": {"column:수리.migration_id"},
		"이관된 수리 기록을 수정하면":                {"column:수리.migration_id", "column:수리.수리기록"},
		"수리데이터의 patient 를 바꾸면":           nil,
	} {
		refs, err := questionColumns(ctx, db, question)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range refs {
			if r.column != "" && !r.precedent {
				got = append(got, r.target().Key)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q → %v (%+v), want %v", question, got, refs, want)
		}
	}
}

// TestAddedWords: "A에 B 추가하면" — B is the new value or field, not yet in
// the code; A, what it is added to, is not.
func TestAddedWords(t *testing.T) {
	for q, want := range map[string][]string{
		"상담방 응대상태에 보류 하나 추가하면?":   {"보류", "하나"},
		"예약에 메모 필드를 넣으면 어디가 바뀌어?": {"메모", "필드"},
		"수리 목록에 담당 의사 칼럼을 더하려면?":  {"담당", "의사", "칼럼"},
		"환자 목록에 관리 항목을 하나 더 만들면?": {"관리", "항목", "하나"},
		"예약을 삭제하면 어디가 영향받아?":      nil,
		"추가 결제는 어디서 처리돼?":         nil,
	} {
		if got := addedWords(q); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v want %v", q, got, want)
		}
	}
}
