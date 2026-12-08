package impact

import "testing"

// TestSymbolSeedImportFilter: import edges into a changed symbol's file are
// kept "static" only when they take its name; an edge without names (an
// extraction before Version 9) or one using the module whole is kept as
// file_import; one taking other names is left out. A file target keeps all.
func TestSymbolSeedImportFilter(t *testing.T) {
	db := fixture(t, "")
	const legacy, open, other = 91, 92, 93
	for _, f := range []struct {
		id   int64
		path string
	}{{legacy, "src/legacy-import.ts"}, {open, "src/open-import.ts"}, {other, "src/other-import.ts"}} {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 5, 'h0')`, f.id, f.path)
	}
	for _, e := range []struct {
		from   int64
		detail string
	}{{legacy, `{"spec":"./pay/service"}`}, {open, `{"spec":"./pay/service","names":[],"open":true}`}, {other, `{"spec":"./pay/service","names":["RATE"],"symbols":["src/pay/service.ts#RATE"]}`}} {
		run(t, db, `INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, 'import', 'static', 1, ?)`, e.from, fileService, e.detail)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	want(t, nodes, fid(fileRoutes), 1, "import", "static")
	want(t, nodes, fid(legacy), 1, "import", CertaintyFileImport)
	want(t, nodes, fid(open), 1, "import", CertaintyFileImport)
	if n, ok := nodes[fid(other)]; ok {
		t.Errorf("an import of RATE only is listed: %+v", n)
	}
	if g.Stats.ByCertainty[CertaintyFileImport] != 2 {
		t.Errorf("by certainty = %v", g.Stats.ByCertainty)
	}

	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	nodes = byID(g)
	for _, id := range []int64{legacy, open, other} {
		want(t, nodes, fid(id), 1, "import", "static")
	}
}
