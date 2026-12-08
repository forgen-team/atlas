package review

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
)

// PlainTitle turns a policy card title that is a code fragment
// ("pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환", policy
// candidateTitle) into business words, deterministically (no LLM). Other
// kinds (component paths, term pairs) and titles a person or narration (L2)
// wrote are returned as is. Order: the code comment the rule came with
// (note) → the message the code shows → the condition put into words → the
// original title. The words follow the server language (plainTitleEn in
// English); the code's own messages stay in their language.
func PlainTitle(kind, title string) string {
	title = oneLine(title)
	switch kind {
	case "question":
		return QuestionTitle(title)
	case "system":
		name, _ := CodeName(title)
		return name
	}
	if kind != "policy" || !LooksLikeCode(title) {
		return title
	}
	if !korean() {
		return plainTitleEn(title)
	}
	head, rest := splitHead(title)
	msg := messageOf(rest)
	switch {
	case head != "" && isNote(head):
		if msg != "" && !strings.HasSuffix(head, "…") && commonPrefix(head, msg) < 6 {
			return clipText(head+" — "+msg, plainTitleMax)
		}
		return clipText(head, plainTitleMax)
	case msg != "":
		return clipText(msg, plainTitleMax)
	}
	if s, ok := plainRule(rest); ok {
		return clipText(predicateHead(head)+s, plainTitleMax)
	}
	if s, ok := plainSchema(rest); ok {
		return clipText(s, plainTitleMax)
	}
	if m := rePermTitle.FindStringSubmatch(rest); m != nil { // hasPermission('netdisk:manage:download')
		return clipText(i18n.T("review.plain.perm", m[1]), plainTitleMax)
	}
	return title
}

var rePermTitle = regexp.MustCompile(`^(?:has|check|require|ensure|assert|verify)\w*\((['"][^'"]+['"](?:, ?['"][^'"]+['"])*)\)$`)

// predicateHead: "웹사이트 수정 권한: " for a rule inside canUpdateWebsite, "" otherwise.
func predicateHead(head string) string {
	if !reCanName.MatchString(head) {
		return ""
	}
	if w := callWords(head); w != head && hasHangul(w) {
		return w + ": "
	}
	return ""
}

var (
	reCanName    = regexp.MustCompile(`^can[A-Z]\w*$`)
	reSchemaRule = regexp.MustCompile(`^(\S+) (?:검증|validates) (.+)$`) // policy candidateTitle, ko / en
	reConstraint = regexp.MustCompile(`(\w+)\(([^()]*(?:\([^()]*\))?[^()]*)\)`)
)

