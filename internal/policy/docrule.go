package policy

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
)

// --- rule sentences only in documents ("구현 확인 안 됨") ---
//
// A document rule candidate is one whole sentence (DESIGN §12.1 "문서 규칙
// 후보"): cut at sentence ends, table cells and list items — never in the
// middle of a word — that
//   - states a number with a unit and a condition word (reDocRule),
//   - says what must, must not or only may happen (reNormative), and
//   - does not report a result or a measurement (reReport).
// The same sentence in several places is one candidate with several hits.

var reDocRule = regexp.MustCompile(`([0-9][0-9,]*(?:\.[0-9]+)?)\s*(분|시간|일|개월|달|년|원|%|퍼센트|회|번|건|명|세|살|주|만원|천원|자|글자|자리|개|초|MB|KB|GB)\s*(이상|이하|초과|미만|이내|전|후|까지|부터|마다|내|넘으면|지나면)`)

// reDocRuleEn is the English form: "30 minutes after", "within 7 days", "at most 10 items".
var reDocRuleEn = regexp.MustCompile(`(?i)\b(?:([0-9][0-9,]*(?:\.[0-9]+)?)\s*(seconds?|minutes?|hours?|days?|weeks?|months?|years?|times|characters|chars|items|MB|GB)\s+(?:after|before|or more|or less|later|ago)|(?:within|at most|at least|up to|no more than|more than|less than|over|under)\s+([0-9][0-9,]*(?:\.[0-9]+)?))`)

// reNormative: an obligation, a prohibition, a limit or a condition → consequence.
var reNormative = regexp.MustCompile(`(?i)(해야|하여야|되어야|돼야|있어야|이어야|여야|않아야|하지 ?않는다|하지 ?않음|하지 ?말|금지|불가|할 ?수 ?없|될 ?수 ?없|수 ?없다|수 ?없음|만 ?가능|까지(만)? ?가능|에만 |만 허용|허용(하지|되지|안)|허용된다|제한(한다|된다|됨|함)|차단(한다|된다|됨)|거부(한다|된다|됨)|막는다|막힌다|만료(된다|됨|한다)|(이면|으면|면|경우|때|시)[,]? [^.;]{0,60}(한다|된다|없다|불가|금지|만료|차단|거부|표시한다|보낸다|발송한다|처리한다)|\b(must|should|shall|only|cannot|can't|may not|not allowed|is required|are required|at most|at least|no more than|no later than|expires?|forbidden|prohibited)\b)`)

// reReport: results, measurements, reports and notes about a text — not
// rules, whatever words they share with one: outcomes (통과·성공·실패·달성·
// 절감·개선 …), past tense, rates and totals ("N건 전부", "커밋", "클릭률"),
// plans and proposals (예정·권고·미확정) and warnings about wording
// ("~라는 단언 금지", "~고 가정하지 말 것").
var reReport = regexp.MustCompile(`(?i)(통과|성공|실패|달성|절감|개선|향상|증가했|감소했|늘었|줄었|완료(했|됨|되었)|확인했|확인됨|검증(했|됨)|측정|벤치|커밋|클릭률|전환율|오픈율|응답률|정확도|커버리지|재현율|정밀도|평균|중앙값|합계|총 ?[0-9]|전부|전건|모두 [0-9]|건 중|위반 ?0|단언|가정하지|가정한다|권고|미확정|예정|검토 중|[가-힣](했|였|었|았)다|[가-힣](했|였|었|았)음|됐다|되었다|하였다|\b(assume|assumes|passed|failed|succeeded|achieved|saved|reduced|improved|increased|decreased|measured|commits?|was|were)\b)`)

// reListMark is a list item, quote or heading mark at the start of a line.
var reListMark = regexp.MustCompile(`^\s*(?:[-*+>]|[0-9]+[.)]|#{1,6})\s+`)

// maxRuleRunes bounds a candidate sentence: a longer one is a paragraph, not a rule.
const maxRuleRunes = 160

func docRulesOf(sec section, out *[]docRule, limit int) {
	inFence := false
	for i, line := range sec.lines {
		if len(*out) >= limit {
			return
		}
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || continuesSentence(sec.lines, i) {
			continue
		}
		for _, s := range sentences(line) {
			r, ok := ruleOf(s)
			if !ok {
				continue
			}
			r.h = hit{ref: sec.ref, line: lineNo(sec, i), heading: sec.heading, text: line}
			*out = append(*out, r)
		}
	}
}

