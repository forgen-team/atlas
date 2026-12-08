package policy

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// PlainKo is the candidate's rule as one Korean line from a fixed sentence
// per rule kind (설계 결정 3: 틀 문장 먼저, 틀이 안 맞으면 AI 서술):
//
//	거절 조건  "<동작> 거절 — <사용자가 보는 문구 | 오류 코드 낱말>"
//	허용 조건  "<동작> 허용 — <문구>"
//	입력 제한  "<동작>: <필드> 길이 6~20"
//	상수      "<동작>: <이름> = <값>"
//	상태 전이  "<동작>: <대상> → <상태>"
//	안내 문구  "<동작>: 「<문구>」 안내"
//
// The action is the Korean comment above the code when there is one, else the
// function's verb in Korean with the code's own noun ("user 삭제"). Empty when
// no template fits (no readable reason, an unknown verb with no comment):
// then the card keeps its AI title (L2) or the code title.
func PlainKo(c *Candidate) string { return PlainKoWith(c, nil) }

// PlainKoWith is PlainKo with the workspace's named constants (NAME → value).
func PlainKoWith(c *Candidate, shared map[string]string) string {
	if len(c.Signals) == 0 {
		return ""
	}
	lead := fieldBounds(thresholdLead(leadSignal(c.Signals), c.Signals), c.Signals)
	if places := rulePlaces(c.Signals); len(places) > 1 || len(places) == 1 && places[0] != lead.Symbol {
		return "" // 여러 곳에 쓴 규칙: 한 곳 이름을 주어로 쓰지 않는다(카드는 모든 곳의 기능에 뜬다) — 코드 제목·AI 제목을 쓴다
	}
	action := actionKo(lead)
	if action == "" {
		return ""
	}
	consts := constValues(c.Signals)
	for k, v := range shared {
		if _, ok := consts[k]; !ok {
			consts[k] = v
		}
	}
	var out string
	switch lead.Kind {
	case SigCondition, SigPermission, SigDateTime:
		out = conditionKo(action, lead)
	case SigSchema:
		if rest := schemaKo(lead, consts); rest != "" {
			out = action + ": " + rest
		}
	case SigConstant:
		if lead.Name != "" && lead.Value != "" && utf8.RuneCountInString(lead.Value) <= 24 {
			out = action + ": " + lead.Name + " = " + lead.Value
		}
	case SigTransition:
		if lead.Name != "" && lead.To != "" {
			out = action + ": " + humanName(lead.Name) + " → " + enumTail(lead.To)
		}
	case SigMessage:
		if m := messageKo(lead.Message); m != "" {
			out = action + ": 「" + m + "」 안내"
		}
	case SigTest:
		if hasHangul(lead.Name) {
			out = action + ": " + lead.Name
		}
	}
	if out == "" {
		return ""
	}
	return clipRunes(out, titleRunes)
}

// conditionKo: refused / allowed with the reason a person reads — the message
// the user sees, else the error code's words. A bare condition is no template.
func conditionKo(action string, s *Signal) string {
	verb := map[string]string{"throw": "거절", EffectDeny: "거절", EffectAllow: "허용"}[s.Effect]
	if verb == "" {
		return ""
	}
	if m := messageKo(s.Message); m != "" {
		return action + " " + verb + " — " + m
	}
	if verb == "거절" {
		if code := errorCode(s.EffectText); code != "" && !vagueReason(code) && !reNamesNoRule.MatchString(code) {
			return action + " " + verb + " — " + code
		}
	}
	return ""
}

// messageKo: a message fit for a title — trimmed, not vague, not code.
func messageKo(m string) string {
	m = strings.ReplaceAll(m, `\n`, " ")
	m = reTemplateVar.ReplaceAllString(m, "…")
	m = strings.TrimSpace(strings.Trim(collapse(m), "'\"`「」"))
	m = strings.TrimRight(m, ".!。 ")
	if m == "" || strings.Contains(m, "${") || vagueReason(m) || reVagueKo.MatchString(m) || !hasHangul(m) && !isLatin(m) {
		return ""
	}
	// 낱말 하나("권한")나 자리 표시가 대부분인 문구는 규칙을 말하지 않는다
	if !strings.Contains(m, " ") || utf8.RuneCountInString(strings.ReplaceAll(m, "…", "")) < 8 {
		return ""
	}
	return m
}

// reTemplateVar: a template literal's ${…} part.
var reTemplateVar = regexp.MustCompile(`\$\{[^{}]*\}`)

// reVagueKo: Korean messages that hide the rule ("오류가 발생했습니다", "잘못된 요청입니다").
var reVagueKo = regexp.MustCompile(`^(?:오류가 발생|에러가 발생|알 수 없는 오류|잘못된 요청|요청에 실패|처리에 실패|권한이 없습니다$|다시 시도)`)

