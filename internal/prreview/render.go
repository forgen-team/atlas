package prreview

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Languages of the comment.
const (
	LangKO = "ko"
	LangEN = "en"
)

// msgs holds the comment wording; ko is polite 해요체, en plain.
type msgs struct {
	title, headline, headChecks, rulesH, rulesMore, rulesOut, hiddenTitle, codeTitle    string
	rulesNoCards, rulesNoIndex, rulesNotLinked, onLines, offLines, changed, reached     string
	checksH, checkLine                                                                  string
	scopeH, scopeChanged, scopeReached, scopeNoReach, scopeRepos, scopeCert, scopeComps string
	scopeCoupled, scopeTop                                                              string
	peopleH, peopleNone, owner, recent                                                  string
	testsH, testsLine, noPair, pairUnchanged, nameRule, nameGraph, testsNone            string
	limitsH, notIndexed, truncated, unseen, snapshotBehind, always                      string
	summaryH, footer, more                                                              string
	status, grade, basis, method, checkKind                                             map[string]string
}

var messages = map[string]msgs{
	LangKO: {
		title:          "## atlas 변경 검토",
		headline:       "`%s`…`%s` · 바뀐 파일 %d개(코드 %d) · 걸리는 업무 규칙 %d · 물어볼 사람 %d · 빠진 테스트 %d",
		headChecks:     " · 규칙 카드 없이 바뀐 조건 %d",
		rulesH:         "### 건드리는 업무 규칙",
		rulesNoCards:   "- 연결된 규칙이 없어요: 이 작업 공간에 아직 정책 카드가 없어요. `atlas policy <작업공간>` 으로 코드에서 규칙 후보를 뽑은 뒤 다시 검토해요.",
		rulesNoIndex:   "- 연결된 규칙이 없어요: 바뀐 파일이 코드 지도에 하나도 없어요(아래 '보지 못한 것' 참고).",
		rulesNotLinked: "- 연결된 규칙이 없어요: 작업 공간의 정책 카드 %d장 중 바뀐 코드나 그 코드를 쓰는 곳에 걸린 카드가 없어요.",
		rulesMore:      "- 외 %d개는 atlas 화면에서 봐요.",
		rulesOut:       "- 반려·근거 사라짐 카드 %d개는 뺐어요.",
		hiddenTitle:    "제목 숨김 · 카드 %s",
		codeTitle:      "코드에서 뽑은 규칙 후보 · 카드 %s",
		onLines:        "바뀐 줄",
		offLines:       "바뀐 파일 · 바뀐 줄 밖",
		changed:        "직접 변경",
		reached:        "바뀐 코드를 쓰는 곳",
		checksH:        "- 바뀐 줄에 있지만 아직 규칙 카드가 없는 것:",
		checkLine:      "  - %s %d행 — %s [코드 지도]",
		scopeH:         "### 영향 범위",
		scopeChanged:   "- 직접 변경: 파일 %d개 · 심볼 %d개 (코드 지도에 있는 파일 %d개)",
		scopeReached:   "- 바뀐 코드를 쓰는 곳: %d곳 · 바뀐 파일 밖 파일 %d개 (import·호출·HTTP·DB 연결)",
		scopeNoReach:   "- 바뀐 코드를 쓰는 다른 코드를 찾지 못했어요 (import·호출·HTTP·DB 연결 기준)",
		scopeRepos:     " · 저장소 %d개에 걸쳐",
		scopeCert:      "- 연결 근거: %s",
		scopeComps:     "- 컴포넌트: %s",
		scopeCoupled:   "- 함께 자주 바뀌는 파일: %d개 [이력 추정]",
		scopeTop:       "- 먼저 볼 파일:",
		peopleH:        "### 물어볼 사람",
		peopleNone:     "- 소유권·최근 커밋 기록이 없어요.",
		owner:          "- %s — 영향 파일 %d개, 평균 점유율 %.0f%% [이력 소유권 · %s]",
		recent:         "- %s — 바뀐 파일의 최근 커밋 %d개 [최근 커밋]",
		testsH:         "### 빠진 테스트",
		testsLine:      "- 바뀐 코드 파일 %d개 중 테스트도 함께 바뀐 파일 %d개 · 바뀐 테스트 파일 %d개",
		noPair:         "- `%s` — 이름이 맞는 테스트 파일이 없어요 [%s]",
		pairUnchanged:  "- `%s` — 테스트 %s 가 있지만 이번 변경에서 안 바뀌었어요 [%s]",
		nameRule:       "이름 규칙",
		nameGraph:      "이름 규칙 · 정적 그래프로도 닿는 테스트 없음",
		testsNone:      "- 빠진 테스트가 보이지 않아요.",
		limitsH:        "### 이 검토가 보지 못한 것",
		notIndexed:     "- 코드 지도 밖이라 영향을 따지지 못한 코드 파일 %d개",
		truncated:      "- 닿는 곳이 너무 많아 일부만 담았어요",
		unseen:         "- 정적 분석 한계: %s",
		snapshotBehind: "- 코드 지도가 `%s` 기준이라 head 와 달라요 — 새로 생긴 코드는 빠질 수 있어요",
		always:         "- DB 트리거·큐 소비자·환경 변수로 바뀌는 동작·외부 웹훅은 원래 보이지 않아요",
		summaryH:       "### 요약 (AI · 인용 검증 통과분)",
		footer:         "<sub>atlas %s · LLM 없이 코드 지도·git 이력으로 만든 결정적 결과예요 · 코드 원문은 싣지 않아요(코드에서 뽑은 후보는 제목도 코드 식이라 빼요) · [ ] 안은 각 항목의 근거예요</sub>",
		more:           "외 %d개",
		status:         map[string]string{"confirmed": "확인됨", "needs_recheck": "다시 확인 필요", "asked": "질문 중", "unreviewed": "확인 전 후보"},
		grade:          map[string]string{"code": "코드 근거", "doc": "문서 근거", "inferred": "추정", "unknown": "근거 미상"},
		basis:          map[string]string{BasisStatic: "정적 그래프", BasisHistory: "이력 추정", BasisRelated: "함께 쓰임 추정"},
		method:         map[string]string{"evidence": "근거 위치", "": "연결"},
		checkKind:      map[string]string{CheckPermission: "권한·역할 조건", CheckGuard: "조기 반환 조건", CheckCandidate: "카드가 아직 없는 규칙 후보"},
	},
	LangEN: {
		title:          "## atlas change review",
		headline:       "`%s`…`%s` · files changed: %d (code: %d) · business rules touched: %d · people to ask: %d · missing tests: %d",
		headChecks:     " · changed conditions with no rule card: %d",
		rulesH:         "### Business rules touched",
		rulesNoCards:   "- No rule is linked: this workspace has no policy cards yet. Run `atlas policy <workspace>` to read rule candidates from the code, then review again.",
		rulesNoIndex:   "- No rule is linked: none of the changed files is in the code map (see what this review could not see, below).",
		rulesNotLinked: "- No rule is linked: none of the workspace's %d policy cards points at the changed code or at code that uses it.",
		rulesMore:      "- %d more in the atlas app.",
		rulesOut:       "- %d rejected or orphaned cards left out.",
		hiddenTitle:    "title hidden · card %s",
		codeTitle:      "rule candidate read from code · card %s",
		onLines:        "on the changed lines",
		offLines:       "in a changed file, not on the changed lines",
		changed:        "changed code",
		reached:        "code that uses the change",
		checksH:        "- On the changed lines, with no rule card yet:",
		checkLine:      "  - %s line %d — %s [code map]",
		scopeH:         "### Impact scope",
		scopeChanged:   "- Changed — files: %d · symbols: %d · files in the code map: %d",
		scopeReached:   "- Code that uses the change — places: %d · files outside the change: %d (through imports, calls, HTTP, DB)",
		scopeNoReach:   "- No other code was found that uses the changed code (imports, calls, HTTP, DB)",
		scopeRepos:     " · across %d repositories",
		scopeCert:      "- Link basis: %s",
		scopeComps:     "- Components: %s",
		scopeCoupled:   "- Files that often change together: %d [history estimate]",
		scopeTop:       "- Look at first:",
		peopleH:        "### Who to ask",
		peopleNone:     "- No ownership or recent commit record.",
		owner:          "- %s — %d affected files, mean ownership %.0f%% [history ownership · %s]",
		recent:         "- %s — %d recent commits on the changed files [recent commits]",
		testsH:         "### Missing tests",
		testsLine:      "- Changed code files: %d · with their test changed too: %d · test files changed: %d",
		noPair:         "- `%s` — no test file by name [%s]",
		pairUnchanged:  "- `%s` — has tests %s but they did not change [%s]",
		nameRule:       "name rule",
		nameGraph:      "name rule · no test reaches it in the static graph either",
		testsNone:      "- No missing test found.",
		limitsH:        "### What this review could not see",
		notIndexed:     "- %d changed code files outside the code map (impact not traced)",
		truncated:      "- Too many reached places; only part is listed",
		unseen:         "- Static analysis limits: %s",
		snapshotBehind: "- The code map was read at `%s`, not at head — new code may be missing",
		always:         "- DB triggers, queue consumers, env-driven behaviour and external webhooks are never visible",
		summaryH:       "### Summary (AI · citation-checked)",
		footer:         "<sub>atlas %s · deterministic result from the code map and git history, no LLM · no source code is quoted (titles of candidates read from code are code too, so they are left out) · [ ] is what each item rests on</sub>",
		more:           "%d more",
		status:         map[string]string{"confirmed": "confirmed", "needs_recheck": "needs re-check", "asked": "asked", "unreviewed": "unreviewed candidate"},
		grade:          map[string]string{"code": "code evidence", "doc": "doc evidence", "inferred": "inferred", "unknown": "unknown basis"},
		basis:          map[string]string{BasisStatic: "static graph", BasisHistory: "history estimate", BasisRelated: "shared-use estimate"},
		method:         map[string]string{"evidence": "evidence anchor", "": "link"},
		checkKind:      map[string]string{CheckPermission: "a permission or role check", CheckGuard: "an early-exit check", CheckCandidate: "a rule candidate with no card yet"},
	},
}

