package ask

import (
	"slices"
	"strings"
	"testing"
)

// The long function's lookup table gives the values of the column it is
// named after; a file naming two of them (or the column with one) is a place.
func TestValueTables(t *testing.T) {
	src := strings.Split(`async function createReceipts(body) {
  const 결제수단우선순위: Record<string, number> = {
    지역지원금: 0,
    현금: 1,
    '선수금-현금': 4,
    [선수금결제수단.카드]: 4,
  };
  const 순서 = [
    a.map(f),
    b.map(g),
    c.map(h),
  ];
}`, "\n")
	vts := valueTablesOf(src, 1, len(src))
	if len(vts) != 1 || vts[0].name != "결제수단우선순위" || !slices.Equal(vts[0].values, []string{"지역지원금", "현금", "선수금-현금"}) || !slices.Equal(vts[0].families, []string{"선수금결제수단"}) {
		t.Fatalf("tables = %+v", vts)
	}
	table, col := valueColumn(vts[0], map[string][]string{"수금": {"메모"}, "수금상세": {"결제", "결제수단", "메모"}})
	if table != "수금상세" || col != "결제수단" {
		t.Fatalf("column = %s.%s", table, col)
	}
	if _, _, ok := valuePlace("const a = '현금'\n", col, vts[0].values); ok {
		t.Fatal("one value alone is a word, not a place")
	}
	if line, hits, ok := valuePlace("x\nconst set = new Set(['현금', \"지역지원금\"])\n", col, vts[0].values); !ok || line != 2 || hits != 2 {
		t.Fatalf("two values: line %d hits %d %v", line, hits, ok)
	}
	if _, _, ok := valuePlace("where 결제수단 = '현금'\n", col, vts[0].values); !ok {
		t.Fatal("the column with a value is a place")
	}
	// a print template names them as the text of its cells
	if line, hits, ok := valuePlace("<tr>\n<th rowspan=\"3\">현금</th>\n<th>지역지원금</th>\n", col, vts[0].values); !ok || hits != 2 || line != 2 {
		t.Fatalf("markup cells: line %d hits %d %v", line, hits, ok)
	}
	if _, _, ok := valuePlace("<th>현금 영수증</th><td>현금성</td>\n", col, vts[0].values); ok {
		t.Fatal("a cell holding more than the value does not name it")
	}
	// the sibling families first: the computed keys' constant less the column, the hyphened values' heads
	if got := siblingNames(vts[0], col); !slices.Equal(got, []string{"선수금", "지역지원금", "현금", "선수금-현금"}) {
		t.Fatalf("siblings = %v", got)
	}
}

// Value places are spread over the layers of the app by their path.
func TestValueLayer(t *testing.T) {
	for _, c := range []struct{ source, path, want string }{
		{"fe", "apps/erp/src/features/documentIssue/templates/orderPaymentReceiptsTemplate.ts", "print"},
		{"be", "src/documents/services/patients.ts", "document"},
		{"fe", "app/constants/dictionary.ts", "code"},
		{"internal-bi-frontend", "app/constants/dictionary.ts", "stats"},
		{"be", "src/bi/utils/analytics.ts", "stats"},
		{"fe", "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOutCalculator.vue", "screen"},
		{"be", "src/desk/services/receipts-list/enrich.ts", "code"},
		{"be", "scripts/tools/export-monthly-settlement.ts", ""},
	} {
		if got := valueLayer(c.source, c.path); got != c.want {
			t.Errorf("valueLayer(%s, %s) = %q, want %q", c.source, c.path, got, c.want)
		}
	}
}

// A registry lists many table names as data within a few lines, one of them
// an anchor; the line is the first anchor's. A query naming two tables is not one.
func TestRegistryBlock(t *testing.T) {
	tables := map[string]bool{}
	for _, n := range []string{"환자", "차트", "예약", "문서", "수리", "수금", "수금상세", "선수금", "선수금거래내역", "도장견적"} {
		tables[n] = true
	}
	anchors := []string{"선수금", "선수금거래내역", "수금상세"}
	reg := strings.Split(`export const 환자경로 = {
  환자: '자신',
  차트: '환자_pk',
  예약: '환자_pk',
  문서: '환자_pk',
  도장견적: '환자_pk',
  수금상세: '차트_pk',
  선수금: '차트_pk',
  선수금거래내역: '차트_pk',
  수리: '차트_pk',
} as const;`, "\n")
	if line, n, hits := registryBlock(reg, tables, anchors); line != 8 || n != 9 || hits != 3 {
		t.Fatalf("object keys: line %d n %d hits %d", line, n, hits)
	}
	rows := strings.Split(`export const 삭제레지스트리 = [
  { 테이블: '수리', 스키마: 'tenant' },
  {
    테이블: '수금',
    스키마: 'tenant',
  },
  { 테이블: '선수금', 스키마: 'tenant' },
];`, "\n")
	if line, n, hits := registryBlock(rows, tables, anchors); line != 7 || n != 3 || hits != 1 {
		t.Fatalf("entries: line %d n %d hits %d", line, n, hits)
	}
	query := strings.Split(`const rows = await db
  .selectFrom('수금')
  .innerJoin('선수금', '선수금.pk', '수금.pk')`, "\n")
	if _, n, _ := registryBlock(query, tables, anchors); n != 0 {
		t.Fatalf("a query is not a registry: n %d", n)
	}
}

// One-off scripts and data migrations come after the app's code.
func TestOneOff(t *testing.T) {
	for path, want := range map[string]bool{
		"scripts/soo-migration-scripts/cleanup.ts":                  true,
		"src/settings/triggers/brand/soo-consultation-migration.ts": true,
		"scripts/rehearsal-soo-cutover-fixture.ts":                  true,
		"src/desk/services/v2/receipts.ts":                          false,
		"src/documents/services/patients.ts":                        false,
	} {
		if got := oneOff(path); got != want {
			t.Errorf("oneOff(%q) = %v", path, got)
		}
	}
}
