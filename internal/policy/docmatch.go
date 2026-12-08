package policy

import (
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
)

// --- does the code state a document rule? (DESIGN §12.1 "문서 규칙 코드 대조") ---
//
// A rule's value counts only where the code is about the same topic. The
// topic words of the sentence (Korean nouns, identifier words, and the code
// words the term pass pairs with those nouns) are weighed by how few code
// files use them, and the value (in code spellings: 5분 = 300 = 300000; in
// Korean text only with its unit) must appear with enough of that weight
//   - in the same function (or, outside functions, within nearLines) → strong,
//   - in the same file only                                          → weak,
//   - nowhere                                                        → none.
// Strong rules back the policy candidate of that code; weak and none become
// "구현 확인 안 됨" questions.

const (
	RuleStrong = "strong"
	RuleWeak   = "weak"
	RuleNone   = "none"
)

// nearLines: two top-level signals this close are one place ("근처 줄").
const nearLines = 10

// ruleMatch is where the code states a rule (sig < 0: nowhere).
type ruleMatch struct {
	grade string
	sig   int      // index into codeIndex.sigs of the value
	keys  []string // topic words seen with the value
	at    string   // source:path:line when the code text (not a signal) states it
}

// codeIndex is the signals' numbers and words, by file and by number.
type codeIndex struct {
	sigs   []Signal
	bags   []map[string]bool          // words of each signal (Korean words, lowercase identifier words)
	byNum  map[string][]int           // code number ("300") or Korean text value ("5|분") → signals stating it
	files  map[string][]int           // source|path → signals
	fileOf map[string]map[string]bool // source|path → words of its signals and path
	words  map[string]map[string]bool // word → files using it
	nears  map[int]map[string]bool    // near(i), memoized
	dfs    map[string]int             // df(key), memoized
	hangul []string                   // the Korean words, sorted (matching)
}

// reTextValue is a number with its unit in Korean text (a test title, a
// message, a comment): there the number counts only with the same unit.
var reTextValue = regexp.MustCompile(`([0-9][0-9,]*(?:\.[0-9]+)?)\s*(분|시간|일|개월|달|년|원|%|퍼센트|회|번|건|명|세|살|주|만원|천원|자|글자|자리|개|초|MB|KB|GB)`)

func newCodeIndex(sigs []Signal) *codeIndex {
	ix := &codeIndex{sigs: sigs, bags: make([]map[string]bool, len(sigs)), byNum: map[string][]int{}, files: map[string][]int{},
		fileOf: map[string]map[string]bool{}, words: map[string]map[string]bool{}, nears: map[int]map[string]bool{}, dfs: map[string]int{}}
	for i, s := range sigs {
		fk := s.Source + "|" + s.Path
		ix.files[fk] = append(ix.files[fk], i)
		seen := map[string]bool{}
		add := func(k string) {
			if !seen[k] {
				seen[k] = true
				ix.byNum[k] = append(ix.byNum[k], i)
			}
		}
		for _, l := range s.Literals {
			if !hasHangul(l) {
				if !strings.ContainsAny(l[:min(1, len(l))], "'\"`") { // a number in a code string ('J3·02') is no value
					for _, n := range evidence.ExtractNumbers(l) {
						add(n.Norm)
					}
				}
				continue
			}
			for _, m := range reTextValue.FindAllStringSubmatch(l, -1) {
				if ns := evidence.ExtractNumbers(m[0]); len(ns) > 0 {
					add(ns[0].Norm + "|" + m[2])
				}
			}
		}
		bag := signalWords(s)
		ix.bags[i] = bag
		fb := ix.fileOf[fk]
		if fb == nil {
			fb = map[string]bool{}
			for _, w := range codeWords(s.Path) {
				fb[w] = true
			}
			ix.fileOf[fk] = fb
		}
		for w := range bag {
			fb[w] = true
		}
	}
	for fk, fb := range ix.fileOf {
		for w := range fb {
			if ix.words[w] == nil {
				ix.words[w] = map[string]bool{}
			}
			ix.words[w][fk] = true
		}
	}
	return ix
}

// signalWords are what a code span is about: its Korean messages, comment
// and test title, and the words of its names (not of its file path).
func signalWords(s Signal) map[string]bool {
	bag := map[string]bool{}
	for _, w := range hangulWords(s.Message + " " + s.Note + " " + s.Name + " " + s.Text + " " + s.Value) {
		bag[w] = true
	}
	sym := s.Symbol
	if _, after, ok := strings.Cut(sym, "#"); ok {
		sym = after
	}
	for _, w := range codeWords(s.Name + " " + sym + " " + s.Text + " " + s.To + " " + s.From) {
		bag[w] = true
	}
	return bag
}

// codeWords are the identifier words of t, lowercase and singular, without
// the words every file uses.
func codeWords(t string) []string {
	var out []string
	for _, w := range words(t) {
		if w = singular(w); len(w) >= 3 && !genericWords[w] && !ruleStopEn[w] && !isDigits(w) {
			out = append(out, w)
		}
	}
	return out
}

func singular(w string) string {
	if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is") {
		return w[:len(w)-1]
	}
	return w
}

