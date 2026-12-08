package policy

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	reScreaming = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*$`)
	rePascal    = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)
)

// maxMembers is how many members / pairs a constant signal lists.
const maxMembers = 8

// onConstDecl: `const NAME = <literal | flat object | literal array>`.
// SCREAMING_CASE names anywhere; other names only at module level with a
// number value.
func (s *scanner) onConstDecl(i int) {
	if !s.hasToken(i, "const") {
		return
	}
	top := s.isModuleLevel(i)
	for _, d := range s.named(i) {
		if s.kind(d) != "variable_declarator" {
			continue
		}
		name, val := s.field(d, "name"), s.field(d, "value")
		if name < 0 || val < 0 || s.kind(name) != "identifier" {
			continue
		}
		s.constant(s.text(name), s.unwrap(val), d, top)
	}
}

// onStaticField: `static readonly NAME = <literal>` in a class.
func (s *scanner) onStaticField(i int) {
	if !s.hasToken(i, "readonly") && !s.hasToken(i, "static") {
		return
	}
	name, val := s.field(i, "name"), s.field(i, "value")
	if name < 0 || val < 0 {
		return
	}
	s.constant(s.text(name), s.unwrap(val), i, false)
}

func (s *scanner) isModuleLevel(i int) bool {
	p := s.parent(i)
	if p >= 0 && s.kind(p) == "export_statement" {
		p = s.parent(p)
	}
	return p >= 0 && s.kind(p) == "program"
}

func (s *scanner) constant(name string, v, at int, top bool) {
	screaming := reScreaming.MatchString(name) && len(name) > 1
	value, lits, parts, ok := s.constValue(v)
	trivial := value == "0" || value == "1" || value == "-1"
	if !ok || !screaming && !(top && isNumberNode(s, v) && !trivial) {
		return
	}
	s.add(Signal{Kind: SigConstant, Name: name, Value: value, Parts: parts, Literals: append([]string{name}, lits...)}, at, -1)
}

func isNumberNode(s *scanner, v int) bool {
	return s.kind(v) == "number" || s.kind(v) == "unary_expression" && strings.HasPrefix(s.text(v), "-")
}

// constValue reads a literal, a flat object of literals or an array of
// literals; ok is false for anything else (calls, functions, …).
func (s *scanner) constValue(v int) (value string, lits, parts []string, ok bool) {
	switch s.kind(v) {
	case "number", "unary_expression":
		if !isNumberNode(s, v) {
			return "", nil, nil, false
		}
		return s.text(v), []string{s.text(v)}, nil, true
	case "string", "template_string":
		str, ok := s.stringValue(v)
		if !ok || strings.Contains(str, "${") || str == "" {
			return "", nil, nil, false
		}
		return str, []string{str}, nil, true
	case "object", "array":
		return s.listValue(v)
	}
	return "", nil, nil, false
}

// listValue reads a flat object of literals ("key: raw" parts) or an array
// of literals (raw parts).
func (s *scanner) listValue(v int) (string, []string, []string, bool) {
	var shown, lits, parts []string
	for _, e := range s.named(v) {
		key, val := -1, e
		if s.kind(v) == "object" {
			if s.kind(e) != "pair" {
				return "", nil, nil, false
			}
			key, val = s.field(e, "key"), s.field(e, "value")
			if key < 0 || val < 0 {
				return "", nil, nil, false
			}
		}
		val = s.unwrap(val)
		inner, l, _, ok := s.constValue(val)
		if !ok || s.kind(val) == "object" || s.kind(val) == "array" {
			return "", nil, nil, false
		}
		if len(parts) == maxMembers {
			continue
		}
		raw := s.text(val)
		if key >= 0 {
			shown, raw = append(shown, s.text(key)+": "+inner), s.text(key)+": "+raw
		} else {
			shown = append(shown, inner)
		}
		parts, lits = append(parts, raw), append(lits, l...)
	}
	if len(parts) == 0 {
		return "", nil, nil, false
	}
	return strings.Join(shown, ", "), lits, parts, true
}

// onEnum: `enum Name { A = 'A', B }` — the member names (and string values).
func (s *scanner) onEnum(i int) {
	name, body := s.field(i, "name"), s.field(i, "body")
	if name < 0 || body < 0 {
		return
	}
	var members, lits, values []string
	last := i
	next, numeric := 0, true // TypeScript numbers members from 0, or from the last number given
	for _, m := range s.named(body) {
		mn := m
		if s.kind(m) == "enum_assignment" {
			mn = s.field(m, "name")
			v := s.field(m, "value")
			n, err := strconv.Atoi(strings.TrimSpace(s.text(v)))
			if v < 0 || err != nil {
				numeric = false
			} else {
				next = n
			}
		}
		if mn < 0 {
			continue
		}
		if len(members) < maxMembers {
			members = append(members, s.text(mn))
			lits = append(lits, s.text(mn))
			values = append(values, strconv.Itoa(next))
			last = m
		}
		next++
	}
	if len(members) == 0 {
		return
	}
	sig := Signal{Kind: SigConstant, Name: s.text(name), Value: strings.Join(members, ", "), Parts: members,
		Literals: append([]string{s.text(name)}, lits...)}
	if numeric {
		sig.EnumValues = values
	}
	s.add(sig, i, last)
}