// certOrder is the order of link certainties in the scope line.
var certOrder = []string{"static", "scip", "string_match", "name_only", "related"}

var certLabel = map[string]map[string]string{
	LangKO: {"static": "정적 확정", "scip": "정적 확정(타입)", "string_match": "문자열 대조", "name_only": "이름만 일치", "related": "추정"},
	LangEN: {"static": "static", "scip": "static (types)", "string_match": "string match", "name_only": "name only", "related": "estimate"},
}

// RenderOptions shape the Markdown.
type RenderOptions struct {
	Lang     string // en (default) | ko
	Version  string // atlas version in the footer
	MaxItems int    // 0 = DefaultMaxItems
}

// Markdown renders the report as one PR comment (starts with Marker).
func Markdown(rep Report, o RenderOptions) string {
	lang := o.Lang
	if _, ok := messages[lang]; !ok {
		lang = LangEN
	}
	m := messages[lang]
	maxN := o.MaxItems
	if maxN <= 0 {
		maxN = DefaultMaxItems
	}
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("%s", Marker)
	line("%s", m.title)
	line("")
	head := fmt.Sprintf(m.headline, plain(short(rep.Base)), plain(short(rep.Head)), rep.Scope.ChangedFiles, rep.Scope.ChangedCode,
		len(rep.Rules), len(rep.People), rep.Tests.Missing())
	if len(rep.Checks) > 0 {
		head += fmt.Sprintf(m.headChecks, len(rep.Checks))
	}
	line("%s", head)
	if len(rep.Summary) > 0 {
		line("")
		line("%s", m.summaryH)
		line("")
		for _, s := range rep.Summary[:min(len(rep.Summary), maxN)] {
			line("- %s", text(s, 300))
		}
	}
	writeRules(&b, rep, m, maxN)
	writeScope(&b, rep.Scope, m, lang, maxN)
	writePeople(&b, rep.People, m, maxN)
	writeTests(&b, rep.Tests, m, maxN)
	writeLimits(&b, rep.Limits, m)
	line("")
	line(m.footer, text(o.Version, 40))
	return b.String()
}

