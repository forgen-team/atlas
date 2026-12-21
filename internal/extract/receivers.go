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
	if name < 0 {
		return
	}
	owner := a.owner[i]
	if a.symNode[i] >= 0 {
		// `const f = () => …` is itself the symbol: its name belongs to the
		// scope around it (the top level, or the hook that returns it)
		owner = -1
		if p := a.t.Nodes[i].Parent; p >= 0 {
			owner = a.owner[p]
		}
	}
	hook := a.hookCalled(a.field(i, "value"))
	if a.kind(name) == "object_pattern" {
		if hook != "" {
			for _, n := range a.patternNames(name) {
				a.hookVars[ownedName{owner, n}] = hook
			}
		}
		return
	}
	if a.kind(name) != "identifier" {
		return
	}
	key := ownedName{owner, a.text(name)}
	if hook != "" {
		a.hookVars[key] = hook
	}
	if val := a.field(i, "value"); val >= 0 {
		a.locals[key] = val
	}
	if t := a.declaredType(i); t != "" {
		a.varTypes[key] = t
	} else if hook == "" {
		if fn := a.calledFn(a.field(i, "value")); fn != "" {
			a.varTypes[key] = fn + returnedMark // the type the function returns (linker: typedCall)
		}
	}
}

// returnedMark marks a receiver type that is the return type of the named
// function (`const s = getSvc()` → "getSvc()"), resolved by the linker.
const returnedMark = "()"

// calledFn is the function a value calls — `getSvc(…)`, also awaited or
// parenthesized — when it is the file's own or an imported function; "" otherwise.
func (a *analyzer) calledFn(v int) string {
	for v >= 0 {
		switch a.kind(v) {
		case "await_expression", "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
			c := a.named(v)
			if len(c) == 0 {
				return ""
			}
			v = c[0]
			continue
		case "call_expression":
			fn := a.callee(v)
			if fn < 0 || a.kind(fn) != "identifier" {
				return ""
			}
			if n := a.text(fn); a.imported[n] || a.topLevel[n] {
				return n
			}
		}
		return ""
	}
	return ""
}

// returnType is a function's return type when written as a type name:
// `(): Svc`, `(): Promise<Svc>` → "Svc"; "" otherwise.
func (a *analyzer) returnType(fn int) string {
	rt := a.field(fn, "return_type")
	if rt < 0 {
		return ""
	}
	for _, c := range a.named(rt) {
		switch a.kind(c) {
		case "type_identifier":
			return a.text(c)
		case "generic_type":
			n := a.field(c, "name")
			if n < 0 {
				return ""
			}
			if a.text(n) != "Promise" {
				return a.text(n)
			}
			if args := a.field(c, "type_arguments"); args >= 0 {
				for _, t := range a.named(args) {
					if a.kind(t) == "type_identifier" {
						return a.text(t)
					}
				}
			}
		}
		return ""
	}
	return ""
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

// hookCalled is the hook a value calls — `useSaveMutation(…)`, also awaited
// or parenthesized — when it is the file's own or an imported function named
// the hook way (use + a capital); "" otherwise.
func (a *analyzer) hookCalled(v int) string {
	for v >= 0 {
		switch a.kind(v) {
		case "await_expression", "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
			c := a.named(v)
			if len(c) == 0 {
				return ""
			}
			v = c[0]
			continue
		case "call_expression":
			fn := a.callee(v)
			if fn < 0 || a.kind(fn) != "identifier" {
				return ""
			}
			n := a.text(fn)
			if !isHookName(n) || !(a.imported[n] || a.topLevel[n]) {
				return ""
			}
			return n
		}
		return ""
	}
	return ""
}

// patternNames are the local names an object pattern binds
// (`{ mutate: save, isPending }` → save, isPending).
func (a *analyzer) patternNames(p int) []string {
	var out []string
	for _, c := range a.named(p) {
		switch a.kind(c) {
		case "shorthand_property_identifier_pattern":
			out = append(out, a.text(c))
		case "pair_pattern":
			if v := a.field(c, "value"); v >= 0 && a.kind(v) == "identifier" {
				out = append(out, a.text(v))
			}
		}
	}
	return out
}

// hookOf is the hook whose result the local name holds, seen from node i
// (its function's locals, then the top level); "" if none.
func (a *analyzer) hookOf(i int, name string) string {
	if h, ok := a.hookVars[ownedName{a.owner[i], name}]; ok {
		return h
	}
	return a.hookVars[ownedName{-1, name}]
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
