// Package terms bridges the words of a question and the names in code: a
// Korean business word ("환불") becomes the identifiers code uses for it
// (refund), and a code name (`refundOrder`) gets its other spellings
// (refund_order, refund-order) and the Korean words documents use for it.
//
// One expansion serves every search that starts from people's words — the
// question pack (internal/ask) and the local MCP code search
// (internal/mcpserver). It only widens what is searched: answers and claims
// are never rewritten with it. Sources, strongest first:
//
//   - term cards: label / aliases → codeIdentifiers confirmed by people;
//   - document glosses: "반품(returnItem)", "`returnItem`(반품)" found in the
//     workspace's documents, tickets and PRs (Load, deterministic), for words
//     the cards and the dictionary do not know;
//   - the built-in dictionary of common business and development words;
//   - romanized code names: src/chunggu for 청구, when the files named so
//     write the word far more than the workspace does (roman.go, Load);
//   - identifier splitting: camelCase / snake_case / kebab-case / acronyms.
package terms

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Where a term came from (Concept.From).
const (
	FromQuestion = "question" // the word as written
	FromCard     = "card"     // a term card
	FromGloss    = "gloss"    // a document / ticket gloss
	FromDict     = "dict"     // the built-in dictionary
	FromCode     = "code"     // a romanized code name of the workspace (roman.go)
	FromLoan     = "loan"     // with FromCode: a loanword read back into code words (loan.go), a guess
	FromSplit    = "split"    // another spelling of the same identifier words
)

// Concept is one thing the question asks about: the word as written and the
// strings searched for it (the word itself plus its synonyms). A candidate's
// score counts how many concepts it matches, so "인증 토큰" prefers code about
// both over code about either.
type Concept struct {
	Key   string   `json:"key"`
	Terms []string `json:"terms"`
	// Ident: the question named it as code (`x`, camelCase, ASCII word) — weighs double.
	Ident bool `json:"ident,omitempty"`
	// From lists the sources that added terms, in the order above.
	From []string `json:"from,omitempty"`
	// Asked: every time the question says the word it asks which one
	// ("어떤 요청이 가고", "어디 테이블에"): the kind of the answer, not what
	// the question is about.
	Asked bool `json:"asked,omitempty"`
}

// askWords are the Korean interrogative determiners: the noun after one is
// what the question asks for.
var askWords = set("어떤 무슨 어느 몇 어떠한 뭔 어디 무엇")

// Expander turns questions into concepts. The zero value (and nil) uses the
// built-in dictionary and identifier splitting only.
type Expander struct {
	cards   map[string][]string // Korean word → identifiers (term cards)
	glosses map[string][]string // Korean word → identifiers (document glosses)
	reverse map[string][]string // lower-case identifier → Korean words (cards, glosses)
	// guessed: words whose cards are all unconfirmed co-occurrence guesses
	// (용어 후보): their concepts come from a gloss, not a card (Load)
	guessed map[string]bool

	code *codeIndex      // the workspace's code names (Load); nil learns none
	ctx  context.Context // for reading code (Load's)
}

// New is an expander with extra card synonyms (word → identifiers) and
// document glosses; either may be nil.
func New(cards, glosses map[string][]string) *Expander {
	x := &Expander{cards: cards, glosses: glosses, reverse: map[string][]string{}}
	for _, table := range []map[string][]string{cards, glosses} {
		for word, ids := range table {
			for _, id := range ids {
				k := strings.ToLower(id)
				if !contains(x.reverse[k], word) {
					x.reverse[k] = append(x.reverse[k], word)
				}
			}
		}
	}
	for k := range x.reverse {
		sort.Strings(x.reverse[k])
	}
	return x
}