// actionKo: the Korean comment above the code ("채널 생성"), else the
// function's verb in Korean with the code's noun: UserService.delete → "user
// 삭제", CreateUserDto → "user 생성 요청", JwtGuard.canActivate → "접근 검사
// (JWT)". "" for a verb it does not know.
func actionKo(lead *Signal) string {
	// 주석이 동작 이름이면 그대로 — 규칙 문장("…있어야 한다")이나 문구를 되풀이한 주석은 이름이 아니다
	if n := strings.TrimSpace(lead.Note); hasHangul(n) && utf8.RuneCountInString(n) <= 30 && !reKoSentenceEnd.MatchString(n) &&
		(lead.Message == "" || !strings.Contains(lead.Message, n)) {
		return n
	}
	sym := lead.Symbol
	if i := strings.LastIndexByte(sym, '#'); i >= 0 {
		sym = sym[i+1:]
	}
	if sym == "" {
		return ""
	}
	owner, fn := "", sym
	if i := strings.LastIndexByte(sym, '.'); i >= 0 {
		owner, fn = sym[:i], sym[i+1:]
	}
	entity := entityOf(owner)
	if fn == "canActivate" {
		if entity == "" {
			return "접근 검사"
		}
		return "접근 검사 (" + entity + ")"
	}
	suffix := ""
	if owner == "" && reInputClass.MatchString(fn) { // CreateUserDto → "user 생성 요청"
		suffix = " 요청"
		fn = reInputClass.ReplaceAllStringFunc(fn, func(m string) string { return m[:1] })
	}
	fw := words(fn)
	if len(fw) == 0 {
		return ""
	}
	switch fw[0] {
	case "should", "can", "is", "has", "assert", "ensure", "validate", "check", "verify", "handle", "do", "on":
		fw = fw[1:]
	}
	if len(fw) == 0 {
		if entity == "" {
			return ""
		}
		return entity + " 검사" + suffix
	}
	verb, ok := verbKo[fw[0]]
	if !ok {
		return ""
	}
	nw := fw[1:]
	for i, x := range nw { // getHistoryByPatientId → "history": what is looked up, not by what
		if x == "by" || x == "for" || x == "with" || x == "error" || x == "exception" {
			nw = nw[:i]
			break
		}
	}
	for i, x := range nw {
		if full, ok := entityWords[x]; ok {
			nw[i] = full
		}
	}
	noun := strings.ToLower(strings.Join(nw, " "))
	if noun == "" {
		noun = entity
	}
	if noun == "" {
		return "" // 동사뿐("제출")이면 무엇을 하는지 모른다 — 사용자 문구 제목이 낫다
	}
	return noun + " " + verb + suffix
}

// reKoSentenceEnd: a Korean sentence's end (…한다, …없습니다, …해요).
var reKoSentenceEnd = regexp.MustCompile(`(?:다|요|함|됨|음)[.!]?$`)

// verbKo: code verbs in Korean.
var verbKo = map[string]string{
	"create": "생성", "add": "추가", "insert": "추가", "register": "등록", "new": "생성", "make": "생성", "post": "등록",
	"update": "수정", "edit": "수정", "modify": "수정", "patch": "수정", "put": "수정", "change": "변경", "set": "설정",
	"delete": "삭제", "remove": "삭제", "destroy": "삭제", "del": "삭제", "rm": "삭제", "drop": "삭제",
	"get": "조회", "find": "조회", "fetch": "조회", "read": "조회", "load": "조회", "list": "목록 조회", "search": "검색",
	"login": "로그인", "signin": "로그인", "logout": "로그아웃", "signout": "로그아웃", "signup": "가입", "join": "참여",
	"invite": "초대", "accept": "수락", "reject": "거절", "approve": "승인", "cancel": "취소", "confirm": "확정",
	"send": "보내기", "upload": "올리기", "download": "내려받기", "import": "가져오기", "export": "내보내기",
	"save": "저장", "submit": "제출", "reset": "초기화", "refresh": "갱신", "renew": "갱신", "sync": "동기화",
	"move": "이동", "copy": "복사", "rename": "이름 변경", "mkdir": "폴더 생성", "upsert": "저장",
	"pay": "결제", "refund": "환불", "charge": "청구", "issue": "발급", "assign": "배정", "book": "예약", "reserve": "예약",
	"lock": "잠금", "unlock": "잠금 해제", "kick": "내보내기", "pin": "고정", "unpin": "고정 해제", "hide": "숨김", "close": "닫기", "open": "열기",
	"start": "시작", "stop": "중지", "pause": "일시 중지", "resume": "재개", "retire": "종료", "archive": "보관", "restore": "복원",
}

// schemaKo: "password 길이 6~20", "files 최대 1000개", "age 18 이상".
func schemaKo(s *Signal, consts map[string]string) string {
	field := s.Name
	if field == "" {
		return ""
	}
	parts := reConstraint.FindAllString(s.Value, -1)
	if len(parts) == 0 {
		parts = s.Parts
	}
	var minLen, maxLen, minV, maxV, minItems, maxItems string
	var other []string
	for _, p := range parts {
		m := reCall.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		arg, _, _ := strings.Cut(m[2], ",")
		arg = withValue(strings.TrimSpace(arg), consts)
		switch strings.ToLower(m[1]) {
		case "minlength":
			minLen = arg
		case "maxlength":
			maxLen = arg
		case "length":
			minLen = arg
			if _, b, ok := strings.Cut(m[2], ","); ok {
				maxLen = strings.TrimSpace(b)
			}
		case "min":
			minV = arg
		case "max":
			maxV = arg
		case "arrayminsize":
			minItems = arg
		case "arraymaxsize":
			maxItems = arg
		case "isemail":
			other = append(other, "이메일 형식")
		case "isnotempty", "isdefined":
			other = append(other, "필수")
		case "matches":
			other = append(other, "형식 검사")
		}
	}
	var out []string
	if r := rangeKo(minLen, maxLen, ""); r != "" {
		out = append(out, "길이 "+r)
	}
	if r := rangeKo(minV, maxV, ""); r != "" {
		out = append(out, r)
	}
	if r := rangeKo(minItems, maxItems, "개"); r != "" {
		out = append(out, "항목 "+r)
	}
	out = append(out, other...)
	if len(out) == 0 {
		return ""
	}
	return field + " " + strings.Join(out, ", ")
}

func rangeKo(lo, hi, unit string) string {
	switch {
	case lo != "" && hi != "":
		return lo + "~" + hi + unit
	case lo != "":
		return lo + unit + " 이상"
	case hi != "":
		return hi + unit + " 이하"
	}
	return ""
}
