package impact

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func analyze(t *testing.T, in Input) Graph {
	t.Helper()
	g, err := Analyze(ctx, fixture(t, ""), in)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func want(t *testing.T, nodes map[string]Node, id string, depth int, kind, certainty string) Node {
	t.Helper()
	n, ok := nodes[id]
	if !ok {
		t.Fatalf("node %s not reached; have %v", id, keys(nodes))
	}
	if n.Depth != depth || n.Via == nil || n.Via.Kind != kind || n.Via.Certainty != certainty {
		t.Fatalf("node %s = depth %d via %+v, want depth %d %s/%s", id, n.Depth, n.Via, depth, kind, certainty)
	}
	return n
}

func keys(m map[string]Node) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestBackendFunctionReachesRouteFrontendAndComponent(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	nodes := byID(g)
	if len(g.Seeds) != 1 || g.Seeds[0].ID != sid(symCalc) || g.Seeds[0].Component != "결제" {
		t.Fatalf("seeds = %+v", g.Seeds)
	}
	route := want(t, nodes, sid(symRoute), 1, "call_resolved", "static")
	want(t, nodes, fid(fileRoutes), 1, "import", "static")
	want(t, nodes, fid(fileLoader), 1, "import", "static")
	legacy := want(t, nodes, sid(symLegacy), 1, "call_name_only", "name_only")
	fetch := want(t, nodes, sid(symFetch), 2, "http", "string_match")
	want(t, nodes, sid(symPage), 3, "call_resolved", "static")
	want(t, nodes, fid(filePage), 3, "import", "static")
	if !(route.Score > fetch.Score && fetch.Score > legacy.Score) {
		t.Errorf("scores route %.3f > http %.3f > name_only %.3f expected", route.Score, fetch.Score, legacy.Score)
	}
	if !fetch.Via.Cross || fetch.Via.Detail != "POST /v1/payments/${id} → /v1/payments/:id" {
		t.Errorf("http via = %+v", fetch.Via)
	}
	if _, ok := nodes[sid(symWrite)]; ok {
		t.Error("callee writePayment must not be affected by a change of its caller")
	}
	if len(g.Coupled) != 1 || g.Coupled[0].Path != "src/pay/constants.ts" || g.Coupled[0].StaticAlso || g.Coupled[0].Source != "shop-backend" {
		t.Errorf("coupled = %+v", g.Coupled)
	}
	if g.Unseen.Counts["dynamic_import"] != 1 || len(g.Unseen.Items) != 1 || g.Unseen.Items[0].Path != "src/loader.ts" {
		t.Errorf("unseen = %+v", g.Unseen)
	}
	if len(g.Tests.Files) != 2 || len(g.Tests.Untested) != 0 {
		t.Errorf("tests = %+v", g.Tests)
	}
	if g.Stats.CrossSources != 2 || g.Stats.ByCertainty["string_match"] != 1 {
		t.Errorf("stats = %+v", g.Stats)
	}
}

func TestDepthLimit(t *testing.T) {
	def := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	for _, n := range def.Nodes {
		if n.Depth > DefaultDepth {
			t.Errorf("default walk reached %s at depth %d (> %d)", n.ID, n.Depth, DefaultDepth)
		}
	}
	if _, ok := byID(def)[sid(symFetch)]; !ok {
		t.Error("default depth should still reach the frontend http caller at depth 2")
	}
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"shop-backend:src/pay/service.ts#calcDiscount"}, Depth: 1})
	for _, n := range g.Nodes {
		if n.Depth > 1 || n.Source != "shop-backend" && n.Via.Kind != "call_name_only" {
			t.Errorf("depth 1 walk reached %s at depth %d", n.ID, n.Depth)
		}
	}
}

func TestUtilitiesTypeCrossesSubmoduleIntoFrontendAndBackend(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"shop-utilities:src/types/payment.ts#Payment"}})
	nodes := byID(g)
	be := want(t, nodes, fid(fileService), 1, "submodule", "static")
	fe := want(t, nodes, fid(fileAPI), 1, "submodule", "static")
	if !be.Via.Cross || !fe.Via.Cross || be.Source != "shop-backend" || fe.Source != "shop-frontend" {
		t.Errorf("submodule nodes = %+v / %+v", be, fe)
	}
	want(t, nodes, sid(symRoute), 2, "call_resolved", "static")
	if g.Stats.Sources != 3 {
		t.Errorf("sources = %d, want 3", g.Stats.Sources)
	}
}

