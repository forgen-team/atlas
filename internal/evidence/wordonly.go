package evidence

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// valueWindow: how many runes after a word its value may stand ("야간가산은 21시").
const valueWindow = 12

var (
	reBacktickSpan = regexp.MustCompile("`[^`]*`")
	reArticleNum   = regexp.MustCompile(`제\s*[0-9]+\s*(조|항|호)`)
)

// WordOnly: the quote shares one plain word of the claim (a quoted string)
// and none of its code, names or numbers, and it does not state a value for
// that word either — a keyword overlap that says nothing about the claim
// (conflict.kind word_only, atlas.md §9-5). The policy run checks it before
// it makes a conflict, the review board names the kind with it.
//
//	'카테고리' 관련 값: `MEMO_PIN_LIMIT` 의 3 vs "(카테고리 `3300`·`290` 접두)" → word only
//	'야간가산' 관련 값: `NIGHT_HOUR` 의 22 vs "야간가산은 21시 이후"          → a value (conflict)
func WordOnly(v Verification, quote string) bool {
	word, ok := SharedWord(v)
	return ok && !statesValue(quote, word)
}

// SharedWord is the part of WordOnly that needs no quote: the one plain word
// the quote shares with the claim, when that is all it shares. Callers that
// count over many evidence rows check it first and read a quote only when it
// holds (quotes are the large column).
func SharedWord(v Verification) (string, bool) {
	if v.OK {
		return "", false
	}
	found := 0
	var word Literal
	for _, l := range v.Literals {
		if l.Found {
			found++
			word = l.Literal
		}
	}
	if found != 1 || word.Kind != LitString || len(ExtractNumbers(word.Norm)) > 0 {
		return "", false
	}
	return word.Norm, true
}

// StatesValue: the quote states a value for word (see WordOnly) — with
// SharedWord it is WordOnly in two steps.
func StatesValue(quote, word string) bool { return statesValue(quote, word) }

// statesValue: the word stands as its own word in the quote (not the tail of
// a longer one: 휴대전화번호 is not 전화번호) and a plain number follows it in
// the same clause, within valueWindow runes. Numbers in `code` and article
// numbers (제50조) are names, not values.
func statesValue(quote, word string) bool {
	if word == "" {
		return false
	}
	text := reArticleNum.ReplaceAllString(reBacktickSpan.ReplaceAllString(quote, " "), " ")
	for i := 0; ; {
		j := strings.Index(text[i:], word)
		if j < 0 {
			return false
		}
		at := i + j
		i = at + len(word)
		if r, _ := utf8.DecodeLastRuneInString(text[:at]); at > 0 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			continue
		}
		if len(ExtractNumbers(clause(text[i:]))) > 0 {
			return true
		}
	}
}

// clause: the text up to the first clause break or valueWindow runes.
func clause(s string) string {
	n := 0
	for k, r := range s {
		if n == valueWindow || strings.ContainsRune(".,;:|!?\n()[]", r) {
			return s[:k]
		}
		n++
	}
	return s
}