// ruleStopKo / ruleStopEn are sentence words that name no topic.
var (
	ruleStopKo = set("경우 이후 이전 해당 모든 각각 대한 위해 위한 기준 이상 이하 이내 초과 미만 사용 가능 불가 처리 여부 다음 같은 다른 " +
		"항목 내용 정보 표시 화면 기능 사용자 필수 반드시 최대 최소 단위 시점 시간 기간 동안 당일 전후 직전 직후 이후에 경우에는")
	ruleStopEn = set("must should shall only cannot may not allowed required least most more less than within after before later ago " +
		"second minute hour day week month year time times character char the and for are can will with that this when then " +
		"none all any each per upto")
)

// ruleKeys are the topic words of a rule sentence: Korean nouns (the value
// with its unit taken out, predicate endings cut: "소멸해야" → "소멸"), the
// words of identifiers written in it, and the code words term pairs give
// its nouns.
func ruleKeys(phrase string, kor2code map[string][]string) []string {
	var out []string
	for _, w := range hangulWords(reTextValue.ReplaceAllString(phrase, " ")) {
		if t := trimEnding(w); t != w {
			w = t
		} else if predicate(w) {
			continue
		}
		if utf8.RuneCountInString(w) < 2 || ruleStopKo[w] || reRuleHint.MatchString(w) || unitWords[w] {
			continue
		}
		out = append(out, w)
		out = append(out, kor2code[w]...)
	}
	for _, tok := range reASCIIIdent.FindAllString(phrase, 20) {
		out = append(out, codeWords(tok)...)
	}
	return uniq(out)
}

// predicateEndings are cut from predicate forms so the noun remains
// ("등재되어야", "소멸해야", "보기라").
var predicateEndings = []string{"되어야", "하여야", "해야", "되면", "하면", "된다", "한다", "되지", "하지", "어야", "아야", "여야", "이라", "라서", "라", "던", "려"}

func trimEnding(w string) string {
	for _, e := range predicateEndings {
		if strings.HasSuffix(w, e) && utf8.RuneCountInString(w) > utf8.RuneCountInString(e) {
			return strings.TrimSuffix(w, e)
		}
	}
	return w
}

// predicate: a verb / adverb form left whole (termWords' endings, without
// "지" and "만", which end nouns too: 메시지, 이만).
func predicate(w string) bool {
	for _, e := range verbEndings {
		if e != "지" && e != "만" && strings.HasSuffix(w, e) {
			return true
		}
	}
	return false
}

var unitWords = set("분 시간 일 개월 달 년 원 퍼센트 회 번 건 명 세 살 주 만원 천원 자 글자 자리 개 초")

// ruleValues are the code spellings of a rule's number: the number itself
// and the same amount in the smaller units code keeps (5분 → 300 s, 300000 ms).
func ruleValues(num, unit string) []string {
	out := []string{num}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return out
	}
	for _, f := range unitFactors[unit] {
		out = append(out, strconv.FormatFloat(v*f, 'f', -1, 64))
	}
	return uniq(out)
}

var unitFactors = map[string][]float64{
	"세": {12}, "살": {12}, "초": {1000}, "분": {60, 60_000}, "시간": {60, 3600, 3_600_000}, "일": {24, 1440, 86_400, 86_400_000},
	"주": {7, 604_800}, "년": {12, 365}, "KB": {1024, 1000}, "MB": {1 << 20, 1_000_000}, "GB": {1 << 30, 1_000_000_000},
}

// enUnit maps an English unit to the Korean unit above.
func enUnit(u string) string {
	u = strings.ToLower(strings.TrimSuffix(strings.ToLower(u), "s"))
	switch u {
	case "second":
		return "초"
	case "minute":
		return "분"
	case "hour":
		return "시간"
	case "day":
		return "일"
	case "week":
		return "주"
	case "month":
		return "개월"
	case "year":
		return "년"
	case "mb", "kb", "gb":
		return strings.ToUpper(u)
	}
	return ""
}

// topicShare: a place is about the rule's topic when its topic words weigh
// as much as two words each used by 1/topicShare of the code files (weight =
// ln(files / files using the word)) — or one rarer word with common ones;
// never common words alone ("요청", "다시", "안내"). Smaller code bases
// need two words found in one file each.
const topicShare = 100

func (ix *codeIndex) minWeight() float64 {
	return 2*math.Log(float64(min(topicShare, max(2, len(ix.fileOf))))) - 1e-9
}

// topicWeight sums the weights of the keys found, a Korean word and the
// code words paired with it (alias: code word → Korean word) counting once
// at the heavier — "해시" and "hash" are one topic word. groups is how many
// distinct topic words were found.
func topicWeight(found []string, alias map[string]string, weight func(string) float64) (w float64, groups int) {
	best := map[string]float64{}
	for _, k := range found {
		g := k
		if a, ok := alias[k]; ok {
			g = a
		}
		best[g] = max(best[g], weight(k))
	}
	for _, x := range best {
		w += x
	}
	return w, len(best)
}