// plainSchema puts "username 검증 MinLength(4)" / "password 검증 min(8).max(100)"
// into words: "사용자 이름은 4자 이상", "비밀번호는 최소 8, 최대 100".
func plainSchema(rest string) (string, bool) {
	m := reSchemaRule.FindStringSubmatch(rest)
	if m == nil {
		return "", false
	}
	field, ok := operand(m[1])
	if !ok {
		return "", false
	}
	var parts []string
	for _, c := range reConstraint.FindAllStringSubmatch(m[2], -1) {
		arg, _, _ := strings.Cut(c[2], ", {")
		arg = strings.TrimSpace(arg)
		if w := constraintWords(c[1], arg); w != "" {
			parts = append(parts, w)
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return topic(field) + " " + strings.Join(parts, ", "), true
}

func constraintWords(name, arg string) string {
	first, second, two := strings.Cut(arg, ",")
	first, second = strings.TrimSpace(first), strings.TrimSpace(second)
	switch name {
	case "MinLength":
		return first + "자 이상"
	case "MaxLength":
		return first + "자 이하"
	case "Length":
		if two {
			return first + "~" + second + "자"
		}
		return first + "자"
	case "min", "gte":
		return "최소 " + first
	case "max", "lte":
		return "최대 " + first
	case "length":
		return first + "자"
	case "Min":
		return first + " 이상"
	case "Max":
		return first + " 이하"
	case "IsIn", "enum", "oneOf", "IsEnum", "nativeEnum":
		return strings.Trim(arg, "[]") + " 중 하나"
	case "email", "IsEmail":
		return "이메일 형식"
	case "regex", "Matches", "matches", "pattern":
		return "형식 검사"
	case "positive", "IsPositive":
		return "양수"
	case "nonnegative":
		return "0 이상"
	case "nonempty":
		return "비울 수 없음"
	}
	return ""
}

const plainTitleMax = 70

var (
	reOperators = regexp.MustCompile(`===|!==|==|!=|&&|\|\||=>|<=|>=| < | > |\$\{`)
	reDotted    = regexp.MustCompile(`[A-Za-z_\p{Hangul}][A-Za-z0-9_]*\.[A-Za-z_\p{Hangul}]`)
	reCamel     = regexp.MustCompile(`\b[a-z][a-z0-9]*[A-Z][A-Za-z0-9]*\b`)
	reSnake     = regexp.MustCompile(`\b[A-Z][A-Z0-9]*_[A-Z0-9_]+\b`)
	reCall      = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*\(`)
	reTemplate  = regexp.MustCompile(`\$\{[^}]*(\}|$)`)
)

// LooksLikeCode reports whether s reads as code rather than words: an
// operator, a template, a dotted path, a camelCase / SNAKE_CASE name or a call.
func LooksLikeCode(s string) bool {
	s = stripQuoted(s)
	return reOperators.MatchString(s) || reDotted.MatchString(s) || reCamel.MatchString(s) ||
		reSnake.MatchString(s) || reCall.MatchString(s)
}

// stripQuoted drops the quoted message parts (a message is words even when
// it holds an identifier) but keeps templates, which are code.
func stripQuoted(s string) string {
	var b strings.Builder
	var quote rune
	for _, r := range s {
		switch {
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			if r == '$' || r == '{' || r == '}' {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// splitHead splits "head: rest" at the first ": " outside quotes ("" head
// when there is none or the title starts with a quote).
func splitHead(title string) (string, string) {
	var quote rune
	for i, r := range title {
		switch {
		case quote == 0 && (r == '\'' || r == '"'):
			if i == 0 {
				return "", title
			}
			quote = r
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && r == ':' && strings.HasPrefix(title[i:], ": "):
			return strings.TrimSpace(title[:i]), strings.TrimSpace(title[i+2:])
		}
	}
	return "", title
}

// isNote: a head that is a sentence (a code comment), not a symbol name.
func isNote(head string) bool {
	return hasHangul(head) && strings.Contains(head, " ") && !reOperators.MatchString(head)
}

// commonPrefix counts the runes two texts start with alike.
func commonPrefix(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n := 0
	for n < len(ra) && n < len(rb) && ra[n] == rb[n] {
		n++
	}
	return n
}

func hasHangul(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// messageOf returns the message the code shows (templates as "…"), "" when
// there is none: the whole rest when it is quoted, the part after the effect
// ("→ 오류 '…'"), or a trailing quote that is not a compared literal.
func messageOf(rest string) string {
	part := ""
	switch {
	case strings.HasPrefix(rest, "'") || strings.HasPrefix(rest, "\""):
		part = rest
	case strings.Contains(rest, " → "):
		_, after, _ := strings.Cut(rest, " → ")
		if i := strings.IndexAny(after, `'"`); i > 0 && after[i-1] == ' ' {
			part = after[i:]
		}
	default:
		if i := strings.LastIndex(rest, " '"); i >= 0 && !endsWithOperator(rest[:i]) {
			part = rest[i+1:]
		}
	}
	for _, q := range quotedParts(part) {
		m := strings.TrimSpace(reTemplate.ReplaceAllString(q, "…"))
		if sentence(m) {
			return m
		}
	}
	return ""
}

var reOneToken = regexp.MustCompile(`^[\w.:/…-]+$`)

// sentence: words people read — Korean (4+ letters), other CJK, or three or
// more words — not a code, key or path.
func sentence(m string) bool {
	if hasHangul(m) {
		return utf8.RuneCountInString(m) >= 4
	}
	if reOneToken.MatchString(m) || LooksLikeCode(m) {
		return false
	}
	cjk, letters := 0, 0
	for _, r := range m {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			cjk++
		case unicode.IsLetter(r):
			letters++
		}
	}
	return cjk >= 2 || letters >= 8 && len(strings.Fields(m)) >= 3
}

