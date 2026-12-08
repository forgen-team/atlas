package policy

import (
	"index/suffixarray"
	"strings"
)

// textIndex answers "does any of these texts contain t?" exactly, so a
// document search can skip its FTS query when the answer is no: a search hit
// is a line of one of these texts containing the term, so a term in none of
// them has no hit. The document check looks up thousands of probes and most
// are in no document (a trigram FTS query costs milliseconds even then).
type textIndex struct {
	data  []byte // texts joined by NUL
	idx   *suffixarray.Index
	exact bool // every text was added (a missing one makes the index unusable)
}

func newTextIndex() *textIndex { return &textIndex{exact: true} }

func (x *textIndex) add(text string) {
	x.data = append(append(x.data, text...), 0)
	x.idx = nil
}

// build indexes the texts added so far.
func (x *textIndex) build() { x.idx = suffixarray.New(x.data) }

// mayContain is false only when no added text contains t; true when unsure
// (not built, a text missing, t holding the NUL separator).
func (x *textIndex) mayContain(t string) bool {
	if x == nil || x.idx == nil || !x.exact || t == "" || strings.IndexByte(t, 0) >= 0 {
		return true
	}
	return len(x.idx.Lookup([]byte(t), 1)) > 0
}
