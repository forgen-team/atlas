package policy

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// DocMatches is the §5.6 document check of a candidate. WordOnly are the
// document lines that share the rule's Korean word but none of its code or
// value (conflict.kind word_only, atlas.md §9-5): kept for the run report,
// never a conflict, never claim evidence.
type DocMatches struct {
	Matches   []DocHit `json:"matches"`
	Conflicts []DocHit `json:"conflicts"`
	WordOnly  []DocHit `json:"wordOnly,omitempty"`
}

// DocHit is one document line that agrees (or, for a conflict, states a
// different number near the same term).
type DocHit struct {
	Probe   string   `json:"probe"` // the term / message / code value searched
	Kind    string   `json:"kind"`  // message | value | code_value
	Value   string   `json:"value"` // the code value compared
	Where   string   `json:"where"` // source:path or item kind:id
	Line    int      `json:"line"`  // markdown line (0 for items)
	Quote   string   `json:"quote"` // the document line
	Numbers []string `json:"numbers,omitempty"`
	Signal  int      `json:"signal"` // index into the candidate's signals
	hit     hit
}

const hitsPerProbe = 3

var reCodeValue = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)+$|^[A-Z0-9]{6,}$`)

// matchDocs runs the probes of a candidate against the documents.
func matchDocs(ctx context.Context, c *corpus, cand *Candidate) error {
	cand.Docs = DocMatches{Matches: []DocHit{}, Conflicts: []DocHit{}}
	for i, s := range cand.Signals {
		if err := matchSignal(ctx, c, cand, i, s); err != nil {
			return err
		}
	}
	return nil
}

func matchSignal(ctx context.Context, c *corpus, cand *Candidate, i int, s Signal) error {
	if m := s.Message; utf8.RuneCountInString(m) >= 6 && !strings.Contains(m, "${") {
		hs, err := c.search(ctx, collapse(m), hitsPerProbe)
		if err != nil {
			return err
		}
		for _, h := range hs {
			if phraseIn(h.text, collapse(m)) { // not the tail of a longer one ("주문 기록 보기 권한이 없습니다")
				cand.Docs.Matches = append(cand.Docs.Matches, DocHit{Probe: m, Kind: "message", Value: m, Where: h.ref.where(), Line: h.line, Quote: h.text, Signal: i, hit: h})
				break
			}
		}
	}
	for _, v := range codeValues(s) {
		hs, err := c.search(ctx, v, 1)
		if err != nil {
			return err
		}
		for _, h := range hs {
			if containsWord(h.text, v) {
				cand.Docs.Matches = append(cand.Docs.Matches, DocHit{Probe: v, Kind: "code_value", Value: v, Where: h.ref.where(), Line: h.line, Quote: h.text, Signal: i, hit: h})
			}
		}
	}
	return matchValue(ctx, c, cand, i, s)
}

// codeValues are enum-like code strings worth finding in documents
// (RECEIPT_DONE, PENDING_PAYMENT), at most three.
func codeValues(s Signal) []string {
	if s.Kind != SigConstant && s.Kind != SigTransition {
		return nil
	}
	var out []string
	for _, l := range append(append([]string{}, s.Parts...), s.To, s.Value) {
		l = strings.Trim(l, `'"`)
		if _, after, ok := strings.Cut(l, ": "); ok {
			l = strings.Trim(after, `'"`)
		}
		if reCodeValue.MatchString(l) && !contains(out, l) && len(out) < 3 {
			out = append(out, l)
		}
	}
	return out
}

// matchValue: a number of the signal near its Korean term (comment above)
// in a document line — same number → match; other numbers → conflict only
// when the line is about the same code too (its constant name or condition):
// a line that shares the term alone is word-only (a PR that says
// '카테고리 `3300`' is not about MEMO_PIN_LIMIT = 3). As before, the first
// line with numbers decides: a word-only one ends the search (looking further
// only finds more lines that happen to hold the word).
func matchValue(ctx context.Context, c *corpus, cand *Candidate, i int, s Signal) error {
	num := signalNumber(s)
	term := noteTerm(s.Note)
	if num == "" || term == "" {
		return nil
	}
	hs, err := c.search(ctx, term, hitsPerProbe)
	if err != nil {
		return err
	}
	for _, h := range hs {
		nums := numbersIn(h.text)
		if len(nums) == 0 {
			continue
		}
		d := DocHit{Probe: term, Kind: "value", Value: num, Where: h.ref.where(), Line: h.line, Quote: h.text, Numbers: nums, Signal: i, hit: h}
		if contains(nums, num) {
			cand.Docs.Matches = append(cand.Docs.Matches, d)
			return nil
		}
		if wordOnlyHit(s, d) {
			cand.Docs.WordOnly = append(cand.Docs.WordOnly, d)
			return nil
		}
		cand.Docs.Conflicts = append(cand.Docs.Conflicts, d)
		return nil
	}
	return nil
}

// wordOnlyHit: the value claim the hit would make ('term' 관련 값: `code` 의 n)
// checked against the document line matches the term only — the same
// judgment as the review's word_only kind, applied before a conflict is made.
func wordOnlyHit(s Signal, d DocHit) bool {
	text := valueClaim(s, d, outlang.KO) // only its literals count, the same in every language
	return text == "" || evidence.WordOnly(evidence.Verify(text, d.Quote), d.Quote)
}

// signalNumber is the normalized number a constant / condition states.
func signalNumber(s Signal) string {
	if s.Kind != SigConstant && s.Kind != SigCondition && s.Kind != SigDateTime {
		return ""
	}
	for _, l := range s.Literals {
		if reNumberLit.MatchString(l) {
			if ns := evidence.ExtractNumbers(l); len(ns) == 1 && l != "0" && l != "1" {
				return ns[0].Norm
			}
		}
	}
	return ""
}

// reNotValue: article / ordinal numbers (제50조, 3번째) are not rule values.
var reNotValue = regexp.MustCompile(`제\s*[0-9]+\s*(조|항|호)|[0-9]+\s*번째|[0-9]+\.[0-9]+\.[0-9]+|#[0-9]+|\[[A-Z]-[0-9]+\]|[A-Z]-[0-9]+`)

func numbersIn(t string) []string {
	var out []string
	for _, n := range evidence.ExtractNumbers(reNotValue.ReplaceAllString(t, " ")) {
		out = append(out, n.Norm)
	}
	return out
}

// noteTerm is the longest noun-like Korean word (≥ 3 runes, not a
// condition word) of a comment phrase.
func noteTerm(note string) string {
	best := ""
	for _, w := range termWords(note) {
		if reRuleHint.MatchString(w) {
			continue
		}
		if utf8.RuneCountInString(w) >= 3 && utf8.RuneCountInString(w) > utf8.RuneCountInString(best) {
			best = w
		}
	}
	return best
}

func containsWord(text, w string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], w)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(w)
		if (a == 0 || !isWordByte(text[a-1])) && (b == len(text) || !isWordByte(text[b])) {
			return true
		}
		i = a + 1
	}
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// valueClaim is the claim that carries a value hit: the Korean term, the
// code (constant name or condition) and the number, so the engine sees the
// same subject in both quotes and flags a different document number.
// dropWordOnlyClaims finds it by its words in both languages.
func valueClaim(s Signal, d DocHit, l outlang.Lang) string {
	subject := code(s.Name)
	if s.Kind != SigConstant {
		subject = code(s.Text)
	}
	if subject == "" {
		return ""
	}
	if l != outlang.KO {
		return quoted(d.Probe) + " related value: " + d.Value + " in " + subject
	}
	return quoted(d.Probe) + " 관련 값: " + subject + " 의 " + d.Value
}