func endsWithOperator(s string) bool {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return false
	}
	switch fields[len(fields)-1] {
	case "===", "==", "!==", "!=", "<", ">", "<=", ">=", "&&", "||", "(":
		return true
	}
	return false
}

// quotedParts lists the '…' / "…" parts of s (an unclosed one runs to the end).
func quotedParts(s string) []string {
	var out []string
	var quote rune
	var cur strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
			cur.Reset()
		case quote != 0 && r == '{':
			depth++
			cur.WriteRune(r)
		case quote != 0 && r == '}':
			depth = max(0, depth-1)
			cur.WriteRune(r)
		case quote != 0 && r == quote && depth == 0:
			out = append(out, cur.String())
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		}
	}
	if quote != 0 && cur.Len() > 0 {
		out = append(out, strings.TrimSuffix(cur.String(), "…")+"…")
	}
	return out
}

// effectText: the words of candidateTitle's effect (policy effectWord, and
// effectWordEn of an English workspace).
var effectText = map[string]string{"반환": "여기서 끝냄", "오류": "오류", "값 지정": "값을 정함", "계산": "계산함", "값 선택": "값을 고름",
	"거절": "막음", "허용": "허용함",
	"return": "여기서 끝냄", "error": "오류", "set value": "값을 정함", "compute": "계산함", "pick value": "값을 고름",
	"denied": "막음", "allowed": "허용함"}

// plainRule puts "cond → effect", "NAME = value" or "name → to" into words.
func plainRule(rest string) (string, bool) {
	if cond, effect, ok := strings.Cut(rest, " → "); ok {
		effect, _, _ = strings.Cut(effect, " '")
		words, ok := effectText[strings.TrimSpace(effect)]
		if !ok {
			// transition "status → 'done'": name changes to the value
			name, ok1 := operand(strings.TrimSpace(cond))
			to, ok2 := operand(strings.TrimSpace(effect))
			if ok1 && ok2 {
				return subject(name) + " " + to + "(으)로 바뀜", true
			}
			return "", false
		}
		c, ok := plainCondition(cond)
		if !ok {
			return "", false
		}
		return c + "면 " + words, true
	}
	if name, value, ok := strings.Cut(rest, " = "); ok {
		n, ok1 := operand(strings.TrimSpace(name))
		v, ok2 := operand(strings.TrimSpace(value))
		if ok1 && ok2 {
			return topic(n) + " " + v, true
		}
	}
	return "", false
}

// plainCondition: "a && (b || !c)" → "A이고 B이거나 C가 없으" (the caller adds 면).
func plainCondition(cond string) (string, bool) {
	st, ok := conditionStem(cond)
	if st.batchim {
		st.text += "으"
	}
	return st.text, ok
}

func conditionStem(cond string) (stem, bool) {
	clauses, ops := splitTop(strings.TrimSpace(cond))
	if len(clauses) > 4 {
		return stem{}, false
	}
	var b strings.Builder
	last := stem{}
	for i, cl := range clauses {
		st, ok := atom(cl)
		if !ok {
			return stem{}, false
		}
		b.WriteString(st.text)
		if i < len(ops) {
			if ops[i] == "&&" {
				b.WriteString("고 ")
			} else {
				b.WriteString("거나 ")
			}
		}
		last = st
	}
	return stem{text: b.String(), batchim: last.batchim}, true
}

// stem is a condition without its ending: "…가 없" (batchim: takes 으면).
type stem struct {
	text    string
	batchim bool
}

var compareWords = []struct {
	op   string
	text string
	b    bool
}{
	{"!==", "", false}, {"!=", "", false},
	{"===", "%s %s이", false}, {"==", "%s %s이", false},
	{"<=", "%s %s 이하이", false}, {">=", "%s %s 이상이", false},
	{"<", "%s %s보다 적", true}, {">", "%s %s보다 많", true},
}

