package policy

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Guard rules: `if (<cond>) <reject | allow>` — a branch that turns the
// request down (an error response, `return { error }`, `return false` in a
// predicate, a throw) or lets it through (`return true` in a predicate) is a
// decision by itself, in any language, so the rule-like comparisons onIf
// needs are not required. Missing-data checks (`!x`, `x == null` on a name
// that is no flag) are not rules.

// Guard effects (Signal.Effect).
const (
	EffectDeny  = "deny"  // 거절: error response / { error } / return false in a predicate
	EffectAllow = "allow" // 허용: return true in a predicate
)

var (
	// reDenyCall: response helpers that reject (Next.js / Express helpers, umami's lib/response).
	reDenyCall = regexp.MustCompile(`^(unauthorized|forbidden|badRequest|conflict|tooManyRequests|unprocessable\w*|notAllowed|methodNotAllowed|paymentRequired|reject)$`)
	// rePredicateFn: functions whose true / false answer is the rule (canViewWebsite, isAllowed, hasAccess).
	rePredicateFn = regexp.MustCompile(`^(can|has|is|check|allow|may|should)[A-Z_]|^(can|allowed|isAllowed|authorize|authorise)$`)
	// rePermWord: a condition about who may do it (call or field name).
	rePermWord = regexp.MustCompile(`(?i)(^|[^a-z])(can[A-Z]\w*|has\w*(permission|role|access)\w*|\w*permission\w*|\w*authori[sz]\w*|is_?admin|is_?owner|isSuperAdmin|role|roles|owner|admin)\b`)
	reErrorKey = regexp.MustCompile(`^['"]?(error|errors|err|errorMessage|error_message)['"]?$`)
	// reMessageConst: a SCREAMING constant passed as the error's message (not ErrorEnum.X).
	reMessageConst = regexp.MustCompile(`[(,]\s*([A-Z][A-Z0-9]*_[A-Z0-9_]+)\s*[),]`)
	reCodeLike     = regexp.MustCompile(`^[\w.:/-]+$`) // one token: an error code or a key, not a sentence
)

// flagWords mark a name whose truthiness is a rule (isAdmin, user.locked, plan.expired).
var flagWords = set("admin owner enabled disabled verified active inactive locked expired paid unpaid deleted blocked banned " +
	"approved rejected allowed required premium pro trial demo suspended archived published private public readonly " +
	"confirmed cancelled canceled closed open overdue past due frozen")

// onGuard reads `if (cond) <reject | allow>`; it reports whether it emitted
// a signal (onIf then skips its own reading).
func (s *scanner) onGuard(i int) bool {
	cond, cons := s.field(i, "condition"), s.field(i, "consequence")
	if cond < 0 || cons < 0 {
		return false
	}
	pred := rePredicateFn.MatchString(s.enclosingFunc(i))
	e, ok := s.guardEffect(cons, pred)
	if !ok {
		return false
	}
	c := s.unwrap(cond)
	if s.missingDataOnly(c) && !alreadyThere(collapse(s.text(c)), e.text+" "+e.message) || e.kind == EffectAllow && s.bareFlags(c) {
		return false
	}
	kind := SigCondition
	text := collapse(s.text(c))
	if rePermWord.MatchString(text) || pred && strings.HasPrefix(s.enclosingFunc(i), "can") {
		kind = SigPermission
	}
	sig := Signal{Kind: kind, Text: clip(text, 160), Effect: e.kind, EffectText: e.text, Message: e.message}
	lits, refs := s.condLiterals(c)
	sig.Literals, sig.Refs = lits, refs
	s.refusalContext(&sig, c, i)
	end := c
	if s.endLine(i)-s.line(i) <= 12 {
		end = i
	} else if s.endLine(cons)-s.line(i) <= 12 {
		end = cons
	}
	s.add(sig, i, end)
	return true
}

// enclosingFunc is the name of the function / method around i ("" when none).
func (s *scanner) enclosingFunc(i int) string {
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		k := s.kind(j)
		if !isFuncKind(k) {
			continue
		}
		if n := s.field(j, "name"); n >= 0 {
			return s.text(n)
		}
		if p := s.parent(j); p >= 0 && s.kind(p) == "variable_declarator" {
			if n := s.field(p, "name"); n >= 0 {
				return s.text(n)
			}
		}
		return ""
	}
	return ""
}

// guardEffect reads the first return / throw at the top of the branch.
func (s *scanner) guardEffect(branch int, pred bool) (effect, bool) {
	stmts := []int{branch}
	if s.kind(branch) == "statement_block" {
		stmts = s.named(branch)
	}
	for _, st := range stmts {
		switch s.kind(st) {
		case "throw_statement":
			return effect{kind: "throw", text: clip(collapse(s.text(st)), 120), message: s.firstMessage(st)}, true
		case "return_statement":
			v := s.named(st)
			if len(v) != 1 {
				return effect{}, false
			}
			return s.returnEffect(st, s.unwrapAwait(v[0]), pred)
		case "expression_statement":
			if s.denyCall(s.unwrapAwait(firstOf(s.named(st)))) {
				return effect{kind: EffectDeny, text: clip(collapse(s.text(st)), 120), message: s.firstMessage(st)}, true
			}
		case "if_statement", "for_statement", "for_in_statement", "while_statement", "switch_statement", "try_statement":
			return effect{}, false
		}
	}
	return effect{}, false
}

