package flow

import (
	"fmt"
	"strings"
	"testing"
)

// TestOrigins: the chain (createPay) reads pays.total_due and pays.memo; a
// price module computes total_due, and of its callers the bill save writes
// pays (the preview does not). memo is computed too, but four tables have a
// memo column (a convention, not a value of these rows); a one-off script computing
// total_due twice, a copy (`total_due: row.total_due`) and a constant are
// not origins. guessDue computes total_due more often than calcDue, but no
// save of pays is seen storing it: another value of the same name. setFee
// computes fee in a file writing pays itself: the origin, no save above.
func TestOrigins(t *testing.T) {
	db := makersFixture(t)
	run(t, db, `UPDATE db_tables SET columns_json = '[{"name":"id"},{"name":"total_due"},{"name":"memo"},{"name":"fee"}]' WHERE name = 'pays'`)
	run(t, db, `UPDATE db_tables SET columns_json = '[{"name":"memo"}]' WHERE name IN ('logs', 'users')`)
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json) VALUES (?, 'notes', '[{"name":"memo"}]')`, fSchema)
	// createPay (lines 9–14 of service.ts) reads both columns
	service := strings.Repeat("\n", 8) + "  async createPay(x) {\n    const due = x.total_due\n    log(x.memo, due, x.fee)\n  }\n"
	run(t, db, `UPDATE file_blobs SET content = ? WHERE content_hash = 'h`+fmt.Sprint(fService)+`'`, service)
	files := []struct {
		id         int64
		path, text string
	}{
		{61, "src/billing/price.ts", "export function calcDue(row) {\n  const base = row.amount\n  return {\n    total_due: base + row.tax - row.discount,\n  }\n}\nexport function preview(row) {\n  return calcDue(row)\n}\n"},
		{62, "src/billing/save.ts", "export async function saveBill(db, row) {\n  const v = calcDue(row)\n  await db.insert(pays).values(v)\n}\n"},
		{63, "src/billing/copy.ts", "export function copyDue(row) {\n  return { total_due: row.total_due, other: 0 }\n}\nexport function zero() {\n  return { total_due: 0 }\n}\n"},
		{64, "scripts/backfill.ts", "export function fake(row) {\n  const a = { total_due: row.a + row.b }\n  return { total_due: row.a + row.b + row.c }\n}\n"},
		{66, "src/billing/estimate.ts", "export function guessDue(row) {\n  const a = { total_due: row.a + row.b }\n  return { total_due: row.a * row.rate }\n}\n"},
		{67, "src/billing/fee.ts", "export async function setFee(db, row) {\n  await db.update(pays).set({ fee: row.amount * row.rate })\n}\n"},
		{65, "src/billing/memo.ts", "export function makeMemo(row) {\n  return { memo: row.first + row.last }\n}\n"},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 10, ?)`, f.id, f.path, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, f.id, f.path, f.text)
	}
	for _, s := range []struct {
		id, file   int64
		name       string
		start, end int
	}{{611, 61, "calcDue", 1, 6}, {612, 61, "preview", 7, 9}, {621, 62, "saveBill", 1, 4}, {631, 63, "copyDue", 1, 3}, {632, 63, "zero", 4, 6}, {641, 64, "fake", 1, 4}, {651, 65, "makeMemo", 1, 3}, {661, 66, "guessDue", 1, 4}, {671, 67, "setFee", 1, 3}} {
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, 'function', ?, ?, ?, ?, 1, 'x')`, s.id, s.file, s.name, fp+"#"+s.name, s.start, s.end)
	}
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 612, 61, 611, 61, 'call_resolved', 'static', 8, '{}')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 621, 62, 611, 61, 'call_resolved', 'static', 2, '{}')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 621, 62, ?, ?, 'db', 'static', 3, '{"op":"insert","table":"pays"}')`, sPays, fSchema)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 671, 67, ?, ?, 'db', 'static', 2, '{"op":"update","table":"pays"}')`, sPays, fSchema)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	oneOff := func(p string) bool { return strings.HasPrefix(p, "scripts/") }
	got, err := Origins(ctx, db, tr, 6, oneOff)
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, p := range got {
		list = append(list, fmt.Sprintf("%s:%d<%s", p.Path, p.Line, p.Via))
	}
	want := []string{"src/billing/price.ts:4<pays.total_due", "src/billing/save.ts:1<saves pays.total_due", "src/billing/fee.ts:2<pays.fee"}
	if strings.Join(list, ",") != strings.Join(want, ",") {
		t.Fatalf("origins %v, want %v", list, want)
	}
	if got, _ := Origins(ctx, db, tr, 1, oneOff); len(got) != 1 {
		t.Fatalf("limit: %v", got)
	}
}

func TestComputedAssign(t *testing.T) {
	for line, want := range map[string]bool{
		"  total: base + tax,":     true,
		"  let total = a * rate":   true,
		"  total: row.total,":      false, // a copy names the column
		"  total: 0,":              false,
		"  total: other,":          false, // one name, no arithmetic
		"  if (total === a + b) {": false, // a comparison
		"  // total: a + b":        false,
		"  total: `${a + b}`,":     false, // text
		"  row.total = a + b":      true,
		"  const 공제청구액 = 총액 - 고객부담금": false, // another column
	} {
		if got := computedAssign(assignOf("total"), line, "total"); got != want {
			t.Errorf("%q: %v, want %v", line, got, want)
		}
	}
	if !computedAssign(assignOf("공제청구액"), "    공제청구액: 요양공제비용총액 + 부속청구액 - 고객부담금,", "공제청구액") {
		t.Error("hangul column")
	}
}

// TestOriginsPastCodes: the chain names ten code columns of pays more
// often than total_due; none is computed, so they give no origin. The
// computed total_due, named less, is still looked up and its origin found.
func TestOriginsPastCodes(t *testing.T) {
	db := makersFixture(t)
	cols := []string{`{"name":"id"}`, `{"name":"total_due"}`}
	var reads []string
	for i := 1; i <= 10; i++ {
		c := fmt.Sprintf("code_%02d", i)
		cols = append(cols, `{"name":"`+c+`"}`)
		reads = append(reads, "x."+c+", x."+c)
	}
	run(t, db, `UPDATE db_tables SET columns_json = ? WHERE name = 'pays'`, "["+strings.Join(cols, ",")+"]")
	service := strings.Repeat("\n", 8) + "  async createPay(x) {\n    const due = x.total_due\n    log(" + strings.Join(reads, ", ") + ", due)\n  }\n"
	run(t, db, `UPDATE file_blobs SET content = ? WHERE content_hash = 'h`+fmt.Sprint(fService)+`'`, service)
	files := []struct {
		id         int64
		path, text string
	}{
		{61, "src/billing/price.ts", "export function calcDue(row) {\n  return {\n    total_due: row.amount + row.tax,\n  }\n}\n"},
		{62, "src/billing/save.ts", "export async function saveBill(db, row) {\n  const v = calcDue(row)\n  await db.insert(pays).values(v)\n}\n"},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 10, ?)`, f.id, f.path, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, f.id, f.path, f.text)
	}
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (611, 61, 'function', 'calcDue', 'src/billing/price.ts#calcDue', 1, 5, 1, 'x')`)
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (621, 62, 'function', 'saveBill', 'src/billing/save.ts#saveBill', 1, 4, 1, 'x')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 621, 62, 611, 61, 'call_resolved', 'static', 2, '{}')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 621, 62, ?, ?, 'db', 'static', 3, '{"op":"insert","table":"pays"}')`, sPays, fSchema)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Origins(ctx, db, tr, 6, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Path != "src/billing/price.ts" || got[0].Via != "pays.total_due" {
		t.Fatalf("origins %v, want price.ts for pays.total_due", got)
	}
}
