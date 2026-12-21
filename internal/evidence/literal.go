package evidence

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Literal kinds pulled out of a claim sentence (design §6.4 step 3).
const (
	LitNumber = "number"
	LitIdent  = "identifier"
	LitString = "string"
	LitCode   = "code" // `backtick` contents that are not a single identifier
)

// Literal is one checkable value of a claim.
type Literal struct {
	Kind string `json:"kind"`
	Text string `json:"text"`           // as written in the claim
	Norm string `json:"norm"`           // what is searched for: canonical number or literal text
	Unit string `json:"unit,omitempty"` // unit after a number ("분", "원", "%"), shown only
}

var (
	reBacktick = regexp.MustCompile("`([^`\n]+)`")
	reQuoted   = regexp.MustCompile(`"([^"\n]+)"|“([^”\n]+)”|'([^'\n]+)'|‘([^’\n]+)’|「([^」\n]+)」|『([^』\n]+)』`)
	reIssueKey = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-[0-9]+\b`)
	reIdents   = []*regexp.Regexp{
		regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`),     // SCREAMING_CASE
		regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`),     // snake_case
		regexp.MustCompile(`\b[a-z][a-z0-9]*(?:[A-Z][a-z0-9]*)+\b`), // camelCase
	}
	reIdentOnly = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	// A number: 1,000 / 30 / 1.5 / 30_000, then an optional Korean multiplier
	// and a unit. Whether it stands alone is checked by numberStartsHere.
	reNumber = regexp.MustCompile(`([0-9]{1,3}(?:,[0-9]{3})+|[0-9][0-9_]*)(\.[0-9]+)?(천|만|억)?\s?(%|퍼센트|원|분|초|시간|일|주|개월|년|건|개|회|명|ms|s|m|h|d)?`)
	reSpaces = regexp.MustCompile(`\s+`)
)

var multipliers = map[string]float64{"천": 1e3, "만": 1e4, "억": 1e8}

// ExtractLiterals returns the numbers, identifiers (backticks, camelCase,
// snake_case, SCREAMING_CASE, issue keys) and quoted strings of a claim:
// backtick code first, then quoted strings, identifiers and numbers.
// Text inside backticks or quotes is not searched again for numbers or names.
// reEnumMark is a sentence's own list marker ("(2):", "(3) "), not a number
// the evidence has to hold.
var reEnumMark = regexp.MustCompile(`\(\d{1,2}\)\s*:`)

func ExtractLiterals(claim string) []Literal {
	var out []Literal
	for _, m := range reBacktick.FindAllStringSubmatch(claim, -1) {
		inner := strings.TrimSpace(m[1])
		kind := LitCode
		if reIdentOnly.MatchString(inner) {
			kind = LitIdent
		}
		out = append(out, Literal{Kind: kind, Text: m[0], Norm: collapse(inner)})
	}
	rest := hideApostrophes(reBacktick.ReplaceAllString(claim, " "))
	for _, m := range reQuoted.FindAllStringSubmatch(rest, -1) {
		inner := firstGroup(m)
		out = append(out, Literal{Kind: LitString, Text: showApostrophes(m[0]), Norm: collapse(showApostrophes(inner))})
	}
	rest = showApostrophes(reQuoted.ReplaceAllString(rest, " "))
	rest = reEnumMark.ReplaceAllString(rest, " ")
	out = append(out, identifiers(&rest)...)
	out = append(out, ExtractNumbers(rest)...)
	return dedupe(out)
}

// In-word apostrophes between Latin letters (English "user's", "isn't",
// "user’s") are not quote marks: they are hidden while quoted strings are
// found, so an English sentence does not turn into a "quoted" literal that
// must be in the evidence.
const (
	hiddenApos      = "\x01"
	hiddenRightQuot = "\x02"
)

func hideApostrophes(s string) string {
	if !strings.ContainsAny(s, "'’") {
		return s
	}
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if (c == '\'' || c == '’') && i > 0 && i+1 < len(r) && isWordRune(r[i-1]) && isWordRune(r[i+1]) {
			if c == '\'' {
				b.WriteString(hiddenApos)
			} else {
				b.WriteString(hiddenRightQuot)
			}
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func showApostrophes(s string) string {
	return strings.NewReplacer(hiddenApos, "'", hiddenRightQuot, "’").Replace(s)
}

// isWordRune: a Latin letter or digit. Korean letters around a quote mark
// ('완료'로) keep it a quote.
func isWordRune(c rune) bool { return c < 0x250 && (unicode.IsLetter(c) || unicode.IsDigit(c)) }

func identifiers(rest *string) []Literal {
	var out []Literal
	for _, re := range append([]*regexp.Regexp{reIssueKey}, reIdents...) {
		for _, m := range re.FindAllString(*rest, -1) {
			out = append(out, Literal{Kind: LitIdent, Text: m, Norm: m})
		}
		*rest = re.ReplaceAllString(*rest, " ")
	}
	return out
}

func firstGroup(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

func dedupe(in []Literal) []Literal {
	seen := map[string]bool{}
	out := []Literal{}
	for _, l := range in {
		key := l.Kind + "\x00" + l.Norm
		if l.Kind == LitIdent || l.Kind == LitCode {
			key = "ident\x00" + l.Norm
		}
		if seen[key] || l.Norm == "" {
			continue
		}
		seen[key] = true
		out = append(out, l)
	}
	return out
}

// ExtractNumbers finds standalone numbers in text (not part of a name like
// v2 or calc2) and normalizes them: "1,000"→1000, "30_000"→30000,
// "5만 원"→50000 (unit 원), "1.5억"→150000000, "61%"→61.
func ExtractNumbers(text string) []Literal {
	var out []Literal
	for _, loc := range reNumber.FindAllStringSubmatchIndex(text, -1) {
		if !numberStartsHere(text, loc[0]) {
			continue
		}
		end := loc[1]
		digits := strings.NewReplacer(",", "", "_", "").Replace(text[loc[2]:loc[3]])
		if loc[4] >= 0 {
			digits += text[loc[4]:loc[5]]
		}
		v, err := strconv.ParseFloat(digits, 64)
		if err != nil {
			continue
		}
		if loc[6] >= 0 {
			mult := text[loc[6]:loc[7]]
			if mult == "만" && strings.HasPrefix(text[loc[7]:], "큼") { // "30만큼" = "as much as 30"
				end = loc[6]
			} else {
				v *= multipliers[mult]
			}
		}
		unit := ""
		if loc[8] >= 0 && end > loc[6] {
			unit = text[loc[8]:loc[9]]
			if isASCIIUnit(unit) && followedByWord(text, loc[9]) {
				unit, end = "", loc[8]
			}
		}
		out = append(out, Literal{Kind: LitNumber, Text: strings.TrimSpace(text[loc[0]:end]), Norm: strconv.FormatFloat(v, 'f', -1, 64), Unit: unit})
	}
	return out
}

// numberStartsHere: the digit is not glued to a name or another number (v2, a.5, x_1).
func numberStartsHere(text string, at int) bool {
	if at == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text[:at])
	return !(r == '_' || r == '.' || r == '$' || r >= '0' && r <= '9' || r < 128 && (r|0x20 >= 'a' && r|0x20 <= 'z'))
}

func isASCIIUnit(u string) bool { return u != "" && u[0] < 128 && u != "%" }

func followedByWord(text string, at int) bool {
	if at >= len(text) {
		return false
	}
	c := text[at]
	return c == '_' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

func collapse(s string) string { return strings.TrimSpace(reSpaces.ReplaceAllString(s, " ")) }

// LiteralCheck is one literal's result against one quote.
type LiteralCheck struct {
	Literal
	Found bool `json:"found"`
}

// Verification is the literal check of a claim against one evidence quote
// (stored as claim_evidence.verify_json).
type Verification struct {
	Literals []LiteralCheck `json:"literals"`
	Matched  []string       `json:"matched"`
	Missing  []string       `json:"missing"`
	// OtherNumbers are numbers in the quote that the claim does not state
	// (used to flag conflicts, e.g. claim 30 vs code 60).
	OtherNumbers []string `json:"otherNumbers,omitempty"`
	// OK: the claim has at least one literal and every literal is in the quote.
	OK bool `json:"ok"`
}

// Verify checks every literal of the claim against quote. Numbers match by
// value against the numbers in the quote; identifiers match as whole names;
// quoted strings and backtick code match as whitespace-collapsed substrings.
func Verify(claim, quote string) Verification {
	lits := ExtractLiterals(claim)
	quoteNums := map[string]bool{}
	for _, n := range ExtractNumbers(quote) {
		quoteNums[n.Norm] = true
	}
	flat := collapse(quote)
	v := Verification{Literals: []LiteralCheck{}, Matched: []string{}, Missing: []string{}}
	claimNums := map[string]bool{}
	for _, l := range lits {
		var found bool
		switch l.Kind {
		case LitNumber:
			claimNums[l.Norm] = true
			found = quoteNums[l.Norm]
		case LitIdent:
			found = containsName(quote, l.Norm)
		default:
			found = strings.Contains(flat, l.Norm)
		}
		v.Literals = append(v.Literals, LiteralCheck{Literal: l, Found: found})
		if found {
			v.Matched = append(v.Matched, l.Text)
		} else {
			v.Missing = append(v.Missing, l.Text)
		}
	}
	for _, n := range ExtractNumbers(quote) {
		if !claimNums[n.Norm] && !contains(v.OtherNumbers, n.Norm) {
			v.OtherNumbers = append(v.OtherNumbers, n.Norm)
		}
	}
	v.OK = len(lits) > 0 && len(v.Missing) == 0
	return v
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// containsName reports whether name occurs in text not glued to other name characters.
func containsName(text, name string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(name)
		if !isNameByteAt(text, start-1) && !isNameByteAt(text, end) {
			return true
		}
		i = start + 1
	}
}

func isNameByteAt(text string, i int) bool {
	if i < 0 || i >= len(text) {
		return false
	}
	c := text[i]
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}
