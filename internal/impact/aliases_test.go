package impact

import (
	"fmt"
	"reflect"
	"testing"
)

func TestCodeNames(t *testing.T) {
	src := "/** 환불 행의 결제수단 접두어 */\nconst REFUND = '환불-'\n" +
		"/**\n * 결제수단(수금상세.결제수단) → ByMethod 칸. deskGrid.scss 참고, GET /x/:chartId\n */\nexport function paymentMethodBucket(method) {}\n" +
		"// 결제수단 은 getPatientsList 가 준다\nconst x = 1\n" +
		"// 결제수단 설명\nfoo(bar)\nconst notDocumented = 1\n"
	got := codeNames(src, "결제수단")
	want := []string{"ByMethod", "paymentMethodBucket"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("code names = %v, want %v", got, want)
	}
}

func TestKeyStem(t *testing.T) {
	for in, want := range map[string]string{"수리의_pk": "수리의", "수리항목_pks": "수리항목", "doctorId": "doctor", "결제수단": "결제수단", "id": "id"} {
		if got := KeyStem(in); got != want {
			t.Errorf("KeyStem(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestAliasUsers: a file about the table whose comment gives the field a
// code name brings in the files naming that name (not naming the field); a
// common name (in more than aliasMaxFiles files) brings in nothing.
func TestAliasUsers(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, 'payments', ?, 1)`, fileSchema,
		`[{"name":"id"},{"name":"결제수단"},{"name":"과세금액"},{"name":"환불금액"},{"name":"수금일자"}]`)
	for i := range 10 {
		run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, ?, ?, 12)`, fileSchema,
			fmt.Sprint("other", i), fmt.Sprintf(`[{"name":"id"},{"name":"col%d"}]`, i))
	}
	const stats, receipts, ledger, common = 81, 82, 83, 84
	addFile(t, db, srcBE, stats, "src/bi/stats.ts", nil)
	addFile(t, db, srcBE, receipts, "src/bi/receipts.ts", nil)
	addFile(t, db, srcBE, ledger, "src/bi/ledger.ts", nil)
	addFile(t, db, srcBE, common, "src/bi/common.ts", nil)
	run(t, db, `UPDATE files SET lang = 'typescript'`)
	for id, content := range map[int64]string{
		fileSchema: "export const payments = table({ 결제수단: text(), 과세금액: int(), 환불금액: int(), 수금일자: date() })\n",
		stats:      "const a = r.과세금액 + r.환불금액 + r.수금일자\n/**\n * 결제수단 → ByMethod 칸, CommonThing 도\n */\nexport function paymentMethodBucket(m) { return r.결제수단 }\n",
		receipts:   "const cells = emptyByMethod()\n",
		ledger:     "import { paymentMethodBucket } from './stats'\n",
		common:     "const c: CommonThing = 1\n",
	} {
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
	}
	// CommonThing is in more than aliasMaxFiles files
	for i := range aliasMaxFiles {
		id := int64(900 + i)
		addFile(t, db, srcFE, id, fmt.Sprintf("src/c%d.ts", i), nil)
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, '', 'CommonThing')`, id)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{ColumnTarget("payments", "결제수단")}})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	for _, id := range []string{fid(receipts), fid(ledger)} {
		n, ok := nodes[id]
		if !ok || n.Via == nil || n.Via.Kind != "field" || n.Depth != 1 {
			t.Errorf("alias user %s = %+v", id, n)
		}
	}
	if n := nodes[fid(receipts)]; n.Via == nil || n.Via.Detail != "payments.결제수단 (ByMethod)" {
		t.Errorf("alias via = %+v", n.Via)
	}
	if _, ok := nodes[fid(common)]; ok {
		t.Errorf("a common name brought in %d", common)
	}
}

// TestReferenceColumn: a key column (the precedent of a new reference
// field) reaches the lines naming its stem with the table, as leaves.
func TestReferenceColumn(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, '예약', ?, 1)`, fileSchema,
		`[{"name":"id"},{"name":"수리의_pk"},{"name":"예약일자"},{"name":"예약시간"},{"name":"소요시간"}]`)
	for i := range 10 {
		run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, ?, ?, 12)`, fileSchema,
			fmt.Sprint("other", i), fmt.Sprintf(`[{"name":"id"},{"name":"col%d"}]`, i))
	}
	const cell, doctors = 85, 86
	addFile(t, db, srcFE, cell, "src/desk/cell.ts", map[int64]string{851: "editDoctor"})
	addFile(t, db, srcFE, doctors, "src/settings/doctors.ts", nil)
	run(t, db, `UPDATE files SET lang = 'typescript'`)
	for id, content := range map[int64]string{
		fileSchema: "export const 예약 = table({ 수리의_pk: int(), 예약일자: text() })\n",
		cell:       "export const editDoctor = (예약) => patch(예약.id, { 수리의Id: 예약.수리의Id })\n",
		doctors:    "export const list = () => 수리의목록\n",
	} {
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, '', ?)`, id, content)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{ColumnTarget("예약", "수리의_pk")}})
	if err != nil {
		t.Fatal(err)
	}
	nodes := byID(g)
	if n, ok := nodes[fid(cell)]; !ok || n.Via == nil || n.Via.Kind != "field" {
		t.Errorf("reference user = %+v (nodes %v)", n, nodes)
	}
	for _, n := range append(g.Nodes, g.More...) {
		if n.FileID == doctors {
			t.Errorf("a file naming the reference without the table is a user: %+v", n)
		}
	}
}
