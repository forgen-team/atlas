package ask

import (
	"fmt"
	"strings"
	"testing"
)

// A footer two template levels under a page: the climb reaches the page a
// client route renders, then the route table's line (a nested route's
// path) and the menu entry linking the path above it (no entry links the
// page's own path). A story importing the inbox is not a screen and is not
// climbed; the page's own users (the router) are not climbed past.
func TestPages(t *testing.T) {
	d := openDB(t)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	run(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('SRCP', ?, 'git', 'web', '{}')`, ws)
	run(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('SNAPP', 'SRCP', 'abc', '2026-01-02T00:00:00Z', '1', 'done')`)
	router := "export const routes = [\n  {\n    path: '/bill',\n    children: [\n      { path: 'review', component: () => import('../views/bill/BillPage.vue') },\n    ],\n  },\n]\n"
	menu := "export const menu = [\n  { id: 1, label: 'Home', href: '/' },\n  { id: 2, label: 'Bills', href: '/bill' },\n]\n"
	files := []struct {
		id         int64
		path, text string
	}{
		{701, "src/views/bill/BillFooter.vue", "<template><button /></template>\n"},
		{702, "src/views/bill/BillInbox.vue", "<template><BillFooter /></template>\n"},
		{703, "src/views/bill/BillPage.vue", "<template><BillInbox /></template>\n"},
		{704, "src/router/index.ts", router},
		{706, "src/constants/menu.ts", menu},
		{708, "src/views/bill/BillInbox.stories.ts", "import BillInbox from './BillInbox.vue'\n"},
	}
	for _, f := range files {
		run(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAPP', ?, 'ts', 10, ?)`, f.id, f.path, fmt.Sprint("hp", f.id))
		run(`INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("hp", f.id), f.text)
	}
	run(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (7031, 703, 'component', 'BillPage', 'src/views/bill/BillPage.vue#BillPage', 1, 1, 1, 'x')`)
	run(`INSERT INTO routes (file_id, method, path_pattern, handler_symbol, framework) VALUES (704, 'GET', '/bill/review', 7031, 'vue-router')`)
	run(`INSERT INTO ui_labels (file_id, kind, path, label, grp, line) VALUES (706, 'menu', '/bill', 'Bills', NULL, 3)`)
	for _, e := range []struct {
		from, to int64
		form     string
	}{{702, 701, "template"}, {703, 702, "template"}, {704, 703, "dynamic"}, {708, 702, "static"}} {
		run(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json) VALUES ('g', ?, ?, 'import', 'static', ?)`, e.from, e.to, `{"form":"`+e.form+`"}`)
	}
	a := &around{s: searcher{db: d, ws: ws}, ctx: ctx, snaps: map[string]string{"web": "SNAPP"}, known: map[string]bool{}, cands: map[string]*aroundCand{}, text: map[int64][]string{}}
	root := aroundFile{701, "SNAPP", "src/views/bill/BillFooter.vue"}
	if err := a.pages(prioEntry, []aroundFile{root}, map[int64]bool{701: true}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range a.places() {
		got = append(got, fmt.Sprintf("%s:%s:%d", p.Kind, p.Path, p.Line))
	}
	want := []string{"entry:src/views/bill/BillPage.vue:0", "entry:src/router/index.ts:5", "entry:src/constants/menu.ts:3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("pages %v, want %v", got, want)
	}
	// the senders' page climb (routedPage) finds the same page, and a page
	// a router imports statically: the client route renders it
	run(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (709, 'SNAPP', 'src/views/report/ReportPage.vue', 'ts', 10, 'hp709'), (710, 'SNAPP', 'src/views/report/ReportChart.vue', 'ts', 10, 'hp710')`)
	run(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (7091, 709, 'component', 'ReportPage', 'src/views/report/ReportPage.vue#ReportPage', 1, 1, 1, 'x')`)
	run(`INSERT INTO routes (file_id, method, path_pattern, handler_symbol, framework) VALUES (704, 'GET', '/report', 7091, 'vue-router')`)
	for _, e := range [][2]any{{709, 710}, {704, 709}} {
		form := "template"
		if e[0] == 704 {
			form = "static"
		}
		run(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json) VALUES ('g', ?, ?, 'import', 'static', ?)`, e[0], e[1], `{"form":"`+form+`"}`)
	}
	s := searcher{db: d, ws: ws}
	for from, want := range map[int64]string{701: "src/views/bill/BillPage.vue", 710: "src/views/report/ReportPage.vue", 706: ""} {
		if got, err := s.routedPage(ctx, from, map[int64]bool{from: true}, 0); err != nil || got != want {
			t.Errorf("routedPage(%d) = %q, %v; want %q", from, got, err, want)
		}
	}
}

func TestRouteLine(t *testing.T) {
	src := lines(`
const routes = [
  { path: '/bill/review', component: A },
  { path: '/bill', children: [{ path: 'review', component: B }] },
]`)
	if got := routeLine(src, "/bill/review"); got != 2 {
		t.Fatalf("full path line %d, want 2", got)
	}
	if got := routeLine(src[2:], "/bill/review"); got != 1 {
		t.Fatalf("nested path line %d, want 1", got)
	}
	if got := routeLine(src, "/none"); got != 0 {
		t.Fatalf("missing path line %d", got)
	}
	if parentPath("/a/b") != "/a" || parentPath("/a") != "" {
		t.Fatal("parentPath")
	}
}
