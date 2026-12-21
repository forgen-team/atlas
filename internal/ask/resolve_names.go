package ask

import (
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 백틱 없이 쓴 코드 이름(괄호 안 이름, PascalCase·camelCase·UPPER_SNAKE, 파일명)도
// unknown 이 가리키는 코드로 본다. 다만 색인에 있는 것만: 낱말을 코드로 잘못 읽지 않게.
// 그리고 라운드가 이어질 때 남은 질문(rest)이 원래 unknown 의 코드 이름·핵심 낱말과
// 하나도 겹치지 않으면 원래 질문 밖으로 번진 것이라 더 읽지 않는다.

var (
	rePascal     = regexp.MustCompile(`\b[A-Z][a-z0-9]+(?:[A-Z][a-z0-9]*)+[A-Za-z0-9]*\b`)
	reCamel      = regexp.MustCompile(`\b[a-z][a-z0-9]*[A-Z][A-Za-z0-9]*\b`)
	reUpperSnake = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)
	reParen      = regexp.MustCompile(`[(（]([^()（）]{2,80})[)）]`)
	reParenSplit = regexp.MustCompile(`[\s,·/、]+`)
)

// nameCandidates are the code names a text writes without backticks: strong
// ones look like code by their shape (a file name, PascalCase, camelCase,
// UPPER_SNAKE); weak ones are any identifier inside parentheses
// ("분리 계산기(공제·비공제)" holds words, "(ShopOrder…)" a name).
func nameCandidates(text string) (strong, weak []string) {
	text = reBacktick.ReplaceAllString(text, " ") // backticked names are codeNames' already
	add := func(list *[]string, s string) {
		s = strings.Trim(s, ".,:;!?'\"")
		if s != "" && !contains(strong, s) && !contains(weak, s) {
			*list = append(*list, s)
		}
	}
	for _, re := range []*regexp.Regexp{reFileName, rePascal, reCamel, reUpperSnake} {
		for _, m := range re.FindAllString(text, -1) {
			add(&strong, m)
		}
	}
	for _, m := range reParen.FindAllStringSubmatch(text, -1) {
		for _, w := range reParenSplit.Split(m[1], -1) {
			if utf8.RuneCountInString(w) >= 2 && reCodeIdent.MatchString(w) {
				add(&weak, w)
			}
		}
	}
	return strong, weak
}

// bareNames are the names an unknown writes without backticks that the
// index has: a strong one as a file, a symbol or a word of the code; a weak
// one (in parentheses) only as a file or a symbol.
func (r *reader) bareNames(u Unknown) ([]string, error) {
	have := codeNames(u)
	strong, weak := nameCandidates(u.Question + "\n" + u.Missing)
	var out []string
	for i, list := range [][]string{strong, weak} {
		for _, n := range list {
			if contains(have, n) || contains(out, n) {
				continue
			}
			ok, err := r.indexed(n, i == 0)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// indexed: a name is a file or a symbol of the pack's code (or, with words,
// a whole word of it); cached for the reader's life.
func (r *reader) indexed(name string, words bool) (bool, error) {
	if r.known == nil {
		r.known = map[string]bool{}
	}
	k := name
	if words {
		k = "\x00" + name
	}
	if ok, seen := r.known[k]; seen {
		return ok, nil
	}
	sites, err := r.sites(name)
	if err != nil {
		return false, err
	}
	ok := len(sites) > 0
	if !ok && words && reCodeIdent.MatchString(name) {
		res, err := r.searchIndex(name)
		if err != nil {
			return false, err
		}
		ok = res.found()
	}
	r.known[k] = ok
	return ok, nil
}

// --- staying on the original question ---

// scopeStop are words every question about code uses: they say nothing of what it is about.
var scopeStop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`어떤 어떻게 어디 어디서 어디에 언제 무엇 무엇인 무슨 왜 정확히 실제 실제로 코드 내용 부분 처리 사용 경우 이후 이전 다른 해당 값 화면 함수 파일 정의 구현 본문 결과 조건 정보 어느 나머지 모든 있는 없는 하는 되는 쓰이 쓰는 쓰나 어디서도 읽는 넘기 바꾸 만드 확인
		what which where when how why does do is are the a an of in on to for with and or from by this that code value file function screen used use uses any other`) {
		scopeStop[w] = true
	}
}

// particles are Korean endings stripped from a word before it is compared (입력칸은 → 입력칸).
var particles = []string{"에서는", "에서도", "에서", "으로는", "으로", "하나요", "되나요", "있나요", "인가요", "합니까", "입니까", "까지", "부터", "에는", "에도", "이나", "나요", "은", "는", "이", "가", "을", "를", "의", "에", "로", "와", "과", "도", "만", "요"}

func stem(w string) string {
	w = strings.ToLower(w)
	for _, p := range particles {
		if strings.HasSuffix(w, p) && utf8.RuneCountInString(w)-utf8.RuneCountInString(p) >= 2 {
			return strings.TrimSuffix(w, p)
		}
	}
	return w
}

// scopeOf is what an unknown is about: its code names (a file also by its
// base name) and its words, less the words of the user's question (common:
// every unknown of the answer shares them).
func scopeOf(u Unknown, common map[string]bool) map[string]bool {
	out := map[string]bool{}
	names := codeNames(u)
	strong, weak := nameCandidates(u.Question + "\n" + u.Missing)
	for _, n := range append(append(names, strong...), weak...) {
		n = strings.ToLower(n)
		out[n] = true
		base := path.Base(n)
		out[strings.TrimSuffix(base, path.Ext(base))] = true
	}
	for _, w := range reWord.FindAllString(u.Question+" "+u.Missing, -1) {
		s := stem(w)
		if utf8.RuneCountInString(s) >= 2 && !scopeStop[s] && !common[s] {
			out[s] = true
		}
	}
	return out
}

// questionStems are the stems of the user's question.
func questionStems(q string) map[string]bool {
	out := map[string]bool{}
	for _, w := range reWord.FindAllString(q, -1) {
		out[stem(w)] = true
	}
	return out
}

// staysOn: a rest shares a code name or a word with the scope it came from.
func staysOn(rest, origin map[string]bool) bool {
	for w := range rest {
		if origin[w] {
			return true
		}
	}
	return false
}
