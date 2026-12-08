package policy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
)

// --- rules the signals do not settle: the code text itself ---
//
// Signals cover constants, conditions, messages and tests. A value passed in
// an options object (refetchInterval: 15_000), a constant whose comment says
// more than the scanner keeps, or a test file named after its topic is in
// the code text only. Rules not strong by signals are looked up there:
// topic words weighed by how many code files (tests and generated files
// left out, filerole) use them in their full text, the value with enough
// weight within nearLines → strong, in the same file → weak.

// smallValue: rule numbers below it are matched on their own line only.
const smallValue = 10

// textFilesPerRule bounds the code files read for one rule.
const textFilesPerRule = 30

// snapText is the word index of one snapshot's code text.
type snapText struct {
	files []textFile
	post  map[string][]int32 // word → files using it (tests included: they are searched)
	df    map[string]int     // word → code files using it (tests, generated left out)
	n     int                // code files counted in df
	words []string           // the Korean words of post, sorted (prefix match)
}

type textFile struct {
	id           int64
	source, path string
	hash         string
}

// textCache keeps the word index of each snapshot (snapshots never change).
var textCache = struct {
	sync.Mutex
	m map[string]*snapText
}{m: map[string]*snapText{}}

func cachedText(snapID string) *snapText {
	textCache.Lock()
	defer textCache.Unlock()
	return textCache.m[snapID]
}

// keepTexts stores the indexes of the current snapshots and drops the rest.
func keepTexts(byID map[string]*snapText) {
	textCache.Lock()
	defer textCache.Unlock()
	textCache.m = byID
}

// textBuilder fills a snapText from file contents.
type textBuilder struct{ st *snapText }

func newTextBuilder() *textBuilder {
	return &textBuilder{st: &snapText{post: map[string][]int32{}, df: map[string]int{}}}
}

// addBatch adds a batch of files, their words read in parallel.
func (b *textBuilder) addBatch(source string, part []fileRow, contents map[string]string) {
	words := make([][]string, len(part))
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers())
	for i, f := range part {
		if filerole.Of(f.path) == filerole.Generated {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			seen := map[string]bool{}
			addWords(contents[f.hash], seen)
			for w := range seen {
				words[i] = append(words[i], w)
			}
		}()
	}
	wg.Wait()
	st := b.st
	for i, f := range part {
		role := filerole.Of(f.path)
		if role == filerole.Generated {
			continue
		}
		idx := int32(len(st.files))
		st.files = append(st.files, textFile{id: f.id, source: source, path: f.path, hash: f.hash})
		counted := role != filerole.Test
		if counted {
			st.n++
		}
		for _, w := range words[i] {
			st.post[w] = append(st.post[w], idx)
			if counted {
				st.df[w]++
			}
		}
	}
}

func (b *textBuilder) done() *snapText {
	for w := range b.st.post {
		if isHangulWord(w) {
			b.st.words = append(b.st.words, w)
		}
	}
	sort.Strings(b.st.words)
	return b.st
}

// textWords are the topic words of code text: identifier words (camelCase,
// snake_case and CONSTANT names split, as codeWords) and Korean words of
// comments, strings and Korean identifiers.
func textWords(t string) map[string]bool {
	out := map[string]bool{}
	addWords(t, out)
	return out
}

func addWords(t string, out map[string]bool) {
	for _, line := range strings.Split(t, "\n") { // line by line: small slices, little garbage
		for _, w := range hangulWords(line) {
			out[w] = true
		}
		for _, w := range codeWords(line) {
			out[w] = true
		}
	}
}

// codeText is the word index of every scanned snapshot.
type codeText struct {
	snaps []*snapText
	n     int
	dfs   map[string]int
}

func newCodeText(snaps []*snapText) *codeText {
	t := &codeText{snaps: snaps, dfs: map[string]int{}}
	for _, s := range snaps {
		t.n += s.n
	}
	return t
}