func TestSameTableUsers(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, SymbolIDs: []int64{symWrite}})
	nodes := byID(g)
	read := want(t, nodes, sid(symRead), 1, "db_shared", "static")
	calc := want(t, nodes, sid(symCalc), 1, "call_resolved", "static")
	if read.Score >= calc.Score || read.Via.Detail != "select payments" {
		t.Errorf("shared table %+v (score %.3f) vs direct call %.3f", read.Via, read.Score, calc.Score)
	}
	g = analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/schema.ts#payments"}})
	nodes = byID(g)
	want(t, nodes, sid(symWrite), 1, "db", "static")
	want(t, nodes, sid(symRead), 1, "db", "static")
}

func TestBadTargets(t *testing.T) {
	_, err := Analyze(ctx, fixture(t, ""), Input{Kind: KindSymbols, Targets: []string{"src/nope.ts#x", "src/pay/service.ts#nope"}})
	if !errors.Is(err, ErrBadInput) {
		t.Fatalf("err = %v, want ErrBadInput", err)
	}
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts", "src/nope.ts"}})
	if len(g.Seeds) != 1 || g.Seeds[0].ID != fid(fileService) || len(g.Notes) != 1 || !strings.Contains(g.Notes[0], "src/nope.ts") {
		t.Errorf("seeds %+v notes %v", g.Seeds, g.Notes)
	}
	if err := (Input{Kind: KindDiff, Source: "x", Base: "--output=/tmp/x", Head: "HEAD"}).Validate(); !errors.Is(err, ErrBadInput) {
		t.Errorf("option-like revision accepted: %v", err)
	}
}

func TestPredictionDiff(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	d := ComparePrediction("PayPage, 결제 화면\nroutes", g)
	if len(d.Hits) != 2 || d.Hits[0].Text != "PayPage" || d.Hits[1].Text != "routes" {
		t.Fatalf("hits = %+v", d.Hits)
	}
	if len(d.Extra) != 1 || d.Extra[0] != "결제 화면" {
		t.Errorf("extra = %v", d.Extra)
	}
	for _, m := range d.Missed {
		if strings.HasSuffix(m, "routes.ts") {
			t.Errorf("named file listed as missed: %v", d.Missed)
		}
	}
	if len(d.Missed) == 0 {
		t.Error("missed should list unnamed depth-1 files")
	}
}

func TestAskPeopleRanksOwnersOfAffectedFiles(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	var got []string
	for _, p := range g.AskPeople {
		got = append(got, fmt.Sprintf("%s %.3f %d", p.DisplayName, p.Share, p.Files))
	}
	want := "Bob 0.433 2|Alice 0.367 2|Carol 0.200 1"
	if strings.Join(got, "|") != want || g.AskPeople[0].IdentityID != "ID_bob" || g.AskPeople[0].Window != "365d" {
		t.Errorf("askPeople = %v, want %s", got, want)
	}
	g = analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/util/legacy.ts"}})
	if len(g.AskPeople) != 0 {
		t.Errorf("no owners expected, got %+v", g.AskPeople)
	}
}

func withTrim(t *testing.T, r TrimRules) {
	t.Helper()
	old := Trim
	Trim = r
	t.Cleanup(func() { Trim = old })
}

