package policy

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PlainEn is the candidate's rule as one plain English line, made from the
// code alone (no AI): "<action>: refused if <condition>" / "<action>:
// refused — <reason>". The reason is, in order, an English message the user
// sees, the error code's name put into words (ErrorEnum.DEPARTMENT_HAS_
// ASSOCIATED_USERS → "department has associated users"), an English test name
// about the same values, or the condition read out. A message in another
// language is never the title (B4 2차 판정: 중국어 오류 문구 제목). Empty
// when the lead signal is not a rule it can read.
func PlainEn(c *Candidate) string { return PlainEnWith(c, nil) }

// PlainEnWith is PlainEn with the workspace's named constants (NAME → value),
// so a bound or a check that names a constant from another file shows its
// value (ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM) → "at most 1000 items").
func PlainEnWith(c *Candidate, shared map[string]string) string {
	if len(c.Signals) == 0 {
		return ""
	}
	lead := fieldBounds(thresholdLead(leadSignal(c.Signals), c.Signals), c.Signals)
	action := actionEn(lead.Symbol)
	if lead.Note != "" && isLatin(lead.Note) {
		action = upperFirst(lead.Note)
	}
	if action == "" {
		return ""
	}
	action, every := withSameRuleActions(action, lead, c.Signals)
	if !every { // a rule of several places names no one of them (the card shows on every one's page)
		action = ""
	}
	consts := constValues(c.Signals)
	for k, v := range shared {
		if _, ok := consts[k]; !ok {
			consts[k] = v
		}
	}
	var rest string
	switch lead.Kind {
	case SigCondition, SigPermission, SigDateTime:
		rest = conditionEn(lead, c.Signals, consts, titleRunes-utf8.RuneCountInString(action+": "))
	case SigSchema:
		rest = schemaEn(lead, consts)
	case SigConstant:
		rest = humanName(lead.Name) + " is " + lead.Value
	case SigTransition:
		rest = humanExpr(lead.Name, consts) + " becomes " + enumTail(lead.To)
	case SigMessage:
		if isLatin(lead.Message) {
			rest = "says “" + lead.Message + "”"
		}
	case SigTest:
		if isLatin(lead.Name) {
			rest = lead.Name
		}
	}
	if rest == "" {
		return ""
	}
	if action == "" {
		return clipRunes(upperFirst(rest), titleRunes)
	}
	return clipRunes(action+": "+rest, titleRunes)
}

// titleRunes caps a card title.
const titleRunes = 140

// withSameRuleActions names every function that checks the lead's rule the
// same way (mkdir and rename both refusing a name that exists):
// "Create folder (net disk), rename (net disk)". At most three. false when a
// place of the rule (rulePlaces) is left unnamed.
func withSameRuleActions(action string, lead *Signal, all []Signal) (string, bool) {
	named := map[string]bool{lead.Symbol: true}
	every := func(out string) (string, bool) {
		for _, p := range rulePlaces(all) {
			if !named[p] {
				return out, false
			}
		}
		return out, true
	}
	if lead.Kind != SigCondition && lead.Kind != SigPermission || lead.Effect != "throw" && lead.Effect != EffectDeny || httpMethods[action] {
		return every(action) // a route handler's name (POST) says nothing; the paths differ
	}
	names := []string{action}
	seen := map[string]bool{strings.ToLower(action): true}
	for i := range all {
		s := &all[i]
		if s.Kind != lead.Kind || s.Symbol == "" || s.Symbol == lead.Symbol || s.Effect != lead.Effect ||
			collapse(s.Text) != collapse(lead.Text) || collapse(s.Message) != collapse(lead.Message) || errorCode(s.EffectText) != errorCode(lead.EffectText) {
			continue
		}
		a := strings.ToLower(actionEn(s.Symbol))
		if e := entityOf(ownerOf(s.Symbol)); e != "" && e == entityOf(ownerOf(lead.Symbol)) { // rename net disk → rename
			a = strings.TrimSpace(strings.NewReplacer(" ("+e+")", "", " "+e, "").Replace(a))
		}
		if seen[a] && a != "" {
			named[s.Symbol] = true
		}
		if a == "" || seen[a] || httpMethods[strings.ToUpper(a)] || len(names) == 3 {
			continue
		}
		seen[a] = true
		named[s.Symbol] = true
		names = append(names, a)
	}
	return every(strings.Join(names, ", "))
}

