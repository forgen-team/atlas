package policy

import (
	"regexp"
	"strings"
)

var reErrorType = regexp.MustCompile(`(Error|Exception)$`)

// messageArgs emits a message signal for the first Korean string argument
// of a call / new expression (or its { message } object).
func (s *scanner) messageArgs(call int, effect string) {
	for _, a := range s.args(call) {
		a = s.unwrap(a)
		var msg string
		switch s.kind(a) {
		case "string", "template_string":
			msg, _ = s.stringValue(a)
		case "object":
			msg = s.messageInObject(a)
		}
		if hasHangul(msg) {
			name, _ := s.calleeName(call)
			s.add(Signal{Kind: SigMessage, Name: name, Message: msg, Effect: effect, Literals: []string{msg}}, call, -1)
			return
		}
	}
}

func (s *scanner) messageInObject(obj int) string {
	for _, p := range s.named(obj) {
		k, v := s.field(p, "key"), s.field(p, "value")
		if s.kind(p) != "pair" || k < 0 || v < 0 || !reMsgKey.MatchString(s.text(k)) {
			continue
		}
		if m, ok := s.stringValue(s.unwrap(v)); ok {
			return m
		}
	}
	return ""
}

// onThrowOrNew: `new XxxError('…')` / `new XxxException('…')`, `throw '…'`.
func (s *scanner) onThrowOrNew(i int) {
	if s.kind(i) == "throw_statement" {
		if v := s.named(i); len(v) == 1 {
			if m, ok := s.stringValue(v[0]); ok && hasHangul(m) {
				s.add(Signal{Kind: SigMessage, Message: m, Effect: "throw", Literals: []string{m}}, i, -1)
			}
		}
		return
	}
	name, _ := s.calleeName(i)
	if reErrorType.MatchString(name) {
		s.messageArgs(i, "throw")
	}
}

// onPair: `message: '…'` with Korean text (response / error objects), and
// `status: 'DONE'` inside an update / insert call (state transition).
func (s *scanner) onPair(i int) {
	k, v := s.field(i, "key"), s.field(i, "value")
	if k < 0 || v < 0 {
		return
	}
	key, val := strings.Trim(s.text(k), `'"`), s.unwrap(v)
	if reMsgKey.MatchString(key) {
		if m, ok := s.stringValue(val); ok && hasHangul(m) && !s.inCallArgs(i) {
			s.add(Signal{Kind: SigMessage, Name: key, Message: m, Effect: "respond", Literals: []string{m}}, i, -1)
		}
		return
	}
	if reStateNm.MatchString(key) && s.isRuleLiteral(val) && s.inUpdateCall(i) {
		s.transition(key, s.text(val), i)
	}
}

// inCallArgs: the object is an argument of a message / error call, which
// messageArgs already reports.
func (s *scanner) inCallArgs(pair int) bool {
	obj := s.parent(pair)
	if obj < 0 {
		return false
	}
	args := s.parent(obj)
	if args < 0 || s.kind(args) != "arguments" {
		return false
	}
	name, _ := s.calleeName(s.parent(args))
	return reMsgCall.MatchString(name) || reErrorType.MatchString(name)
}

func (s *scanner) inUpdateCall(pair int) bool {
	for j := s.parent(pair); j >= 0; j = s.parent(j) {
		switch s.kind(j) {
		case "call_expression":
			name, _ := s.calleeName(j)
			return updateCalls.MatchString(name)
		case "statement_block", "program":
			return false
		}
	}
	return false
}

// onAssign: `x.status = Status.DONE` (state transition).
func (s *scanner) onAssign(i int) {
	l, r := s.field(i, "left"), s.unwrap(s.field(i, "right"))
	if l < 0 || r < 0 || !s.isRuleLiteral(r) {
		return
	}
	if field := lastName(s.text(l)); reStateNm.MatchString(field) {
		s.transition(collapse(s.text(l)), s.text(r), i)
	}
}

// transition records (from, to) where from is the literal the same field is
// compared with in an enclosing if, when there is one.
func (s *scanner) transition(field, to string, at int) {
	from := ""
	for j := s.parent(at); j >= 0 && from == ""; j = s.parent(j) {
		if isFuncKind(s.kind(j)) {
			break
		}
		if s.kind(j) != "if_statement" {
			continue
		}
		for _, c := range s.comparisons(s.field(j, "condition")) {
			if c.state && lastName(c.subject) == lastName(field) {
				from = c.literal
			}
		}
	}
	sig := Signal{Kind: SigTransition, Name: lastName(field), From: from, To: to, Literals: []string{to, from}, Refs: []string{constRef(to), constRef(from)}}
	s.add(sig, at, -1)
}

