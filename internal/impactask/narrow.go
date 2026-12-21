package impactask

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/filerole"
)

// A follow-up that leaves targets out ("결제 쪽은 빼고", "문구 사전 파일은
// 제외하고", "leave out payments") or keeps only some ("결제만", "only
// payments") changes what the turn analyzes: the targets it names go (or
// stay), and the impact analysis runs again on the rest. Deterministic: the
// words of that clause are matched against each target's feature and code
// name, and a few words name a kind of file (문구 사전, 테스트, 생성 파일).

var (
	// leaveOutKo is the clause before 빼고·제외 ("…, 결제 쪽은 빼고, …").
	leaveOutKo = regexp.MustCompile(`([^,.!?\n]+?)\s*(?:빼고|빼줘|빼 줘|빼 주세요|빼서|빼면|제외하고|제외해|제외한|제외)`)
	leaveOutEn = regexp.MustCompile(`(?i)\b(?:leave out|leaving out|without|except|exclude|excluding|skip)\s+([^,.!?\n]+)`)
	// onlyKo is a word ending in 만 ("결제만", "결제 쪽만"); onlyEn "only …".
	onlyKo = regexp.MustCompile(`([^\s,.!?\n]+)(?:\s*쪽)?만(?:\s|$|[,.!?])`)
	onlyEn = regexp.MustCompile(`(?i)\bonly\s+([^,.!?\n]+)`)
)

// particles are Korean endings stripped from a word ("결제는" → "결제").
var particles = []string{"에서", "에", "으로", "은", "는", "이", "가", "을", "를", "도", "의", "와", "과", "로", "쪽"}

// filler words name nothing by themselves.
var filler = map[string]bool{
	"파일": true, "쪽": true, "쪽은": true, "쪽을": true, "쪽도": true, "쪽이": true, "부분": true, "코드": true, "관련": true, "것": true, "거": true, "건": true, "그": true, "이": true, "저": true,
	"file": true, "files": true, "code": true, "the": true, "part": true, "parts": true, "side": true, "and": true, "please": true,
}

// kinds are words that name a kind of file rather than a name.
var kinds = map[string]func(path string) bool{
	"문구": filerole.IsDictionary, "사전": filerole.IsDictionary, "번역": filerole.IsDictionary, "다국어": filerole.IsDictionary,
	"i18n": filerole.IsDictionary, "locale": filerole.IsDictionary, "locales": filerole.IsDictionary, "dictionary": filerole.IsDictionary, "translations": filerole.IsDictionary,
	"테스트": filerole.IsTest, "test": filerole.IsTest, "tests": filerole.IsTest,
	"생성": isGenerated, "generated": isGenerated,
}

func isGenerated(p string) bool { return filerole.Of(p) == filerole.Generated }

// narrow is the targets a follow-up keeps, and whether it changes them: some
// left out (never all), or only some kept.
func narrow(question string, targets []Target) ([]Target, bool) {
	if len(targets) < 2 {
		return targets, false
	}
	var out, only []string
	for _, m := range leaveOutKo.FindAllStringSubmatch(question, -1) {
		out = append(out, m[1])
	}
	for _, m := range leaveOutEn.FindAllStringSubmatch(question, -1) {
		out = append(out, m[1])
	}
	for _, m := range onlyKo.FindAllStringSubmatch(question, -1) {
		only = append(only, m[1])
	}
	for _, m := range onlyEn.FindAllStringSubmatch(question, -1) {
		only = append(only, m[1])
	}
	keep := targets
	if words := phraseWords(out); len(words) > 0 {
		var rest []Target
		for _, t := range keep {
			if !matches(t, words) {
				rest = append(rest, t)
			}
		}
		if len(rest) > 0 {
			keep = rest
		}
	}
	if words := phraseWords(only); len(words) > 0 {
		var hit []Target
		for _, t := range keep {
			if matches(t, words) {
				hit = append(hit, t)
			}
		}
		if len(hit) > 0 {
			keep = hit
		}
	}
	return keep, len(keep) < len(targets)
}

// phraseWords are the naming words of the clauses (particles and filler gone).
func phraseWords(clauses []string) []string {
	var out []string
	for _, c := range clauses {
		for _, w := range strings.FieldsFunc(strings.ToLower(c), func(r rune) bool {
			return unicode.IsSpace(r) || (unicode.IsPunct(r) && r != '.' && r != '_' && r != '/' && r != '#' && r != '-')
		}) {
			w = strings.Trim(w, ".")
			for _, p := range particles {
				if s, ok := strings.CutSuffix(w, p); ok && utf8.RuneCountInString(s) >= 2 {
					w = s
					break
				}
			}
			if utf8.RuneCountInString(w) >= 2 && !filler[w] {
				out = append(out, w)
			}
		}
	}
	return out
}

// matches: a word is in the target's feature or code name, or names its kind of file.
func matches(t Target, words []string) bool {
	path := targetPath(t.Key)
	hay := strings.ToLower(t.Feature + " " + t.Label + " " + t.Key)
	for _, w := range words {
		if kind, ok := kinds[w]; ok {
			if path != "" && kind(path) {
				return true
			}
			continue
		}
		if strings.Contains(hay, w) {
			return true
		}
	}
	return false
}

// targetPath is the file of a symbols target ("source:path#name" → "path").
func targetPath(key string) string {
	_, rest, ok := strings.Cut(key, ":")
	if !ok {
		return ""
	}
	path, _, _ := strings.Cut(rest, "#")
	return path
}