var httpMethods = set("GET POST PUT PATCH DELETE HEAD OPTIONS")

// ownerOf: "path#UserService.create" → "UserService".
func ownerOf(symbol string) string {
	if i := strings.LastIndexByte(symbol, '#'); i >= 0 {
		symbol = symbol[i+1:]
	}
	owner, _, ok := strings.Cut(symbol, ".")
	if !ok {
		return ""
	}
	return owner
}

// thresholdLead: among checks of the same kind and effect, the one with a
// limit (limitCountOfDay > LIMIT_TIME) says the rule better than a bare
// presence (if (ipLimit) throw TOO_MANY_REQUESTS) — when it has a reason to
// read too, and the lead has no English message of its own.
func thresholdLead(lead *Signal, all []Signal) *Signal {
	if lead.Kind != SigCondition || thresholdLiteral(lead.Literals) || isLatin(lead.Message) {
		return lead // an English message the user sees says it already
	}
	for i := range all {
		s := &all[i]
		readable := isLatin(s.Message) || errorCode(s.EffectText) != ""
		if s.Kind == lead.Kind && s.Effect == lead.Effect && thresholdLiteral(s.Literals) && readable {
			if s.Symbol == "" {
				cp := *s
				cp.Symbol = lead.Symbol
				return &cp
			}
			return s
		}
	}
	return lead
}

// conditionEn: the effect and why. refused / allowed come from the effect.
// The other reasons are dropped rather than cut when they do not fit in
// room runes — the lead rule and whether it holds come first.
func conditionEn(s *Signal, all []Signal, consts map[string]string, room int) string {
	rest := sameKeys(conditionBody(s, all, consts), s) + notEnforced(s, all)
	if more := rest + otherReasons(s, all); utf8.RuneCountInString(more) <= room {
		return more
	}
	return rest
}

// notEnforced: the limit reads a store key no code writes, so the check never
// triggers — the card says so instead of stating a rule that does not hold.
// Every unwritten key behind the same reason is named (a daily limit per
// address and per IP: captcha:*:limit-day and ip:*:send:limit-day, B4 r9 #11).
func notEnforced(lead *Signal, all []Signal) string {
	if !lead.Unwritten {
		return ""
	}
	keys := []string{lead.StoreKey}
	own := readableReason(lead)
	for i := range all {
		s := &all[i]
		if !s.Unwritten || s.Effect != lead.Effect || own == "" || readableReason(s) != own || slices.Contains(keys, s.StoreKey) || len(keys) == 3 {
			continue
		}
		keys = append(keys, s.StoreKey)
	}
	return " (not enforced: no code writes " + strings.Join(keys, " or ") + ")"
}