func atom(s string) (stem, bool) {
	s = strings.TrimSpace(s)
	if inner, ok := unwrapParens(s); ok {
		return conditionStem(inner)
	}
	for _, cw := range compareWords {
		a, b, ok := strings.Cut(s, " "+cw.op+" ")
		if !ok {
			continue
		}
		left, ok1 := operand(a)
		if strings.TrimSpace(b) == "null" || strings.TrimSpace(b) == "undefined" {
			if !ok1 {
				return stem{}, false
			}
			if strings.HasPrefix(cw.op, "!") {
				return stem{subject(left) + " 있", true}, true
			}
			return stem{subject(left) + " 없", true}, true
		}
		right, ok2 := operand(b)
		if !ok1 || !ok2 {
			return stem{}, false
		}
		text := strings.Replace(strings.Replace(cw.text, "%s", subject(left), 1), "%s", right, 1)
		if cw.op == "!==" || cw.op == "!=" {
			text = subject(left) + " " + subject(right) + " 아니"
		}
		return stem{text, cw.b}, true
	}
	if m := reIncludes.FindStringSubmatch(s); m != nil { // roles.includes(Roles.ADMIN) → 역할에 ADMIN이 있
		list, ok1 := operand(m[2])
		item, ok2 := operand(enumMember(m[3]))
		if ok1 && ok2 {
			if m[1] == "!" {
				return stem{list + "에 " + subject(item) + " 없", true}, true
			}
			return stem{list + "에 " + subject(item) + " 있", true}, true
		}
	}
	if m := reEmptyCall.FindStringSubmatch(s); m != nil { // !isEmpty(exists) → 기존 항목이 있 (not "빈 값이 없")
		o, ok := operand(m[3])
		switch {
		case !ok:
			return stem{}, false
		case m[1] == "!":
			return stem{subject(o) + " 있", true}, true
		case m[2] == "isEmpty" || m[2] == "isBlank":
			return stem{subject(o) + " 비어 있", true}, true
		}
		return stem{subject(o) + " 없", true}, true
	}
	if strings.HasPrefix(s, "!") && !strings.HasPrefix(s, "!=") {
		rest := strings.TrimPrefix(s, "!")
		o, ok := operand(rest)
		if isFlag(rest) {
			return stem{subject(o) + " 아니", false}, ok
		}
		return stem{subject(o) + " 없", true}, ok
	}
	o, ok := operand(s)
	if isFlag(s) {
		return stem{o + "이", false}, ok
	}
	return stem{subject(o) + " 있", true}, ok
}

var (
	reFlagSeg  = regexp.MustCompile(`^(is|has)[A-Z]`)
	reIncludes = regexp.MustCompile(`^(!?)([\w$.?]+)\.includes\((.+)\)$`)
	// reEmptyCall: an emptiness check on one value (lodash / util style).
	reEmptyCall = regexp.MustCompile(`^(!?)(?:[A-Za-z_$][\w$]*\.)?(isEmpty|isBlank|isNil|isNull|isUndefined)\(([^(),]+)\)$`)
)

// enumMember: Roles.ADMIN → ADMIN (the enum's name says nothing more).
func enumMember(s string) string {
	s = strings.TrimSpace(s)
	if holder, member, ok := strings.Cut(s, "."); ok && reEnumHolder.MatchString(holder) && reIdent.MatchString(member) {
		return member
	}
	return s
}

var reEnumHolder = regexp.MustCompile(`^[A-Z][a-z]\w*$`)

// isFlag: the operand's last name is a yes/no flag (user.isAdmin, hasAccess).
func isFlag(s string) bool {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "()"))
	if strings.Contains(s, "(") {
		return false
	}
	segs := strings.Split(strings.ReplaceAll(s, "?.", "."), ".")
	return reFlagSeg.MatchString(segs[len(segs)-1])
}

// unwrapParens: "(x)" → "x" when the outer parens wrap the whole.
func unwrapParens(s string) (string, bool) {
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(s)-1 {
				return "", false
			}
		}
	}
	return s[1 : len(s)-1], true
}

// splitTop splits at && / || outside parens and quotes.
func splitTop(s string) ([]string, []string) {
	var parts, ops []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && i+1 < len(s) && (s[i:i+2] == "&&" || s[i:i+2] == "||"):
			parts = append(parts, strings.TrimSpace(s[start:i]))
			ops = append(ops, s[i:i+2])
			start = i + 2
			i++
		}
	}
	return append(parts, strings.TrimSpace(s[start:])), ops
}

var (
	reNumber = regexp.MustCompile(`^-?[0-9][0-9_]*(\.[0-9]+)?$`)
	reIdent  = regexp.MustCompile(`^[A-Za-z_$\p{Hangul}][A-Za-z0-9_$\p{Hangul}]*$`)
	reWords  = regexp.MustCompile(`[A-Z]+[a-z0-9]*|[a-z]+[0-9]*|[0-9]+`)
)

