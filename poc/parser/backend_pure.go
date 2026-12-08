package main

import (
	"fmt"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
)

func init() { backends["pure"] = newPureWorker }

type pureWorker struct {
	langs   [2]*gts.Language
	parsers [2]*gts.Parser
}

func newPureWorker() (worker, error) {
	w := &pureWorker{langs: [2]*gts.Language{typescript.Language(), tsx.Language()}}
	for i, l := range w.langs {
		w.parsers[i] = gts.NewParser(l)
	}
	return w, nil
}

func (w *pureWorker) parse(lang int, src []byte) (Stats, error) {
	tree, err := w.parsers[lang].Parse(src)
	if err != nil {
		return Stats{}, err
	}
	if tree == nil {
		return Stats{}, fmt.Errorf("parse returned nil")
	}
	defer tree.Release()
	l := w.langs[lang]
	var st Stats
	var walk func(n *gts.Node)
	walk = func(n *gts.Node) {
		st.visit(n.Type(l), n.IsError(), n.IsMissing())
		for i := range n.ChildCount() {
			walk(n.Child(i))
		}
	}
	walk(tree.RootNode())
	return st, nil
}

func (w *pureWorker) close() {}
