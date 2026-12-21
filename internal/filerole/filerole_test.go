package filerole

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func TestOf(t *testing.T) {
	cases := map[string]string{
		// code
		"src/app.ts":                Code,
		"src/components/Button.vue": Code,
		"src/testids/ids.ts":        Code, // "testids" is not a test folder
		"src/contest/rules.ts":      Code,
		"src/types/env.d.ts":        Code, // hand-written declarations
		"cmd/server/main.go":        Code,
		"src/latest/index.ts":       Code,
		"migrations/0001_init.sql":  Code,
		"src/views/protest.vue":     Code,
		// test
		"src/app.spec.ts":                                 Test,
		"src/app.test.tsx":                                Test,
		"src/Button.stories.tsx":                          Test,
		"src/__tests__/app.ts":                            Test,
		"src/__mocks__/axios.ts":                          Test,
		"test/helpers.ts":                                 Test,
		"tests/e2e/login.ts":                              Test,
		"src/features/x/mocks/data.ts":                    Test,
		"src/features/x/fixtures/a.json":                  Test,
		"src/storybook/Decorators.tsx":                    Test,
		".storybook/main.ts":                              Test,
		"pkg/store/store_test.go":                         Test,
		"pkg/testdata/a.txt":                              Test,
		"packages/backend-test-utils/src/db/workflows.ts": Test,
		"src/test-utils/render.ts":                        Test,
		"internal/testutil/db.go":                         Test,
		"src/test-helpers/user.ts":                        Test,
		"integration-tests/api.ts":                        Test,
		"src/__snapshots__/a.snap":                        Test,
		"tests/test_models.py":                            Test,
		"src/setupTests.ts":                               Test,
		// generated
		"package-lock.json":                     Generated,
		"web/yarn.lock":                         Generated,
		"pnpm-lock.yaml":                        Generated,
		"go.sum":                                Generated,
		"src/api/client.gen.ts":                 Generated,
		"src/api/schema.generated.ts":           Generated,
		"api/v1/user.pb.go":                     Generated,
		"src/__generated__/graphql.ts":          Generated,
		"vendor/github.com/x/y.go":              Generated,
		"migrations/meta/0001_snapshot.json":    Generated,
		"drizzle/migrations/meta/_journal.json": Generated,
		"auto-imports.d.ts":                     Generated,
		// config
		"package.json":             Config,
		"tsconfig.app.json":        Config,
		"vite.config.ts":           Config,
		"vitest.config.ts":         Config,
		".eslintrc.cjs":            Config,
		"Dockerfile":               Config,
		"docker-compose.yml":       Config,
		".github/workflows/ci.yml": Config,
		"deploy/values.yaml":       Config,
		// doc
		"README.md":                Doc,
		"docs/guide/intro.md":      Doc,
		"docs/catalog/tokens.json": Doc,
		"CHANGELOG":                Doc,
		"specs/billing.mdx":        Doc,
		"meta/notes.json":          Code, // meta/ outside migrations is not a snapshot
	}
	for p, want := range cases {
		if got := Of(p); got != want {
			t.Errorf("Of(%q) = %s, want %s", p, got, want)
		}
	}
}

// TestIsTest: every path the old per-package test rules (impact, audit,
// extract, history, policy, ask) matched is still a test, plus mocks,
// stories and test folders they missed; IsTestCode keeps only what a test
// runner runs.
func TestIsTest(t *testing.T) {
	cases := []struct {
		path       string
		test, code bool
	}{
		{"src/app.spec.ts", true, true},
		{"src/app.test.tsx", true, true},
		{"pkg/store/store_test.go", true, true},
		{"src/__tests__/app.ts", true, true},
		{"__tests__/app.ts", true, true},
		{"test/helpers.ts", true, true},
		{"src/test/a.ts", true, true},
		{"tests/e2e/login.ts", true, true},
		{"e2e/login.ts", true, true},
		{"integration-tests/api.ts", true, true},
		{"cypress/login.cy.ts", true, true},
		{"tests/test_models.py", true, true},
		{"src/Button.stories.tsx", true, false},
		{"src/Button.story.ts", true, false},
		{"src/__mocks__/axios.ts", true, false},
		{"src/mocks/handlers.ts", true, false},
		{"src/api/user.mock.ts", true, false},
		{"fixtures/a.json", true, false},
		{"src/__fixtures__/a.ts", true, false},
		{"tests/fixtures/user.ts", true, false},
		{"src/__snapshots__/a.snap", true, false},
		{".storybook/main.ts", true, false},
		{"pkg/testdata/a.txt", true, false},
		{"src/app.ts", false, false},
		{"src/testids/ids.ts", false, false},
		{"src/contest/rules.ts", false, false},
		{"src/api/client.gen.ts", false, false},
		{"README.md", false, false},
	}
	for _, c := range cases {
		if got := IsTest(c.path); got != c.test {
			t.Errorf("IsTest(%q) = %v, want %v", c.path, got, c.test)
		}
		if got := IsTestCode(c.path); got != c.code {
			t.Errorf("IsTestCode(%q) = %v, want %v", c.path, got, c.code)
		}
	}
}

func TestRepoOf(t *testing.T) {
	if got := RepoOf(map[string]int{Doc: 91, Code: 3, Config: 6}); got != RepoDoc {
		t.Errorf("doc repo = %s", got)
	}
	if got := RepoOf(map[string]int{Code: 90, Doc: 3, Test: 7}); got != RepoCode {
		t.Errorf("code repo = %s", got)
	}
	if got := RepoOf(map[string]int{Config: 70, Code: 30}); got != RepoConfig {
		t.Errorf("config repo = %s", got)
	}
	if got := RepoOf(nil); got != RepoCode {
		t.Errorf("empty repo = %s", got)
	}
}

