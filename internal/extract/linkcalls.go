package extract

import "strings"

// maxNameOnly caps name-only candidates; a name defined in more files is too ambiguous.
const maxNameOnly = 5

// linkCalls turns the calls of file i into call_resolved / call_name_only edges.
func (l *linker) linkCalls(i int) error {
	for _, c := range l.facts[i].calls {
		l.stats.Calls.Total++
		got, err := l.linkCall(i, c)
		if err != nil {
			return err
		}
		if got == "" {
			l.stats.Calls.Unresolved++
		}
	}
	return nil
}

// linkCall adds the edges of one call; it returns the outcome ("" if none).
func (l *linker) linkCall(i int, c call) (string, error) {
	if c.prop {
		return l.propCall(i, c), nil
	}
	if c.recv != "" {
		got, err := l.typedCall(i, c)
		if got != "" || err != nil {
			return got, err
		}
	}
	switch {
	case c.base == "":
		return l.plainCall(i, c)
	case c.base == "this":
		owner := l.facts[i].symbols
		if c.owner < 0 {
			return "", nil
		}
		cls, _, ok := strings.Cut(owner[c.owner].qual, ".")
		if !ok {
			return "", nil
		}
		if m, ok := l.quals[i][cls+"."+c.name]; ok {
			l.callEdge(i, c, symRef{file: i, sym: m}, l.files[i].id, nil)
			return "resolved", nil
		}
		return "", nil
	}
	if b, ok := l.bindings[i][c.base]; ok {
		return l.memberOfImport(i, c, b)
	}
	if s, ok := l.topSyms[i][c.base]; ok && l.facts[i].symbols[s].kind == "class" {
		if m, ok := l.quals[i][c.base+"."+c.name]; ok {
			l.callEdge(i, c, symRef{file: i, sym: m}, l.files[i].id, nil)
			return "resolved", nil
		}
	}
	return l.propCall(i, c), nil
}

// typedCall: a method call on a receiver whose class is known from its
// declaration — `const s = new Svc()`, a parameter or field typed `Svc`, a
// constructor parameter property — resolved like the class name itself
// (import binding or same-file class) to the class's method. Static: the
// type is written in the code; the edge notes the receiver type. "" when the
// type is not a class here (an interface, an npm type) or has no such method.
func (l *linker) typedCall(i int, c call) (string, error) {
	recv, file := c.recv, i
	if fn, ok := strings.CutSuffix(recv, returnedMark); ok {
		// `const s = getSvc()`: the class getSvc's return type names, where
		// getSvc is written
		f, err := l.nameSym(i, fn)
		if err != nil || f.file < 0 || f.sym < 0 {
			return "", err
		}
		sym := l.facts[f.file].symbols[f.sym]
		if sym.kind != "function" || sym.returns == "" {
			return "", nil
		}
		recv, file = sym.returns, f.file
	}
	cls, err := l.nameSym(file, recv)
	if err != nil || cls.file < 0 || cls.sym < 0 {
		return "", err
	}
	sym := l.facts[cls.file].symbols[cls.sym]
	if sym.kind != "class" && !isHookName(sym.name) {
		return "", nil // a hook's methods: the functions it returns (hookMethods)
	}
	m, ok := l.quals[cls.file][sym.name+"."+c.name]
	detail := map[string]any{"receiverType": recv}
	if !ok {
		// a method the class inherits (a TypeORM repository's save): the
		// inherited code runs on what its constructor configures
		ctor, has := l.quals[cls.file][sym.name+".constructor"]
		if !sym.extends || !has {
			return "", nil
		}
		m, detail["inherited"] = ctor, c.name
	}
	l.callEdge(i, c, symRef{file: cls.file, sym: m}, l.files[cls.file].id, detail)
	return "resolved", nil
}

// nameSym is the symbol a name means in file i: an import binding's export
// or a top-level symbol of the file (noSym when neither).
func (l *linker) nameSym(i int, name string) (symRef, error) {
	if b, ok := l.bindings[i][name]; ok {
		if b.res.status != resOK {
			return noSym, nil
		}
		return l.exportSym(b.res, b.imported, 0)
	}
	if s, ok := l.topSyms[i][name]; ok {
		return symRef{file: i, sym: s}, nil
	}
	return noSym, nil
}

func (l *linker) plainCall(i int, c call) (string, error) {
	if c.owner >= 0 {
		// a hook's method calling a sibling the hook also returns, by name
		if hook, _, ok := strings.Cut(l.facts[i].symbols[c.owner].qual, "."); ok && isHookName(hook) {
			if m, ok := l.quals[i][hook+"."+c.name]; ok {
				l.callEdge(i, c, symRef{file: i, sym: m}, l.files[i].id, nil)
				return "resolved", nil
			}
		}
	}
	if b, ok := l.bindings[i][c.name]; ok {
		if b.res.status != resOK {
			l.stats.Calls.External++
			return "external", nil
		}
		s, err := l.exportSym(b.res, b.imported, 0)
		if err != nil {
			return "", err
		}
		l.callEdge(i, c, s, b.res.id, map[string]any{"export": b.imported})
		return "resolved", nil
	}
	if s, ok := l.topSyms[i][c.name]; ok {
		l.callEdge(i, c, symRef{file: i, sym: s}, l.files[i].id, nil)
		return "resolved", nil
	}
	var cands []symRef
	for _, s := range l.exported[c.name] {
		if s.file != i {
			cands = append(cands, s)
		}
	}
	if len(cands) == 0 || len(cands) > maxNameOnly {
		return "", nil
	}
	l.stats.Calls.NameOnly++
	for _, s := range cands {
		l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: c.owner, toFileID: l.files[s.file].id, to: s,
			kind: "call_name_only", certainty: "name_only", line: c.line,
			detail: map[string]any{"name": c.name, "candidates": len(cands)}})
	}
	return "name_only", nil
}

// memberOfImport: ns.f() on a namespace import, Cls.m() / obj.m() on an imported binding.
func (l *linker) memberOfImport(i int, c call, b bindingTarget) (string, error) {
	if b.res.status != resOK {
		l.stats.Calls.External++
		return "external", nil
	}
	if b.imported == "*" {
		s, err := l.exportSym(b.res, c.name, 0)
		if err != nil {
			return "", err
		}
		l.callEdge(i, c, s, b.res.id, map[string]any{"export": c.name})
		return "resolved", nil
	}
	s, err := l.exportSym(b.res, b.imported, 0)
	if err != nil {
		return "", err
	}
	if s.file >= 0 {
		if sym := l.facts[s.file].symbols[s.sym]; sym.kind == "class" {
			if m, ok := l.quals[s.file][sym.name+"."+c.name]; ok {
				s = symRef{file: s.file, sym: m}
			}
		}
	}
	l.callEdge(i, c, s, b.res.id, map[string]any{"export": b.imported, "member": c.name})
	return "resolved", nil
}

func (l *linker) callEdge(i int, c call, to symRef, toFile int64, detail map[string]any) {
	l.stats.Calls.Resolved++
	if detail == nil {
		detail = map[string]any{}
	}
	detail["name"] = c.name
	if c.isNew {
		detail["new"] = true
	}
	l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: c.owner, toFileID: toFile, to: to,
		kind: "call_resolved", certainty: "static", line: c.line, detail: detail})
}
