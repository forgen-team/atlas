package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token kinds of the normalized token stream (design §4.2 anchor.spanHash).
const (
	TokIdent  = "id"
	TokNumber = "num"
	TokString = "str"
	TokPunct  = "p"
)

// Token is one normalized code token: comments and whitespace are dropped,
// a string keeps only its contents (so quote style does not matter), and
// punctuation is one character per token.
type Token struct {
	Kind string
	Text string
	Line int // 1-based line where the token starts
}

// Tokenize splits JS/TS-like source into normalized tokens. It is a small
// lexer, not a parser: regex literals are read as punctuation and identifiers,
// and template literals are one string token (their ${…} parts included).
func Tokenize(src string) []Token {
	lx := lexer{src: src, line: 1}
	for lx.pos < len(src) {
		lx.next()
	}
	return lx.out
}

type lexer struct {
	src  string
	pos  int
	line int
	out  []Token
}

func (lx *lexer) next() {
	c := lx.src[lx.pos]
	switch {
	case c == '\n':
		lx.line++
		lx.pos++
	case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
		lx.pos++
	case strings.HasPrefix(lx.src[lx.pos:], "//"):
		lx.skipUntil("\n", false)
	case strings.HasPrefix(lx.src[lx.pos:], "/*"):
		lx.pos += 2
		lx.skipUntil("*/", true)
	case c == '"' || c == '\'' || c == '`':
		lx.str(c)
	case c >= '0' && c <= '9' || c == '.' && lx.pos+1 < len(lx.src) && isDigit(lx.src[lx.pos+1]):
		lx.number()
	default:
		r, size := utf8.DecodeRuneInString(lx.src[lx.pos:])
		if isIdentStart(r) {
			lx.ident()
			return
		}
		if unicode.IsSpace(r) {
			lx.pos += size
			return
		}
		lx.emit(TokPunct, lx.src[lx.pos:lx.pos+size], lx.line)
		lx.pos += size
	}
}

func (lx *lexer) emit(kind, text string, line int) {
	lx.out = append(lx.out, Token{Kind: kind, Text: text, Line: line})
}

// skipUntil moves past end (or to it when consume is false), counting newlines.
func (lx *lexer) skipUntil(end string, consume bool) {
	i := strings.Index(lx.src[lx.pos:], end)
	stop := len(lx.src)
	if i >= 0 {
		stop = lx.pos + i
		if consume {
			stop += len(end)
		}
	}
	lx.line += strings.Count(lx.src[lx.pos:stop], "\n")
	lx.pos = stop
}

func (lx *lexer) str(q byte) {
	start, line := lx.pos+1, lx.line
	i := start
	for i < len(lx.src) && lx.src[i] != q {
		if lx.src[i] == '\\' {
			i++
		} else if lx.src[i] == '\n' && q != '`' {
			break // unterminated: the string ends at the line end
		}
		i++
	}
	i = min(i, len(lx.src))
	lx.emit(TokString, lx.src[start:i], line)
	lx.line += strings.Count(lx.src[start:i], "\n")
	lx.pos = min(i+1, len(lx.src))
	if i < len(lx.src) && lx.src[i] == '\n' {
		lx.pos = i
	}
}

func (lx *lexer) number() {
	start := lx.pos
	for lx.pos < len(lx.src) {
		c := lx.src[lx.pos]
		if isDigit(c) || c == '.' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			lx.pos++
			continue
		}
		break
	}
	lx.emit(TokNumber, strings.ReplaceAll(lx.src[start:lx.pos], "_", ""), lx.line)
}

func (lx *lexer) ident() {
	start := lx.pos
	for lx.pos < len(lx.src) {
		r, size := utf8.DecodeRuneInString(lx.src[lx.pos:])
		if !isIdentStart(r) && !unicode.IsDigit(r) {
			break
		}
		lx.pos += size
	}
	lx.emit(TokIdent, lx.src[start:lx.pos], lx.line)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(r rune) bool { return r == '_' || r == '$' || unicode.IsLetter(r) }

// LineTokens returns the tokens that start on lines start..end (1-based, inclusive).
func LineTokens(toks []Token, start, end int) []Token {
	var out []Token
	for _, t := range toks {
		if t.Line >= start && t.Line <= end {
			out = append(out, t)
		}
	}
	return out
}

// HashTokens is the sha256 (hex) of a normalized token sequence.
func HashTokens(toks []Token) string {
	h := sha256.New()
	for _, t := range toks {
		h.Write([]byte(t.Kind))
		h.Write([]byte{0})
		h.Write([]byte(t.Text))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SpanHash is the anchor hash of lines startLine..endLine of src: the sha256
// of the normalized tokens starting on those lines (the whole file is lexed,
// so a span starting inside a block comment is still read correctly).
func SpanHash(src string, startLine, endLine int) string {
	return HashTokens(LineTokens(Tokenize(src), startLine, endLine))
}

// Similarity is the token similarity of two normalized sequences:
// 2·LCS / (len a + len b), in [0, 1]. Two empty sequences are 1.
func Similarity(a, b []Token) float64 {
	if len(a)+len(b) == 0 {
		return 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			switch {
			case a[i-1].Kind == b[j-1].Kind && a[i-1].Text == b[j-1].Text:
				cur[j] = prev[j-1] + 1
			case prev[j] >= cur[j-1]:
				cur[j] = prev[j]
			default:
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return 2 * float64(prev[len(b)]) / float64(len(a)+len(b))
}

// SameLiterals reports whether a and b hold the same number and string
// tokens in the same order — a near-identical span that differs only in
// identifiers or punctuation (a rename) rather than in a value.
func SameLiterals(a, b []Token) bool {
	la, lb := literalTokens(a), literalTokens(b)
	if len(la) != len(lb) {
		return false
	}
	for i := range la {
		if la[i] != lb[i] {
			return false
		}
	}
	return true
}

func literalTokens(toks []Token) []string {
	var out []string
	for _, t := range toks {
		if t.Kind == TokNumber || t.Kind == TokString {
			out = append(out, t.Kind+"\x00"+t.Text)
		}
	}
	return out
}
