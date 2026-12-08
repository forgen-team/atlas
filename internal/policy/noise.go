package policy

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// noiseRule drops signals that are not business rules (design §5.5 "노이즈
// 규칙 기반 제외 목록"). Rules run in order; the first match wins and its id
// is counted in Result.Noise.
type noiseRule struct {
	ID    string
	Desc  string
	Kinds []string // nil: every kind
	Match func(s *Signal) bool
}

var (
	reFixturePath = regexp.MustCompile(`(^|/)(fixtures?|__fixtures__|__mocks__|mocks?|stories|storybook|e2e|cypress|playwright|seeds?|demos?|examples?|samples?)/|\.stories\.|\.mock\.`)
	reGenPath     = regexp.MustCompile(`(^|/)(dist|build|node_modules|vendor|generated|__generated__|\.nuxt|\.next|coverage|public)/|\.d\.ts$|\.min\.js$`)
	reToolConfig  = regexp.MustCompile(`^(vite|webpack|eslint|prettier|tailwind|postcss|jest|vitest|babel|tsup|rollup|nuxt|next|playwright|cypress|karma|commitlint|stylelint|vue)\.config\.`)
	reStylePath   = regexp.MustCompile(`(^|/)(styles?|themes?|tokens|assets|icons|locales?|i18n|lang|translations)/`)
	reCSSValue    = regexp.MustCompile(`(?i)^(#[0-9a-f]{3,8}|rgba?\(.*|hsla?\(.*|-?[0-9.]+(px|rem|em|vh|vw|%|ms|s|deg|fr)|[0-9.]+(px|rem|em) .*|(solid|dashed|none|auto|inherit|flex|block|inline|absolute|relative|fixed|center|left|right|top|bottom|bold|normal|transparent|pointer))$`)
	reURLValue    = regexp.MustCompile(`(?i)^(https?://|wss?://|/|\./|\.\./|[a-z]+/[a-z0-9.+-]+$|\.[a-z0-9]{1,5}$|[A-Za-z]:\\)`)
	reFormatValue = regexp.MustCompile(`(YYYY|yyyy|MM|DD|dd|HH|hh|mm|ss)[-./: ]`)
	reSuccessMsg  = regexp.MustCompile(`(되었습니다|됐습니다|했습니다|하였습니다|완료|성공|하시겠습니까|중입니다|로딩|불러오는|입력해\s*주세요|선택해\s*주세요|확인해\s*주세요)`)
	reRuleHint    = regexp.MustCompile(`[0-9]|이상|이하|초과|미만|이내|까지|부터|만\s|불가|할\s*수\s*없|필수|중복|이미|제한|최대|최소|한도|기간|만료|권한|허용|금지|안\s*됩니다|아닙니다|일치하지`)
	reMissingMsg  = regexp.MustCompile(`찾을\s*수\s*없|존재하지\s*않|조회되지\s*않|불러오지\s*못|(이|가)\s*없습니다|없음|미확인|미설정|설정되지\s*않|실패|오류가\s*발생|문맥이\s*없|수정할\s*내용이\s*없|지\s*못했|지\s*못해`)
	reTechMsg     = regexp.MustCompile(`(?i)토큰|token|authorization|client|로그아웃|cognito|url|api|환경\s*변수|서버|네트워크|연결|timeout|클립보드|프로그램|브라우저|팝업|미지원|지원하지\s*않|pool|ssoid|json|형식이\s*올바르지`)
	rePlaceholder = regexp.MustCompile(`\$\{[^}]*\}`)
	reLabelMsg    = regexp.MustCompile(`^[^$]{0,24}:\s*\$\{`)
	reUINotice    = regexp.MustCompile(`저장되지\s*않|지워지지\s*않|사라집니다|변경\s*사항|작성한\s*내용|저장하지\s*않은|나가시겠|닫으시겠|이동하시겠|취소하시겠|계속하시겠|삭제하시겠`)
	// reUndoWarn: the "cannot be undone" line of a delete / reject confirm
	// dialog ("삭제한 내용은 복구되지 않습니다") — a notice, unless thrown.
	reUndoWarn    = regexp.MustCompile(`복구되지\s*않|복구할\s*수\s*없`)
	reGenericTest = regexp.MustCompile(`(?i)^(should\s+)?(render|renders|rendered|mount|mounts|match(es)?\s+snapshot|be\s+defined|is\s+defined|be\s+truthy|work|works|exist|exists|create|creates|display|displays|show|shows)(\s+(correctly|properly|successfully|without\s+(crash|error)s?))?$`)
	reEnvSubject  = regexp.MustCompile(`process\.env|import\.meta\.env|NODE_ENV|__DEV__|isDev|isProd|resolveStage|\bstage\b`)
	reDOMSubject  = regexp.MustCompile(`(^|\W)(window|document|navigator|screen|localStorage|sessionStorage)\.|innerWidth|innerHeight|scroll[XY]|scrollTop|clientWidth|offsetWidth|\.tagName|\.nodeType|\.keyCode|\.which\b|(^|\W)(e|ev|evt|event)\.(key|code|button|type)$`)
	reHTTPStatus  = regexp.MustCompile(`(?i)(^|\.)(status|statusCode|code)$`)
	// Messages in other languages (OSS code: English, Chinese): the same three
	// readings as the Korean ones — missing data, technical, rule wording.
	reForeignMissing = regexp.MustCompile(`(?i)\b(not found|does not exist|doesn't exist|no such|failed to|unable to|could not|couldn't|unexpected|something went wrong|try again|unknown error)\b|不存在|未找到|找不到|失败`)
	reForeignTech    = regexp.MustCompile(`(?i)\b(token|json|url|uri|headers?|env|environment|config|configuration|network|timeout|parse|payload|database|redis|cache|server|internal|format|uuid|id|validation failed)\b|未登录|登录已过期|令牌`)
	// reErrSubject: a branch on a caught error's message / code (`e.message.includes('unique constraint')`).
	reErrSubject = regexp.MustCompile(`^[!(\s]*(e|err|error|ex|exception|cause)\.(message|code|name|status|response)`)
	// reErrType: a branch on the type of a caught error (`e instanceof NotFoundError`) — error translation.
	reErrType = regexp.MustCompile(`^[!(\s]*\w+\s+instanceof\s+[\w.]+[)\s]*$`)
	// reProgrammerError: errors that report a programming or argument mistake, not a business refusal.
	reProgrammerError = regexp.MustCompile(`\bthrow\s+new\s+(TypeError|RangeError|AssertionError|ReferenceError|SyntaxError)\b|^\s*assert\w*\(`)
	// reEnumOnly: a schema check that only lists the allowed codes (IsIn([0, 1]), IsEnum(Status), oneOf([...])) — the type restated.
	reEnumOnly = regexp.MustCompile(`^(IsIn|IsEnum|isIn|oneOf|nativeEnum|enum|valid)\(`)
	// reEnumPick: a ternary between two members of one enum (Order.ASC : Order.DESC).
	reEnumPick = regexp.MustCompile(`^\s*([A-Z]\w*)\.\w+\s*:\s*([A-Z]\w*)\.\w+\s*$`)
	// reForeignType: a message about a value's type (must be an integer) is technical even with "must".
	reForeignType = regexp.MustCompile(`(?i)\b(an? )?(integer|numeric|number|string|array|object|boolean|multipart|records?|rows?|columns?|constraint|query|expect(ed|ing))\b`)
	// reInfraFile: database / queue / cache client files — their branches are plumbing.
	reInfraFile = regexp.MustCompile(`(?i)(^|[/._-])(clickhouse|prisma|redis|kafka|knex|typeorm|mongo(ose)?|sequelize|drizzle|database|db|sql|http|fetch|axios|request)\.(ts|js|mjs|cjs)$`)
	// reCredential: password / captcha / one-time code matching — every app's sign-in, no business rule.
	reCredentialRule = regexp.MustCompile(`(?i)\bmust\b|\bdifferent\b|\bat (?:least|most)\b|\bcannot\b|\bonly\b|\breuse`)
	reCredential     = regexp.MustCompile(`(?i)password|passwd|captcha|comparePassword|isPasswordValid|verifyPassword|verifyCode|checkCode`)
	reForeignRule    = regexp.MustCompile(`(?i)\b(already|must|at least|at most|only|cannot|can't|not allowed|exceeds?|exceeded|limit|expired|required|maximum|minimum|too many|too long|too short|different|do not match|don't match|permission|not authorized|unauthorized|forbidden|reached|not permitted)\b|[0-9]|不能|不可|必须|已经|超过|最多|最少|只能|不得|过期|限制|无权|没有权限|重复|不一致`)
	// reKeyValue: a key / tag value, not a business value ('__permission_key__', 'partial-auth').
	reKeyValue = regexp.MustCompile(`^__\w+__$|^[a-z][a-z0-9]*([-_:.][a-z0-9]+)*$`)
	keyNames   = set("key keys type prefix event name header cookie token channel topic queue tag storage symbol")
)

