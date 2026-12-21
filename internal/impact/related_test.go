package impact

import (
	"database/sql"
	"fmt"
	"testing"
)

// relatedFixture adds: routes.ts also imports validate.ts (a sibling of
// service.ts), refund.ts also imports repo.ts (a co-dependent of
// service.ts), service.ts imports a hub (util.ts, used by 51 other files),
// and constants.ts has a test by name only.
func relatedFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	files := map[int64]string{19: "src/pay/validate.ts", 20: "src/pay/refund.ts", 40: "src/lib/util.ts", 41: "src/pay/constants.test.ts"}
	for i := int64(0); i <= relHubLimit; i++ {
		files[1000+i] = fmt.Sprintf("src/many/m%d.ts", i)
	}
	for id, p := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 5, 'hx')`, id, p)
	}
	imp := func(from, to int64) {
		run(t, db, `INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty) VALUES ('g', ?, ?, 'import', 'static')`, from, to)
	}
	imp(fileRoutes, 19)
	imp(20, fileRepo)
	imp(fileService, 40)
	for i := int64(0); i <= relHubLimit; i++ {
		imp(1000+i, 40)
	}
}

func relatedByID(t *testing.T, g Graph) map[string]Node {
	t.Helper()
	out := map[string]Node{}
	for _, n := range g.Related {
		if n.Via == nil || n.Via.Certainty != "related" || n.Score >= 0.24 {
			t.Errorf("related node %s must be low-certainty below name_only: %+v score %.2f", n.ID, n.Via, n.Score)
		}
		out[n.ID] = n
	}
	return out
}

func TestRelatedSiblingsCoDependentsAndTestPairs(t *testing.T) {
	db := fixture(t, "")
	relatedFixture(t, db)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	rel := relatedByID(t, g)
	if n, ok := rel["f19"]; !ok || n.Via.Kind != relSibling || n.Via.Detail != "src/pay/routes.ts" {
		t.Errorf("sibling validate.ts = %+v (related %v)", n, keys(rel))
	}
	if n, ok := rel["f20"]; !ok || n.Via.Kind != relCoDep || n.Via.Detail != "src/pay/repo.ts" {
		t.Errorf("co-dependent refund.ts = %+v", n)
	}
	for id := range rel {
		if id >= "f1000" && id <= "f1050" {
			t.Errorf("users of a hub must not relate: %s", id)
		}
	}
	for _, n := range append(g.Nodes, g.Uses...) {
		if _, dup := rel[fid(n.FileID)]; dup {
			t.Errorf("related repeats a known file %s", n.Path)
		}
	}
	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/constants.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := relatedByID(t, g)["f41"]; !ok || n.Via.Kind != relTest {
		t.Errorf("test of constants.ts = %+v", n)
	}
	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/constants.test.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := relatedByID(t, g)[fid(fileConst)]; !ok || n.Via.Kind != relTest {
		t.Errorf("target of constants.test.ts = %+v", n)
	}
}

// TestTestsStoryDoesNotCover: a story or a mock that reaches a seed is listed
// with the tests but does not make the seed tested; a spec does.
func TestTestsStoryDoesNotCover(t *testing.T) {
	seedA := Node{ID: "a", Path: "src/a.ts"}
	seedB := Node{ID: "b", Path: "src/b.ts"}
	nodes := []Node{
		{ID: "as", Path: "src/a.stories.ts", Test: true, Via: &Via{From: "a"}},
		{ID: "bm", Path: "src/mocks/b.ts", Test: true, Via: &Via{From: "b"}},
		{ID: "bs", Path: "src/b.spec.ts", Test: true, Via: &Via{From: "b"}},
	}
	got := tests([]Node{seedA, seedB}, nodes, nil)
	if len(got.Files) != 3 {
		t.Errorf("files = %d, want 3", len(got.Files))
	}
	if len(got.Untested) != 1 || got.Untested[0] != "a" {
		t.Errorf("untested = %v, want [a]", got.Untested)
	}
}

// TestTestsDocsAreNotUntested: a changed document or config is not code that
// wants a test, so it is never listed as untested.
func TestTestsDocsAreNotUntested(t *testing.T) {
	seeds := []Node{
		{ID: "doc", Path: "docs/VISION.md"},
		{ID: "cfg", Path: "package.json"},
		{ID: "dict", Path: "web/src/shared/i18n/dict/today.ts"},
		{ID: "code", Path: "internal/store/seed.go"},
	}
	got := tests(seeds, nil, nil)
	if len(got.Untested) != 1 || got.Untested[0] != "code" {
		t.Errorf("untested = %v, want [code]", got.Untested)
	}
}
