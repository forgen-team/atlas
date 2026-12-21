package impactask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestModuleTargets: a question naming a field (비공제 → 수리.비공제총부담금)
// starts from the column alone — unless it also names a business the
// workspace names its code after (청구 → src/chunggu, learned from the files):
// then the search's code about both the business and the field joins, and
// code about the field elsewhere (a revenue report) does not.
func TestModuleTargets(t *testing.T) {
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
	exec := func(q string, args ...any) int64 {
		t.Helper()
		res, err := db.Exec(q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'clinic', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, extract.Version)
	files := map[string]string{
		"src/lib/schema.ts":               "export const 수리 = table('수리', { id: serial(), 비공제총부담금: int(), 공제청구액: int() })\n",
		"src/chunggu/models/danbo.ts":     "// 단보 청구 명세서\nexport function 명세서생성(수리) {\n  // 비공제 견적은 청구 명세서에서 건너뛴다\n  return 수리.공제청구액\n}\n",
		"src/chunggu/services/before.ts":  "// 청구 집계\nexport function 집계() { return 1 }\n",
		"src/chunggu/services/after.ts":   "// 청구 전송 뒤\nexport function 전송완료() { return 1 }\n",
		"src/chunggu/utils/status.ts":     "// 청구 상태\nexport const 상태 = 1\n",
		"src/bi/services/revenue.ts":      "// 매출: 비공제 금액 합계\nexport function 매출() { return 수리.비공제총부담금 }\n",
		"src/desk/services/statements.ts": "// 영수증 비공제 줄\nexport function 영수증() { return 수리.비공제총부담금 }\n",
	}
	for i := range 20 {
		files[fmt.Sprintf("src/desk/part%02d.ts", i)] = fmt.Sprintf("export const part%d = %d\n", i, i)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		sum := sha256.Sum256([]byte(files[p]))
		hash := hex.EncodeToString(sum[:])
		exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, files[p])
		fid := exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('N', ?, 'typescript', ?, ?)`, p, strings.Count(files[p], "\n"), hash)
		exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fid, p, files[p])
		switch p {
		case "src/lib/schema.ts":
			exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, '수리', '[{"name":"id"},{"name":"비공제총부담금"},{"name":"공제청구액"}]', 1)`, fid)
		case "src/chunggu/models/danbo.ts":
			exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 'function', '명세서생성', 'src/chunggu/models/danbo.ts#명세서생성', 2, 5, 1, 'x')`, fid)
		}
	}

	keys := func(question string) []string {
		t.Helper()
		targets, err := Find(ctx, db, "W", question)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, tg := range targets {
			out = append(out, tg.Key)
		}
		return out
	}
	got := keys("청구할 때 수리 내역에서 비공제 항목도 같이 보내야 한다면 어디를 고쳐야 해?")
	if !slices.Contains(got, "column:수리.비공제총부담금") {
		t.Fatalf("targets %v: the column is missing", got)
	}
	if !slices.ContainsFunc(got, func(k string) bool { return strings.Contains(k, "src/chunggu/models/danbo.ts") }) {
		t.Errorf("targets %v: the 청구 code about 비공제 is missing", got)
	}
	for _, k := range got {
		if strings.Contains(k, "src/bi/") || strings.Contains(k, "src/desk/") {
			t.Errorf("targets %v: %s is about the field, not 청구", got, k)
		}
	}
	// the field alone: the column, and no code pieces
	if got := keys("수리 내역에서 비공제 항목을 바꾸면 어디를 고쳐야 해?"); !slices.Equal(got, []string{"column:수리.비공제총부담금"}) {
		t.Errorf("field only: targets %v, want the column alone", got)
	}
}
