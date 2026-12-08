package terms

import (
	"sort"
	"strings"
)

// verbs are English words of the dictionary that say what is done, not what
// it is done to: a search word bridged to one of them would match every
// feature that does that ("등록" is register and create).
var verbs = set("create generate make issue sign add save store delete remove update edit change get find list search sort order filter " +
	"apply reset init run execute convert transform parse clear empty move copy approve reject complete done fail error success retry " +
	"validate verify encrypt hash renew refresh reload publish hide hidden calc calculate compute repeat")

// Knows: the cards, the glosses or the dictionary have Korean words for the
// English word (or its singular).
func (x *Expander) Knows(word string) bool {
	return len(x.korean(word)) > 0
}

// korean are the Korean words for an English word (lower case, or its
// singular): term cards and glosses first, then the dictionary.
func (x *Expander) korean(word string) []string {
	if x == nil {
		x = &Expander{}
	}
	w := strings.ToLower(strings.TrimSpace(word))
	var out []string
	for _, k := range []string{w, singular(w)} {
		if k == "" {
			continue
		}
		out = append(out, x.reverse[k]...)
		out = append(out, reverseDict[k]...)
	}
	return out
}

// Related are the other words people search a thing by — the same bridge a
// question takes (Concepts), the other way: the Korean words the term cards,
// document glosses and dictionary give for each of its English words, and
// for its subject words (what it is about, not what it does) the
// dictionary's other English words of those Korean words ("checkout" →
// 결제 → payment, pay). Verbs stay out of the English ones. Sorted, without
// the words given.
func (x *Expander) Related(subject, other []string) []string {
	if x == nil {
		x = &Expander{}
	}
	given := map[string]bool{}
	for _, w := range append(append([]string{}, subject...), other...) {
		given[strings.ToLower(strings.TrimSpace(w))] = true
	}
	out := map[string]bool{}
	bridge := func(words []string, siblings bool) {
		for _, w := range words {
			for _, ko := range x.korean(w) {
				out[ko] = true
				if !siblings {
					continue
				}
				syn := append(append([]string{}, x.cards[ko]...), builtin[ko]...)
				for _, en := range syn {
					if en = strings.ToLower(en); isASCII(en) && len(en) >= 3 && !verbs[en] {
						out[en] = true
					}
				}
			}
		}
	}
	bridge(subject, true)
	bridge(other, false)
	list := make([]string, 0, len(out))
	for w := range out {
		if !given[w] {
			list = append(list, w)
		}
	}
	sort.Strings(list)
	return list
}