var (
	reCallOperand   = regexp.MustCompile(`^([A-Za-z_$][\w$.]*)\(.*\)$`)
	rePredicateCall = regexp.MustCompile(`^(can|is|has)[A-Z]`)
)

func lastSegment(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// operand: a literal, a number, a dotted name or a call in words ("" / false when it is an expression).
func operand(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if inner, ok := unwrapParens(s); ok {
		return operand(inner)
	}
	s = strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "await ")), "?.", ".")
	if m := reCallOperand.FindStringSubmatch(s); m != nil && rePredicateCall.MatchString(lastSegment(m[1])) {
		return callWords(m[1]), true
	}
	switch {
	case s == "":
		return "", false
	case reNumber.MatchString(s):
		return s, true
	case s == "true":
		return "참", true
	case s == "false":
		return "거짓", true
	case len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0]:
		return "'" + s[1:len(s)-1] + "'", true
	}
	segs := strings.Split(s, ".")
	var words []string
	count := false
	for i, seg := range segs {
		if !reIdent.MatchString(seg) {
			return "", false
		}
		if i == len(segs)-1 && i > 0 && (seg == "length" || seg == "size") {
			count = true
			continue
		}
		if dropSegment[seg] && len(segs) > 1 {
			continue
		}
		words = append(words, segmentWords(seg))
	}
	if len(words) == 0 {
		words = []string{segmentWords(segs[len(segs)-1])}
	}
	out := strings.Join(words, " ")
	if count {
		out += " 개수"
	}
	return out, true
}

// callWords: a predicate call in words — canUpdateWebsite(…) → "웹사이트 수정 권한",
// isExpired(…) → "만료", other calls by their name's words.
func callWords(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	parts := reWords.FindAllString(name, -1)
	if len(parts) > 1 && strings.EqualFold(parts[0], "can") {
		var ko []string
		for i := len(parts) - 1; i >= 1; i-- { // English verb-object → Korean object-verb
			w, ok := wordKo[strings.ToLower(parts[i])]
			if !ok {
				return name
			}
			if w != "" {
				ko = append(ko, w)
			}
		}
		return strings.Join(ko, " ") + " 권한"
	}
	return segmentWords(name)
}

// dropSegment: holder names that say nothing about the rule (row.기준 → 기준).
var dropSegment = map[string]bool{"this": true, "props": true, "state": true, "row": true, "data": true, "params": true,
	"req": true, "request": true, "body": true, "payload": true, "args": true, "options": true, "opts": true, "ctx": true,
	"self": true, "input": true, "values": true, "form": true, "dto": true, "query": true}