// reverseDict: English word → Korean words, from the built-in dictionary.
var reverseDict = func() map[string][]string {
	out := map[string][]string{}
	for ko, ens := range builtin {
		for _, en := range ens {
			if isASCII(en) && !contains(out[en], ko) {
				out[en] = append(out[en], ko)
			}
		}
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}()

// particles are Korean postpositions stripped from the end of a word, longest first.
var particles = []string{"인가요", "에서는", "으로는", "이라는", "인가", "인지", "에서", "으로", "까지", "부터", "에게", "한테", "라는", "이나", "처럼", "보다",
	"은", "는", "이", "가", "을", "를", "의", "에", "로", "도", "만", "과", "와", "랑"}

var (
	reBacktick = regexp.MustCompile("`([^`\n]+)`")
	reASCII    = regexp.MustCompile(`[0-9]*[A-Za-z_$][A-Za-z0-9_$]*`) // a leading digit stays: "2FA"
	reHangul   = regexp.MustCompile(`[\p{Hangul}]+`)
)

// Concepts extracts the concepts of a question, in the order they appear
// (code names first), one per distinct key.
func (x *Expander) Concepts(question string) []Concept {
	if x == nil {
		x = &Expander{}
	}
	var out []Concept
	seen := map[string]bool{}
	add := func(c Concept) {
		if c.Key == "" || seen[c.Key] {
			return
		}
		seen[c.Key] = true
		c.Terms = uniqueSorted(c.Terms)
		out = append(out, c)
	}
	for _, m := range reBacktick.FindAllStringSubmatch(question, -1) {
		if inner := strings.TrimSpace(m[1]); utf8.RuneCountInString(inner) >= 2 {
			add(x.identConcept(inner))
		}
	}
	rest := reBacktick.ReplaceAllString(question, " ")
	words := reASCII.FindAllString(rest, -1)
	for i, w := range words {
		lw := strings.ToLower(w)
		if len(lw) < 3 || stopwords[lw] {
			continue
		}
		c := x.identConcept(w)
		if plainWord(w) {
			if s := singular(lw); s != "" {
				c.Terms = append(c.Terms, s) // "registers" finds register / RegisterDto
			}
			if p := limitPrefix[lw]; p != "" {
				// "minimum (password) length" finds MinLength: the next two words
				for _, next := range words[i+1 : min(i+3, len(words))] {
					if next = strings.ToLower(next); len(next) >= 3 && !stopwords[next] {
						c.Terms = append(c.Terms, spellings(p+" "+next)...)
					}
				}
			}
		}
		add(c)
	}
	locs := reHangul.FindAllStringIndex(rest, -1)
	asked, said := map[string]bool{}, map[string]bool{}
	mark := func(c Concept, i int) {
		if i > 0 && askWords[rest[locs[i-1][0]:locs[i-1][1]]] && strings.TrimSpace(rest[locs[i-1][1]:locs[i][0]]) == "" {
			asked[c.Key] = true
		} else {
			said[c.Key] = true
		}
	}
	for i := 0; i < len(locs); i++ {
		w := rest[locs[i][0]:locs[i][1]]
		if d := digitsBefore(rest, locs[i][0]); d != "" {
			// "2단계 인증": a word written with its number is known with it
			// (and with the word after it, as two words written apart are)
			if i+1 < len(locs) && strings.TrimSpace(rest[locs[i][1]:locs[i+1][0]]) == "" {
				if key := x.joined(d+w, rest[locs[i+1][0]:locs[i+1][1]]); key != "" {
					c, _ := x.known(key)
					x.addRomanized(&c)
					mark(c, i)
					add(c)
					i++
					continue
				}
			}
			if key := x.prefix(d + w); strings.HasPrefix(key, d+string([]rune(w)[:1])) {
				c, _ := x.known(key)
				x.addRomanized(&c)
				mark(c, i)
				add(c)
				continue
			}
		}
		if i+1 < len(locs) && strings.TrimSpace(rest[locs[i][1]:locs[i+1][0]]) == "" {
			if key := x.joined(w, rest[locs[i+1][0]:locs[i+1][1]]); key != "" {
				c, _ := x.known(key)
				x.addRomanized(&c)
				mark(c, i)
				add(c)
				i++
				continue
			}
		}
		for k, c := range x.hangulConcepts(w) {
			if k == 0 {
				mark(c, i)
			} else {
				said[c.Key] = true // the later parts of a compound follow its first
			}
			add(c)
		}
	}
	for i := range out {
		out[i].Asked = asked[out[i].Key] && !said[out[i].Key]
	}
	return out
}

// digitsBefore is the run of digits written right before at ("2" of "2단계").
func digitsBefore(s string, at int) string {
	i := at
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	return s[i:at]
}

// joined is the known word two words written apart spell together ("수신
// 거부한" → 수신거부): the longest known word the pair starts with, when it
// runs two runes or more into the second word; "" otherwise.
func (x *Expander) joined(first, second string) string {
	if stopwords[first] || stopwords[second] {
		return ""
	}
	key := x.prefix(first + second)
	if !strings.HasPrefix(key, first) || utf8.RuneCountInString(key)-utf8.RuneCountInString(first) < 2 {
		return ""
	}
	return key
}

// identConcept: a code name, its other spellings and the Korean words for it.
func (x *Expander) identConcept(name string) Concept {
	c := Concept{Key: name, Terms: []string{strings.ToLower(name)}, Ident: true, From: []string{FromQuestion}}
	if v := Variants(name); len(v) > 0 {
		c.Terms = append(c.Terms, v...)
		c.From = append(c.From, FromSplit)
	}
	low := strings.ToLower(name)
	if ko := x.reverse[low]; len(ko) > 0 {
		c.Terms = append(c.Terms, ko...)
		c.From = append(c.From, FromCard)
	}
	if ko := reverseDict[low]; len(ko) > 0 {
		c.Terms = append(c.Terms, ko...)
		c.From = append(c.From, FromDict)
	}
	if ab := abbrev[low]; len(ab) > 0 {
		for _, s := range ab {
			c.Terms = append(c.Terms, spellings(s)...)
		}
		c.From = append(c.From, FromDict)
	}
	return c
}

// hangulConcepts strips particles and looks the stem up: a known word, the
// longest known word it starts with ("만들어지나" → 만들), or — for a compound
// written without spaces ("환불금액") — one concept per known part.
func (x *Expander) hangulConcepts(word string) []Concept {
	out := x.hangulWords(word)
	for i := range out {
		x.addRomanized(&out[i])
	}
	return out
}

// addRomanized adds the workspace's romanized code names of the concept's
// word, else — for a word no other source bridged — the code words it
// spells as a loanword (loan.go).
func (x *Expander) addRomanized(c *Concept) {
	if x.code == nil {
		return
	}
	ctx := x.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if ids := x.code.romanized(ctx, c.Key); len(ids) > 0 {
		c.Terms = append(c.Terms, ids...)
		c.From = append(c.From, FromCode)
		return
	}
	for _, t := range c.Terms {
		if isASCII(t) {
			return // the word has its code words already
		}
	}
	if ids := x.code.loaned(c.Key); len(ids) > 0 {
		c.Terms = append(c.Terms, ids...)
		c.From = append(c.From, FromCode, FromLoan)
	}
}

func (x *Expander) hangulWords(word string) []Concept {
	if stopwords[word] {
		return nil
	}
	stem := x.stripParticle(word)
	if stopwords[stem] {
		return nil
	}
	if c, ok := x.known(stem); ok {
		return []Concept{c}
	}
	if parts := x.segment(stem); len(parts) > 1 {
		var out []Concept
		for _, p := range parts {
			c, _ := x.known(p)
			out = append(out, c)
		}
		return out
	}
	if key := x.prefix(stem); key != "" {
		c, _ := x.known(key)
		return []Concept{c}
	}
	if utf8.RuneCountInString(stem) < 2 {
		return nil
	}
	if noun := verbStem(stem); noun != "" {
		stem = noun
	}
	return []Concept{{Key: stem, Terms: []string{stem}, From: []string{FromQuestion}}}
}

// verbEndings: 하다/되다 endings a noun takes to be used as a verb.
var verbEndings = []string{"되면", "하면", "되고", "하고", "돼서", "해서", "됐어", "했어", "된다", "한다", "되는", "하는", "됐", "했", "돼", "해", "된", "한", "됨", "함"}

// verbStem is the noun of an unknown word used as a verb ("차감돼",
// "발행하면" → 차감, 발행): two runes or more before a 하다/되다 ending; ""
// otherwise. A known noun was already found by its prefix (저장돼 → 저장).
func verbStem(word string) string {
	for _, e := range verbEndings {
		if stem, ok := strings.CutSuffix(word, e); ok && utf8.RuneCountInString(stem) >= 2 {
			return stem
		}
	}
	return ""
}

// known builds the concept of a word found in a table.
func (x *Expander) known(word string) (Concept, bool) {
	c := Concept{Key: word, Terms: []string{word}, From: []string{FromQuestion}}
	found := false
	for _, src := range []struct {
		from  string
		table map[string][]string
	}{{FromCard, x.cards}, {FromGloss, x.glosses}, {FromDict, builtin}} {
		syn, ok := src.table[word]
		if !ok || src.from == FromGloss && x.curated(word) {
			continue // a gloss only fills a gap: "카드(CustomerCard)" is one card, not the word
		}
		found = true
		from := src.from
		if from == FromCard && x.guessed[word] {
			from = FromGloss
		}
		c.From = append(c.From, from)
		for _, s := range syn {
			c.Terms = append(c.Terms, spellings(s)...)
		}
	}
	return c, found
}

// spellings of a synonym: as written, and its other code spellings
// ("sign in" → sign in, signin, sign_in, sign-in).
func spellings(s string) []string {
	s = strings.TrimSpace(s)
	if !isASCII(s) {
		return []string{s}
	}
	out := []string{s}
	if v := Variants(s); len(v) > 0 {
		if strings.Contains(s, " ") {
			out = v // "sign in" as such is not a code name
		} else {
			out = append(out, v...)
		}
	}
	return out
}

// curated: a person or the built-in dictionary already says what the word is in code.
func (x *Expander) curated(word string) bool {
	_, a := x.cards[word]
	_, b := builtin[word]
	return a || b
}

func (x *Expander) has(word string) bool {
	_, a := x.cards[word]
	_, b := x.glosses[word]
	_, c := builtin[word]
	return a || b || c
}

func (x *Expander) stripParticle(word string) string {
	for _, p := range particles {
		if strings.HasSuffix(word, p) {
			// "평가" keeps its 가; "표가" → "표" only because 표 is a known word.
			stem := strings.TrimSuffix(word, p)
			if utf8.RuneCountInString(stem) >= 2 || (stem != "" && x.has(stem)) {
				return stem
			}
		}
	}
	return word
}

// prefix is the longest known word (two runes or more) the stem starts with.
func (x *Expander) prefix(stem string) string {
	best := ""
	for _, table := range []map[string][]string{x.cards, x.glosses, builtin} {
		for k := range table {
			if utf8.RuneCountInString(k) >= 2 && strings.HasPrefix(stem, k) && (len(k) > len(best) || len(k) == len(best) && k < best) {
				best = k
			}
		}
	}
	return best
}

// segment splits a compound into known words of two runes or more that
// cover it exactly, longest first from the left; nil when they do not.
func (x *Expander) segment(stem string) []string {
	var out []string
	for rest := stem; rest != ""; {
		k := x.prefix(rest)
		if k == "" {
			return nil
		}
		out = append(out, k)
		rest = strings.TrimPrefix(rest, k)
	}
	return out
}

// Terms lists every term of the concepts, sorted.
func Terms(concepts []Concept) []string {
	var out []string
	for _, c := range concepts {
		out = append(out, c.Terms...)
	}
	return uniqueSorted(out)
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

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return s != ""
}

func splitSpace(s string) []string { return strings.Fields(s) }

// limitPrefix: the short form code writes a limit word in ("minimum length"
// → minLength / min_length).
var limitPrefix = map[string]string{"minimum": "min", "maximum": "max"}

// plainWord: an English word written as prose (letters, one identifier word).
func plainWord(w string) bool {
	for _, r := range w {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return len(SplitIdent(w)) == 1
}

// singular is the singular of a regular English plural ("registers" →
// register, "policies" → policy), or "" when the word does not look plural.
func singular(w string) string {
	if len(w) < 5 {
		return ""
	}
	switch {
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"), strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "ss"), strings.HasSuffix(w, "us"), strings.HasSuffix(w, "is"):
		return ""
	case strings.HasSuffix(w, "s"):
		return w[:len(w)-1]
	}
	return ""
}