// match grades one rule (keys: its topic words, alias: see topicWeight; dir:
// a code comparison the other way round does not count, see contradicts).
func (ix *codeIndex) match(num, unit, dir string, keys []string, alias map[string]string) ruleMatch {
	best := ruleMatch{grade: RuleNone, sig: -1}
	if len(keys) == 0 {
		return best
	}
	rank := func(k []string) float64 {
		w, _ := topicWeight(k, alias, ix.weight)
		if w < ix.minWeight() {
			return 0
		}
		return w
	}
	bestRank := 0.0
	values := map[string]bool{}
	for _, v := range ruleValues(num, unit) {
		values[v] = true
	}
	for _, v := range ruleLookups(num, unit) {
		for _, i := range ix.byNum[v] {
			if contradicts(dir, ix.sigs[i].Text, values) {
				continue
			}
			if k := hitKeys(keys, ix.near(i)); rank(k) > 0 && (best.grade != RuleStrong || rank(k) > bestRank) {
				best, bestRank = ruleMatch{grade: RuleStrong, sig: i, keys: k}, rank(k)
				continue
			}
			if best.grade == RuleStrong {
				continue
			}
			s := ix.sigs[i]
			if k := hitKeys(keys, ix.fileOf[s.Source+"|"+s.Path]); rank(k) > bestRank {
				best, bestRank = ruleMatch{grade: RuleWeak, sig: i, keys: k}, rank(k)
			}
		}
	}
	return best
}

// ruleLookups are the byNum keys of a rule value: its code spellings and,
// with a unit, the Korean text form ("5|분").
func ruleLookups(num, unit string) []string {
	out := ruleValues(num, unit)
	if unit != "" {
		out = append(out, num+"|"+unit)
	}
	return out
}

// weight is how much a topic word narrows the code: ln(files / files using it).
func (ix *codeIndex) weight(k string) float64 {
	return math.Log(float64(len(ix.fileOf)) / float64(max(1, ix.df(k))))
}

// df is how many code files use the key (Korean keys: or a word starting
// with it, as hitKeys matches).
func (ix *codeIndex) df(k string) int {
	if n, ok := ix.dfs[k]; ok {
		return n
	}
	files := map[string]bool{}
	for f := range ix.words[k] {
		files[f] = true
	}
	if isHangulWord(k) {
		for _, w := range ix.matching(k) {
			for f := range ix.words[w] {
				files[f] = true
			}
		}
	}
	ix.dfs[k] = len(files)
	return len(files)
}

// matching are the Korean code words keyMatches pairs with k: the words
// starting with k (a range of the sorted words) and k less its last syllable.
func (ix *codeIndex) matching(k string) []string {
	if ix.hangul == nil {
		for w := range ix.words {
			if isHangulWord(w) {
				ix.hangul = append(ix.hangul, w)
			}
		}
		sort.Strings(ix.hangul)
	}
	var out []string
	for i := sort.SearchStrings(ix.hangul, k); i < len(ix.hangul) && strings.HasPrefix(ix.hangul[i], k); i++ {
		out = append(out, ix.hangul[i])
	}
	if _, size := utf8.DecodeLastRuneInString(k); utf8.RuneCountInString(k) >= 3 && ix.words[k[:len(k)-size]] != nil {
		out = append(out, k[:len(k)-size])
	}
	return out
}

// near is the words of signal i's place: its file name, every signal of the
// same function, or the top-level signals within nearLines of it.
func (ix *codeIndex) near(i int) map[string]bool {
	if out, ok := ix.nears[i]; ok {
		return out
	}
	s := ix.sigs[i]
	out := map[string]bool{}
	ix.nears[i] = out
	for _, w := range codeWords(strings.SplitN(path.Base(s.Path), ".", 2)[0]) {
		out[w] = true // the file name names what its code is about (tvPresence.test.ts)
	}
	for _, j := range ix.files[s.Source+"|"+s.Path] {
		o := ix.sigs[j]
		if j == i || s.Symbol != "" && o.Symbol == s.Symbol || s.Symbol == "" && o.Symbol == "" && abs(o.Start-s.Start) <= nearLines {
			for w := range ix.bags[j] {
				out[w] = true
			}
		}
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// hitKeys are the keys found in bag: the same word, or (Korean) one word
// starting with the other ("예약" ~ "예약금").
func hitKeys(keys []string, bag map[string]bool) []string {
	var out []string
	for _, k := range keys {
		if bag[k] {
			out = append(out, k)
			continue
		}
		if !isHangulWord(k) {
			continue
		}
		for w := range bag {
			if isHangulWord(w) && keyMatches(k, w) {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// keyMatches: the code word is the key or starts with it ("예약" ~ "예약금"),
// or the key is the code word with one more syllable left ("대상자" ~ "대상").
func keyMatches(k, w string) bool {
	return strings.HasPrefix(w, k) || strings.HasPrefix(k, w) && utf8.RuneCountInString(w) >= 2 && utf8.RuneCountInString(k)-utf8.RuneCountInString(w) <= 1
}

func isHangulWord(w string) bool {
	r, _ := utf8.DecodeRuneInString(w)
	return r >= 0xAC00 && r <= 0xD7A3
}
