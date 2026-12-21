package impact

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

// addFile adds a file (and its symbols "path#name", function unless the name
// is a component) to a fixture source snapshot.
func addFile(t *testing.T, db *sql.DB, src string, id int64, path string, syms map[int64]string) {
	t.Helper()
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 20, ?)`, id, "SNAP_"+src, path, fmt.Sprint("h", id))
	run(t, db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", id), strings.Repeat("x\n", 20))
	for sym, name := range syms {
		kind := "function"
		if strings.HasSuffix(path, ".vue") {
			kind = "component"
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, 1, 10, 1, 'x')`,
			sym, id, kind, name, path+"#"+name)
	}
}

func addEdge(t *testing.T, db *sql.DB, fromFile int64, fromSym any, toFile int64, toSym any, kind, certainty, detail string) {
	t.Helper()
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, ?, 1, ?)`,
		fromSym, fromFile, toSym, toFile, kind, certainty, detail)
}

// TestCarriedFileIsNotWalked: a hooks file that imports the changed function
// by name, and whose hook calling it is reached, is not walked on as a whole
// — the importer of its other hook is not affected; the importer of the hook
// that calls the change is (through the hook).
func TestCarriedFileIsNotWalked(t *testing.T) {
	db := fixture(t, "")
	const hooks, usesCalc, usesOther = 41, 42, 43
	const useCalc, useOther = 411, 412
	addFile(t, db, srcBE, hooks, "src/pay/hooks.ts", map[int64]string{useCalc: "useCalc", useOther: "useOther"})
	addFile(t, db, srcBE, usesCalc, "src/screens/calc.ts", nil)
	addFile(t, db, srcBE, usesOther, "src/screens/other.ts", nil)
	addEdge(t, db, hooks, nil, fileService, nil, "import", "static", `{"spec":"./service","names":["calcDiscount"],"symbols":["src/pay/service.ts#calcDiscount"]}`)
	addEdge(t, db, hooks, useCalc, fileService, symCalc, "call_resolved", "static", `{}`)
	addEdge(t, db, usesCalc, nil, hooks, nil, "import", "static", `{"spec":"../pay/hooks","names":["useCalc"],"symbols":["src/pay/hooks.ts#useCalc"]}`)
	addEdge(t, db, usesOther, nil, hooks, nil, "import", "static", `{"spec":"../pay/hooks","names":["useOther"],"symbols":["src/pay/hooks.ts#useOther"]}`)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	want(t, nodes, fid(hooks), 1, "import", "static")
	want(t, nodes, sid(useCalc), 1, "call_resolved", "static")
	want(t, nodes, fid(usesCalc), 2, "import", "static")
	if n, ok := nodes[fid(usesOther)]; ok {
		t.Errorf("the importer of another hook is listed: %+v", n)
	}
}

// TestPartsSharedUsesAndForks: a reached screen's own template children are
// its parts (a widget every screen renders is not); a function the change
// calls with callers on its paths is a shared use; a predicate it calls, with
// a table its file writes, and an update of a table it inserts into are forks.
func TestPartsSharedUsesAndForks(t *testing.T) {
	db := fixture(t, "")
	const calc, button, vip, fix = 51, 52, 53, 54
	const symCalcPart, symButton, symIsVip, symAppendVip, symFix = 511, 521, 531, 532, 541
	addFile(t, db, srcFE, calc, "src/pages/PayPageCalculator.vue", map[int64]string{symCalcPart: "PayPageCalculator"})
	addFile(t, db, srcFE, button, "src/ui/Button.vue", map[int64]string{symButton: "Button"})
	addEdge(t, db, filePage, symPage, calc, symCalcPart, "import", "static", `{"form":"template","tag":"PayPageCalculator"}`)
	addEdge(t, db, filePage, symPage, button, symButton, "import", "static", `{"form":"template","tag":"Button"}`)
	for i := int64(0); i < partsFanIn; i++ { // Button is rendered by partsFanIn+1 files
		f := 60 + i
		addFile(t, db, srcFE, f, fmt.Sprintf("src/pages/Other%d.vue", i), nil)
		addEdge(t, db, f, nil, button, symButton, "import", "static", `{"form":"template","tag":"Button"}`)
	}
	// writePayment is also called by the route, the legacy helper (both
	// reached) and the report (not reached).
	for _, c := range [][2]int64{{fileRoutes, symRoute}, {fileLegacy, symLegacy}, {fileRead, symRead}} {
		addEdge(t, db, c[0], c[1], fileRepo, symWrite, "call_resolved", "static", `{}`)
	}
	addFile(t, db, srcBE, vip, "src/pay/vip.ts", map[int64]string{symIsVip: "isVip", symAppendVip: "appendVipUsage"})
	addEdge(t, db, fileService, symCalc, vip, symIsVip, "call_resolved", "static", `{}`)
	addEdge(t, db, fileService, symCalc, vip, symAppendVip, "call_resolved", "static", `{}`)
	addEdge(t, db, vip, symAppendVip, fileSchema, symTable, "db", "string_match", `{"op":"insert","table":"vip_ledger"}`)
	addFile(t, db, srcBE, fix, "src/report/fix.ts", map[int64]string{symFix: "fixPayments"})
	addEdge(t, db, fix, symFix, fileSchema, symTable, "db", "string_match", `{"op":"update","table":"payments"}`)

	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Parts) != 1 || g.Parts[0].ID != sid(symCalcPart) || g.Parts[0].Via.Kind != "template" || g.Parts[0].Via.From != sid(symPage) && g.Parts[0].Via.From != fid(filePage) {
		t.Errorf("parts = %+v", g.Parts)
	}
	if len(g.SharedUses) != 1 || g.SharedUses[0].Node.ID != sid(symWrite) || g.SharedUses[0].Callers != 3 || g.SharedUses[0].Reached != 2 {
		t.Fatalf("shared uses = %+v", g.SharedUses)
	}
	if ex := g.SharedUses[0].Examples; len(ex) != 3 || ex[2].ID != sid(symRead) {
		t.Errorf("examples (reached first) = %+v", ex)
	}
	if len(g.Forks) != 1 || g.Forks[0].Kind != ForkValueBranch || g.Forks[0].Subject != "isVip" || len(g.Forks[0].Nodes) != 2 ||
		g.Forks[0].Nodes[1].ID != sid(symAppendVip) || !strings.Contains(g.Forks[0].Nodes[1].Via.Detail, "vip_ledger") {
		t.Errorf("forks = %+v", g.Forks)
	}

	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/repo.ts#writePayment"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Forks) != 1 || g.Forks[0].Kind != ForkRewrite || g.Forks[0].Subject != "payments" || len(g.Forks[0].Nodes) != 1 || g.Forks[0].Nodes[0].ID != sid(symFix) {
		t.Errorf("rewrite forks = %+v", g.Forks)
	}
}

// TestPackNodesTakesTurns: a layer with many nodes does not fill the pack —
// every layer gives its best node in turn, a file node whose symbol is listed
// is left out, and the picks keep the result order.
func TestPackNodesTakesTurns(t *testing.T) {
	g := Graph{Seeds: []Node{{ID: "s1", SourceID: "BE", Path: "src/schema.ts"}}}
	for i := range 70 {
		g.Nodes = append(g.Nodes, Node{ID: fmt.Sprintf("s%d", 100+i), SymbolID: int64(100 + i), FileID: int64(100 + i), SourceID: "BE", Component: "desk", Path: fmt.Sprintf("src/desk/a%02d.ts", i), Depth: 1, Score: 0.48, Via: &Via{From: "s1", Kind: "db", Certainty: "string_match"}})
	}
	g.Nodes = append(g.Nodes,
		Node{ID: "f300", FileID: 300, SourceID: "BE", Component: "record", Path: "src/record/x.ts", Depth: 1, Score: 0.8, Via: &Via{From: "s1", Kind: "import", Certainty: "static"}},
		Node{ID: "s301", SymbolID: 301, FileID: 300, SourceID: "BE", Component: "record", Path: "src/record/x.ts", Depth: 1, Score: 0.8, Via: &Via{From: "s1", Kind: "call_resolved", Certainty: "static"}},
		Node{ID: "s400", SymbolID: 400, FileID: 400, SourceID: "BE", Component: "crm", Path: "src/crm/y.ts", Depth: 1, Score: 0.24, Via: &Via{From: "s1", Kind: "db_shared", Certainty: "string_match"}},
		Node{ID: "s401", SymbolID: 401, FileID: 401, SourceID: "BE", Component: "crm", Path: "src/crm/z.ts", Depth: 2, Score: 0.19, Via: &Via{From: "s400", Kind: "call_resolved", Certainty: "static"}},
		Node{ID: "s402", SymbolID: 402, FileID: 402, SourceID: "BE", Component: "crm", Path: "src/crm/w.ts", Depth: 2, Score: 0.38, Via: &Via{From: "s100", Kind: "call_resolved", Certainty: "static"}},
	)
	got := packNodes(g, 10)
	ids := map[string]bool{}
	last := -1
	index := map[string]int{}
	for i, n := range g.Nodes {
		index[n.ID] = i
	}
	for _, n := range got {
		ids[n.ID] = true
		if index[n.ID] < last {
			t.Errorf("picks out of result order: %v", got)
		}
		last = index[n.ID]
	}
	if len(got) != 10 || !ids["s301"] || ids["f300"] || !ids["s400"] || !ids["s401"] || !ids["s402"] {
		t.Errorf("picked %v", ids)
	}
	if packLayer(g.Nodes[len(g.Nodes)-2], map[string]Node{"s400": g.Nodes[72]}) == packLayer(g.Nodes[len(g.Nodes)-1], map[string]Node{"s100": g.Nodes[0]}) {
		t.Error("callers of a shared-table user and of a table reader share a layer")
	}
}

// TestPackAddsPartsAndSharedUses: parts and shared uses are cited with what
// they are, a caller cited twice only once.
func TestPackAddsPartsAndSharedUses(t *testing.T) {
	seed := Node{ID: "s1", Source: "be", Path: "src/v2/receipts.ts", Symbol: "src/v2/receipts.ts#createReceipts"}
	screen := Node{ID: "s2", Source: "fe", Path: "src/CheckOut.vue", Symbol: "src/CheckOut.vue#CheckOut", Depth: 2, Via: &Via{From: "s1", Kind: "import", Certainty: "static"}}
	caller := Node{ID: "s5", Source: "be", Path: "src/details.ts", Symbol: "src/details.ts#patchDetail", Via: &Via{Kind: "call_resolved", Certainty: "static"}}
	g := Graph{Seeds: []Node{seed}, Nodes: []Node{screen},
		Parts: []Node{{ID: "s3", Source: "fe", Path: "src/CheckOutCalculator.vue", Symbol: "src/CheckOutCalculator.vue#CheckOutCalculator", Via: &Via{From: "s2", Kind: "template", Certainty: "static"}}},
		SharedUses: []SharedUse{
			{Node: Node{ID: "s4", Source: "be", Path: "src/chart.ts", Symbol: "src/chart.ts#putUnpaidAmount", Via: &Via{Kind: "call_resolved", Certainty: "static"}}, Callers: 12, Reached: 10, Examples: []Node{caller}},
			{Node: Node{ID: "s6", Source: "be", Path: "src/prepaid.ts", Symbol: "src/prepaid.ts#lockChart", Via: &Via{Kind: "call_resolved", Certainty: "static"}}, Callers: 10, Reached: 10, Examples: []Node{caller}},
		}}
	text := pack(g, outlang.KO).pack.Format()
	for _, s := range []string{"[화면 구성 요소 · fe/src/CheckOut.vue#CheckOut 가 그림] fe/src/CheckOutCalculator.vue#CheckOutCalculator",
		"[변경 코드가 부름 · 다른 12곳도 부름, 그중 10곳은 이 결과 안] be/src/chart.ts#putUnpaidAmount", "[be/src/chart.ts#putUnpaidAmount 를 함께 부름] be/src/details.ts#patchDetail"} {
		if !strings.Contains(text, s) {
			t.Errorf("pack lacks %q:\n%s", s, text)
		}
	}
	if strings.Count(text, "be/src/details.ts#patchDetail") != 1 {
		t.Errorf("a caller of two shared uses is cited twice:\n%s", text)
	}
}

// TestAddForks: fork candidates join the evidence with what each one is, and
// the prompt names their refs for "decide"; no forks, no line.
func TestAddForks(t *testing.T) {
	g := Graph{Seeds: []Node{{ID: "s1", Source: "be", Path: "src/v2/receipts.ts"}}}
	p := pack(g, outlang.KO)
	if got := addForks(p, nil, outlang.KO); got != "" {
		t.Errorf("no forks: %q", got)
	}
	n := p.pack.Len()
	forks := []Fork{
		{Kind: ForkValueBranch, Subject: "is선수금결제수단", Nodes: []Node{
			{ID: "s7", Source: "be", Path: "src/prepaid.ts", Symbol: "src/prepaid.ts#is선수금결제수단", Via: &Via{Kind: "call_resolved", Certainty: "static"}},
			{ID: "s8", Source: "be", Path: "src/prepaid.ts", Symbol: "src/prepaid.ts#appendPrepaidUsage", Via: &Via{Kind: "db", Certainty: "string_match", Detail: "insert/update 선수금거래내역"}}}},
		{Kind: ForkRewrite, Subject: "수금상세", Nodes: []Node{{ID: "s9", Source: "be", Path: "src/documents.ts", Symbol: "src/documents.ts#patchDeductionExclusion", Via: &Via{Kind: "db", Certainty: "string_match", Detail: "update 수금상세"}}}},
	}
	line := addForks(p, forks, outlang.KO)
	if p.pack.Len() != n+3 {
		t.Fatalf("pack len %d, want %d", p.pack.Len(), n+3)
	}
	if !strings.Contains(line, "E2, E3, E4") || !strings.Contains(line, `"decide"`) {
		t.Errorf("prompt line = %q", line)
	}
	text := p.pack.Format()
	for _, s := range []string{"[갈림길 후보 · 변경 코드가 `is선수금결제수단` 를 부름: 기존 값 하나가 따로 가는 분기]", "[갈림길 후보 · `is선수금결제수단` 옆에서 그 값만의 표에 씀] be/src/prepaid.ts#appendPrepaidUsage (insert/update 선수금거래내역)",
		"[갈림길 후보 · 변경 코드가 넣는 수금상세 행을 나중에 고쳐 씀] be/src/documents.ts#patchDeductionExclusion (update 수금상세)"} {
		if !strings.Contains(text, s) {
			t.Errorf("pack lacks %q:\n%s", s, text)
		}
	}
	if !strings.Contains(answerSystem, `"decide"`) {
		t.Error("the answer contract has no decide section")
	}
}
