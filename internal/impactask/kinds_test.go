package impactask

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestMainKind: a word no table has whole ("주문") stands for the kind of
// it the code reads and writes most (매장주문, used by labelLead times the
// files of 배달주문), as its row shape; the column the code labels with the
// rest of the question's words is the precedent, a code word ending with
// the question's word counting ("주문수량" is a 수량), a json column never.
// When no kind leads clearly, nothing.
func TestMainKind(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		storeUses int
		want      []string
	}{
		{"leads", 3 * kindMinFiles, []string{"column:매장주문.주문수량", "column:매장주문"}},
		{"no lead", kindMinFiles + 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 10, 'h')`)
			exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, '매장주문', '[{"name":"pk"},{"name":"주문수량"},{"name":"할인율"},{"name":"결제금액"},{"name":"기타정보","type":"jsonb"}]', 1)`)
			exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, '배달주문', '[{"name":"pk"},{"name":"배달주소"}]', 5)`)
			for i := range 10 {
				exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, ?, ?, 9)`, fmt.Sprint("other", i), fmt.Sprintf(`[{"name":"pk"},{"name":"col%d"}]`, i))
			}
			id := 10
			file := func(path, content string) int {
				id++
				exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'typescript', 5, ?)`, id, path, fmt.Sprint("h", id))
				if content != "" {
					exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
				}
				return id
			}
			for i := range tc.storeUses {
				// the json bag's lines say 수량 more often than the column's
				f := file(fmt.Sprintf("src/store/a%d.ts", i),
					"const n = 매장주문.주문수량 // 주문 수량\nconst r = 매장주문.할인율 + 매장주문.결제금액 // 할인\nconst x = 매장주문.기타정보 // 포장 수량\nconst y = 매장주문.기타정보 // 옵션 수량\n")
				exec(`INSERT INTO edges (snapshot_group, from_file, kind, certainty, detail_json) VALUES ('G', ?, 'db', 'static', '{"table":"매장주문"}')`, f)
			}
			for i := range kindMinFiles {
				f := file(fmt.Sprintf("src/delivery/b%d.ts", i), "")
				exec(`INSERT INTO edges (snapshot_group, from_file, kind, certainty, detail_json) VALUES ('G', ?, 'db', 'static', '{"table":"배달주문"}')`, f)
			}
			refs, err := questionColumns(ctx, db, "주문에 수량 단위를 하나 더 넣으면")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range refs {
				got = append(got, r.target().Key)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("→ %v, want %v", got, tc.want)
			}
		})
	}
}

// TestWantOf: a code word stands for the question words it is or ends with.
func TestWantOf(t *testing.T) {
	want := map[string]bool{"횟수": true, "량": true, "일수": true}
	for w, exp := range map[string][]string{
		"횟수":   {"횟수"},
		"투여횟수": {"횟수"},
		"투약일수": {"일수"},
		"일투여량": nil, // one-rune words name nothing by suffix
		"비고":   nil,
	} {
		got := wantOf(w, want)
		sort.Strings(got)
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("wantOf(%q) = %v, want %v", w, got, exp)
		}
	}
	for typ, exp := range map[string]bool{"jsonb": true, "JSON": true, "integer": false, "": false} {
		if bagType(typ) != exp {
			t.Errorf("bagType(%q) = %v", typ, !exp)
		}
	}
}
