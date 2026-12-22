package changes

import (
	"strings"
	"testing"
	"time"
)

func breakList(list []Break) string {
	var out []string
	for _, b := range list {
		s := b.Kind + " " + b.Change + " " + b.Name
		if b.To != "" {
			s += " → " + b.To
		}
		out = append(out, s+" @"+b.File)
	}
	return strings.Join(out, "\n")
}

// TestCompareStructure: routes, tables, columns and exported names taken
// away are breaking; ones under a new path or name are renamed; additions
// and names moved to another file are not breaking.
func TestCompareStructure(t *testing.T) {
	before := structure{
		routes: []routeDef{
			{method: "GET", path: "/orders", framework: "fastify", file: "src/orders.ts", handler: "src/orders.ts#list", line: 3},
			{method: "POST", path: "/orders", framework: "fastify", file: "src/orders.ts", handler: "src/orders.ts#create", line: 9},
			{method: "GET", path: "/users", framework: "fastify", file: "src/users.ts", line: 2},
			{method: "DELETE", path: "/carts/:id", framework: "fastify", file: "src/carts.ts", line: 4},
		},
		tables: map[string]*tableDef{
			"orders":  {name: "orders", file: "db/schema.sql", line: 1, columns: []column{{"id", "bigint"}, {"status", "varchar"}, {"memo", "text"}, {"total", "integer"}}},
			"coupons": {name: "coupons", file: "db/schema.sql", line: 20, columns: []column{{"id", "bigint"}, {"code", "varchar"}, {"rate", "integer"}}},
			"logs":    {name: "logs", file: "db/schema.sql", line: 30, columns: []column{{"id", "bigint"}, {"body", "text"}}},
		},
		exports: []exportDef{
			{name: "formatPrice", kind: "function", symbolPath: "src/price.ts#formatPrice", file: "src/price.ts", line: 1},
			{name: "toCents", kind: "function", symbolPath: "src/price.ts#toCents", file: "src/price.ts", line: 5},
			{name: "Cart", kind: "class", symbolPath: "src/cart.ts#Cart", file: "src/cart.ts", line: 1},
			{name: "oldHelper", kind: "function", symbolPath: "src/util.ts#oldHelper", file: "src/util.ts", line: 7},
		},
	}
	now := structure{
		routes: []routeDef{
			{method: "GET", path: "/orders", framework: "fastify", file: "src/orders.ts", handler: "src/orders.ts#list", line: 3},
			{method: "POST", path: "/v2/orders", framework: "fastify", file: "src/orders.ts", handler: "src/orders.ts#create", line: 9},
			{method: "DELETE", path: "/carts/:cartId", framework: "fastify", file: "src/carts.ts", line: 4},
			{method: "GET", path: "/health", framework: "fastify", file: "src/health.ts"},
		},
		tables: map[string]*tableDef{
			"orders":         {name: "orders", file: "db/schema.sql", line: 1, columns: []column{{"id", "bigint"}, {"state", "varchar"}, {"total", "integer"}, {"paid_at", "timestamp"}}},
			"discount_codes": {name: "discount_codes", file: "db/schema.sql", line: 20, columns: []column{{"id", "bigint"}, {"code", "varchar"}, {"rate", "integer"}}},
		},
		exports: []exportDef{
			{name: "formatPrice", kind: "function", symbolPath: "src/money.ts#formatPrice", file: "src/money.ts", line: 1},
			{name: "toMinorUnits", kind: "function", symbolPath: "src/price.ts#toMinorUnits", file: "src/price.ts", line: 5},
			{name: "Cart", kind: "class", symbolPath: "src/cart.ts#Cart", file: "src/cart.ts", line: 1},
		},
		excluded: map[string]bool{},
	}
	got := breakList(compareStructure("shop", before, now))
	want := strings.Join([]string{
		"route renamed POST /orders → POST /v2/orders @shop:src/orders.ts",
		"route removed GET /users @shop:src/users.ts",
		"route renamed DELETE /carts/:id → DELETE /carts/:cartId @shop:src/carts.ts",
		"table renamed coupons → discount_codes @shop:db/schema.sql",
		"table removed logs @shop:db/schema.sql",
		"column renamed orders.status → orders.state @shop:db/schema.sql",
		"column removed orders.memo @shop:db/schema.sql",
		"export renamed toCents → toMinorUnits @shop:src/price.ts",
		"export removed oldHelper @shop:src/util.ts",
	}, "\n")
	if got != want {
		t.Fatalf("breaks:\n%s\nwant:\n%s", got, want)
	}
	// a file now left out of the analysis says nothing about its names
	now.excluded["src/util.ts"] = true
	if got := breakList(exportBreaks(func(p string) string { return p }, before.exports, now)); strings.Contains(got, "oldHelper") {
		t.Fatalf("excluded file: %s", got)
	}
	if len(compareStructure("shop", before, before)) != 0 {
		t.Fatal("no change, no break")
	}
}

