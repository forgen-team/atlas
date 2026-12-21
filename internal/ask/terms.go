package ask

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/terms"
)

// Concept is one thing the question asks about (internal/terms builds it:
// the word and the code names it maps to).
type Concept = terms.Concept

// Concepts extracts the concepts of a question with extra synonyms (word →
// code identifiers, e.g. term cards) and no document glosses.
func Concepts(question string, extra map[string][]string) []Concept {
	return terms.New(extra, nil).Concepts(question)
}

func uniqueSorted(in []string) []string {
	m := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !m[s] {
			m[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// matchConcepts returns the keys of the concepts whose terms occur in text
// (case-insensitive), in concept order, and the weighted count.
func matchConcepts(concepts []Concept, text string) (keys []string, weight int) {
	lower := strings.ToLower(text)
	for _, c := range concepts {
		for _, t := range c.Terms {
			if strings.Contains(lower, strings.ToLower(t)) {
				keys = append(keys, c.Key)
				weight += conceptWeight(c)
				break
			}
		}
	}
	return keys, weight
}

func conceptWeight(c Concept) int {
	if c.Ident {
		return 2
	}
	return 1
}

// ftsable: the trigram index only matches strings of three or more characters.
func ftsable(term string) bool { return utf8.RuneCountInString(term) >= 3 }

// isASCIIWord: a term that can be part of an identifier.
func isASCIIWord(term string) bool {
	for _, r := range term {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return term != ""
}

// ftsQuery quotes terms for an FTS5 MATCH joined with OR.
func ftsQuery(terms []string) string {
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		if ftsable(t) {
			parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
		}
	}
	return strings.Join(parts, " OR ")
}

// Where a concept's terms came from (Concept.From).
const (
	fromGloss = terms.FromGloss
	fromDict  = terms.FromDict
	fromLoan  = terms.FromLoan
	fromCard  = terms.FromCard
	fromCode  = terms.FromCode
)

// isAbbrev: a known initialism (terms.IsAbbrev), for code where terms is a
// variable's name.
var isAbbrev = terms.IsAbbrev