// otherReasons: the other refusals a card holds, by their reason (a limit a
// day and a limit a minute in one check function): "; too many requests".
// At most two; "" when the card refuses for one reason.
func otherReasons(lead *Signal, all []Signal) string {
	own := readableReason(lead)
	if own == "" {
		return ""
	}
	var out []string
	seen := map[string]bool{own: true}
	for i := range all {
		r := readableReason(&all[i])
		if r == "" || seen[r] || len(out) == 2 {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	if len(out) == 0 {
		return ""
	}
	return "; " + strings.Join(out, "; ")
}

// readableReason: a refusal's English message or error code, "" when vague or none.
func readableReason(s *Signal) string {
	if s.Effect != "throw" && s.Effect != EffectDeny {
		return ""
	}
	if s.Message != "" && isLatin(s.Message) && !vagueReason(s.Message) {
		return strings.TrimRight(s.Message, ".!")
	}
	if c := errorCode(s.EffectText); c != "" && !vagueReason(c) && !reNamesNoRule.MatchString(c) {
		return c
	}
	return ""
}

// sameKeys: "a user already exists" with the lookup it checks ({ email }) →
// "a user with the same email already exists".
func sameKeys(rest string, s *Signal) string {
	if len(s.Lookup) == 0 {
		return rest
	}
	return reAlreadyExists.ReplaceAllStringFunc(rest, func(m string) string {
		noun := reAlreadyExists.FindStringSubmatch(m)[1]
		rec := s.Record
		if rec == "" {
			f := strings.Fields(noun)
			rec = f[len(f)-1]
		}
		return article(rec) + " " + rec + " with the same " + strings.Join(humanNames(s.Lookup), " and ") + " already exists"
	})
}

var reAlreadyExists = regexp.MustCompile(`\b(?:the|a|an) ([\w ]+?) already exists`)

func humanNames(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = humanName(n)
	}
	return out
}

func article(w string) string {
	if w != "" && (strings.ContainsRune("aeio", rune(w[0])) || strings.HasPrefix(w, "un") || strings.HasPrefix(w, "um")) {
		return "an"
	}
	return "a"
}

func conditionBody(s *Signal, all []Signal, consts map[string]string) string {
	verb := map[string]string{"throw": "refused", EffectDeny: "refused", EffectAllow: "allowed"}[s.Effect]
	if t := testFor(s, all); t != "" && s.Effect == EffectAllow { // a yes/no helper: its test says what yes means
		return t
	}
	if verb == "" {
		verb = "applies"
	}
	if s.Effect == EffectAllow && symbolName(s.Symbol) == "canActivate" { // a guard's early yes skips every later check
		return guardSkip(s, consts)
	}
	who := whoEn(s.Text, consts) // "the root user", "the signed-in user"
	switch {
	case s.Message != "" && isLatin(s.Message) && !vagueReason(s.Message):
		return verb + " — " + strings.TrimRight(s.Message, ".!")
	case errorCode(s.EffectText) != "" && !vagueReason(errorCode(s.EffectText)):
		if c := codeCondition(errorCode(s.EffectText)); c != "" && verb == "refused" {
			if w := enumChecks(s, c, consts); w != "" {
				return verb + " if " + w + " and " + c
			}
			return verb + " if " + c
		}
		if verb == "refused" && reNamesNoRule.MatchString(errorCode(s.EffectText)) { // ILLEGAL_OPERATION_…: the code says only "no"; the check says when
			return verb + " if " + nestedCondition(s, consts)
		}
		return verb + " — " + errorCode(s.EffectText)
	case who != "":
		return verb + " for " + who
	}
	if verb == "refused" {
		if what := refusedByTests(s, all); what != "" { // the tests name what the rule blocks
			return verb + " — " + what
		}
	}
	if t := testFor(s, all); t != "" {
		return t
	}
	return verb + " if " + humanExpr(s.Text, consts)
}

// guardSkip says what a guard's early yes does, the one who gets it first:
// `if (roles.includes(Roles.ADMIN)) return true` → "the ADMIN role skips
// the remaining checks"; otherwise "skips the remaining checks if <condition>".
func guardSkip(s *Signal, consts map[string]string) string {
	if m := reRoleIncludes.FindStringSubmatch(s.Text); m != nil {
		return "the " + m[1] + " role skips the remaining checks"
	}
	return "skips the remaining checks if " + humanExpr(s.Text, consts)
}

// reRoleIncludes: `roles.includes(Roles.ADMIN)`, `user.roles.includes('admin')` → ADMIN / admin.
var reRoleIncludes = regexp.MustCompile(`^(?:[\w.]+\.)?roles?\.includes\(\s*(?:\w+\.)?['"]?(\w+)['"]?\s*\)$`)

// reNamesNoRule: an error code that says the request is wrong but not why.
var reNamesNoRule = regexp.MustCompile(`^(?:illegal|invalid|bad|wrong|unsupported)\b`)

// nestedCondition reads the check together with the if it sits in, numbers
// named by the subject's enum (MenuService: type === 1 → MenuType.MENU) and
// bare presence parts (`parent && …`, `dto.parentId`) left out:
// "type is MENU and parent type is MENU".
func nestedCondition(s *Signal, consts map[string]string) string {
	entity := strings.ReplaceAll(entityOf(ownerOf(s.Symbol)), " ", "")
	var parts []string
	for _, cond := range []string{s.Within, s.Text} {
		for _, atom := range strings.Split(cond, "&&") {
			atom = strings.TrimSpace(atom)
			if atom == "" || reBareRef.MatchString(atom) {
				continue
			}
			atom, _ = namedEnums(atom, entity, consts)
			atom = reRequestObj.ReplaceAllString(atom, "")
			parts = append(parts, humanExpr(atom, consts))
		}
	}
	if len(parts) == 0 {
		return humanExpr(s.Text, consts)
	}
	return strings.Join(parts, " and ")
}

// namedEnums names the numbers an atom compares with the subject's numeric
// enum (MenuService: type === 1 → type === MENU); ok when it named one.
func namedEnums(atom, entity string, consts map[string]string) (string, bool) {
	named := false
	out := reEnumCompare.ReplaceAllStringFunc(atom, func(m string) string {
		p := reEnumCompare.FindStringSubmatch(m)
		if name, ok := consts["enum:"+strings.ToLower(entity+p[2])+":"+p[4]]; ok {
			named = true
			return p[1] + p[2] + " " + p[3] + " " + name
		}
		return m
	})
	return out, named
}

// enumChecks: the enum checks a refusal holds under, read out — its own
// condition or the if it sits in: `if (dto.type === 1 && dto.parentId) { …
// throw PARENT_MENU_NOT_FOUND }` → "type is MENU", so the title says for
// which kind the refusal holds. A check the reason already names ("a
// permission has no parent" under type === PERMISSION) is left out. "" when
// there is no named enum check.
func enumChecks(s *Signal, reason string, consts map[string]string) string {
	entity := strings.ReplaceAll(entityOf(ownerOf(s.Symbol)), " ", "")
	var parts []string
	for _, cond := range []string{s.Within, s.Text} {
		for _, atom := range strings.Split(cond, "&&") {
			atom = strings.TrimSpace(atom)
			named, ok := namedEnums(atom, entity, consts)
			if !ok {
				continue
			}
			if m := reEnumName.FindStringSubmatch(named); m != nil && subjectIs(reason, m[1]) {
				continue
			}
			parts = append(parts, humanExpr(reRequestObj.ReplaceAllString(named, ""), consts))
		}
	}
	return strings.Join(parts, " and ")
}

// subjectIs: the reason is about that kind — "a permission has no parent" is
// about PERMISSION; "the parent menu does not exist" is about a parent, not MENU.
func subjectIs(reason, name string) bool {
	f := strings.Fields(strings.ToLower(reason))
	if len(f) > 1 && (f[0] == "a" || f[0] == "an" || f[0] == "the") {
		f = f[1:]
	}
	return len(f) > 0 && f[0] == strings.ToLower(name)
}

// reEnumName: the enum member a named check compares with (type === MENU → MENU).
var reEnumName = regexp.MustCompile(`[=!]==?\s*([A-Z][A-Z0-9_]*)`)

var (
	reBareRef     = regexp.MustCompile(`^!?[\w.]+$`)
	reEnumCompare = regexp.MustCompile(`\b((?:\w+\.)?)(\w+)\s*(===?|!==?)\s*(\d+)\b`)
	reRequestObj  = regexp.MustCompile(`\b(?:dto|input|body|payload|params|data)\.`)
)

// schemaEn: "files at most NETDISK_HANDLE_MAX_ITEM items".
func schemaEn(s *Signal, consts map[string]string) string {
	field := humanName(s.Name)
	parts := reConstraint.FindAllString(s.Value, -1) // fieldBounds joins every bound of the field
	if len(parts) == 0 {
		parts = s.Parts
	}
	var out []string
	for _, p := range parts {
		m := reCall.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		arg, _, _ := strings.Cut(m[2], ",") // MinLength(2, { message: … }): the bound, not its options
		arg = withValue(strings.TrimSpace(arg), consts)
		switch strings.ToLower(m[1]) {
		case "arraymaxsize":
			out = append(out, "at most "+arg+" items")
		case "arrayminsize":
			out = append(out, "at least "+arg+" items")
		case "maxlength", "max":
			out = append(out, "at most "+arg)
		case "minlength", "min":
			out = append(out, "at least "+arg)
		default:
			out = append(out, strings.ToLower(humanName(m[1])))
		}
	}
	if len(out) == 0 {
		return ""
	}
	if field == "" {
		field = "input"
	}
	return field + " " + strings.Join(out, ", ")
}

var (
	reCall       = regexp.MustCompile(`^@?(\w+)\((.*)\)$`)
	reConstraint = regexp.MustCompile(`\w+\([^()]*\)`)
)

// testFor: the English test name of the same function that shares a word
// with the condition ("stops when the configured limit has been consumed" for
// task.limit …), else "".
func testFor(s *Signal, all []Signal) string {
	t := testMatching(s, all, 4)
	if t == "" {
		return ""
	}
	lead, _, _ := strings.Cut(t, " ")
	for i := range all { // another branch with the same result tested the same way: "stops when … or once …"
		o := &all[i]
		if o == s || o.Kind != s.Kind || o.Effect != s.Effect || collapse(o.Text) == collapse(s.Text) {
			continue
		}
		if u := testMatching(o, all, 3); u != "" && u != t { // the same result narrows the guess: a short name (end) is enough
			if first, rest, ok := strings.Cut(u, " "); ok && first == lead {
				return t + " or " + rest
			}
		}
	}
	return t
}

// refusedByTests: what two or more English tests say the rule turns down
// ("rejects deleting the built-in admin in demo mode" → "deleting the
// built-in admin in demo mode"), the clause after when / if / but dropped;
// at most three, "" with fewer than two.
func refusedByTests(lead *Signal, all []Signal) string {
	want := map[string]bool{} // a test about this check names a word of it (isBuiltInAdminAccount → admin)
	for _, w := range words(lead.Text) {
		if len(w) >= 4 {
			want[w] = true
		}
	}
	var what []string
	seen := map[string]bool{}
	for i := range all {
		t := &all[i]
		if t.Kind != SigTest || !isLatin(t.Name) {
			continue
		}
		m := reRefuseTest.FindStringSubmatch(t.Name)
		if m == nil {
			continue
		}
		w := reTestTail.ReplaceAllString(m[1], "")
		if w == "" || seen[w] || reClauseStart.MatchString(w) || !sharesWord(w, want) {
			continue
		}
		seen[w] = true
		what = append(what, w)
	}
	if len(what) < 2 {
		return ""
	}
	sort.SliceStable(what, func(a, b int) bool { return len(what[a]) < len(what[b]) }) // the short ones fit a title
	if len(what) > 3 {
		what = what[:3]
	}
	return strings.Join(what, ", ")
}

func sharesWord(t string, want map[string]bool) bool {
	for _, w := range words(t) {
		if want[w] {
			return true
		}
	}
	return false
}

var (
	reClauseStart = regexp.MustCompile(`(?i)^(?:when|if|unless|while)\b`)
	reRefuseTest  = regexp.MustCompile(`(?i)^(?:it\s+)?(?:rejects|refuses|blocks|denies|forbids|prevents|disallows)\s+(.+)$`)
	reTestTail    = regexp.MustCompile(`(?i)(?:,\s*but\b.*|\s+(?:when|if|unless|while|because)\b.*|\s+from\s+\w+\s+management\b.*|\s+in\s+\w+\s+mode\b.*)$`)
)

// testMatching: the first English test title that shares a word with the condition.
func testMatching(s *Signal, all []Signal, minLen int) string {
	want := map[string]bool{}
	for _, w := range words(s.Text) {
		if len(w) >= minLen {
			want[w] = true
		}
	}
	for _, t := range all {
		if t.Kind != SigTest || !isLatin(t.Name) {
			continue
		}
		for _, w := range words(t.Name) {
			if want[w] {
				return t.Name
			}
		}
	}
	return ""
}

// errorCode: BusinessException(ErrorEnum.NOT_ALLOWED_TO_LOGOUT_USER) → "not allowed to logout user".
func errorCode(effect string) string {
	m := reErrorCode.FindStringSubmatch(effect)
	if m == nil {
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(m[1], "_", " "))
}

// codeCondition reads an error code that names a state as the condition it
// refuses on: "department has associated users" → "the department has
// associated users", "system user exists" → "the system user already
// exists", "permission requires parent" → "a permission has no parent",
// "parent menu not found" → "the parent menu does not exist". "" otherwise.
func codeCondition(code string) string {
	w := strings.Fields(code)
	n := len(w)
	if n < 2 {
		return ""
	}
	the := func(x []string) string { return "the " + strings.Join(x, " ") }
	switch {
	case n >= 3 && w[n-2] == "not" && (w[n-1] == "found" || w[n-1] == "exist" || w[n-1] == "exists"):
		return the(w[:n-2]) + " does not exist"
	case w[n-1] == "exist" || w[n-1] == "exists":
		if n >= 3 && w[n-2] == "already" {
			return the(w[:n-2]) + " already exists"
		}
		return the(w[:n-1]) + " already exists"
	}
	for i := 1; i < n-1; i++ {
		switch w[i] {
		case "has", "have":
			return the(w[:i]) + " has " + strings.Join(w[i+1:], " ")
		case "requires", "require":
			return "a " + strings.Join(w[:i], " ") + " has no " + strings.Join(w[i+1:], " ")
		}
	}
	return ""
}

var reErrorCode = regexp.MustCompile(`\b(?:Error|Err|Errors)\w*\.([A-Z][A-Z0-9_]{3,})\b`)

// actionEn: RoleService.delete → "Delete role", JwtAuthGuard.canActivate →
// "Access check (JWT auth)", shouldRetireRepeatableTask → "Retire repeatable task".
func actionEn(symbol string) string {
	sym := symbol
	if i := strings.LastIndexByte(sym, '#'); i >= 0 {
		sym = sym[i+1:]
	}
	owner, fn := "", sym
	if i := strings.LastIndexByte(sym, '.'); i >= 0 {
		owner, fn = sym[:i], sym[i+1:]
	}
	entity := entityOf(owner)
	if owner == "" && reInputClass.MatchString(fn) { // DeleteDto → "Delete request"
		return upperFirst(entityOf(fn) + " request")
	}
	fw := words(fn)
	if len(fw) == 0 {
		return upperFirst(entity)
	}
	if checkVerbs[fw[0]] && entity != "" { // checkLimit in MailerService → "Mailer": the name says nothing a reader needs
		return upperFirst(entity)
	}
	if full, ok := verbWords[fw[0]]; ok { // mkdir → create folder
		fw = append(strings.Fields(full), fw[1:]...)
	}
	switch fw[0] {
	case "should", "can", "is", "has", "assert", "ensure", "validate":
		if len(fw) > 1 && fn != "canActivate" {
			fw = fw[1:]
		}
	}
	if fn == "canActivate" {
		if entity == "" {
			return "Access check"
		}
		return "Access check (" + entity + ")"
	}
	for i, x := range fw {
		if full, ok := entityWords[x]; ok {
			fw[i] = full
		} else if len(x) > 1 && strings.Contains(fn, strings.ToUpper(x)) { // isLAN → LAN
			fw[i] = strings.ToUpper(x)
		}
	}
	phrase := strings.Join(fw, " ")
	if entity != "" && !strings.Contains(phrase, entity) {
		if len(fw) == 1 {
			phrase += " " + entity
		} else {
			phrase += " (" + entity + ")"
		}
	}
	return upperFirst(phrase)
}

// entityOf: RoleService → "role", DeptController → "department", NetDiskManageController → "net disk manage".
func entityOf(owner string) string {
	w := words(owner)
	for len(w) > 0 && entitySuffix[w[len(w)-1]] {
		w = w[:len(w)-1]
	}
	for i, x := range w {
		if full, ok := entityWords[x]; ok {
			w[i] = full
		}
	}
	return strings.Join(w, " ")
}

var (
	entitySuffix = set("service controller guard manage util utils dto input request form schema manager constraint resolver handler provider repository store helper")
	checkVerbs   = set("check verify validate assert ensure")
	verbWords    = map[string]string{"mkdir": "create folder", "rmdir": "delete folder", "rm": "delete", "del": "delete", "upd": "update", "ls": "list"}
	entityWords  = map[string]string{"dept": "department", "jwt": "JWT", "rbac": "RBAC", "auth": "auth", "org": "organization", "msg": "message"}
)

// humanExpr reads a condition out: === → is, !== → is not, && → and,
// x.length > 0 → x exists, a.includes(b) → a includes b, NAME → NAME (value).
func humanExpr(expr string, consts map[string]string) string {
	e := collapse(expr)
	for _, r := range exprRewrites {
		e = r.re.ReplaceAllString(e, r.to)
	}
	e = reGuardThen.ReplaceAllString(e, "$2") // limits.x && !limits.x.includes(y): the guard is the same value
	e = reNotIncludes.ReplaceAllString(e, "$1 does not include $2")
	e = reIncludes.ReplaceAllStringFunc(e, func(m string) string { // roles include ADMIN, user ids include …
		p := reIncludes.FindStringSubmatch(m)
		if strings.HasSuffix(p[1], "s") {
			return p[1] + " include " + p[2]
		}
		return p[1] + " includes " + p[2]
	})
	e = reHasBy.ReplaceAllStringFunc(e, func(m string) string {
		p := reHasBy.FindStringSubmatch(m)
		return "the " + strings.ToLower(humanName(p[2])) + " has " + strings.ToLower(humanName(p[1])) + "s"
	})
	e = reIsOn.ReplaceAllString(e, "${1} is ${2}")        // isDemoAdminProtectionEnabled() → DemoAdminProtection is Enabled
	e = reIsAbout.ReplaceAllString(e, "the ${2} is ${1}") // isBuiltInAdminAccount(user) → the user is BuiltInAdminAccount
	e = reCallArgs.ReplaceAllString(e, "$1")              // other calls: the name alone
	e = strings.NewReplacer("(", "", ")", "").Replace(e)
	e = reNotIdent.ReplaceAllString(e, "${1}no $2")
	e = reExprIdent.ReplaceAllStringFunc(e, func(id string) string {
		if v, ok := consts[id]; ok {
			return id + " (" + v + ")"
		}
		if reAllCaps.MatchString(id) {
			return id
		}
		if h := humanName(id); reAllCaps.MatchString(h) { // Roles.ADMIN → ADMIN
			return h
		}
		return strings.ToLower(humanName(id))
	})
	return collapse(e)
}

var (
	exprRewrites = []struct {
		re *regexp.Regexp
		to string
	}{
		{regexp.MustCompile(`\bawait\s+`), ""},
		{regexp.MustCompile(`\bthis\.\w+\.`), ""},
		{regexp.MustCompile(`\b(?:dto|request|req|params|body|ctx)\.`), ""},
		{regexp.MustCompile(`\bNumber\(([^()]*)\)`), "$1"},
		{regexp.MustCompile(`\s*\?\?\s*0`), ""},
		{regexp.MustCompile(`\?\.`), "."},
		{regexp.MustCompile(`\bexisting(\w+)\.length\s*>\s*0`), "a $1 already exists"},
		{regexp.MustCompile(`([\w.]+)\.length\s*>\s*0`), "$1 exists"},
		{regexp.MustCompile(`\s*!==?\s*null\b`), " is set"},
		{regexp.MustCompile(`\s*!==?\s*`), " is not "},
		{regexp.MustCompile(`\s*===?\s*`), " is "},
		{regexp.MustCompile(`\s*>=\s*`), " is at least "},
		{regexp.MustCompile(`\s*<=\s*`), " is at most "},
		{regexp.MustCompile(`\s*>\s*`), " is over "},
		{regexp.MustCompile(`\s*<\s*`), " is under "},
		{regexp.MustCompile(`\s*&&\s*`), " and "},
		{regexp.MustCompile(`\s*\|\|\s*`), " or "},
		{regexp.MustCompile(`\(\s*\)`), ""},
	}
	reGuardThen   = regexp.MustCompile(`\b([\w.]+) and (!?([\w.]+)\.includes\([^()]*\))`)
	reNotIncludes = regexp.MustCompile(`!([\w.]+)\.includes\(([^()]*)\)`)
	reIncludes    = regexp.MustCompile(`([\w.]+)\.includes\(([^()]*)\)`)
	reHasBy       = regexp.MustCompile(`\bcheck(\w+?)By(\w+?)Id\b(?:\([^()]*\))?`)
	reInputClass  = regexp.MustCompile(`[a-z](Dto|DTO|Input|Request|Form|Schema)$`)
	reCallArgs    = regexp.MustCompile(`(\w)\([^()]*\)`)
	reIsOn        = regexp.MustCompile(`\bis([A-Z]\w*?)(Enabled|Disabled|Active|Expired|Locked)\b`)
	reIsAbout     = regexp.MustCompile(`\bis([A-Z]\w*)\(\s*(\w+)\s*\)`)
	reNotIdent    = regexp.MustCompile(`(^|\s)!(\w)`)
	reExprIdent   = regexp.MustCompile(`[A-Za-z_][\w]*(?:\.[A-Za-z_][\w]*)*`)
	reAllCaps     = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
)

// humanName: request.user.uid → "request user uid", userIds → "user ids",
// isBuiltInAdminAccount → "built in admin account", Roles.ADMIN → "ADMIN".
func humanName(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 && reAllCaps.MatchString(id[i+1:]) {
		return id[i+1:]
	}
	var out []string
	for _, part := range strings.Split(id, ".") {
		w := words(part)
		if len(w) > 1 && (w[0] == "is" || w[0] == "has" || w[0] == "get") {
			w = w[1:]
		}
		out = append(out, w...)
	}
	return strings.Join(out, " ")
}

// enumTail: TaskStatus.Activited → "Activited".
func enumTail(v string) string {
	if i := strings.LastIndexByte(v, '.'); i >= 0 {
		return v[i+1:]
	}
	return v
}

// constValues: NAME → value of the candidate's constants (LIMIT_TIME → 5).
func constValues(sigs []Signal) map[string]string {
	out := map[string]string{}
	for _, s := range sigs {
		if s.Kind == SigConstant && s.Name != "" && s.Value != "" && len(s.Value) <= 12 {
			out[s.Name] = s.Value
		}
		if s.Kind == SigConstant && len(s.EnumValues) == len(s.Parts) { // numeric enum: enum:menutype:1 → MENU
			for i, v := range s.EnumValues {
				out["enum:"+strings.ToLower(s.Name)+":"+v] = s.Parts[i]
			}
		}
	}
	return out
}

// SharedConstants: NAME → value of every constant the candidates state, for
// PlainEnWith; a name with two values in the workspace is left out.
func SharedConstants(list []*Candidate) map[string]string {
	out, clash := map[string]string{}, map[string]bool{}
	for _, c := range list {
		for k, v := range constValues(c.Signals) {
			if old, ok := out[k]; ok && old != v {
				clash[k] = true
			}
			out[k] = v
		}
	}
	for k := range clash {
		delete(out, k)
	}
	return out
}

func withValue(arg string, consts map[string]string) string {
	if v, ok := consts[arg]; ok {
		return arg + " (" + v + ")"
	}
	return arg
}

// isLatin: no letters outside Latin script (an English message, not a Chinese one).
func isLatin(t string) bool {
	has := false
	for _, r := range t {
		if unicode.IsLetter(r) {
			if !unicode.In(r, unicode.Latin) {
				return false
			}
			has = true
		}
	}
	return has
}

func upperFirst(t string) string {
	if t == "" {
		return t
	}
	r := []rune(t)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func clipRunes(t string, n int) string {
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	return string(r[:n-1]) + "…"
}

// vagueReason: a reason that hides the rule ("Failed to create user. Please
// try again", "not allowed to logout user") — the condition says more (B4 r5 판정 5).
func vagueReason(r string) bool { return reVague.MatchString(strings.TrimSpace(r)) }

var reVague = regexp.MustCompile(`(?i)^(?:failed|fail|unable|could not|not allowed|no operation|oss no operation|invalid request|something went wrong|forbidden|unauthorized|bad request|operation failed)\b|try again`)

// whoEn reads a check of who a record is: id === ROOT_ROLE_ID → "the root
// role (id 1)", userIds.includes(rootUserId) → "the root user", uid ===
// user.uid → "the signed-in user". Every part joined by || must be one;
// else "".
func whoEn(expr string, consts map[string]string) string {
	var out []string
	for _, part := range strings.Split(collapse(expr), "||") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
			part = strings.TrimSpace(part[1 : len(part)-1])
		}
		var a, b string
		if m := reWhoEq.FindStringSubmatch(part); m != nil {
			a, b = m[1], m[2]
		} else if m := reWhoIn.FindStringSubmatch(part); m != nil {
			a, b = m[1], m[2]
		} else {
			return ""
		}
		w := entityID(b, consts)
		if w == "" {
			w = entityID(a, consts)
		}
		if w == "" {
			return ""
		}
		out = append(out, w)
	}
	return strings.Join(out, " or ")
}

var (
	reWhoEq = regexp.MustCompile(`^(?:Number\()?([\w.]+)\)?\s*===?\s*(?:Number\()?([\w.]+)\)?$`)
	reWhoIn = regexp.MustCompile(`^([\w.]+)\.includes\(([\w.]+)\)$`)
)

// entityID: ROOT_ROLE_ID → "the root role (id 1)", rootUserId → "the root
// user", user.uid → "the signed-in user"; "" for a plain id (targetUid, id).
func entityID(id string, consts map[string]string) string {
	if id == "user.uid" || id == "user.id" || id == "currentUser.id" || id == "me.id" {
		return "the signed-in user"
	}
	name := id
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	w := strings.Fields(strings.ToLower(humanName(name)))
	if len(w) < 3 || (w[len(w)-1] != "id" && w[len(w)-1] != "uid") || !whoWords[w[0]] {
		return ""
	}
	out := "the " + strings.Join(w[:len(w)-1], " ")
	if v, ok := consts[name]; ok {
		out += " (id " + v + ")"
	}
	return out
}

var whoWords = set("root super admin owner system builtin default guest anonymous")
