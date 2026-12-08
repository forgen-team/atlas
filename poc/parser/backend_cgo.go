//go:build cgo

package main

import (
	"fmt"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

func init() { backends["cgo"] = newCgoWorker }

type cgoWorker struct {
	parsers [2]*sitter.Parser
	names   [2][]string
}

func newCgoWorker() (worker, error) {
	w := &cgoWorker{}
	for i, ptr := range [2]unsafe.Pointer{tsts.LanguageTypescript(), tsts.LanguageTSX()} {
		lang := sitter.NewLanguage(ptr)
		p := sitter.NewParser()
		if err := p.SetLanguage(lang); err != nil {
			return nil, err
		}
		w.parsers[i] = p
		names := make([]string, lang.NodeKindCount())
		for id := range names {
			names[id] = lang.NodeKindForId(uint16(id))
		}
		w.names[i] = names
	}
	return w, nil
}

func (w *cgoWorker) parse(lang int, src []byte) (Stats, error) {
	tree := w.parsers[lang].Parse(src, nil)
	if tree == nil {
		return Stats{}, fmt.Errorf("parse returned nil")
	}
	defer tree.Close()
	names := w.names[lang]
	var st Stats
	c := tree.Walk()
	defer c.Close()
	for {
		n := c.Node()
		kind := "ERROR"
		if id := int(n.KindId()); id < len(names) {
			kind = names[id]
		}
		st.visit(kind, n.IsError(), n.IsMissing())
		if c.GotoFirstChild() {
			continue
		}
		for !c.GotoNextSibling() {
			if !c.GotoParent() {
				return st, nil
			}
		}
	}
}

func (w *cgoWorker) close() {
	for _, p := range w.parsers {
		p.Close()
	}
}
