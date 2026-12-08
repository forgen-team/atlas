package terms

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Lengths of the two sides of a gloss.
const (
	glossKoMin, glossKoMax = 2, 10 // runes
	glossIDMin, glossIDMax = 3, 41 // bytes
)

// scanGlosses calls note for every "한글(ident)" and "ident(한글)" in text
// (full-width parentheses and `backticks` around the identifier allowed).
// It walks the parentheses once instead of running a regular expression
// over every document.
func scanGlosses(text string, note func(ko, id string)) {
	for i := 0; i < len(text); {
		j := strings.IndexAny(text[i:], "(（")
		if j < 0 {
			return
		}
		open := i + j
		_, size := utf8.DecodeRuneInString(text[open:])
		i = open + size
		before, bKo := wordBefore(text, open)
		after, aKo, ok := wordInside(text, i)
		switch {
		case !ok || before == "" || after == "" || bKo == aKo:
		case bKo:
			note(before, after)
		default:
			note(after, before)
		}
	}
}

// wordBefore is the Hangul run or identifier ending just before at (spaces
// and a closing backtick skipped); ko tells which.
func wordBefore(text string, at int) (word string, ko bool) {
	end := at
	for end > 0 && text[end-1] == ' ' {
		end--
	}
	if end > 0 && text[end-1] == '`' {
		end--
	}
	if end == 0 {
		return "", false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:end])
	start := end
	if isHangul(r) {
		n := 0
		for start > 0 {
			r, size := utf8.DecodeLastRuneInString(text[:start])
			if !isHangul(r) {
				break
			}
			start -= size
			n++
		}
		if n < glossKoMin || n > glossKoMax {
			return "", false
		}
		return text[start:end], true
	}
	for start > 0 && isIdentByte(text[start-1]) {
		start--
	}
	return ident(text[start:end]), false
}

// wordInside is the Hangul run or identifier right after an opening
// parenthesis at i, when the parenthesis closes right after it.
func wordInside(text string, i int) (word string, ko, ok bool) {
	for i < len(text) && text[i] == ' ' {
		i++
	}
	tick := i < len(text) && text[i] == '`'
	if tick {
		i++
	}
	start := i
	r, _ := utf8.DecodeRuneInString(text[i:])
	if isHangul(r) && !tick {
		n := 0
		for i < len(text) {
			r, size := utf8.DecodeRuneInString(text[i:])
			if !isHangul(r) {
				break
			}
			i += size
			n++
		}
		if n < glossKoMin || n > glossKoMax {
			return "", false, false
		}
		word, ko = text[start:i], true
	} else {
		for i < len(text) && isIdentByte(text[i]) {
			i++
		}
		if word = ident(text[start:i]); word == "" {
			return "", false, false
		}
		if tick {
			if i >= len(text) || text[i] != '`' {
				return "", false, false
			}
			i++
		}
	}
	for i < len(text) && text[i] == ' ' {
		i++
	}
	if strings.HasPrefix(text[i:], ")") || strings.HasPrefix(text[i:], "）") {
		return word, ko, true
	}
	return "", false, false
}

// ident accepts an identifier that starts with a letter and has a usable length.
func ident(s string) string {
	if len(s) < glossIDMin || len(s) > glossIDMax || !unicode.IsLetter(rune(s[0])) {
		return ""
	}
	return s
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isHexHash: a commit hash written as a gloss ("이동(e7fe1a4)").
func isHexHash(s string) bool {
	if len(s) < 7 {
		return false
	}
	digit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digit = true
		case c < 'a' || c > 'f':
			return false
		}
	}
	return digit
}
