package terms

import (
	"strings"
	"unicode"
)

// SplitIdent splits a code identifier into its lower-case words: camelCase
// and PascalCase, snake_case, kebab-case, dotted and slashed names, acronyms
// ("getHTTPResponse" → get http response, "userID" → user id) and Hangul
// glued to Latin ("고객Id" → 고객 id). Digits stay with the word before them.
func SplitIdent(s string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case unicode.IsLetter(r) && len(cur) > 0 && isHangul(r) != isHangul(cur[len(cur)-1]) && !unicode.IsDigit(cur[len(cur)-1]):
			flush() // "고객Id" → 고객 id
		case unicode.IsUpper(r) && len(cur) > 0:
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || unicode.IsUpper(prev) && nextLower {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

// Variants are the spellings code uses for the same words: joined
// ("refundorder", matching refundOrder and RefundOrder case-insensitively),
// snake ("refund_order", DB columns) and kebab ("refund-order", files, routes).
// A one-word name has no variants.
func Variants(s string) []string {
	w := SplitIdent(s)
	if len(w) < 2 {
		return nil
	}
	return []string{strings.Join(w, ""), strings.Join(w, "_"), strings.Join(w, "-")}
}

func isHangul(r rune) bool { return unicode.Is(unicode.Hangul, r) }
