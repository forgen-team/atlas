package extract

import (
	"slices"
	"testing"
)

// A raw SQL template names its tables after FROM / JOIN / INTO / UPDATE:
// through sql.id(schema, 'table'), ${sql.id(schema)}."table" or a quoted
// name. Another tag's template is not SQL.
func TestSQLTemplateTables(t *testing.T) {
	f := analyzeSnippet(t, "filter.ts", "import { sql } from 'kysely'\n"+
		"export function 순수금(s: string) {\n"+
		"  return sql`select sum(d.\"과세금액\") from ${sql.id(s, '수금상세')} as d\n"+
		"    join ${sql.id(s)}.\"차트\" as c on c.pk = d.\"차트_pk\"`\n"+
		"}\n"+
		"export function 정리(s: string) {\n"+
		"  return sql`delete from \"tenant\".\"임시\" where true; update \"환자\" set a = 1`\n"+
		"}\n"+
		"export const label = html`<p>from \"수금\"</p>`\n")
	var got []string
	for _, s := range f.tableStrs {
		got = append(got, s.op+" "+s.name)
	}
	want := []string{"select 수금상세", "select 차트", "delete 임시", "update 환자"}
	if !slices.Equal(got, want) {
		t.Fatalf("tables\n got %q\nwant %q", got, want)
	}
	if f.tableStrs[1].line != 4 {
		t.Fatalf("line of 차트 = %d", f.tableStrs[1].line)
	}
}