// matches are the words of s that key k matches (keyMatches).
func (s *snapText) matches(k string) []string {
	out := []string{}
	if _, ok := s.post[k]; ok {
		out = append(out, k)
	}
	if !isHangulWord(k) {
		return out
	}
	for i := sort.SearchStrings(s.words, k); i < len(s.words) && strings.HasPrefix(s.words[i], k); i++ {
		if s.words[i] != k {
			out = append(out, s.words[i])
		}
	}
	for _, w := range []string{trimLastRune(k)} {
		if w != k && len([]rune(w)) >= 2 {
			if _, ok := s.post[w]; ok {
				out = append(out, w)
			}
		}
	}
	return out
}

func trimLastRune(k string) string {
	r := []rune(k)
	return string(r[:len(r)-1])
}

// df: code files whose text uses the key.
func (t *codeText) df(k string) int {
	if n, ok := t.dfs[k]; ok {
		return n
	}
	n := 0
	for _, s := range t.snaps {
		ws := s.matches(k)
		if len(ws) == 1 {
			n += s.df[ws[0]]
			continue
		}
		files := map[int32]bool{}
		for _, w := range ws {
			for _, f := range s.post[w] {
				if filerole.Of(s.files[f].path) != filerole.Test {
					files[f] = true
				}
			}
		}
		n += len(files)
	}
	t.dfs[k] = n
	return n
}

func (t *codeText) weight(k string) float64 {
	return math.Log(float64(max(2, t.n)) / float64(max(1, t.df(k))))
}

func (t *codeText) minWeight() float64 {
	return 2*math.Log(float64(min(topicShare, max(2, t.n)))) - 1e-9
}

// candidates are the files whose text weighs most on the keys (at least the
// topic weight), heaviest first.
func (t *codeText) candidates(keys []string) []textFile {
	type scored struct {
		f textFile
		w float64
	}
	var list []scored
	for _, s := range t.snaps {
		score := map[int32]float64{}
		for _, k := range keys {
			w := t.weight(k)
			seen := map[int32]bool{}
			for _, x := range s.matches(k) {
				for _, f := range s.post[x] {
					if !seen[f] {
						seen[f] = true
						score[f] += w
					}
				}
			}
		}
		for f, w := range score {
			if w >= t.minWeight() {
				list = append(list, scored{s.files[f], w})
			}
		}
	}
	sort.Slice(list, func(a, b int) bool {
		if list[a].w != list[b].w {
			return list[a].w > list[b].w
		}
		return list[a].f.source+list[a].f.path < list[b].f.source+list[b].f.path
	})
	out := make([]textFile, 0, min(len(list), textFilesPerRule))
	for _, x := range list[:min(len(list), textFilesPerRule)] {
		out = append(out, x.f)
	}
	return out
}

// textHit is where the code text states a rule.
type textHit struct {
	grade        string
	source, path string
	line         int
	keys         []string
	weight       float64
}

// matchText grades a rule from the code text of its topic files.
func (t *codeText) matchText(ctx context.Context, db *sql.DB, r docRule) (textHit, error) {
	best := textHit{grade: RuleNone}
	if len(r.keys) == 0 || t.n == 0 {
		return best, nil
	}
	files := t.candidates(r.keys)
	if len(files) == 0 {
		return best, nil
	}
	contents, err := readContents(ctx, db, textRows(files))
	if err != nil {
		return best, err
	}
	values := map[string]bool{}
	for _, v := range ruleValues(r.number, r.unit) {
		values[v] = true
	}
	for _, f := range files {
		h := t.gradeFile(f, strings.Split(contents[f.hash], "\n"), values, r)
		if rank(h) > rank(best) {
			best = h
		}
	}
	return best, nil
}

func rank(h textHit) float64 {
	switch h.grade {
	case RuleStrong:
		return 1000 + h.weight
	case RuleWeak:
		return h.weight
	}
	return 0
}

func textRows(files []textFile) []fileRow {
	out := make([]fileRow, len(files))
	for i, f := range files {
		out[i] = fileRow{id: f.id, path: f.path, hash: f.hash}
	}
	return out
}