func writeRules(b *strings.Builder, rep Report, m msgs, maxN int) {
	fmt.Fprintf(b, "\n%s\n\n", m.rulesH)
	if len(rep.Rules) == 0 {
		switch {
		case rep.PolicyCards == 0:
			b.WriteString(m.rulesNoCards + "\n")
		case rep.Scope.IndexedFiles == 0:
			b.WriteString(m.rulesNoIndex + "\n")
		default:
			fmt.Fprintf(b, m.rulesNotLinked+"\n", rep.PolicyCards)
		}
	}
	for _, r := range rep.Rules[:min(len(rep.Rules), maxN)] {
		var title string
		switch {
		case r.Title != "":
			title = text(r.Title, 120)
		case r.TitleHidden == "code":
			title = fmt.Sprintf(m.codeTitle, code(shortID(r.CardID)))
		default:
			title = fmt.Sprintf(m.hiddenTitle, code(shortID(r.CardID)))
		}
		where := m.reached
		switch {
		case r.Lines == "on":
			where = m.onLines
		case r.Lines == "off":
			where = m.offLines
		case r.Changed:
			where = m.changed
		}
		method := m.method[r.Method]
		if method == "" {
			method = m.method[""]
		}
		fmt.Fprintf(b, "- **%s** %s — %s (%s) [%s · %s]\n", label(m.status, r.Status), title, code(r.At), where, label(m.grade, r.Grade), method)
	}
	if n := len(rep.Rules) - maxN; n > 0 {
		fmt.Fprintf(b, m.rulesMore+"\n", n)
	}
	if rep.RulesOut > 0 {
		fmt.Fprintf(b, m.rulesOut+"\n", rep.RulesOut)
	}
	if len(rep.Checks) == 0 {
		return
	}
	b.WriteString(m.checksH + "\n")
	for _, c := range rep.Checks[:min(len(rep.Checks), maxN)] {
		fmt.Fprintf(b, m.checkLine+"\n", code(c.At), c.Start, label(m.checkKind, c.Kind))
	}
	if n := len(rep.Checks) - maxN; n > 0 {
		fmt.Fprintf(b, "  - "+m.more+"\n", n)
	}
}