// ruleOf judges one sentence.
func ruleOf(s string) (docRule, bool) {
	if utf8.RuneCountInString(s) > maxRuleRunes || !reNormative.MatchString(s) || reReport.MatchString(s) {
		return docRule{}, false
	}
	var num, unit, cond string
	if loc := reDocRule.FindStringSubmatchIndex(s); loc != nil {
		num, unit, cond = s[loc[2]:loc[5]], s[loc[4]:loc[5]], s[loc[6]:loc[7]] // "5만원" is 50000
	} else if m := reDocRuleEn.FindStringSubmatch(s); m != nil {
		num, unit = m[1]+m[3], enUnit(m[2])
	} else {
		return docRule{}, false
	}
	nums := evidence.ExtractNumbers(num)
	if len(nums) == 0 || nums[0].Norm == "0" || nums[0].Norm == "1" {
		return docRule{}, false
	}
	return docRule{phrase: s, number: nums[0].Norm, unit: unit, dir: ruleDirs[cond], norm: normSentence(s)}, true
}

// continuesSentence: a plain line right after a plain line that did not end
// a sentence is the wrapped rest of that sentence (its start is elsewhere).
func continuesSentence(lines []string, i int) bool {
	if i == 0 || reListMark.MatchString(lines[i]) || strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
		return false
	}
	prev := strings.TrimSpace(lines[i-1])
	if prev == "" || strings.HasPrefix(prev, "|") || strings.HasPrefix(prev, "#") || strings.HasPrefix(prev, "```") {
		return false
	}
	last, _ := utf8.DecodeLastRuneInString(prev)
	return !strings.ContainsRune(".!?。:;", last) && !strings.HasSuffix(prev, "다") && !strings.HasSuffix(prev, "요")
}

// sentences cuts a line into sentences: table cells, then sentence ends
// ("다." "요." ". " "! " "? " "; "), each trimmed of list and emphasis marks
// at its ends only — every sentence is a substring of the line (quotes are
// verified against it). Pieces that start or end inside a word are dropped.
func sentences(line string) []string {
	body := reListMark.ReplaceAllString(line, "")
	var cells []string
	if strings.HasPrefix(strings.TrimSpace(body), "|") {
		if strings.Trim(strings.TrimSpace(body), "|-: ") == "" {
			return nil // table divider
		}
		cells = strings.Split(body, "|")
	} else {
		cells = []string{body}
	}
	var out []string
	for _, cell := range cells {
		for _, s := range splitEnds(cell) {
			s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "*_>#"))
			if s == "" || !wordStart(s) || unbalancedCode(s) {
				continue
			}
			out = append(out, s)
		}
	}
	return out
}

// splitEnds splits after a sentence end followed by a space; a period inside
// a number (1.5) or a code span is not an end.
func splitEnds(text string) []string {
	var out []string
	start, inCode := 0, false
	rs := []rune(text)
	pos := 0 // byte offset of rs[i]
	for i, r := range rs {
		size := utf8.RuneLen(r)
		if r == '`' {
			inCode = !inCode
		}
		end := !inCode && (r == '.' || r == '!' || r == '?' || r == ';' || r == '。') && (i+1 == len(rs) || unicode.IsSpace(rs[i+1]))
		if end {
			out = append(out, text[start:pos+size])
			start = pos + size
		}
		pos += size
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}

// wordStart: a sentence must start at a word, not inside one: its first
// letter follows nothing (it is the piece's start) and is not a lowercase
// Latin letter glued to a cut identifier, nor a closing mark.
func wordStart(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case strings.ContainsRune(")]}>,.;:→`'\"", r):
		return false
	case unicode.IsLower(r) && r < 0x80:
		// "ow is not defined…" — an English sentence starts with a capital, a number or a mark
		return false
	}
	return true
}

// unbalancedCode: an odd number of backticks means the piece cut a code span.
func unbalancedCode(s string) bool { return strings.Count(s, "`")%2 == 1 }

var reNormSpace = regexp.MustCompile(`[\s*_` + "`" + `"'“”‘’]+`)

// normSentence is the sentence as compared for "the same rule": marks,
// emphasis and spacing removed, lowercased.
func normSentence(s string) string {
	return strings.ToLower(strings.TrimRight(reNormSpace.ReplaceAllString(s, " "), " .!?;。"))
}

// docRule is a rule sentence found in documents; also are the other places
// the same sentence (normSentence) was found.
type docRule struct {
	h      hit
	also   []hit
	phrase string // the sentence, quoted in the claim
	norm   string
	number string // normalized
	unit   string // 분, 일, MB … ("" when the sentence has none)
	dir    string // ge | gt | le | lt: the bound the condition word sets (이상 …), "" otherwise
	keys   []string
	alias  map[string]string // code word → the Korean key it was paired with
	match  ruleMatch
}
