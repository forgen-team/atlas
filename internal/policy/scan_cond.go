package policy

import (
	"regexp"
	"strings"
)

var (
	compareOps = map[string]bool{"==": true, "===": true, "!=": true, "!==": true, "<": true, ">": true, "<=": true, ">=": true}
	reRoleName = regexp.MustCompile(`(?i)(^|[._])(role|roles|permission|permissions|authority|authorities|is_?admin|user_?type|member_?type|grade|scope|scopes|auth_?level)$`)
	reStateNm  = regexp.MustCompile(`(?i)(^|[._])(status|state|stage|phase|step)$`)
	reDateCall = regexp.MustCompile(`(?i)\.(getHours|getDay|getDate|getMonth|getMinutes|hour|day|date|month|minute|weekday|diff|differenceIn\w+)\(|^(differenceIn\w+)\(`)
)

// comparison is one rule-like comparison found in a condition.
type comparison struct {
	node        int
	subject     string // the non-literal side
	literal     string // the literal side as written
	weak        bool   // 0 / 1 / -1 / '' — needs a throw to count
	role, state bool
	date        bool
}

// comparisons finds the rule-like comparisons of a condition: one side a
// number / string / enum-member / SCREAMING constant, the other not typeof,
// null-ish or a boolean. Nested functions are not entered.
func (s *scanner) comparisons(cond int) []comparison {
	var out []comparison
	s.t.Walk(cond, func(j int) bool {
		if j != cond && isFuncKind(s.kind(j)) {
			return false
		}
		if s.kind(j) != "binary_expression" {
			return true
		}
		op := s.field(j, "operator")
		if op < 0 || !compareOps[s.text(op)] {
			return true
		}
		if c, ok := s.comparison(j); ok {
			out = append(out, c)
		}
		return true
	})
	return out
}

func (s *scanner) comparison(j int) (comparison, bool) {
	l, r := s.unwrap(s.field(j, "left")), s.unwrap(s.field(j, "right"))
	if l < 0 || r < 0 {
		return comparison{}, false
	}
	if s.isRuleLiteral(l) && !s.isRuleLiteral(r) {
		l, r = r, l
	}
	if !s.isRuleLiteral(r) || s.isRuleLiteral(l) || s.kind(l) == "unary_expression" && strings.HasPrefix(s.text(l), "typeof") {
		return comparison{}, false
	}
	subj, lit := collapse(s.text(l)), s.text(r)
	if strings.HasSuffix(subj, ".length") && (lit == "0" || lit == "1") {
		return comparison{}, false
	}
	c := comparison{node: j, subject: subj, literal: lit, weak: lit == "0" || lit == "1" || lit == "-1" || lit == "''" || lit == `""`}
	last := lastName(subj)
	c.role, c.state = reRoleName.MatchString(last), reStateNm.MatchString(last)
	c.date = reDateCall.MatchString(subj)
	return c, true
}

// isRuleLiteral: number, string, enum member (Status.DONE) or SCREAMING constant.
func (s *scanner) isRuleLiteral(i int) bool {
	switch s.kind(i) {
	case "number", "string":
		return true
	case "unary_expression":
		return isNumberNode(s, i)
	case "identifier":
		return reScreaming.MatchString(s.text(i)) && len(s.text(i)) > 1
	case "member_expression":
		obj, prop := s.field(i, "object"), s.field(i, "property")
		return obj >= 0 && prop >= 0 && s.kind(obj) == "identifier" && rePascal.MatchString(s.text(obj)) &&
			(reScreaming.MatchString(s.text(prop)) || rePascal.MatchString(s.text(prop)))
	}
	return false
}

func lastName(expr string) string {
	expr = strings.TrimRight(expr, "()!?")
	if i := strings.LastIndexAny(expr, ".?"); i >= 0 {
		return expr[i+1:]
	}
	return expr
}

func isFuncKind(k string) bool {
	switch k {
	case "arrow_function", "function_expression", "function", "function_declaration", "method_definition", "generator_function":
		return true
	}
	return false
}

// effect is what a branch does (first match, nested functions not entered).
type effect struct {
	kind, text, message string
	assignTo, value     string // assign: target and value
}

func (s *scanner) effectOf(branch int) (effect, bool) {
	if branch < 0 {
		return effect{}, false
	}
	var e effect
	found := false
	s.t.Walk(branch, func(j int) bool {
		if found || j != branch && isFuncKind(s.kind(j)) {
			return false
		}
		switch s.kind(j) {
		case "throw_statement":
			e, found = effect{kind: "throw", text: clip(collapse(s.text(j)), 120), message: s.firstMessage(j)}, true
		case "return_statement":
			e, found = effect{kind: "return", text: clip(collapse(s.text(j)), 120)}, true
			if v := s.named(j); len(v) == 1 && len(s.text(v[0])) <= 40 {
				e.value = collapse(s.text(v[0]))
			}
		case "assignment_expression", "augmented_assignment_expression":
			e, found = s.assignEffect(j), true
		case "binary_expression":
			if op := s.field(j, "operator"); op >= 0 && (s.text(op) == "*" || s.text(op) == "/") {
				e, found = effect{kind: "calc", text: clip(collapse(s.text(j)), 120)}, true
			}
		}
		return !found
	})
	return e, found
}