func TestTrimFoldsInsteadOfDropping(t *testing.T) {
	all := analyze(t, Input{Kind: KindSymbols, SymbolIDs: []int64{symRead}})
	if len(all.More) != 0 {
		t.Fatalf("default rules fold %d nodes", len(all.More))
	}

	// The changed code only reads the table; the other user writes it → kept.
	withTrim(t, TrimRules{ExpandShared: true, FoldReadOnly: true})
	g := analyze(t, Input{Kind: KindSymbols, SymbolIDs: []int64{symRead}})
	want(t, byID(g), sid(symWrite), 1, "db_shared", "static")

	// A table with more users than the cap is common: its users are folded, not lost.
	withTrim(t, TrimRules{ExpandShared: true, MaxTableUsers: 1})
	g = analyze(t, Input{Kind: KindSymbols, SymbolIDs: []int64{symRead}})
	if _, shown := byID(g)[sid(symWrite)]; shown {
		t.Fatal("common-table user still shown")
	}
	more := map[string]Node{}
	for _, n := range g.More {
		more[n.ID] = n
	}
	if n, ok := more[sid(symWrite)]; !ok || n.Via.Kind != "db_shared" || g.Stats.Folded != len(g.More) {
		t.Fatalf("more = %+v, stats %+v", g.More, g.Stats)
	}
	if len(g.Nodes)+len(g.More) != len(all.Nodes) {
		t.Fatalf("shown %d + folded %d != %d before", len(g.Nodes), len(g.More), len(all.Nodes))
	}

	// A score floor folds the weak tail; together it is the same set as before.
	withTrim(t, TrimRules{ExpandShared: true, MinScore: 0.5})
	g = analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	base := func() Graph {
		withTrim(t, TrimRules{ExpandShared: true})
		return analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	}()
	for _, n := range g.Nodes {
		if n.Score < 0.5 {
			t.Errorf("shown %s with score %.2f", n.ID, n.Score)
		}
	}
	if len(g.More) == 0 || len(g.Nodes)+len(g.More) != len(base.Nodes) {
		t.Fatalf("shown %d + folded %d, before %d", len(g.Nodes), len(g.More), len(base.Nodes))
	}
}

func TestTrimHoldsSharedTableWalk(t *testing.T) {
	withTrim(t, TrimRules{ExpandShared: false})
	g := analyze(t, Input{Kind: KindSymbols, SymbolIDs: []int64{symWrite}, Depth: 3})
	read := want(t, byID(g), sid(symRead), 1, "db_shared", "static")
	for _, n := range g.Nodes {
		if n.Via != nil && n.Via.From == read.ID {
			t.Errorf("%s reached from a shared-table node is shown", n.ID)
		}
	}
}

// addCodeFiles adds n indexed code files (plus non-code and excluded ones,
// which must not count) to the backend snapshot.
func addCodeFiles(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	run(t, db, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?)
		INSERT INTO files (snapshot_id, path, lang, lines, content_hash) SELECT 'SNAP_'||?, 'gen/f'||i||'.ts', 'typescript', 1, 'g'||i FROM k`, n, srcBE)
	run(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('SNAP_'||?, 'README.md', 'markdown', 1, 'md')`, srcBE)
	run(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash, excluded_reason) VALUES ('SNAP_'||?, 'dist/x.js', 'javascript', 1, 'ex', 'generated')`, srcBE)
}

func TestTableCapFollowsWorkspaceSize(t *testing.T) {
	withTrim(t, TrimRules{ExpandShared: true, TableUsersShare: 0.0061, TableUsersFloor: 20})
	for _, c := range []struct{ files, cap int }{{0, 20}, {1000, 20}, {12321, 75}, {40000, 244}} {
		db := fixture(t, "")
		if c.files > 0 {
			addCodeFiles(t, db, c.files)
		}
		w, err := newWalker(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := w.tableUserCap(); err != nil || got != c.cap {
			t.Errorf("%d code files: cap %d (%v), want %d", c.files, got, err, c.cap)
		}
	}
	// A fixed cap overrides the share.
	withTrim(t, TrimRules{MaxTableUsers: 5, TableUsersShare: 0.0061, TableUsersFloor: 20})
	if got := Trim.tableCap(12321); got != 5 {
		t.Errorf("fixed cap = %d, want 5", got)
	}
}

// Input.Couplings replaces the couplings table (the self-check harness
// counts co-change as of a PR's merge); the table's thresholds still apply.
func TestCouplingLookupReplacesTable(t *testing.T) {
	var asked []string
	lookup := func(support int) CouplingLookup {
		return func(subject string) ([]CouplingRow, error) {
			asked = append(asked, subject)
			return []CouplingRow{{Other: srcBE + ":src/pay/constants.ts", Support: support, Confidence: 0.5}}, nil
		}
	}
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Couplings: lookup(4)})
	if len(g.Coupled) != 1 || g.Coupled[0].Path != "src/pay/constants.ts" || g.Coupled[0].Support != 4 {
		t.Fatalf("coupled = %+v (want the lookup's support 4, not the table's 6)", g.Coupled)
	}
	if len(asked) != 1 || asked[0] != srcBE+":src/pay/service.ts" {
		t.Fatalf("asked = %v", asked)
	}
	if g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Couplings: lookup(couplingMinSupport - 1)}); len(g.Coupled) != 0 {
		t.Fatalf("below the minimum support: coupled = %+v", g.Coupled)
	}
}