func firstOf(list []int) int {
	if len(list) == 0 {
		return -1
	}
	return list[0]
}

func (s *scanner) returnEffect(st, v int, pred bool) (effect, bool) {
	text := clip(collapse(s.text(st)), 120)
	switch {
	case v < 0:
		return effect{}, false
	case pred && s.text(v) == "true":
		return effect{kind: EffectAllow, text: text, value: "true"}, true
	case pred && s.text(v) == "false":
		return effect{kind: EffectDeny, text: text, value: "false"}, true
	case s.denyCall(v):
		return effect{kind: EffectDeny, text: text, message: s.firstMessage(v)}, true
	case s.kind(v) == "object":
		for _, p := range s.named(v) {
			k, val := s.field(p, "key"), s.field(p, "value")
			if s.kind(p) == "pair" && k >= 0 && val >= 0 && reErrorKey.MatchString(s.text(k)) {
				return effect{kind: EffectDeny, text: text, message: s.firstMessage(val)}, true
			}
		}
	}
	return effect{}, false
}

func (s *scanner) unwrapAwait(i int) int {
	for i >= 0 {
		i = s.unwrap(i)
		if s.kind(i) != "await_expression" {
			return i
		}
		kids := s.named(i)
		if len(kids) == 0 {
			return i
		}
		i = kids[0]
	}
	return i
}

// denyCall: unauthorized(…), Promise.reject(…), NextResponse.json(…, { status: 4xx }),
// res.status(403).json(…), new Response(…, { status: 4xx }).
func (s *scanner) denyCall(v int) bool {
	if v < 0 || s.kind(v) != "call_expression" && s.kind(v) != "new_expression" {
		return false
	}
	name, _ := s.calleeName(v)
	if reDenyCall.MatchString(name) && !s.ownMethodCall(v) {
		return true
	}
	return s.clientErrorStatus(v)
}

// ownMethodCall: `this.forbidden(id)` — a method of the class itself (a
// service that disables a user), not a response helper that turns the request down.
func (s *scanner) ownMethodCall(v int) bool {
	if s.kind(v) != "call_expression" {
		return false
	}
	fn := s.field(v, "function")
	if fn < 0 || s.kind(fn) != "member_expression" {
		return false
	}
	obj := s.field(fn, "object")
	return obj >= 0 && s.kind(obj) == "this"
}

// clientErrorStatus: a 4xx status (401–429, not 404) in the call's arguments
// or in a `.status(4xx)` call of its chain.
func (s *scanner) clientErrorStatus(v int) bool {
	found := false
	s.t.Walk(v, func(j int) bool {
		if found || isFuncKind(s.kind(j)) {
			return false
		}
		if s.kind(j) != "number" {
			return true
		}
		n, err := strconv.Atoi(s.text(j))
		if err != nil || n < 400 || n > 429 || n == 404 {
			return true
		}
		p := s.parent(j)
		switch {
		case p >= 0 && s.kind(p) == "pair":
			if k := s.field(p, "key"); k >= 0 && strings.Trim(s.text(k), `'"`) == "status" {
				found = true
			}
		case p >= 0 && s.kind(p) == "arguments":
			if name, _ := s.calleeName(s.parent(p)); name == "status" || name == "sendStatus" {
				found = true
			}
		}
		return !found
	})
	return found
}

// missingDataOnly: every part of the condition is a presence check of a name
// that is no flag (`!user`, `x == null`, `!a || !b.id`).
func (s *scanner) missingDataOnly(c int) bool {
	atoms := s.condAtoms(c)
	if len(atoms) == 0 {
		return true
	}
	for _, a := range atoms {
		if !s.presenceCheck(a) {
			return false
		}
	}
	return true
}

// condAtoms splits a condition at top-level && / ||.
func (s *scanner) condAtoms(c int) []int {
	c = s.unwrap(c)
	if s.kind(c) == "binary_expression" {
		if op := s.field(c, "operator"); op >= 0 && (s.text(op) == "&&" || s.text(op) == "||") {
			return append(s.condAtoms(s.field(c, "left")), s.condAtoms(s.field(c, "right"))...)
		}
	}
	if c < 0 {
		return nil
	}
	return []int{c}
}

// rePresenceCall: calls that only ask whether a value is there or of a type.
var rePresenceCall = regexp.MustCompile(`^(isEmpty|isNil|isNull|isUndefined|isNaN|isArray|isInteger|isString|isNumber|isObject|isFunction|isBoolean|isFinite|isDate|isValid\w*|isMultipart)$`)

