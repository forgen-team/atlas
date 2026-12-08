package extract

import "strings"

// ownedName keys a local binding by the symbol that declares it (-1 = top level).
type ownedName struct {
	owner int32
	name  string
}

// collectBindings reads, before the main walk, what the receivers of member
// calls are: local consts (for URL values), the declared or constructed type
// of locals and parameters (`const s = new Svc()`, `(s: Svc) =>`) and of
// class fields (`svc: Svc`, `svc = new Svc()`, constructor parameter
// properties, `this.svc = new Svc()`).
func (a *analyzer) collectBindings() {
	for i := range a.t.Nodes {
		switch a.kind(i) {
		case "variable_declarator":
			a.noteLocal(i)
		case "required_parameter", "optional_parameter":
			a.noteParam(i)
		case "public_field_definition":
			if cls := a.classOf(a.owner[i]); cls != "" {
				if t := a.declaredType(i); t != "" {
					a.fieldTypes[cls+"."+a.text(a.field(i, "name"))] = t
				}
			}
		case "assignment_expression":
			l, r := a.field(i, "left"), a.field(i, "right")
			if o, prop, ok := a.memberParts(l); ok && a.kind(o) == "this" && r >= 0 {
				if t := a.newType(r); t != "" {
					if cls := a.classOf(a.owner[i]); cls != "" {
						a.fieldTypes[cls+"."+prop] = t
					}
				}
			}
		}
	}
}

func (a *analyzer) noteLocal(i int) {
	name := a.field(i, "name")
	if name < 0 || a.kind(name) != "identifier" {
		return
	}
	owner := a.owner[i]
	if a.symNode[i] >= 0 {
		owner = -1 // `const f = () => …` is itself the symbol: its name is top level
	}
	key := ownedName{owner, a.text(name)}
	if val := a.field(i, "value"); val >= 0 {
		a.locals[key] = val
	}
	if t := a.declaredType(i); t != "" {
		a.varTypes[key] = t
	}
}

func (a *analyzer) noteParam(i int) {
	pat := a.field(i, "pattern")
	if pat < 0 || a.kind(pat) != "identifier" {
		return
	}
	name := a.text(pat)
	t := a.declaredType(i)
	if t == "" {
		return
	}
	a.varTypes[ownedName{a.owner[i], name}] = t
	property := a.hasToken(i, "readonly")
	for _, c := range a.named(i) {
		if a.kind(c) == "accessibility_modifier" {
			property = true
		}
	}
	if property {
		if cls := a.classOf(a.owner[i]); cls != "" {
			a.fieldTypes[cls+"."+name] = t
		}
	}
}

// declaredType is the type of a declarator, parameter or field: its type
// annotation (Foo, Foo<T>, ns.Foo → Foo), else the class it is constructed from.
func (a *analyzer) declaredType(i int) string {
	if ta := a.field(i, "type"); ta >= 0 {
		for _, c := range a.named(ta) {
			switch a.kind(c) {
			case "type_identifier":
				return a.text(c)
			case "generic_type", "nested_type_identifier":
				if n := a.field(c, "name"); n >= 0 {
					return a.text(n)
				}
			}
		}
		return ""
	}
	if v := a.field(i, "value"); v >= 0 {
		return a.newType(v)
	}
	return ""
}

// newType: `new Foo(…)` (also awaited or parenthesized) → "Foo".
func (a *analyzer) newType(v int) string {
	switch a.kind(v) {
	case "new_expression":
		if c := a.field(v, "constructor"); c >= 0 && a.kind(c) == "identifier" {
			return a.text(c)
		}
	case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if c := a.named(v); len(c) > 0 {
			return a.newType(c[0])
		}
	}
	return ""
}

// classOf: the class of a symbol — the class itself or the class of a method.
func (a *analyzer) classOf(sym int32) string {
	if sym < 0 || int(sym) >= len(a.f.symbols) {
		return ""
	}
	s := a.f.symbols[sym]
	if s.kind == "class" {
		return s.name
	}
	if s.kind == "method" {
		if cls, _, ok := strings.Cut(s.qual, "."); ok {
			return cls
		}
	}
	return ""
}

// receiverType is the type of a member call's receiver o: a typed local or
// parameter (`svc.m()`), or a typed field (`this.svc.m()`); "" if unknown.
func (a *analyzer) receiverType(o int, owner int32) string {
	switch a.kind(o) {
	case "identifier":
		n := a.text(o)
		if a.imported[n] {
			return "" // the import binding resolves it
		}
		if t, ok := a.varTypes[ownedName{owner, n}]; ok {
			return t
		}
		return a.varTypes[ownedName{-1, n}]
	case "member_expression":
		if obj, prop, ok := a.memberParts(o); ok && a.kind(obj) == "this" {
			return a.fieldTypes[a.classOf(owner)+"."+prop]
		}
	}
	return ""
}

// local returns the value node of a const visible from node i (its
// function's locals, then the top level).
func (a *analyzer) local(i int, name string) (int, bool) {
	if v, ok := a.locals[ownedName{a.owner[i], name}]; ok {
		return v, true
	}
	v, ok := a.consts[name]
	return v, ok
}
