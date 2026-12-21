package impact

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/crossrepo"
)

// TestColumnTarget: a column target reaches the code naming the column —
// a file naming the table's other columns as the symbols holding the
// mentions, a file naming only the word as a file the walk stops at; tests
// and the definition are left out.
func TestColumnTarget(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, 'payments', ?, 1)`, fileSchema,
		`[{"name":"id"},{"name":"method"},{"name":"amount"},{"name":"paid_at"},{"name":"memo"}]`)
	for i := range 10 {
		run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, ?, ?, 12)`, fileSchema,
			fmt.Sprint("other", i), fmt.Sprintf(`[{"name":"id"},{"name":"col%d"}]`, i))
	}
	const receipt, request, spec = 71, 72, 73
	const symReceipt = 711
	addFile(t, db, srcFE, receipt, "src/pages/Receipt.vue", map[int64]string{symReceipt: "Receipt"})
	addFile(t, db, srcFE, request, "src/util/request.ts", nil)
	addFile(t, db, srcBE, spec, "src/pay/receipt.spec.ts", nil)
	run(t, db, `UPDATE files SET lang = 'typescript'`)
	for id, content := range map[int64]string{
		fileSchema: "export const payments = table({ method: text(), amount: int(), paid_at: date(), memo: text() })\n",
		receipt:    "<script>\nconst label = row.method === 'cash' ? '현금' : '카드'\nconst total = row.amount + row.paid_at\nconst memo = row.memo\n</script>\n",
		request:    "export const get = (url) => fetch(url, { method: 'GET' })\n",
		spec:       "expect(row.method).toBe('cash')\nexpect(row.amount).toBe(1)\n",
	} {
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{ColumnTarget("payments", "method")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Seeds) != 1 || g.Seeds[0].ID != sid(symTable) {
		t.Fatalf("seeds = %+v", g.Seeds)
	}
	nodes := byID(g)
	for _, id := range []string{sid(symReceipt), fid(request)} {
		n, ok := nodes[id]
		if !ok || n.Via == nil || n.Via.Kind != "field" || n.Depth != 1 {
			t.Errorf("field user %s = %+v", id, n)
		}
	}
	if nodes[sid(symReceipt)].Score <= nodes[fid(request)].Score {
		t.Errorf("the file about the table does not rank first: %v <= %v", nodes[sid(symReceipt)].Score, nodes[fid(request)].Score)
	}
	for _, n := range append(g.Nodes, g.More...) {
		if n.FileID == spec || n.FileID == fileSchema && n.Via != nil && n.Via.Kind == "field" {
			t.Errorf("a test or the definition is a field user: %+v", n)
		}
	}
}

func TestComparedValues(t *testing.T) {
	src := "if (x.method === 'cash') {}\nconst m = { method: 'card' }\nif ('point' == p.method) {}\n" +
		"['a', 'b'].includes(row.method)\nrow['method']\nwhere('method', '=', 'bank')\n"
	got := comparedValues(src, "method")
	want := map[string]bool{"cash": true, "card": true, "point": true, "a": true, "b": true, "bank": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("compared = %v, want %v", got, want)
	}
}

func TestMentions(t *testing.T) {
	src := "const a = row.method // method\n/* method\nmethod */\nconst url = 'http://x/method'\n<!-- method -->\nrow.method + row.method\n"
	if got := mentionLines(src, "method"); !reflect.DeepEqual(got, []int{1, 1, 2, 3, 4, 5, 6, 6}) {
		t.Errorf("mention lines = %v", got)
	}
	if got := CodeMentions(src, "method"); got != 4 {
		t.Errorf("code mentions = %d, want 4 (comments left out, strings kept)", got)
	}
}

func TestKeyColumn(t *testing.T) {
	for name, want := range map[string]bool{"id": true, "pk": true, "patient_id": true, "item_pks": true, "doctorId": true,
		"method": false, "paid_at": false, "Idle": false} {
		if got := KeyColumn(name); got != want {
			t.Errorf("KeyColumn(%q) = %v", name, got)
		}
	}
	if ColumnTarget("payments", "") != "column:payments" || ColumnTarget("payments", "method") != "column:payments.method" {
		t.Error("column target keys")
	}
}