func TestMatchPath(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"legacy", "src/legacy/a.ts", true},
		{"legacy", "src/legacy.ts", false},
		{"*.snap", "src/a/b.snap", true},
		{"src/old", "src/old/a.ts", true},
		{"src/old", "src/older/a.ts", false},
		{"src/old/", "src/old/a.ts", true},
		{"src/*/gen", "src/api/gen/a.ts", true},
		{"src/**/*.gen.ts", "src/a/b/c.gen.ts", true},
		{"src/**/*.gen.ts", "src/c.gen.ts", true},
		{"src/**/*.gen.ts", "lib/c.gen.ts", false},
		{"", "src/a.ts", false},
	}
	for _, c := range cases {
		if got := MatchPath(c.pattern, c.path); got != c.want {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestSettingsClean(t *testing.T) {
	s, err := Settings{ExcludePaths: []string{" ./legacy/ ", "legacy/", "", "*.snap"}, RepoRoles: map[string]string{"a": RepoDoc, "b": ""}}.Clean()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ExcludePaths) != 2 || s.ExcludePaths[0] != "legacy/" || len(s.RepoRoles) != 1 {
		t.Errorf("clean = %+v", s)
	}
	for _, bad := range []Settings{{ExcludePaths: []string{"*"}}, {ExcludePaths: []string{"src/[x"}}, {RepoRoles: map[string]string{"a": "spec"}}} {
		if _, err := bad.Clean(); err == nil {
			t.Errorf("Clean(%+v) accepted", bad)
		}
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func TestFilter(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json, enabled) VALUES ('app','ws','git','app','{}',1), ('specs','ws','git','specs','{}',1)`)
	exec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, status, analyzer_version) VALUES ('s1','app','c1','2026-11-27','done','1'), ('s2','specs','c2','2026-11-27','done','1')`)
	for _, p := range []string{"src/a.ts", "src/b.ts", "src/a.spec.ts", "package-lock.json", "src/legacy/x.ts"} {
		exec(t, db, `INSERT INTO files (snapshot_id, path, content_hash) VALUES ('s1', ?, 'h')`, p)
	}
	for _, p := range []string{"billing.md", "claims.md", "auth.md", "tools/gen.ts"} {
		exec(t, db, `INSERT INTO files (snapshot_id, path, content_hash) VALUES ('s2', ?, 'h')`, p)
	}
	if n, err := Sync(ctx, db); err != nil || n != 9 {
		t.Fatalf("Sync = %d, %v", n, err)
	}
	if n, err := Sync(ctx, db); err != nil || n != 0 {
		t.Fatalf("second Sync = %d, %v (want 0: roles are current)", n, err)
	}
	var role string
	if err := db.QueryRow(`SELECT role FROM files WHERE path = 'src/a.spec.ts'`).Scan(&role); err != nil || role != Test {
		t.Fatalf("stored role = %q, %v", role, err)
	}
	if _, err := SaveSettings(ctx, db, Settings{ExcludePaths: []string{"legacy"}}); err != nil {
		t.Fatal(err)
	}
	f, err := LoadFilter(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if f.RepoRole("specs") != RepoDoc || f.RepoRole("app") != RepoCode {
		t.Fatalf("repo roles = %+v", f.Repos())
	}
	checks := []struct {
		src, path, code, evidence string
	}{
		{"app", "src/a.ts", "", ""},
		{"app", "src/a.spec.ts", ReasonTest, ReasonTest},
		{"app", "package-lock.json", ReasonGenerated, ReasonGenerated},
		{"app", "src/legacy/x.ts", ReasonExcluded, ReasonExcluded},
		{"specs", "billing.md", ReasonDocRepo, ""}, // documents of a doc repository stay as evidence
		{"specs", "tools/gen.ts", ReasonDocRepo, ReasonDocRepo},
	}
	for _, c := range checks {
		if got := f.Code(c.src, c.path); got != c.code {
			t.Errorf("Code(%s, %s) = %q, want %q", c.src, c.path, got, c.code)
		}
		if got := f.Evidence(c.src, c.path); got != c.evidence {
			t.Errorf("Evidence(%s, %s) = %q, want %q", c.src, c.path, got, c.evidence)
		}
	}
	if f.SnapshotSource("s2") != "specs" {
		t.Errorf("snapshot source = %q", f.SnapshotSource("s2"))
	}
	// the settings can say otherwise
	if _, err := SaveSettings(ctx, db, Settings{RepoRoles: map[string]string{"specs": RepoCode}}); err != nil {
		t.Fatal(err)
	}
	if f, err = LoadFilter(ctx, db); err != nil || f.Code("specs", "tools/gen.ts") != "" || f.Code("app", "src/legacy/x.ts") != "" {
		t.Fatalf("after override: %v %+v", err, f.Repos())
	}
	var nilFilter *Filter
	if nilFilter.Code("specs", "a.spec.ts") != "" || nilFilter.Evidence("x", "y") != "" {
		t.Error("a nil filter keeps everything")
	}
	if !IncludeNoise(WithNoise(ctx, true)) || IncludeNoise(ctx) {
		t.Error("WithNoise")
	}
}