func (s *scanner) assignEffect(j int) effect {
	e := effect{kind: "assign", text: clip(collapse(s.text(j)), 120)}
	l, r := s.field(j, "left"), s.field(j, "right")
	if l >= 0 && r >= 0 && len(s.text(l)) <= 40 && len(s.text(r)) <= 40 && !strings.Contains(s.text(r), "`") {
		e.assignTo, e.value = collapse(s.text(l)), collapse(s.text(r))
	}
	return e
}

// onIf: `if (<rule comparison>) <throw | return | assign | calc>`, or a
// guard that rejects / allows (onGuard) — a guard read first when its
// branch is a reject or allow answer, last when it only throws.
func (s *scanner) onIf(i int) {
	cond := s.field(i, "condition")
	if cond < 0 {
		return
	}
	pred := rePredicateFn.MatchString(s.enclosingFunc(i))
	if g, ok := s.guardEffect(s.field(i, "consequence"), pred); ok && g.kind != "throw" && s.onGuard(i) {
		return
	}
	cs := s.comparisons(cond)
	if len(cs) > 0 && !anyStrong(cs) && s.missingDataOnly(s.unwrap(cond)) {
		return // `x === ''` with `x == null`: a presence check, whatever the branch does
	}
	if len(cs) > 0 {
		if e, ok := s.effectOf(s.field(i, "consequence")); ok && s.conditionSignal(cs, s.unwrap(cond), e, i) {
			return
		}
	}
	s.onGuard(i)
}

// onTernary: `<rule comparison> ? a : b` where a branch is a literal or a calculation.
func (s *scanner) onTernary(i int) {
	cond := s.field(i, "condition")
	cons, alt := s.field(i, "consequence"), s.field(i, "alternative")
	if cond < 0 || cons < 0 || alt < 0 {
		return
	}
	cs := s.comparisons(cond)
	if len(cs) == 0 || !(s.isValueLike(s.unwrap(cons)) || s.isValueLike(s.unwrap(alt))) {
		return
	}
	e := effect{kind: "value", text: clip(collapse(s.text(cons))+" : "+collapse(s.text(alt)), 120)}
	if len(s.text(cons)) <= 40 {
		e.value = collapse(s.text(cons))
	}
	s.conditionSignal(cs, s.unwrap(cond), e, i)
}

func (s *scanner) isValueLike(i int) bool {
	if s.isRuleLiteral(i) {
		return true
	}
	if s.kind(i) == "binary_expression" {
		op := s.field(i, "operator")
		return op >= 0 && strings.Contains("*/+-", s.text(op))
	}
	return false
}

// conditionSignal emits a condition, permission or date-time signal (false: not rule-like).
func (s *scanner) conditionSignal(cs []comparison, cond int, e effect, at int) bool {
	if !anyStrong(cs) && e.kind != "throw" {
		return false
	}
	kind := SigCondition
	for _, c := range cs {
		switch {
		case c.role:
			kind = SigPermission
		case c.date && kind == SigCondition:
			kind = SigDateTime
		}
	}
	text := collapse(s.text(cond))
	if len([]rune(text)) > 120 {
		text = collapse(s.text(cs[0].node))
	}
	sig := Signal{Kind: kind, Text: text, Effect: e.kind, EffectText: e.text, Message: e.message, Value: e.value}
	if e.assignTo != "" {
		sig.Name, sig.Value = e.assignTo, e.value
	}
	for _, c := range cs {
		sig.Literals = append(sig.Literals, c.literal)
		sig.Refs = append(sig.Refs, constRef(c.literal))
	}
	s.refusalContext(&sig, cond, at)
	end := cond
	if s.endLine(at)-s.line(at) <= 12 {
		end = at
	} else if b := s.field(at, "consequence"); b >= 0 && s.endLine(b)-s.line(at) <= 12 {
		end = b
	}
	s.add(sig, at, end)
	return true
}

func anyStrong(cs []comparison) bool {
	for _, c := range cs {
		if !c.weak {
			return true
		}
	}
	return false
}

// constRef is the constant a literal names (Status.DONE → Status, MAX_X → MAX_X).
func constRef(lit string) string {
	if i := strings.IndexByte(lit, '.'); i > 0 && rePascal.MatchString(lit[:i]) {
		return lit[:i]
	}
	if reScreaming.MatchString(lit) {
		return lit
	}
	return ""
}

// onSwitch: `switch (x) { case LIT: … }` with an effect in some case.
func (s *scanner) onSwitch(i int) {
	val, body := s.field(i, "value"), s.field(i, "body")
	if val < 0 || body < 0 {
		return
	}
	var cases []string
	var eff effect
	has, last := false, val
	for _, c := range s.named(body) {
		v := s.field(c, "value")
		if s.kind(c) != "switch_case" || v < 0 || !s.isRuleLiteral(s.unwrap(v)) {
			continue
		}
		if len(cases) < maxMembers {
			last = v
		}
		cases = append(cases, s.text(v))
		if !has {
			eff, has = s.effectOf(c)
		}
	}
	if len(cases) < 2 || !has {
		return
	}
	subj := collapse(s.text(s.unwrap(val)))
	kind := SigCondition
	if reRoleName.MatchString(lastName(subj)) {
		kind = SigPermission
	}
	if len(cases) > maxMembers {
		cases = cases[:maxMembers]
	}
	sig := Signal{Kind: kind, Text: subj, Name: subj, Value: strings.Join(cases, ", "),
		Effect: eff.kind, EffectText: eff.text, Message: eff.message, Literals: cases}
	for _, c := range cases {
		sig.Refs = append(sig.Refs, constRef(c))
	}
	s.add(sig, i, last)
}
