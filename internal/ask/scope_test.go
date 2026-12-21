package ask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

func codeItem(repo, path, sym string, a, b int) Item {
	return Item{Evidence: evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: evidence.Locator{Repo: repo, Path: path, Symbol: sym, StartLine: a, EndLine: b}}}
}

// A feature question keeps the code of the repositories its feature lives
// in; a list with nothing in scope keeps what it had.
func TestKeepInScope(t *testing.T) {
	by := map[string][]Item{
		"code": {codeItem("erp-backend", "a.ts", "", 1, 2), codeItem("crm", "b.ts", "", 1, 2)},
		"card": {codeItem("crm", "c.ts", "", 1, 2)},
	}
	keepInScope(by, map[string]bool{"erp-backend": true})
	if len(by["code"]) != 1 || by["code"][0].Evidence.Locator.Repo != "erp-backend" {
		t.Fatalf("code = %+v", by["code"])
	}
	if len(by["card"]) != 1 {
		t.Fatalf("a list left empty keeps what it had: %+v", by["card"])
	}
}

// One shared submodule pinned in several repositories is one place.
func TestCopyKey(t *testing.T) {
	a := codeItem("fe1", "src/submodules/ds/Input.vue", "fe1:src/submodules/ds/Input.vue#Input", 1, 9)
	b := codeItem("fe2", "apps/x/src/submodules/ds/Input.vue", "fe2:apps/x/src/submodules/ds/Input.vue#Input", 3, 11)
	if copyKey(a) == "" || copyKey(a) != copyKey(b) {
		t.Fatalf("copies differ: %q %q", copyKey(a), copyKey(b))
	}
	if copyKey(codeItem("fe1", "src/Input.vue", "", 1, 9)) != "" {
		t.Fatal("a file outside submodules has no copy key")
	}
	c := codeItem("fe1", "src/submodules/ds/Input.vue", "", 1, 9)
	d := codeItem("fe1", "src/submodules/ds/Input.vue", "", 20, 29)
	if copyKey(c) == copyKey(d) {
		t.Fatal("different lines of one copy are different places")
	}
}

// The request schema's property is cut at the next key of its indentation.
func TestPropertySpanAndSchemaLine(t *testing.T) {
	src := strings.Split(`export const receiptsSchemas = {
  createReceiptsV2: {
    body: {
      차트Id: { type: 'string' },
    },
  },
  updateReceipt: {
    body: {},
  },
}`, "\n")
	a, b, ok := propertySpan(src, 1, len(src), "createReceiptsV2")
	if !ok || a != 2 || b != 6 {
		t.Fatalf("span = %d-%d %v", a, b, ok)
	}
	m := schemaLine.FindStringSubmatch("      schema: receiptsSchemas.createReceiptsV2,")
	if m == nil || m[1] != "receiptsSchemas" || m[2] != "createReceiptsV2" {
		t.Fatalf("schemaLine = %v", m)
	}
	if schemaLine.MatchString("      schema: build(x),") {
		t.Fatal("a call is not a schema name")
	}
}

// The long body's lookup table is a window of its own; a computed list is
// not a table.
func TestTableWindowsOf(t *testing.T) {
	var src []string
	add := func(l ...string) { src = append(src, l...) }
	add("async function createReceipts(body) {")
	for i := 0; i < 5; i++ {
		add("  const x" + string(rune('a'+i)) + " = 1")
	}
	add("  const 우선순위 = {", "    지역지원금: 0,", "    현금: 1,", "    카드: 2,", "    기타: 4,", "  }")
	for i := 0; i < 20; i++ {
		add("  step()")
	}
	add("  const list = [", "    a.map(f),", "    b.map(g),", "    c.map(h),", "  ]")
	for i := 0; i < 20; i++ {
		add("  step()")
	}
	add("  if (!chart) {", "    throw new InvalidParameterError('차트 없음')", "  }")
	for i := 0; i < 20; i++ {
		add("  step()")
	}
	add("  use(body.메모)", "}")
	ws := tableWindowsOf(src, 1, len(src))
	if len(ws) != 1 || ws[0] != [2]int{7, 12} {
		t.Fatalf("windows = %v", ws)
	}
	if isTable(src, 33, len(src)) {
		t.Fatal("a computed list is not a table")
	}
}
