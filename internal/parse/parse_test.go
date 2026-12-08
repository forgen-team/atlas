package parse

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func newTestPool(t *testing.T, n int) *Pool {
	t.Helper()
	p, err := NewPool(n)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	return p
}

func mustParse(t *testing.T, p *Pool, lang Lang, src string) *Tree {
	t.Helper()
	tr, err := p.Parse(context.Background(), lang, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// find returns the index of the first node (pre-order) with kind, or fails.
func find(t *testing.T, tr *Tree, kind string) int {
	t.Helper()
	for i, n := range tr.Nodes {
		if n.Kind == kind {
			return i
		}
	}
	t.Fatalf("no %s node", kind)
	return -1
}

func TestLangForPath(t *testing.T) {
	cases := map[string]struct {
		lang Lang
		ok   bool
	}{
		"a.ts": {TS, true}, "a.d.ts": {TS, true}, "a.mts": {TS, true}, "a.cts": {TS, true}, "A.TS": {TS, true},
		"a.tsx": {TSX, true}, "a.js": {TSX, true}, "a.jsx": {TSX, true}, "a.mjs": {TSX, true}, "a.cjs": {TSX, true},
		"a.vue": {0, false}, "a.json": {0, false}, "Makefile": {0, false},
	}
	for path, want := range cases {
		lang, ok := LangForPath(path)
		if ok != want.ok || (ok && lang != want.lang) {
			t.Errorf("%s: got %v,%v want %v,%v", path, lang, ok, want.lang, want.ok)
		}
	}
}

const tsSample = "// c\nexport function f(a: number): string {\n  return g<T>(a)\n}"

func TestParseTS(t *testing.T) {
	tr := mustParse(t, newTestPool(t, 1), TS, tsSample)
	if len(tr.Nodes) != 35 || tr.Nodes[0].Kind != "program" || tr.Nodes[0].Parent != -1 {
		t.Fatalf("root/count: %d nodes, root %+v", len(tr.Nodes), tr.Nodes[0])
	}
	if got := tr.Children(0); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("Children(root) = %v", got)
	}
	if c := tr.Nodes[1]; c.Kind != "comment" || !c.Extra || !c.Named {
		t.Errorf("comment: %+v", c)
	}
	fn := find(t, tr, "function_declaration")
	n := tr.Nodes[fn]
	if n.Field != "declaration" || tr.Nodes[n.Parent].Kind != "export_statement" || n.StartRow != 1 || n.EndRow != 3 {
		t.Errorf("function_declaration: %+v", n)
	}
	if name := tr.ChildByField(fn, "name"); name < 0 || tr.Text(name) != "f" {
		t.Errorf("name field: %d", name)
	}
	if rt := tr.ChildByField(fn, "return_type"); rt < 0 || tr.Text(rt) != ": string" {
		t.Errorf("return_type field: %d", rt)
	}
	if tr.ChildByField(fn, "nope") != -1 {
		t.Error("unknown field should be -1")
	}
	call := find(t, tr, "call_expression")
	if c := tr.Nodes[call]; c.StartRow != 2 || tr.Text(call) != "g<T>(a)" || tr.Nodes[c.Parent].Kind != "return_statement" {
		t.Errorf("call: %+v %q", c, tr.Text(call))
	}
	if ta := tr.ChildByField(call, "type_arguments"); ta < 0 || tr.Nodes[ta].Kind != "type_arguments" {
		t.Errorf("type_arguments: %d", ta)
	}
	if paren := tr.Nodes[find(t, tr, "(")]; paren.Named || paren.Field != "" {
		t.Errorf("anonymous token: %+v", paren)
	}
	if r := ErrorRanges(tr); r != nil {
		t.Errorf("ErrorRanges = %v", r)
	}
}

func TestWalkSkip(t *testing.T) {
	tr := mustParse(t, newTestPool(t, 1), TS, tsSample)
	var all, skipped int
	tr.Walk(0, func(int) bool { all++; return true })
	tr.Walk(0, func(i int) bool { skipped++; return tr.Nodes[i].Kind != "statement_block" })
	if all != len(tr.Nodes) || skipped != all-14 { // statement_block has 14 descendants
		t.Errorf("walk all=%d skipped=%d", all, skipped)
	}
}

func TestParseTSX(t *testing.T) {
	p := newTestPool(t, 1)
	const src = `const x = <div a="1">{y}</div>;`
	tr := mustParse(t, p, TSX, src)
	el := find(t, tr, "jsx_element")
	if tr.Nodes[el].Field != "value" || tr.Text(tr.ChildByField(el, "open_tag")) != `<div a="1">` {
		t.Errorf("jsx_element: %+v", tr.Nodes[el])
	}
	if ErrorRanges(tr) != nil {
		t.Error("tsx sample should parse cleanly")
	}
	if ErrorRanges(mustParse(t, p, TS, src)) == nil {
		t.Error("JSX under the typescript grammar should report errors")
	}
}

func TestErrorRanges(t *testing.T) {
	p := newTestPool(t, 1)
	tr := mustParse(t, p, TS, "const a = 1;\nconst b = ;\nconst c = 2;")
	if got := ErrorRanges(tr); !reflect.DeepEqual(got, [][2]uint32{{21, 22}}) {
		t.Errorf("ErrorRanges = %v", got)
	}
	e := find(t, tr, "ERROR")
	if n := tr.Nodes[e]; !n.IsError || n.StartRow != 1 {
		t.Errorf("ERROR node: %+v", n)
	}
	tr = mustParse(t, p, TS, "f(a, b;")
	miss := -1
	for i, n := range tr.Nodes {
		if n.IsMissing {
			miss = i
		}
	}
	if miss < 0 || tr.Nodes[miss].Kind != ")" || tr.Nodes[miss].Start != tr.Nodes[miss].End {
		t.Fatalf("missing ')' not reported: %+v", tr.Nodes)
	}
	if got := ErrorRanges(tr); !reflect.DeepEqual(got, [][2]uint32{{6, 6}}) {
		t.Errorf("ErrorRanges(missing) = %v", got)
	}
}

// Every worker must produce identical trees, repeatedly, under -race.
func TestConcurrentDeterministic(t *testing.T) {
	p := newTestPool(t, 4)
	srcs := []string{tsSample, "const a = 1;\nconst b = ;", "class A { m() { return this.x?.y ?? 1 } }"}
	want := make([]*Tree, len(srcs))
	for i, s := range srcs {
		want[i] = mustParse(t, p, TS, s)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := range 16 {
		wg.Go(func() {
			for k := range 20 {
				i := (g + k) % len(srcs)
				tr, err := p.Parse(context.Background(), TS, []byte(srcs[i]))
				if err != nil {
					errs <- err
					return
				}
				if !reflect.DeepEqual(tr.Nodes, want[i].Nodes) {
					errs <- fmt.Errorf("goroutine %d: tree %d differs", g, i)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestCancelAndClose(t *testing.T) {
	p, err := NewPool(1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Parse(ctx, TS, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled ctx: %v", err)
	}
	if _, err := p.Parse(context.Background(), Lang(7), []byte("x")); err == nil {
		t.Error("unknown lang should fail")
	}
	mustParse(t, p, TS, "x") // the pool still works
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse(context.Background(), TS, []byte("x")); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

func TestEmptySource(t *testing.T) {
	tr := mustParse(t, newTestPool(t, 1), TSX, "")
	if len(tr.Nodes) != 1 || tr.Nodes[0].Kind != "program" || tr.Text(0) != "" {
		t.Errorf("empty: %+v", tr.Nodes)
	}
}

// Patterns fixed by scripts/grammars/typescript-atlas.patch (see GRAMMARS.md).
func TestGrammarPatch(t *testing.T) {
	p := newTestPool(t, 1)
	for _, lang := range []Lang{TS, TSX} {
		tr := mustParse(t, p, lang, "const n = sql<number>`count(*)`;")
		call := find(t, tr, "call_expression")
		if tr.Text(tr.ChildByField(call, "function")) != "sql" || tr.Nodes[tr.ChildByField(call, "type_arguments")].Kind != "type_arguments" ||
			tr.Nodes[tr.ChildByField(call, "arguments")].Kind != "template_string" || ErrorRanges(tr) != nil {
			t.Errorf("%v generic tagged template: %+v", lang, tr.Nodes[call])
		}

		tr = mustParse(t, p, lang, "const m = { ...(await importOriginal<typeof import('@/x')>()) };")
		if r := ErrorRanges(tr); r != nil {
			t.Errorf("%v importOriginal<typeof import()>: errors %v", lang, r)
		}
		if find(t, tr, "type_query") < 0 {
			t.Errorf("%v: no type_query", lang)
		}

		tr = mustParse(t, p, lang, "const c = a < b && d > e;")
		if find(t, tr, "binary_expression") < 0 || ErrorRanges(tr) != nil {
			t.Errorf("%v comparison regressed", lang)
		}
	}
}

// GRAMMARS.md must name the embedded wasm; rebuild → update the doc.
func TestGrammarsWasmHash(t *testing.T) {
	doc, err := os.ReadFile("GRAMMARS.md")
	if err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(grammarsWasm))
	if !strings.Contains(string(doc), "sha256: `"+sum+"`") {
		t.Errorf("GRAMMARS.md does not record sha256 %s of grammars.wasm", sum)
	}
}

// Release drops the idle workers (their memory only grows) and the pool
// still parses afterwards with new ones.
func TestPoolRelease(t *testing.T) {
	p := newTestPool(t, 2)
	mustParse(t, p, TS, "const a = 1")
	if err := p.Release(); err != nil {
		t.Fatal(err)
	}
	for range p.n {
		in := <-p.idle
		if in != nil {
			t.Fatal("an idle worker survived Release")
		}
		p.idle <- in
	}
	if tr := mustParse(t, p, TS, "const b = 2"); len(tr.Nodes) == 0 {
		t.Fatal("no nodes after Release")
	}
}