func writeScope(b *strings.Builder, s Scope, m msgs, lang string, maxN int) {
	fmt.Fprintf(b, "\n%s\n\n", m.scopeH)
	fmt.Fprintf(b, m.scopeChanged+"\n", s.ChangedFiles, s.ChangedSymbols, s.IndexedFiles)
	reach := m.scopeNoReach
	if s.Reached > 0 {
		reach = fmt.Sprintf(m.scopeReached, s.Reached, s.DependentFiles)
	}
	if s.Sources > 1 {
		reach += fmt.Sprintf(m.scopeRepos, s.Sources)
	}
	b.WriteString(reach + "\n")
	var certs []string
	for _, c := range certOrder {
		if n := s.ByCertainty[c]; n > 0 {
			certs = append(certs, fmt.Sprintf("%s %d", certLabel[lang][c], n))
		}
	}
	if len(certs) > 0 {
		fmt.Fprintf(b, m.scopeCert+"\n", strings.Join(certs, " · "))
	}
	if len(s.Components) > 0 {
		comps := make([]string, 0, maxN)
		for _, c := range s.Components[:min(len(s.Components), maxN)] {
			comps = append(comps, text(c, 80))
		}
		if n := len(s.Components) - maxN; n > 0 {
			comps = append(comps, fmt.Sprintf(m.more, n))
		}
		fmt.Fprintf(b, m.scopeComps+"\n", strings.Join(comps, ", "))
	}
	if s.Coupled > 0 {
		fmt.Fprintf(b, m.scopeCoupled+"\n", s.Coupled)
	}
	if len(s.Top) == 0 {
		return
	}
	b.WriteString(m.scopeTop + "\n")
	for _, f := range s.Top[:min(len(s.Top), maxN)] {
		bases := make([]string, len(f.Basis))
		for i, x := range f.Basis {
			bases[i] = m.basis[x]
		}
		fmt.Fprintf(b, "  - %s [%s]\n", code(f.Source+"/"+f.Path), strings.Join(bases, " · "))
	}
}

func writePeople(b *strings.Builder, ps []Person, m msgs, maxN int) {
	fmt.Fprintf(b, "\n%s\n\n", m.peopleH)
	if len(ps) == 0 {
		b.WriteString(m.peopleNone + "\n")
	}
	for _, p := range ps[:min(len(ps), maxN)] {
		if p.Basis == BasisOwnership {
			fmt.Fprintf(b, m.owner+"\n", text(p.Name, 60), p.Files, p.Share*100, text(p.Window, 10))
			continue
		}
		fmt.Fprintf(b, m.recent+"\n", text(p.Name, 60), p.Commits)
	}
}