// onDecorator: class-validator (@Max(100)) and permission (@Roles('ADMIN')) decorators.
func (s *scanner) onDecorator(i int) {
	kids := s.named(i)
	if len(kids) != 1 || s.kind(kids[0]) != "call_expression" {
		return
	}
	call := kids[0]
	name, _ := s.calleeName(call)
	lits := s.literalArgs(call)
	switch {
	case validatorDecos[name] && len(lits) > 0:
		field, end := "", -1
		if p := s.parent(i); p >= 0 {
			if n := s.field(p, "name"); n >= 0 {
				field, end = s.text(n), n // the span reaches the field, so the claim can name it
			}
		}
		s.add(Signal{Kind: SigSchema, Name: field, Value: collapse(s.text(call)), Parts: []string{collapse(s.text(call))}, Literals: lits}, i, end)
	case permissionDecos[name] && len(lits) > 0:
		s.add(Signal{Kind: SigPermission, Name: name, Literals: lits, Effect: "guard"}, i, -1)
	}
}

// onDateCall: dayjs/moment `.add(30, 'day')`, date-fns `addDays(d, 30)`
// with a number literal ≥ 1.
func (s *scanner) onDateCall(i int, name string) {
	var nums []string
	unit := reDateFns.MatchString(name)
	for _, a := range s.args(i) {
		a = s.unwrap(a)
		if s.kind(a) == "number" && s.text(a) != "0" {
			nums = append(nums, s.text(a))
		}
		if v, ok := s.stringValue(a); ok && dateUnits[v] {
			unit = true
		}
	}
	if len(nums) == 0 || !unit {
		return
	}
	s.add(Signal{Kind: SigDateTime, Name: name, Literals: nums, Text: clip(collapse(s.text(i)), 120)}, i, -1)
}

// onTestCall: it('…') / test('…') with the describe titles around it.
func (s *scanner) onTestCall(i int) {
	name, recv := s.calleeName(i)
	if recv != "" || !reTestCall[name] {
		return
	}
	args := s.args(i)
	if len(args) == 0 {
		return
	}
	title, ok := s.stringValue(args[0])
	if !ok || title == "" {
		return
	}
	var suite []string
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		if s.kind(j) != "call_expression" {
			continue
		}
		if n, r := s.calleeName(j); n == "describe" && r == "" {
			if as := s.args(j); len(as) > 0 {
				if t, ok := s.stringValue(as[0]); ok {
					suite = append([]string{t}, suite...)
				}
			}
		}
	}
	sig := Signal{Kind: SigTest, Name: title, Value: strings.Join(suite, " > "), Literals: []string{title}, Text: title}
	for _, t := range suite {
		sig.Refs = append(sig.Refs, identWords(t)...)
	}
	sig.Refs = append(sig.Refs, s.imports...) // after the describe names: those win
	s.add(sig, i, args[0])
}

// onTestImport keeps the names a test imports from a relative path
// (`import { canDeleteEntity } from './entity'`), so a test whose describe
// names no symbol still attaches to the rule it checks.
func (s *scanner) onTestImport(i int) {
	src := s.field(i, "source")
	if src < 0 {
		return
	}
	if from, ok := s.stringValue(src); !ok || !strings.HasPrefix(from, ".") && !strings.HasPrefix(from, "@/") {
		return
	}
	s.t.Walk(i, func(j int) bool {
		if s.kind(j) == "import_specifier" {
			if n := s.field(j, "name"); n >= 0 {
				s.imports = append(s.imports, s.text(n))
			}
			return false
		}
		return true
	})
}

var reIdentWord = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]{3,}`)

// identWords are identifier-like words of a title (describe('calcDiscount')).
func identWords(t string) []string { return reIdentWord.FindAllString(t, -1) }

// onComment records TODO/FIXME/HACK/XXX and "do not touch" comments, at
// the line of the comment where the tag is.
func (s *scanner) onComment(i int) {
	for k, raw := range strings.Split(s.text(i), "\n") {
		body := commentText(raw)
		tag := ""
		if m := reTodo.FindStringSubmatch(body); m != nil {
			tag = strings.ToUpper(m[1])
		} else if reDoNot.MatchString(body) {
			tag = "WARN"
		}
		if tag == "" || len([]rune(body)) < 6 {
			continue
		}
		line := s.line(i) + k
		s.out.comments = append(s.out.comments, Comment{Path: s.path, Line: line, Tag: tag, Text: clip(body, 200), Hash: textHash(body)})
		return
	}
}
