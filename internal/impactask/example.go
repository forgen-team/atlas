package impactask

import (
	"strings"
	"unicode"
)

// A change question often names an existing thing only as an example of the
// new one it adds: "'클릭 ID(gclid)' 같은 새 조건을 추가", "보호자번호처럼
// 하나 더". The example shows the shape (a precedent); the change is to
// where such things are listed, not to the example itself.

// exampleMarks follow the example: "X 같은", "X처럼".
var exampleMarks = []string{"같은", "처럼"}

// exampleSpans are the examples the question gives, lower-cased with spaces
// and quotes dropped: the quoted text before a mark, else the word before it.
func exampleSpans(q string) []string {
	var out []string
	rs := []rune(q)
	for i := 0; i < len(rs); i++ {
		for _, m := range exampleMarks {
			mr := []rune(m)
			if i+len(mr) > len(rs) || string(rs[i:i+len(mr)]) != m {
				continue
			}
			if end := i + len(mr); end < len(rs) && isHangul(rs[end]) && m == "같은" {
				continue // 같은데, 같은지: not the mark
			}
			if s := spanBefore(rs, i); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func isHangul(r rune) bool { return unicode.Is(unicode.Hangul, r) }

// spanBefore is the example ending just before rs[i]: a quoted text or the
// word there.
func spanBefore(rs []rune, i int) string {
	j := i
	for j > 0 && rs[j-1] == ' ' {
		j--
	}
	if j == 0 {
		return ""
	}
	if open, ok := quotePair[rs[j-1]]; ok {
		k := j - 2
		for k >= 0 && rs[k] != open && rs[k] != rs[j-1] {
			k--
		}
		if k < 0 {
			return ""
		}
		return compact(string(rs[k+1 : j-1]))
	}
	k := j
	for k > 0 && rs[k-1] != ' ' {
		k--
	}
	return compact(string(rs[k:j]))
}

var quotePair = map[rune]rune{'\'': '\'', '"': '"', '’': '‘', '”': '“', '」': '「', '』': '『'}

func compact(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

// exampleColumn: the column is one of the question's examples — an
// identifier of an example span names it.
func exampleColumn(column string, spans []string) bool {
	c := normIdent(column)
	if c == "" {
		return false
	}
	for _, s := range spans {
		for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r != '_' && keepASCII(r) < 0 }) {
			if normIdent(w) == c {
				return true
			}
		}
	}
	return false
}
