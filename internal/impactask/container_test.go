package impactask

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/terms"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestContainerTargets: "A에 B 추가하면" targets the type naming every word
// of A (상담 응대상태 → CounselReplyStatus), a type before a class, not a
// symbol naming only some of A, and nothing without the shape.
func TestContainerTargets(t *testing.T) {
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
		{`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'chat', '{}')`, nil},
		{`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`, nil},
		{`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, []any{extract.Version}},
		{`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 10, 'h')`, nil},
		{`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (2, 'N', 'src/__tests__/schema.ts', 'typescript', 10, 'h2')`, nil},
		{`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES
			(1, 1, 'class', 'CounselReplyStatusBox', 'src/schema.ts#CounselReplyStatusBox', 1, 2, 1, 'x'),
			(2, 1, 'type', 'CounselReplyStatus', 'src/schema.ts#CounselReplyStatus', 3, 4, 1, 'x'),
			(3, 1, 'type', 'CounselStatus', 'src/schema.ts#CounselStatus', 5, 6, 1, 'x'),
			(4, 2, 'type', 'CounselReplyStatusMock', 'src/__tests__/schema.ts#CounselReplyStatusMock', 1, 2, 1, 'x'),
			(5, 1, 'const', 'CounselStatusCode', 'src/schema.ts#CounselStatusCode', 7, 8, 1, 'x'),
			(6, 1, 'function', 'counselStatusCodeOf', 'src/schema.ts#counselStatusCodeOf', 9, 10, 1, 'x'),
			(7, 1, 'const', 'PermissionCode', 'src/schema.ts#PermissionCode', 11, 12, 1, 'x'),
			(8, 1, 'type', 'PermissionCodeType', 'src/schema.ts#PermissionCodeType', 13, 14, 1, 'x'),
			(9, 1, 'type', 'AccountPermissionCode', 'src/schema.ts#AccountPermissionCode', 15, 16, 1, 'x')`, nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	for question, want := range map[string][]string{
		"상담방 응대상태에 보류 하나 추가하면?": {"chat:src/schema.ts#CounselReplyStatus", "chat:src/schema.ts#CounselReplyStatusBox"},
		"상태에 보류 추가하면?":          nil, // one word of A names too many things
		"상담 상태를 바꾸면?":           nil,
		// "새 B 추가": B names the kind of value; the list of them spells all of B
		"새 상담 상태 코드를 하나 추가하려면?": {"chat:src/schema.ts#CounselStatusCode"},
		"새 코드를 추가하려면?":          nil, // one word names too many things
		// the list named by B's words alone before a type with more words
		"새 권한 코드를 하나 추가하려면?": {"chat:src/schema.ts#PermissionCode", "chat:src/schema.ts#PermissionCodeType"},
	} {
		got, err := containerTargets(ctx, db, question)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, t := range got {
			keys = append(keys, t.Key)
		}
		if !reflect.DeepEqual(keys, want) {
			t.Errorf("%s: got %v want %v", question, keys, want)
		}
	}
}

// TestAddedRegistryTargets: "A에 새 B 추가" where B is a kind of thing the code
// already lists (자동 변수) targets the lists naming B's word with A's
// (TEMPLATE_VARIABLES) or two of B's (AUTO_SUBSTITUTION_VARIABLES), not a
// function, not a symbol naming one word alone, and not the example in
// parentheses.
func TestAddedRegistryTargets(t *testing.T) {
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
	for _, q := range []string{
		`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'crm', '{}')`,
		`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`,
		`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', '` + extract.Version + `', '2026-01-02', '{}')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/vars.ts', 'typescript', 10, 'h')`,
		`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES
			(1, 1, 'const', 'AUTO_SUBSTITUTION_VARIABLES', 'src/vars.ts#AUTO_SUBSTITUTION_VARIABLES', 1, 2, 1, 'x'),
			(2, 1, 'const', 'TEMPLATE_VARIABLES', 'src/vars.ts#TEMPLATE_VARIABLES', 3, 4, 1, 'x'),
			(3, 1, 'type', 'TemplateRow', 'src/vars.ts#TemplateRow', 5, 6, 1, 'x'),
			(4, 1, 'function', 'formatTemplateVariable', 'src/vars.ts#formatTemplateVariable', 7, 8, 1, 'x'),
			(5, 1, 'type', 'VariableName', 'src/vars.ts#VariableName', 9, 10, 1, 'x'),
			(6, 1, 'const', 'TEMPLATE_NAME_VARIABLES', 'src/vars.ts#TEMPLATE_NAME_VARIABLES', 11, 12, 1, 'x'),
			(7, 1, 'type', 'AutoTemplateVariable', 'src/vars.ts#AutoTemplateVariable', 13, 14, 1, 'x'),
			(8, 1, 'type', 'TemplateVariables', 'src/vars.ts#TemplateVariables', 15, 16, 1, 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	got, err := containerTargets(ctx, db, "template 에 새 자동 변수(예: 담당 이름)를 넣으려면?")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, t := range got {
		keys = append(keys, t.Key)
	}
	// the lists' values (const) before a plural type; 이름 (name) is the example: it does not put TEMPLATE_NAME_VARIABLES first
	want := []string{"crm:src/vars.ts#TEMPLATE_VARIABLES", "crm:src/vars.ts#TEMPLATE_NAME_VARIABLES", "crm:src/vars.ts#AUTO_SUBSTITUTION_VARIABLES"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("got %v want %v", keys, want)
	}
}

// TestMergeConcepts: two concepts naming each other (role → 권한, 권한 → role)
// are one; the others stay.
func TestMergeConcepts(t *testing.T) {
	got := mergeConcepts([]terms.Concept{
		{Key: "role", Terms: []string{"role", "권한", "역할"}},
		{Key: "권한", Terms: []string{"permission", "role", "권한"}},
		{Key: "코드", Terms: []string{"code", "코드"}},
	})
	var keys []string
	for _, c := range got {
		keys = append(keys, c.Key+"="+strings.Join(c.Terms, ","))
	}
	want := []string{"role=role,권한,역할,permission", "코드=code,코드"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("got %v want %v", keys, want)
	}
}

// TestOtherKindColumn: for 새 권한 role 코드, participants.role (a table no
// word names) is another thing's field; 권한.코드 and 권한.role are the
// kind's own, a row shape and an example column are never dropped.
func TestOtherKindColumn(t *testing.T) {
	words := []string{"권한", "role", "코드"}
	sets := [][]string{{"permission", "role"}, {"code"}}
	for _, c := range []struct {
		ref  columnRef
		want bool
	}{
		{columnRef{table: "participants", column: "role"}, true},
		{columnRef{table: "권한", column: "코드"}, false},
		{columnRef{table: "권한", column: "role"}, false},
		{columnRef{table: "role_permissions", column: "code"}, false},
		{columnRef{table: "participants", column: "name"}, false},
		{columnRef{table: "participants"}, false},
		{columnRef{table: "participants", column: "role", precedent: true}, false},
	} {
		if got := otherKindColumn(c.ref, words, sets); got != c.want {
			t.Errorf("%s.%s: got %v want %v", c.ref.table, c.ref.column, got, c.want)
		}
	}
}