// TestPairRenames: an added and a removed feature sharing most files are
// one feature — renamed when the name differs, changed when its files were
// touched, and out of the diff when neither.
func TestPairRenames(t *testing.T) {
	before := []Feature{
		{ID: "order", Name: "주문", Files: []string{"r:a.ts", "r:b.ts"}},
		{ID: "coupon", Name: "쿠폰", Files: []string{"r:c.ts", "r:d.ts", "r:e.ts"}},
		{ID: "gone", Name: "없어짐", Files: []string{"r:g.ts"}},
	}
	now := []Feature{
		{ID: "order~r", Name: "주문", Files: []string{"r:a.ts", "r:b.ts"}},
		{ID: "discount", Name: "할인", Files: []string{"r:c.ts", "r:d.ts", "r:x.ts"}},
		{ID: "new", Name: "새 기능", Files: []string{"r:n.ts", "r:g2.ts"}},
	}
	d := Compare(before, now, map[string]bool{"r:c.ts": true})
	if names(d.Added) != "order~r,discount,new" || names(d.Removed) != "order,coupon,gone" {
		t.Fatalf("by id: %+v", d)
	}
	d = pairRenames(d, before, now, map[string]bool{"r:c.ts": true})
	if names(d.Added) != "new" || names(d.Removed) != "gone" {
		t.Fatalf("left: added %s removed %s", names(d.Added), names(d.Removed))
	}
	if len(d.Renamed) != 1 || d.Renamed[0] != (Renamed{ID: "discount", Name: "할인", PrevID: "coupon", PrevName: "쿠폰"}) {
		t.Fatalf("renamed: %+v", d.Renamed)
	}
	if names(d.Changed) != "discount" || d.Changed[0].Files[0] != "r:c.ts" {
		t.Fatalf("changed: %+v", d.Changed)
	}
}

