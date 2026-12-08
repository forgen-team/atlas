//go:build cgo

package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"unsafe"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
	sitter "github.com/tree-sitter/go-tree-sitter"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// DIAG_FILE=<path> DIAG_KIND=call_expression go test -run TestDiag -v
// Prints ERROR nodes (C) and DIAG_KIND ranges present in only one backend.
func TestDiag(t *testing.T) {
	path := os.Getenv("DIAG_FILE")
	if path == "" {
		t.Skip("DIAG_FILE not set")
	}
	kind := os.Getenv("DIAG_KIND")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lang := langTS
	switch {
	case strings.HasSuffix(path, ".vue"):
		src, lang = vueScript(src)
	case !strings.HasSuffix(path, ".ts"):
		lang = langTSX
	}

	cRanges, cErrs := cgoRanges(t, lang, src, kind)
	pRanges := pureRanges(t, lang, src, kind)
	for _, r := range cErrs {
		t.Logf("C ERROR %s", snippet(src, r))
	}
	for r := range cRanges {
		if !pRanges[r] {
			t.Logf("only C   %s %s", kind, snippet(src, r))
		}
	}
	for r := range pRanges {
		if !cRanges[r] {
			t.Logf("only pure %s %s", kind, snippet(src, r))
		}
	}
}

type span [2]uint32

func snippet(src []byte, r span) string {
	s := string(src[r[0]:min(int(r[1]), int(r[0])+120)])
	line := 1 + strings.Count(string(src[:r[0]]), "\n")
	return fmt.Sprintf("L%d [%d,%d] %q", line, r[0], r[1], s)
}

func cgoRanges(t *testing.T, lang int, src []byte, kind string) (map[span]bool, []span) {
	ptr := [2]unsafe.Pointer{tsts.LanguageTypescript(), tsts.LanguageTSX()}[lang]
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(ptr)); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(src, nil)
	defer tree.Close()
	out := map[span]bool{}
	var errs []span
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		r := span{uint32(n.StartByte()), uint32(n.EndByte())}
		if n.IsError() || n.IsMissing() {
			errs = append(errs, r)
		}
		if n.Kind() == kind {
			out[r] = true
		}
		for i := range n.ChildCount() {
			walk(n.Child(i))
		}
	}
	walk(tree.RootNode())
	return out, errs
}

func pureRanges(t *testing.T, lang int, src []byte, kind string) map[span]bool {
	l := [2]*gts.Language{typescript.Language(), tsx.Language()}[lang]
	tree, err := gts.NewParser(l).Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	out := map[span]bool{}
	var walk func(n *gts.Node)
	walk = func(n *gts.Node) {
		if n.Type(l) == kind {
			out[span{n.StartByte(), n.EndByte()}] = true
		}
		for i := range n.ChildCount() {
			walk(n.Child(i))
		}
	}
	walk(tree.RootNode())
	return out
}