// presenceCheck: one condition part that only asks whether a value is there
// or of a type (`!user`, `x == null`, `isEmpty(token)`, `typeof x === 'string'`).
func (s *scanner) presenceCheck(a int) bool {
	a = s.unwrapAwait(a)
	if s.kind(a) == "unary_expression" && strings.HasPrefix(s.text(a), "!") {
		if kids := s.named(a); len(kids) == 1 {
			a = s.unwrapAwait(kids[0])
		}
	}
	switch s.kind(a) {
	case "identifier", "member_expression", "subscript_expression":
		return !isFlagName(lastName(s.text(a)))
	case "call_expression":
		name, _ := s.calleeName(a)
		if name == "" {
			if fn := s.field(a, "function"); fn >= 0 {
				name = s.text(fn)
			}
		}
		return rePresenceCall.MatchString(name)
	case "binary_expression":
		l, r := s.field(a, "left"), s.field(a, "right")
		if l < 0 || r < 0 {
			return false
		}
		lt, rt := s.text(s.unwrap(l)), s.text(s.unwrap(r))
		op := ""
		if o := s.field(a, "operator"); o >= 0 {
			op = s.text(o)
		}
		empty := strings.HasSuffix(lt, ".length") && (op == "===" || op == "==" || op == "<") && (rt == "0" || op == "<" && rt == "1")
		return isNullish(rt) || isNullish(lt) || strings.HasPrefix(lt, "typeof ") || strings.HasPrefix(rt, "typeof ") || op == "in" || empty
	}
	return false
}

// alreadyThere: a presence check that refuses because the thing is already
// there — a name taken (`if (!isEmpty(exists)) throw SYSTEM_USER_EXISTS`,
// `if (result) throw OSS_FILE_OR_DIR_EXIST`) or a send too soon (`if (limit)
// throw TOO_MANY_REQUESTS`). A uniqueness or rate rule, not missing data.
func alreadyThere(cond, effect string) bool {
	return rePositivePresence.MatchString(cond) && reAlreadyThere.MatchString(effect)
}

var (
	rePositivePresence = regexp.MustCompile(`^(?:!is(?:Empty|Nil|Null|Undefined)\([\w.]+\)|[\w.]+|[\w.]+\.length\s*>\s*0)$`)
	reAlreadyThere     = regexp.MustCompile(`(?i)_EXISTS?\b|ALREADY|DUPLICATE|_TAKEN\b|TOO_MANY|already (?:exists|taken|in use|registered)|已存在|重复`)
)

// bareFlags: every part is a plain local name (`isPublic`, `allowAnon`) —
// what it stands for is decided elsewhere (route metadata).
func (s *scanner) bareFlags(c int) bool {
	for _, a := range s.condAtoms(c) {
		a = s.unwrapAwait(a)
		if s.kind(a) == "unary_expression" && strings.HasPrefix(s.text(a), "!") {
			if kids := s.named(a); len(kids) == 1 {
				a = s.unwrapAwait(kids[0])
			}
		}
		if s.kind(a) != "identifier" {
			return false
		}
	}
	return true
}

func isNullish(t string) bool { return t == "null" || t == "undefined" || t == "''" || t == `""` }

// isFlagName: isAdmin, hasAccess, locked, expired …
func isFlagName(name string) bool {
	ws := words(name)
	if len(ws) == 0 {
		return false
	}
	switch ws[0] {
	case "is", "has", "can", "should", "allow", "allows":
		return len(ws) > 1
	}
	for _, w := range ws {
		if flagWords[w] {
			return true
		}
	}
	return false
}

// condLiterals: the literals a claim may name (strings, numbers, SCREAMING
// constants, enum members) and the names the condition reads — constants
// and called functions (grouping refs).
func (s *scanner) condLiterals(c int) (lits, refs []string) {
	s.t.Walk(c, func(j int) bool {
		if j != c && isFuncKind(s.kind(j)) {
			return false
		}
		switch {
		case s.kind(j) == "call_expression":
			if name, _ := s.calleeName(j); name != "" {
				refs = append(refs, name)
			}
		case s.isRuleLiteral(j):
			lits = append(lits, s.text(j))
			refs = append(refs, constRef(s.text(j)))
			return false
		}
		return true
	})
	return lits, refs
}

// firstMessage is the first sentence-like string inside i, in any language
// (Korean, CJK, or three or more words), "" when none.
func (s *scanner) firstMessage(i int) string {
	out := ""
	s.t.Walk(i, func(j int) bool {
		if out != "" || isFuncKind(s.kind(j)) {
			return false
		}
		if k := s.kind(j); k == "string" || k == "template_string" {
			if v, ok := s.stringValue(j); ok && isSentence(v) {
				out = v
			}
			return false
		}
		return true
	})
	return out
}

// isSentence: words people read, not a code / key / path.
func isSentence(v string) bool {
	v = strings.TrimSpace(rePlaceholder.ReplaceAllString(v, "…"))
	if v == "" || reCodeLike.MatchString(v) {
		return false
	}
	cjk, letters := 0, 0
	for _, r := range v {
		switch {
		case unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			cjk++
		case unicode.IsLetter(r):
			letters++
		}
	}
	if cjk >= 2 {
		return true
	}
	return letters >= 8 && len(strings.Fields(v)) >= 3
}