// uiWords: identifier words that mark layout, style, animation, logging and
// infrastructure numbers rather than business values.
var uiWords = set("color colour colors bg background border shadow zindex z index width height margin padding gap font radius opacity " +
	"duration delay timeout interval debounce throttle animation anim offset breakpoint scroll top left right bottom icon px rem " +
	"spacing column columns grid layout zoom scale rotate blur viewport screen mobile tablet desktop modal drawer tooltip toast " +
	"snackbar skeleton spinner loading placeholder pixel pixels css style styles theme dark light " +
	"log logs logger logging debug trace verbose sentry " +
	"retry retries port host url uri endpoint version cache ttl env buffer chunk batch concurrency pool worker workers socket " +
	"redis kafka queue polling poll fps frame frames")

// pageWords together mark pagination sizes (PAGE_SIZE, PER_PAGE).
var pageWords = set("page pages per")

var noiseRules = []noiseRule{
	{"fixture_path", "테스트 픽스처·목·스토리·e2e·시드·예제 폴더", nil, func(s *Signal) bool {
		return reFixturePath.MatchString(s.Path) && s.Kind != SigTest || strings.Contains(s.Path, "/e2e/")
	}},
	{"generated_path", "빌드 산출물·외부 코드·자동 생성·타입 선언", nil, func(s *Signal) bool { return reGenPath.MatchString(s.Path) }},
	{"tool_config", "도구 설정 파일(vite·eslint·jest …)", nil, func(s *Signal) bool { return reToolConfig.MatchString(path.Base(s.Path)) }},
	{"style_path", "스타일·테마·아이콘·번역 폴더", nil, func(s *Signal) bool { return reStylePath.MatchString(s.Path) }},
	{"env_check", "실행 환경 분기(NODE_ENV …)", []string{SigCondition, SigConstant}, func(s *Signal) bool { return reEnvSubject.MatchString(s.Text) }},
	{"ui_name", "레이아웃·색상·z-index·애니메이션·로깅·인프라 이름", nil, func(s *Signal) bool { return hasWord(s.Name, uiWords) || hasWord(subjectOf(s), uiWords) }},
	{"pagination", "페이지 크기", []string{SigConstant, SigCondition}, func(s *Signal) bool {
		w := words(s.Name + " " + subjectOf(s))
		return pageWords[firstOr(w)] || hasAll(w, "page", "size") || hasAll(w, "per", "page")
	}},
	{"css_value", "CSS 값(색·px·정렬어)", []string{SigConstant, SigCondition}, func(s *Signal) bool { return anyLiteral(s, reCSSValue) }},
	{"url_value", "URL·경로·MIME·확장자", []string{SigConstant, SigCondition}, func(s *Signal) bool { return anyLiteral(s, reURLValue) }},
	{"format_value", "날짜 표시 형식 문자열", []string{SigConstant, SigCondition, SigDateTime}, func(s *Signal) bool { return anyLiteral(s, reFormatValue) }},
	{"dom_check", "DOM·키보드·화면 크기 분기", []string{SigCondition, SigDateTime}, func(s *Signal) bool { return reDOMSubject.MatchString(subjectOf(s)) }},
	{"http_status", "HTTP 상태 코드 비교", []string{SigCondition}, func(s *Signal) bool { return httpStatus(s) }},
	{"label_value", "코드 값에 따라 화면 문구·색·태그를 고르는 분기", []string{SigCondition}, labelBranch},
	{"credential_check", "비밀번호·캡차 일치 확인(어느 앱에나 있는 로그인 동작)", []string{SigCondition}, func(s *Signal) bool {
		// a message that states a rule about the password ("must be different from the current password") is no plain match
		return guardEffects[s.Effect] && (reCredential.MatchString(s.Text) || reCredential.MatchString(shortSymbol(s.Symbol))) && !reCredentialRule.MatchString(s.Message)
	}},
	{"infra_file", "DB·HTTP 클라이언트 파일의 분기(연결·조회 도구)", []string{SigCondition, SigConstant}, func(s *Signal) bool { return reInfraFile.MatchString(s.Path) }},
	{"error_branch", "잡은 오류의 문구·코드·종류로 나누는 분기", []string{SigCondition, SigPermission}, func(s *Signal) bool {
		return reErrSubject.MatchString(s.Text) || reErrType.MatchString(s.Text)
	}},
	{"programmer_error", "인자·형식 실수를 알리는 오류(TypeError·RangeError·assert)", []string{SigCondition, SigDateTime}, func(s *Signal) bool {
		return reProgrammerError.MatchString(s.EffectText)
	}},
	{"enum_check", "허용 코드 목록만 적은 검증(IsIn·IsEnum — 타입 재진술, 문구 없음)", []string{SigSchema}, func(s *Signal) bool {
		if s.Message != "" || len(s.Parts) == 0 || strings.Contains(s.Value, "message") {
			return false
		}
		for _, p := range s.Parts {
			if !reEnumOnly.MatchString(p) {
				return false
			}
		}
		return true
	}},
	{"key_value", "키·종류 표시용 문자열 상수(__permission_key__ 등)", []string{SigConstant}, func(s *Signal) bool {
		w := words(s.Name)
		return len(s.Parts) == 0 && !reNumberLit.MatchString(s.Value) && reKeyValue.MatchString(s.Value) &&
			(strings.HasPrefix(s.Value, "__") || len(w) > 0 && keyNames[w[len(w)-1]])
	}},
	{"ui_feedback", "성공·진행·입력 안내 문구(규칙 표현 없음)", []string{SigMessage}, func(s *Signal) bool {
		return s.Effect != "throw" && reSuccessMsg.MatchString(s.Message) && !reRuleHint.MatchString(s.Message)
	}},
	{"missing_data", "데이터 없음·조회 실패·설정 누락 문구(규칙이 아니라 존재 확인)", []string{SigMessage}, func(s *Signal) bool {
		return reMissingMsg.MatchString(s.Message) && !strings.Contains(s.Message, "권한")
	}},
	{"technical_msg", "토큰·설정·환경·형식 같은 기술 오류 문구", []string{SigMessage}, func(s *Signal) bool {
		return reTechMsg.MatchString(s.Message) || hangulShare(s.Message) < 0.3
	}},
	{"label_msg", "값 표시용 문자열(라벨: ${값})", []string{SigMessage}, func(s *Signal) bool { return reLabelMsg.MatchString(s.Message) }},
	{"ui_notice", "화면 이탈·미저장 안내·확인 질문", []string{SigMessage}, func(s *Signal) bool {
		return reUINotice.MatchString(s.Message) || s.Effect != "throw" && reUndoWarn.MatchString(s.Message)
	}},
	{"generic_test", "규칙을 말하지 않는 테스트 이름(renders …)", []string{SigTest}, func(s *Signal) bool { return reGenericTest.MatchString(strings.TrimSpace(s.Name)) }},
	{"boolean_flag", "참/거짓 깃발 상수", []string{SigConstant}, func(s *Signal) bool { return s.Value == "true" || s.Value == "false" }},
}

