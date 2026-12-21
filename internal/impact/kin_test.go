package impact

import (
	"slices"
	"testing"
)

func TestFileStem(t *testing.T) {
	for in, want := range map[string]string{
		"src/views/order/OrderDeclineView.vue": "orderdeclineview",
		"src/declines/services/declines.ts":    "declines",
		"src/api/declines.types.ts":            "declines",
		"src/declines/index.ts":                "",
		"src/api/pay.ts":                       "",
	} {
		if got := fileStem(in); got != want {
			t.Errorf("fileStem(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"declines": "decline", "address": "address", "news": "news"} {
		if got := singular(in); got != want {
			t.Errorf("singular(%q) = %q, want %q", in, got, want)
		}
	}
}

// A folded node whose file has a changed file's stem is shown; other folded
// nodes and tests stay folded.
func TestStemKin(t *testing.T) {
	seeds := []Node{{ID: "s1", Path: "src/declines/services/declines.ts"}, {ID: "s2", Path: "src/index.ts"}}
	nodes := []Node{{ID: "s3", Path: "src/orders/routes.ts", Depth: 1}}
	more := []Node{
		{ID: "s4", Path: "src/desk/triggers/declines.ts", Depth: 1},
		{ID: "s5", Path: "src/desk/triggers/orders.ts", Depth: 1},
		{ID: "s6", Path: "test/declines.ts", Depth: 1, Test: true},
		{ID: "s7", Path: "src/other/index.ts", Depth: 1},
	}
	nodes, more = stemKin(seeds, nodes, more)
	var shown, folded []string
	for _, n := range nodes {
		shown = append(shown, n.ID)
	}
	for _, n := range more {
		folded = append(folded, n.ID)
	}
	if want := []string{"s4", "s3"}; !slices.Equal(shown, want) {
		t.Errorf("shown = %v, want %v", shown, want)
	}
	if want := []string{"s5", "s6", "s7"}; !slices.Equal(folded, want) {
		t.Errorf("folded = %v, want %v", folded, want)
	}
}

// The page two imports above a reached API client, named with the client's
// stem, is a node; a page named for something else, a non-page and a page
// three imports away are not.
func TestClientPages(t *testing.T) {
	db := fixture(t, "")
	const api, list, page, other, mid1, mid2, far, notPage = 71, 72, 73, 74, 75, 76, 77, 78
	const symAPI, symPage, symOther, symFar, symNotPage = 711, 731, 741, 771, 781
	addFile(t, db, srcFE, api, "src/api/declines.ts", map[int64]string{symAPI: "fetchDeclines"})
	addFile(t, db, srcFE, list, "src/views/decline/DeclineList.vue", nil)
	addFile(t, db, srcFE, page, "src/views/decline/DeclineView.vue", map[int64]string{symPage: "DeclineView"})
	addFile(t, db, srcFE, other, "src/views/OrderView.vue", map[int64]string{symOther: "OrderView"})
	addFile(t, db, srcFE, mid1, "src/views/x/A.vue", nil)
	addFile(t, db, srcFE, mid2, "src/views/x/B.vue", nil)
	addFile(t, db, srcFE, far, "src/views/x/DeclineHistoryView.vue", map[int64]string{symFar: "DeclineHistoryView"})
	addFile(t, db, srcFE, notPage, "src/views/decline/DeclineBadge.vue", map[int64]string{symNotPage: "DeclineBadge"})
	addEdge(t, db, api, symAPI, fileRoutes, symRoute, "http", "string_match", `{"method":"POST","url":"/v1/payments/1","pattern":"/v1/payments/:id"}`)
	addEdge(t, db, list, nil, api, nil, "import", "static", `{}`)
	addEdge(t, db, page, nil, list, nil, "import", "static", `{}`)
	addEdge(t, db, other, nil, api, nil, "import", "static", `{}`)
	addEdge(t, db, notPage, nil, api, nil, "import", "static", `{}`)
	addEdge(t, db, mid1, nil, api, nil, "import", "static", `{}`)
	addEdge(t, db, mid2, nil, mid1, nil, "import", "static", `{}`)
	addEdge(t, db, far, nil, mid2, nil, "import", "static", `{}`)
	for i, r := range []struct {
		sym  int64
		path string
	}{{symPage, "/declines"}, {symOther, "/orders"}, {symFar, "/declines/history"}} {
		run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, (SELECT file_id FROM symbols WHERE id = ?), 'GET', ?, ?, 'vue-router')`, 10+i, r.sym, r.path, r.sym)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/routes.ts#payRoute"}, Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	if _, ok := nodes[sid(symAPI)]; !ok {
		t.Fatalf("the client is not reached: %v", g.Nodes)
	}
	n, ok := nodes[fid(page)]
	if !ok {
		t.Fatalf("the page is not a node: %v", g.Nodes)
	}
	if n.Via == nil || n.Via.Kind != "import" || n.Via.From != sid(symAPI) || n.Depth != 3 {
		t.Errorf("page via = %+v depth %d", n.Via, n.Depth)
	}
	for _, id := range []int64{other, far, notPage, list} {
		if _, ok := nodes[fid(id)]; ok {
			t.Errorf("file %d is a node", id)
		}
	}
}