// gradeFile: the value line with the heaviest topic words within nearLines
// (strong), else the value and the topic words anywhere in the file (weak).
func (t *codeText) gradeFile(f textFile, lines []string, values map[string]bool, r docRule) textHit {
	words := make([]map[string]bool, len(lines))
	all := map[string]bool{}
	for i, l := range lines {
		words[i] = textWords(l)
		for w := range words[i] {
			all[w] = true
		}
	}
	for w := range textWords(f.path[strings.LastIndex(f.path, "/")+1:]) {
		all[w] = true // the file name names what its code is about
	}
	best := textHit{grade: RuleNone, source: f.source, path: f.path}
	need := t.minWeight()
	v, _ := strconv.ParseFloat(r.number, 64)
	small := v < smallValue
	fileName := textWords(strings.SplitN(f.path[strings.LastIndex(f.path, "/")+1:], ".", 2)[0])
	backs := func(found []string) (float64, bool) {
		w, groups := topicWeight(found, r.alias, t.weight)
		return w, groups >= 2 && w >= need
	}
	for i, l := range lines {
		if !lineHasValue(l, values, r.number, r.unit) {
			continue
		}
		if r.dir != "" && windowContradicts(r, lines, i, values) {
			continue
		}
		near := map[string]bool{}
		for w := range fileName {
			near[w] = true
		}
		span := nearLines
		if small {
			span = 0 // 2, 3, 5 are on every other line: only the line itself
		}
		for j := max(0, i-span); j <= min(len(lines)-1, i+span); j++ {
			for w := range words[j] {
				near[w] = true
			}
		}
		k := hitKeys(r.keys, near)
		if w, ok := backs(k); ok && (best.grade != RuleStrong || w > best.weight) {
			best = textHit{grade: RuleStrong, source: f.source, path: f.path, line: i + 1, keys: k, weight: w}
			continue
		}
		if best.grade == RuleStrong {
			continue
		}
		k = hitKeys(r.keys, all)
		if w, ok := backs(k); ok && w > best.weight {
			best = textHit{grade: RuleWeak, source: f.source, path: f.path, line: i + 1, keys: k, weight: w}
		}
	}
	return best
}

var (
	reQuoted   = regexp.MustCompile(`'[^'\n]*'|"[^"\n]*"`)
	reComment  = regexp.MustCompile(`//.*$|/\*.*?\*/|^\s*\*.*$`)
	reProduct  = regexp.MustCompile(`\b[0-9][0-9_]*(?:\s*\*\s*[0-9][0-9_]*)+\b`)
	reSciHex   = regexp.MustCompile(`\b(?:[0-9]+(?:\.[0-9]+)?[eE][0-9]+|0[xX][0-9a-fA-F]+)\b`)
	reCodeUnit = map[string]bool{"": true, "ms": true, "s": true, "m": true, "h": true, "d": true}
)

// lineHasValue: a code number of the line (outside strings and comments;
// 15_000, 15e3, 0x3c, 5 * 60 * 1000 included) is one of the values, or
// Korean text on it states the number with the rule's unit.
func lineHasValue(l string, values map[string]bool, num, unit string) bool {
	if !strings.ContainsAny(l, "0123456789") {
		return false
	}
	code := reComment.ReplaceAllString(reQuoted.ReplaceAllString(l, `""`), "")
	for _, n := range codeNumbers(code) {
		if values[n] {
			return true
		}
	}
	if unit == "" || !hasHangul(l) {
		return false
	}
	for _, m := range reTextValue.FindAllStringSubmatch(l, -1) {
		if ns := evidence.ExtractNumbers(m[0]); len(ns) > 0 && ns[0].Norm == num && m[2] == unit {
			return true
		}
	}
	return false
}

// ruleDirs: the bound a Korean condition word sets on the value.
var ruleDirs = map[string]string{"이상": "ge", "초과": "gt", "이하": "le", "미만": "lt"}

var reCompare = regexp.MustCompile(`([<>]=?)\s*([0-9][0-9_]*)\b|\b([0-9][0-9_]*)\s*([<>]=?)`)