// hangulShare is the share of Hangul among the letters of t (placeholders removed).
func hangulShare(t string) float64 {
	t = rePlaceholder.ReplaceAllString(t, "")
	var h, all int
	for _, r := range t {
		if unicode.IsLetter(r) {
			all++
			if unicode.Is(unicode.Hangul, r) {
				h++
			}
		}
	}
	if all == 0 {
		return 0
	}
	return float64(h) / float64(all)
}

// messageNoise: the Korean message s carries (a message signal, or the one
// thrown / shown in a condition's branch) is no rule wording by the message
// noise rules — a notice, a missing-data or technical error.
func messageNoise(s *Signal) bool {
	if s.Message == "" {
		return false
	}
	if hangulShare(s.Message) < 0.3 { // another language: the foreign readings
		return reForeignType.MatchString(s.Message) ||
			(reForeignMissing.MatchString(s.Message) || reForeignTech.MatchString(s.Message)) && !reForeignRule.MatchString(s.Message)
	}
	cp := *s
	cp.Kind = SigMessage
	return noiseOf(&cp) != ""
}

// ruleWording: the message says a rule (a number, 이미·최대·권한 …, already, must, 不能 …).
func ruleWording(m string) bool { return reRuleHint.MatchString(m) || reForeignRule.MatchString(m) }

