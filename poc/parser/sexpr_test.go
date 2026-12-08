//go:build cgo

package main

import (
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
)

// go test -run TestSExpr -v : pure trees for the cases where C fails, plus real syntax errors.
func TestSExpr(t *testing.T) {
	l := typescript.Language()
	for _, src := range []string{
		"const a = sql<number>`count(*)`.as('t')",
		"const b = await importOriginal<typeof import('@/x')>()",
		"function f( { return 1",
		"const c = ;",
		"if (a < b && c > d) {}",
	} {
		tree, err := gts.NewParser(l).Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s\n    => %s", src, tree.RootNode().SExpr(l))
		tree.Release()
	}
}
