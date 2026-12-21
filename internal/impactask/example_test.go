package impactask

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestExampleWords: what a question gives as an example of the new thing
// ("'클릭 ID(gclid)' 같은 새 조건", "보호자번호처럼") is a precedent, not the
// thing changed; a word used plainly is not an example.
func TestExampleWords(t *testing.T) {
	cases := map[string][]string{
		"방문 필터에 '클릭 ID(gclid)' 같은 새 조건을 하나 더 추가하고 싶은데": {"클릭id(gclid)"},
		"환자 정보에 보호자번호처럼 연락처를 하나 더 두면":                  {"보호자번호"},
		"utm_source 나 gclid 같은 값을 더 받으면":               {"gclid"},
		"결제수단에 포인트를 추가하면":                              {},
		"같은 화면에서 저장하면":                                 {},
	}
	for q, want := range cases {
		got := exampleSpans(q)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("exampleSpans(%q) = %q, want %q", q, got, want)
		}
	}
	if !exampleColumn("gclid", exampleSpans("'클릭 ID(gclid)' 같은 새 조건")) {
		t.Error("gclid is the example")
	}
	if exampleColumn("gclid", exampleSpans("gclid 를 필터에 추가하면")) {
		t.Error("gclid used plainly is not an example")
	}
}

// TestRegistryTargets: with an example column (gclid of website_event), the
// data declarations named after a question concept that list three or more
// of the table's other columns are the targets — the list the new thing
// joins — most columns first; a function querying the columns, a list of
// another name and a test are not.
func TestRegistryTargets(t *testing.T) {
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
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'web', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', ?, '2026-01-02', '{}')`, extract.Version)
	id := 0
	file := func(path, content, kind, name string) {
		id++
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'typescript', 9, ?)`, id, path, fmt.Sprint("h", id))
		exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
		if name != "" {
			exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, ?, ?, ?, 1, ?, 'x')`,
				id, kind, name, path+"#"+name, strings.Count(content, "\n"))
		}
	}
	file("prisma/schema.prisma", "model WebsiteEvent {}\n", "", "")
	exec(`INSERT INTO db_tables (file_id, name, columns_json) VALUES (1, 'website_event', ?)`,
		`[{"name":"url_path"},{"name":"referrer_domain"},{"name":"utm_source"},{"name":"utm_medium"},{"name":"gclid"},{"name":"os"}]`)
	file("src/constants.ts", "export const FILTER_COLUMNS = {\n  path: 'url_path',\n  referrer: 'referrer_domain',\n  utmSource: 'utm_source',\n  utmMedium: 'utm_medium',\n}\n", "const", "FILTER_COLUMNS")
	file("src/schema.ts", "export const filterParams = {\n  url_path: z.string(),\n  referrer_domain: z.string(),\n  utm_source: z.string(),\n}\n", "const", "filterParams")
	file("src/query.ts", "export function filterQuery() {\n  return `select url_path, referrer_domain, utm_source, utm_medium`\n}\n", "function", "filterQuery")
	file("src/columns.ts", "export const EXPORT_COLUMNS = [\n  'url_path',\n  'referrer_domain',\n  'utm_source',\n]\n", "const", "EXPORT_COLUMNS")
	file("src/constants.test.ts", "export const FILTER_FIXTURE = {\n  a: 'url_path',\n  b: 'referrer_domain',\n  c: 'utm_source',\n}\n", "const", "FILTER_FIXTURE")
	got, err := registryTargets(ctx, db, "visit filter 에 'gclid' 같은 새 조건을 추가하면", []columnRef{{table: "website_event", column: "gclid", source: "web", path: "prisma/schema.prisma"}})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, g := range got {
		keys = append(keys, g.Key)
	}
	want := []string{"web:src/constants.ts#FILTER_COLUMNS", "web:src/schema.ts#filterParams"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("registryTargets = %q, want %q", keys, want)
	}
}