// labelBranch: a condition that only picks what the screen shows — a ternary
// between two strings / JSX, or a branch returning / setting a string, JSX or
// translation — by a code value (no number range, no message, no reject).
func labelBranch(s *Signal) bool {
	if s.Message != "" {
		return false
	}
	for _, l := range s.Literals {
		if n, err := strconv.ParseFloat(l, 64); err == nil && (n >= 2 || n <= -2) {
			return false
		}
	}
	switch s.Effect {
	case "value":
		if m := reEnumPick.FindStringSubmatch(s.EffectText); m != nil && m[1] == m[2] {
			return true
		}
		a, b, ok := strings.Cut(s.EffectText, " : ")
		return ok && labelExpr(a) && labelExpr(strings.TrimSuffix(b, "…"))
	case "return":
		return labelExpr(strings.TrimSuffix(strings.TrimPrefix(s.EffectText, "return "), ";"))
	case "assign":
		return uiFile(s.Path) && labelExpr(s.Value)
	}
	return false
}

// labelExpr: a string / template literal, JSX, or a t('…') translation.
func labelExpr(t string) bool {
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "…"))
	t = strings.TrimSpace(strings.Trim(t, "()"))
	if t == "" {
		return false
	}
	switch t[0] {
	case '\'', '"', '`', '<':
		return true
	}
	return strings.HasPrefix(t, "t(") || strings.HasPrefix(t, "$t(") || strings.HasPrefix(t, "i18n.t(")
}