// contradicts: the code compares the value the other way round from the
// rule (rule "18세 이상", code "age < 18") — the place is about the rule's
// topic but does not state it.
func contradicts(dir, code string, values map[string]bool) bool {
	if dir == "" {
		return false
	}
	lower := lowerBound(dir)
	for _, m := range reCompare.FindAllStringSubmatch(code, -1) {
		op, v := m[1], m[2]
		if op == "" { // "18 > x" reads "x < 18"
			op, v = map[string]string{"<": ">", "<=": ">=", ">": "<", ">=": "<="}[m[4]], m[3]
		}
		if !values[strings.ReplaceAll(v, "_", "")] {
			continue
		}
		if codeLower := strings.HasPrefix(op, "<"); codeLower != lower {
			return true
		}
	}
	return false
}

// windowContradicts: a line within nearLines of i states the value the
// other way round, in code (contradicts) or in Korean ("만18세미만").
func windowContradicts(r docRule, lines []string, i int, values map[string]bool) bool {
	for j := max(0, i-nearLines); j <= min(len(lines)-1, i+nearLines); j++ {
		if contradicts(r.dir, lines[j], values) {
			return true
		}
		for _, m := range reDocRule.FindAllStringSubmatch(lines[j], -1) {
			ns := evidence.ExtractNumbers(m[1] + m[2])
			if d := ruleDirs[m[3]]; d != "" && len(ns) > 0 && ns[0].Norm == r.number && m[2] == r.unit && lowerBound(d) != lowerBound(r.dir) {
				return true
			}
		}
	}
	return false
}

func lowerBound(dir string) bool { return dir == "le" || dir == "lt" }

// codeNumbers are the normalized numbers of a code line.
func codeNumbers(code string) []string {
	var out []string
	for _, n := range evidence.ExtractNumbers(code) {
		if reCodeUnit[n.Unit] {
			out = append(out, n.Norm)
		}
	}
	for _, m := range reProduct.FindAllString(code, -1) {
		v := 1.0
		for _, p := range strings.Split(m, "*") {
			f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(p), "_", ""), 64)
			if err != nil {
				v = 0
				break
			}
			v *= f
		}
		if v > 0 {
			out = append(out, strconv.FormatFloat(v, 'f', -1, 64))
		}
	}
	for _, m := range reSciHex.FindAllString(code, -1) {
		if v, err := strconv.ParseFloat(m, 64); err == nil && !strings.HasPrefix(strings.ToLower(m), "0x") {
			out = append(out, strconv.FormatFloat(v, 'f', -1, 64))
		} else if v, err := strconv.ParseInt(m[2:], 16, 64); err == nil && strings.HasPrefix(strings.ToLower(m), "0x") {
			out = append(out, strconv.FormatInt(v, 10))
		}
	}
	return out
}

// textMatch upgrades r.match from the code text. A strong place links to a
// policy candidate only through a signal of that file that states the value
// itself within nearLines (the same statement, not just a neighbour).
func (sc *scanned) textMatch(ctx context.Context, db *sql.DB, t *codeText, ix *codeIndex, r *docRule) error {
	if r.match.grade == RuleStrong {
		return nil
	}
	h, err := t.matchText(ctx, db, *r)
	if err != nil {
		return err
	}
	at := fmt.Sprintf("%s:%s:%d", h.source, h.path, h.line)
	switch {
	case h.grade == RuleStrong:
		r.match = ruleMatch{grade: RuleStrong, sig: ix.valueSignal(h.source, h.path, h.line, r.number, r.unit), keys: h.keys, at: at}
	case h.grade == RuleWeak && r.match.grade == RuleNone:
		r.match = ruleMatch{grade: RuleWeak, sig: -1, keys: h.keys, at: at}
	}
	return nil
}

// valueSignal is the signal of the file nearest line (within nearLines)
// that states the value, -1 if none.
func (ix *codeIndex) valueSignal(source, path string, line int, num, unit string) int {
	states := map[int]bool{}
	for _, v := range ruleLookups(num, unit) {
		for _, i := range ix.byNum[v] {
			states[i] = true
		}
	}
	best, dist := -1, nearLines+1
	for _, i := range ix.files[source+"|"+path] {
		s := ix.sigs[i]
		d := max(0, s.Start-line, line-s.End)
		if states[i] && d < dist {
			best, dist = i, d
		}
	}
	return best
}