// segmentWords: Korean as is; an English name in words when every word is
// known (memoPinLimit → 메모 고정 상한), else the name itself.
func segmentWords(seg string) string {
	if hasHangul(seg) {
		return seg
	}
	parts := reWords.FindAllString(seg, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if reNumber.MatchString(p) {
			out = append(out, p)
			continue
		}
		w, ok := wordKo[strings.ToLower(p)]
		if !ok {
			return seg
		}
		if w != "" {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return seg
	}
	return strings.Join(out, " ")
}

// wordKo: common name words in code ("" = drop: is, has, …).
var wordKo = map[string]string{
	"is": "", "has": "", "should": "", "can": "", "get": "", "in": "", "of": "", "at": "", "by": "", "to": "",
	"pin": "고정", "pinned": "고정된 것", "limit": "상한", "max": "최대", "min": "최소", "count": "개수", "cnt": "개수",
	"length": "개수", "size": "크기", "total": "합계", "sum": "합계", "key": "키", "type": "종류", "kind": "종류",
	"status": "상태", "state": "상태", "date": "날짜", "time": "시각", "hour": "시", "hours": "시간", "minute": "분",
	"minutes": "분", "day": "일", "days": "일수", "month": "월", "year": "연도", "user": "사용자", "role": "역할",
	"permission": "권한", "permissions": "권한", "price": "금액", "amount": "금액", "fee": "요금", "phone": "전화번호",
	"number": "번호", "no": "번호", "id": "ID", "name": "이름", "memo": "메모", "memos": "메모", "message": "메시지",
	"retry": "재시도", "retries": "재시도", "attempt": "시도", "attempts": "시도", "expired": "만료됨", "expire": "만료",
	"enabled": "켜짐", "disabled": "꺼짐", "active": "활성", "deleted": "삭제", "file": "파일", "files": "파일",
	"page": "페이지", "index": "순번", "list": "목록", "items": "항목", "item": "항목", "patient": "환자",
	"patients": "환자", "hospital": "병원", "reservation": "예약", "schedule": "일정", "payment": "결제",
	"card": "카드", "ad": "광고", "env": "환경 변수", "empty": "빈 값", "valid": "유효", "invalid": "무효",
	"error": "오류", "result": "결과", "now": "지금", "start": "시작", "end": "끝", "duration": "기간",
	"version": "버전", "admin": "관리자", "owner": "소유자", "tx": "거래", "seq": "일련", "caller": "발신",
	"holder": "명의자", "point": "포인트", "points": "포인트", "coupon": "쿠폰", "stock": "재고", "quantity": "수량",
	"qty": "수량", "rate": "비율", "ratio": "비율", "level": "등급", "grade": "등급", "tag": "태그", "tags": "태그",
	"doctor": "의사", "staff": "직원", "employee": "직원", "visit": "방문", "visits": "방문", "category": "카테고리",
	"chart": "차트", "receipt": "영수증", "insurance": "보험", "code": "코드", "mode": "모드", "plan": "요금제",
	"remaining": "남은", "remain": "남은", "used": "사용한", "current": "현재", "next": "다음", "prev": "이전",
	"last": "마지막", "first": "처음", "new": "새", "old": "이전", "send": "발송", "sent": "발송됨", "group": "묶음", "detail": "상세", "night": "야간",
	"step": "단계", "steps": "단계", "per": "당", "allowed": "허용", "required": "필수", "selected": "선택한",
	"password": "비밀번호", "email": "이메일", "address": "주소", "birth": "생년월일", "age": "나이", "gender": "성별",
	"sms": "문자", "kakao": "카카오", "template": "템플릿", "channel": "채널", "notice": "공지", "release": "해제",
	"percentile": "백분위", "floor": "하한", "ceil": "상한", "ceiling": "상한", "tick": "눈금", "expires": "만료",
	"months": "개월", "reserved": "예약됨", "deposit": "예치금", "method": "수단", "action": "동작", "reason": "사유",
	"website": "웹사이트", "websites": "웹사이트", "team": "팀", "teams": "팀", "member": "구성원", "members": "구성원",
	"share": "공유", "link": "링크", "links": "링크", "update": "수정", "view": "보기", "delete": "삭제", "create": "만들기",
	"edit": "편집", "invite": "초대", "invitation": "초대", "account": "계정", "subscription": "구독", "report": "리포트",
	"reports": "리포트", "board": "보드", "entity": "대상", "existing": "기존", "exists": "기존 항목", "verified": "인증됨", "locked": "잠김",
	"menu": "메뉴", "parent": "상위", "task": "작업", "upload": "올리기", "download": "내려받기", "access": "접근",
	"username": "사용자 이름", "roles": "역할", "nickname": "별명", "dept": "부서", "department": "부서", "remark": "비고",
	"pro": "프로", "free": "무료", "trial": "체험", "billing": "결제", "past": "지난", "due": "기한",
}

// subject adds 이/가 by the last letter's final consonant.
func subject(word string) string { return word + josa(word, "이", "가") }

// topic adds 은/는.
func topic(word string) string { return word + josa(word, "은", "는") }

func josa(word, withFinal, without string) string {
	w := strings.TrimRight(word, "'\" )")
	if w == "" {
		return without
	}
	r, _ := utf8.DecodeLastRuneInString(w)
	switch {
	case r >= 0xAC00 && r <= 0xD7A3:
		if (r-0xAC00)%28 != 0 {
			return withFinal
		}
		return without
	case r >= '0' && r <= '9':
		if strings.ContainsRune("013678", r) {
			return withFinal
		}
		return without
	case strings.ContainsRune("lmnLMN", r):
		return withFinal
	}
	return without
}

func clipText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}