// uiFile: a screen file (.tsx / .jsx / .vue, or a components / views / pages folder).
func uiFile(p string) bool {
	switch path.Ext(p) {
	case ".tsx", ".jsx", ".vue":
		return true
	}
	for _, w := range strings.Split(path.Dir(p), "/") {
		if uiDirs[w] {
			return true
		}
	}
	return false
}

// noiseOf returns the id of the first noise rule matching s, or "".
func noiseOf(s *Signal) string {
	for _, r := range noiseRules {
		if r.Kinds != nil && !contains(r.Kinds, s.Kind) {
			continue
		}
		if r.Match(s) {
			return r.ID
		}
	}
	return ""
}

// commentNoise: comments in generated / vendored code.
func commentNoise(c Comment) bool {
	return reGenPath.MatchString(c.Path) || reToolConfig.MatchString(path.Base(c.Path))
}

func subjectOf(s *Signal) string {
	if s.Kind == SigCondition || s.Kind == SigPermission || s.Kind == SigDateTime {
		return s.Text
	}
	return ""
}

func httpStatus(s *Signal) bool {
	for _, l := range s.Literals {
		if n, err := strconv.Atoi(l); err == nil && n >= 100 && n < 600 {
			for _, part := range strings.FieldsFunc(s.Text, func(r rune) bool { return r == ' ' || r == '(' || r == ')' || r == '!' }) {
				if reHTTPStatus.MatchString(part) {
					return true
				}
			}
		}
	}
	return false
}

func anyLiteral(s *Signal, re *regexp.Regexp) bool {
	for _, l := range s.Literals {
		if re.MatchString(strings.Trim(l, `'"`+"`")) {
			return true
		}
	}
	return false
}

// words splits identifiers (camelCase, snake_case, SCREAMING_CASE, dotted
// paths) into lowercase words.
func words(t string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(t)
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1])):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

func hasWord(t string, ws map[string]bool) bool {
	for _, w := range words(t) {
		if ws[w] {
			return true
		}
	}
	return false
}

func hasAll(ws []string, a, b string) bool { return contains(ws, a) && contains(ws, b) }

func firstOr(ws []string) string {
	if len(ws) == 0 {
		return ""
	}
	return ws[0]
}

func set(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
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