// TestRowCarriers: a table's row shape seeds, besides the table, the
// symbols outside its definition named after it — the name alone or with
// one capitalized word (paymentsType, a request schema payments) — and not
// a name going on in words of its own (paymentsHistoryList) or a test's.
func TestRowCarriers(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, 'payments', ?, 1)`, fileSchema,
		`[{"name":"id"},{"name":"method"},{"name":"amount"},{"name":"paid_at"},{"name":"memo"}]`)
	const types, schema, list, spec = 81, 82, 83, 84
	const symType, symSchema, symList, symSpec = 811, 821, 831, 841
	addFile(t, db, srcFE, types, "src/types/payment.ts", map[int64]string{symType: "paymentsType"})
	addFile(t, db, srcBE, schema, "src/pay/schema.ts", map[int64]string{symSchema: "payments"})
	addFile(t, db, srcFE, list, "src/pages/list.ts", map[int64]string{symList: "paymentsHistoryList"})
	addFile(t, db, srcBE, spec, "src/pay/payments.spec.ts", map[int64]string{symSpec: "paymentsType"})
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{ColumnTarget("payments", "")}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range g.Seeds {
		got = append(got, s.ID)
	}
	want := []string{sid(symTable), sid(symType), sid(symSchema)}
	if !sameSet(got, want) {
		t.Errorf("seeds = %v, want %v", got, want)
	}
	for name, ok := range map[string]bool{"payments": true, "paymentsType": true, "paymentsRow": true,
		"paymentsHistoryList": false, "paymentsX": false, "payments_type": false, "payment": false} {
		if rowCarrierName(name, "payments") != ok {
			t.Errorf("rowCarrierName(%q) = %v", name, !ok)
		}
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	in := map[string]int{}
	for _, x := range a {
		in[x]++
	}
	for _, x := range b {
		if in[x] == 0 {
			return false
		}
		in[x]--
	}
	return true
}

// TestFieldCode: a place naming the changed field shows every line that names
// it, a function only its own, and links by its own first mention.
func TestFieldCode(t *testing.T) {
	db := fixture(t, "")
	var src strings.Builder
	for i := 1; i <= 60; i++ {
		switch i {
		case 5:
			src.WriteString("const form = { amount: '' }\n")
		case 30:
			src.WriteString("  save({ amount: form.amount.replace(/[^0-9]/g, '') })\n")
		default:
			fmt.Fprintf(&src, "line%d()\n", i)
		}
	}
	const file = 81
	addFile(t, db, srcFE, file, "src/pages/Form.vue", nil)
	run(t, db, `UPDATE files SET content_hash = 'form' WHERE id = ?`, file)
	run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES ('form', ?)`, src.String())
	f, err := crossrepo.LoadFile(ctx, db, file)
	if err != nil {
		t.Fatal(err)
	}
	via := &Via{Kind: "field", Line: 5, Detail: "payments.amount"}
	whole := fieldCode(f, Node{Via: via})
	for _, want := range []string{"5\tconst form", "30\t  save(", "\n…\n"} {
		if !strings.Contains(whole, want) {
			t.Errorf("the file's lines lack %q:\n%s", want, whole)
		}
	}
	if strings.Contains(whole, "line15()") {
		t.Errorf("lines far from the field are shown:\n%s", whole)
	}
	save := Node{SymbolID: 1, Line: 25, EndLine: 35, Via: via}
	if got := fieldCode(f, save); strings.Contains(got, "const form") || !strings.Contains(got, "replace(") {
		t.Errorf("a function's lines = %s", got)
	}
	if l := firstWithin([]int{5, 30}, save); l != 30 {
		t.Errorf("the function links at line %d", l)
	}
	if l := firstWithin([]int{5, 30}, Node{}); l != 5 {
		t.Errorf("the file links at line %d", l)
	}
	if got := fieldCode(f, Node{Via: &Via{Kind: "import", Line: 5}}); got != "" {
		t.Errorf("a link by import has field lines: %s", got)
	}
}