func TestLineDiff(t *testing.T) {
	old := []string{"func a() {", "  x := 1", "  y := 2", "  return x", "}"}
	now := []string{"func a() {", "  x := 10", "  y := 2", "  z := 3", "  return x", "}"}
	var got []string
	for _, l := range lineDiff(old, now, 10, 20) {
		got = append(got, l.Op+itoa(l.Old)+"/"+itoa(l.New)+" "+strings.TrimSpace(l.Text))
	}
	if strings.Join(got, "|") != "-11/0 x := 1|+0/21 x := 10|+0/23 z := 3" {
		t.Fatalf("%v", got)
	}
	if len(lineDiff(nil, now, 1, 1)) != len(now) || len(lineDiff(old, old, 1, 1)) != 0 {
		t.Fatal("new symbol or no change")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// TestByWeek: rows go to the Monday-to-Sunday week of their commit time in
// the workspace's zone; a feature counts once a week however many rows
// touched it, and the most touched come first among the changed names.
func TestByWeek(t *testing.T) {
	kst := time.FixedZone("KST", 9*60*60)
	row := func(id, at string, d Diff) Change {
		c := Change{Summary: Summary{ID: id, Kind: "change", CommittedAt: at, CommitCount: 2}, Features: d.nonNil()}
		c.count()
		return c
	}
	f := func(id, name string) Feature { return Feature{ID: id, Name: name} }
	list := []Change{
		// Monday 08:00 KST is still Sunday in UTC: the week of the zone
		row("c1", "2026-12-20T23:00:00Z", Diff{Changed: []Feature{f("pay", "결제"), f("order", "주문")}, Added: []Feature{f("refund", "환불")},
			Breaking: []Break{{Kind: "route", Change: "removed", Name: "GET /a", File: "r:a.ts", Line: 3}}}),
		row("c2", "2026-12-21T05:00:00Z", Diff{Changed: []Feature{f("pay", "결제")}, Breaking: []Break{{Kind: "route", Change: "removed", Name: "GET /a", File: "r:a.ts"}}}),
		row("c3", "2026-12-19T05:00:00Z", Diff{Removed: []Feature{f("memo", "메모")}, Renamed: []Renamed{{ID: "d", Name: "할인", PrevID: "c", PrevName: "쿠폰"}}, BreaksMore: 3}),
		{Summary: Summary{ID: "s", Kind: "start", CommittedAt: "2026-12-18T00:00:00Z"}},
	}
	weeks := byWeek(list, kst)
	if len(weeks) != 2 || weeks[0].Start != "2026-12-21" || weeks[0].End != "2026-12-27" || weeks[1].Start != "2026-12-14" {
		t.Fatalf("weeks: %+v", weeks)
	}
	w := weeks[0]
	// the same breaking change in two rows of the week counts once, like a feature
	if w.Changes != 2 || w.Commits != 4 || w.Added != 1 || w.Changed != 2 || w.Removed != 0 || w.Breaking != 1 {
		t.Fatalf("this week: %+v", w)
	}
	if strings.Join(w.Highlights.Changed, ",") != "결제,주문" || strings.Join(w.Highlights.Added, ",") != "환불" || len(w.Highlights.Breaking) != 1 {
		t.Fatalf("highlights: %+v", w.Highlights)
	}
	if w.Items[0].ID != "c2" || w.Items[1].ID != "c1" {
		t.Fatalf("items newest first: %+v", w.Items)
	}
	p := weeks[1]
	if p.Changes != 2 || p.Removed != 1 || p.Renamed != 1 || p.Breaking != 3 || p.Highlights.Renamed[0].PrevName != "쿠폰" {
		t.Fatalf("last week: %+v", p)
	}
}

// TestCommentMask: line and block comments of the common languages are
// comments; code, and a comment after code, are not.
func TestCommentMask(t *testing.T) {
	lines := []string{
		"// a", "x := 1 // b", "", "  # c", "#include <x>", "-- d", "--flag",
		"/* e", " * f", " */", "/* g */ y()", "<!-- h", "-->", "#!/bin/sh", "z = '/*'",
	}
	want := []bool{true, false, true, true, false, true, false, true, true, true, false, true, true, true, false}
	got := commentMask(lines)
	for i := range lines {
		if got[i] != want[i] {
			t.Errorf("%q: %v, want %v", lines[i], got[i], want[i])
		}
	}
}

// TestLineDiffLong: a one-line change in a long text is one line out, one in.
func TestLineDiffLong(t *testing.T) {
	var a, b []string
	for i := range 3000 {
		a = append(a, "line "+itoa(i))
	}
	b = append(b, a...)
	b[1500] = "changed"
	b = append(b[:2000], b[2001:]...)
	got := lineDiff(a, b, 1, 1)
	var s []string
	for _, l := range got {
		s = append(s, l.Op+itoa(l.Old)+"/"+itoa(l.New)+" "+l.Text)
	}
	if strings.Join(s, "|") != "-1501/0 line 1500|+0/1501 changed|-2001/0 line 2000" {
		t.Fatalf("diff: %v", s)
	}
	// unchanged lines lie between the second and the third line only
	if got[0].Gap || got[1].Gap || !got[2].Gap {
		t.Fatalf("gaps: %+v", got)
	}
}

// TestCallReaches: a call reaches a route by method and path, with a prefix
// of up to two segments, parameters matching anything but one literal needed.
func TestCallReaches(t *testing.T) {
	for _, c := range []struct {
		method, url, route string
		want               bool
	}{
		{"GET", "/users", "GET /users", true},
		{"", "https://api.example.com/api/v1/users/${id}?x=1", "GET /users/:id", true},
		{"POST", "/users", "GET /users", false},
		{"GET", "/a/b/c/users", "GET /users", false},
		{"GET", "/orders", "GET /users", false},
		{"GET", "/x", "GET /:id", false},
	} {
		m, p, _ := strings.Cut(c.route, " ")
		if got := callReaches(c.method, c.url, m, p); got != c.want {
			t.Errorf("%s %s → %s: %v", c.method, c.url, c.route, got)
		}
	}
}

// TestNamed: a use is the whole word in code; a column only as a string or a property.
func TestNamed(t *testing.T) {
	code := "import { countAllSplit } from './usage'\n// countAll here\nconst n = countAll(db)\nlog(`the scheduler runs`)\ndb.select(['scheduler']).where(row.type)\n"
	for _, c := range []struct {
		name  string
		field bool
		want  string
	}{
		{"countAll", false, "3"},
		{"scheduler", false, "4,5"},
		{"scheduler", true, "5"},
		{"type", true, "5"},
	} {
		var got []string
		for _, n := range named(code, c.name, c.field) {
			got = append(got, itoa(n))
		}
		if strings.Join(got, ",") != c.want {
			t.Errorf("%s field=%v: %v, want %s", c.name, c.field, got, c.want)
		}
	}
}

// TestColumnLines: a column counts near a mention of its own table only.
func TestColumnLines(t *testing.T) {
	code := "db.selectFrom('jobs').select(['type'])\n" + strings.Repeat("\n", 20) + "db.insertInto('logs').returning(['type'])\n"
	if got := columnLines(code, "jobs", "type"); len(got) != 1 || got[0] != 1 {
		t.Fatalf("lines: %v", got)
	}
}
