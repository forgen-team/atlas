package flow

import (
	"path"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/terms"
)

// fileWordSpread: a file-name word two or more files of this many features
// carry is a shared helper's (auth.service, auth-user.decorator), no
// feature's own word.
const fileWordSpread = 3

// fileKinds are file-name words that say what kind of file it is
// (checkout/route.ts, dashboard/page.tsx), not what it is about.
var fileKinds = map[string]bool{"route": true, "routes": true, "page": true, "pages": true, "view": true, "views": true, "screen": true,
	"layout": true, "index": true, "component": true, "components": true, "controller": true, "service": true, "module": true,
	"entity": true, "dto": true, "model": true, "schema": true, "middleware": true, "decorator": true, "guard": true, "helper": true,
	"helpers": true, "hook": true, "hooks": true, "store": true, "type": true, "types": true, "constant": true, "constants": true,
	"style": true, "styles": true, "test": true, "spec": true, "button": true, "modal": true, "dialog": true, "drawer": true,
	"form": true, "input": true, "table": true, "column": true, "request": true, "response": true}

// SearchTerms gives each feature the other words people look it up by
// (Terms, for ⌘K and the feature list's filter): the words of its own files
// the dictionary knows ("lib/payments/stripe.ts" → payments), and through
// the same bridge a question takes (internal/terms) the Korean words for its
// name, path words and file words ("Register" → 회원가입) and the other
// English words of what it is about ("payments" → billing).
func SearchTerms(list []Feature, x *terms.Expander) {
	counts := make([]map[string]int, len(list))
	spread := map[string]int{}
	for i := range list {
		res, _, _ := strings.Cut(list[i].ID, "~")
		counts[i] = fileWordCounts(list[i].Files, res)
		for w, n := range counts[i] {
			if n >= 2 {
				spread[w]++
			}
		}
	}
	for i := range list {
		ft := &list[i]
		res, _, _ := strings.Cut(ft.ID, "~")
		var files []string
		for _, w := range sortedKeys(counts[i]) {
			if ownFileWord(w, i, counts, spread, res) && x.Knows(w) {
				files = append(files, w)
			}
		}
		subject := append([]string{res}, files...)
		other := append(append(append([]string{ft.Name}, terms.SplitIdent(ft.Name)...), ft.Aliases...), ft.Words...)
		found := append(append([]string{}, files...), x.Related(subject, other)...)
		ft.Terms = dedupeFold(found, append(append([]string{ft.Name, res}, ft.Aliases...), ft.Words...))
	}
}

// ownFileWord: a word two or more of the feature's files carry, more than
// in any other feature's files, and two or more files of few features
// carry; not a word of its id or a kind of file.
func ownFileWord(w string, i int, counts []map[string]int, spread map[string]int, res string) bool {
	n := counts[i][w]
	if n < 2 || spread[w] >= fileWordSpread || len(w) < 3 || singular(w) == res || slices.Contains(terms.SplitIdent(res), singular(w)) ||
		genericSeg[w] || codeAbbrev[w] || fileKinds[w] {
		return false
	}
	for j, c := range counts {
		if j != i && c[w] >= n {
			return false
		}
	}
	return true
}

// fileWordCounts counts the words of a feature's file names (once per file)
// and the folder of a file named after the feature, twice ("payments" of
// lib/payments/stripe.ts in the stripe feature): a word one file name
// carries is that file's, not the feature's.
func fileWordCounts(files []string, res string) map[string]int {
	count := map[string]int{}
	for _, key := range files {
		_, p, ok := strings.Cut(key, ":")
		if !ok {
			p = key
		}
		base := path.Base(p)
		if dot := strings.IndexByte(base, '.'); dot > 0 {
			base = base[:dot]
		}
		words := terms.SplitIdent(base)
		if len(words) > 0 && singular(words[0]) == res {
			for _, w := range terms.SplitIdent(path.Base(path.Dir(p))) {
				count[w] += 2
			}
		}
		seen := map[string]bool{}
		for _, w := range words {
			if !seen[w] {
				seen[w] = true
				count[w]++
			}
		}
	}
	return count
}

// dedupeFold drops repeats and the words already given, case-insensitively.
func dedupeFold(words, given []string) []string {
	seen := map[string]bool{}
	for _, w := range given {
		seen[strings.ToLower(w)] = true
	}
	out := []string{}
	for _, w := range words {
		if k := strings.ToLower(w); !seen[k] {
			seen[k] = true
			out = append(out, w)
		}
	}
	return out
}