func writeTests(b *strings.Builder, t TestReport, m msgs, maxN int) {
	fmt.Fprintf(b, "\n%s\n\n", m.testsH)
	fmt.Fprintf(b, m.testsLine+"\n", t.CodeFiles, t.Covered, t.TestsChanged)
	graph := map[string]bool{} // changed files the static graph also finds no test for
	for _, at := range t.GraphUntestedK {
		p, _, _ := strings.Cut(at, "#")
		graph[p] = true
	}
	basis := func(p string) string {
		if graph[p] {
			return m.nameGraph
		}
		return m.nameRule
	}
	shown := 0
	for _, p := range t.NoPair {
		if shown == maxN {
			break
		}
		shown++
		fmt.Fprintf(b, m.noPair+"\n", plain(p), basis(p))
	}
	for _, p := range t.PairUnchanged {
		if shown == maxN {
			break
		}
		shown++
		names := make([]string, 0, 2)
		for _, x := range p.Tests[:min(len(p.Tests), 2)] {
			names = append(names, code(x))
		}
		if n := len(p.Tests) - 2; n > 0 {
			names = append(names, fmt.Sprintf(m.more, n))
		}
		fmt.Fprintf(b, m.pairUnchanged+"\n", plain(p.Path), strings.Join(names, ", "), basis(p.Path))
	}
	if n := len(t.NoPair) + len(t.PairUnchanged) - shown; n > 0 {
		fmt.Fprintf(b, "- "+m.more+"\n", n)
	}
	if t.Missing() == 0 {
		b.WriteString(m.testsNone + "\n")
	}
}

func writeLimits(b *strings.Builder, l Limits, m msgs) {
	fmt.Fprintf(b, "\n%s\n\n", m.limitsH)
	if l.SnapshotBehind {
		fmt.Fprintf(b, m.snapshotBehind+"\n", plain(short(l.SnapshotCommit)))
	}
	if l.NotIndexed > 0 {
		fmt.Fprintf(b, m.notIndexed+"\n", l.NotIndexed)
	}
	if l.Truncated {
		b.WriteString(m.truncated + "\n")
	}
	if len(l.Unseen) > 0 {
		kinds := make([]string, 0, len(l.Unseen))
		for k := range l.Unseen {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		parts := make([]string, len(kinds))
		for i, k := range kinds {
			parts[i] = fmt.Sprintf("%s %d", text(k, 40), l.Unseen[k])
		}
		fmt.Fprintf(b, m.unseen+"\n", strings.Join(parts, " · "))
	}
	b.WriteString(m.always + "\n")
}

func label(table map[string]string, k string) string {
	if v, ok := table[k]; ok {
		return v
	}
	return text(k, 30)
}

// short cuts a full commit hash to 10 characters; refs stay as they are.
func short(ref string) string {
	if len(ref) == 40 && strings.Trim(ref, "0123456789abcdef") == "" {
		return ref[:10]
	}
	return ref
}

func shortID(id string) string {
	if len(id) > 10 {
		return id[:10]
	}
	return id
}

// plain is a value placed inside an existing code span of a message: no
// backticks or line breaks can leave it.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '`':
			return '\''
		case '\n', '\r', '\t':
			return ' '
		}
		return r
	}, s)
	return clip(s, 200)
}

// code puts a path or symbol in a code span (where Markdown, HTML and
// mentions do nothing).
func code(s string) string { return "`" + plain(s) + "`" }

// mdSpecial are escaped in free text so a card title or a name cannot make
// links, images, HTML, headings or tables in the comment.
var mdSpecial = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", "&lt;", ">", "&gt;",
	"#", `\#`, "|", `\|`, "~", `\~`, "!", `\!`, "\n", " ", "\r", " ",
	// A zero-width space after @ keeps a name or title from notifying a GitHub user.
	"@", "@​")

// text is free text (card title, person name) made inert and clipped.
func text(s string, max int) string { return mdSpecial.Replace(clip(strings.TrimSpace(s), max)) }

func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}
