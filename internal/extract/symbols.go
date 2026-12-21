package extract

import (
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// topLevelNode reads one statement directly under the program: imports,
// exports and declarations (symbols).
func (a *analyzer) topLevelNode(c int) {
	switch a.kind(c) {
	case "import_statement":
		a.importStatement(c)
	case "export_statement":
		a.exportStatement(c)
	default:
		a.declaration(c, c, false)
	}
}

// declaration adds the symbols of a declaration node d; outer is the node
// whose range the symbol covers (the export statement when exported).
func (a *analyzer) declaration(d, outer int, exported bool) {
	switch a.kind(d) {
	case "function_declaration", "generator_function_declaration":
		if name := a.field(d, "name"); name >= 0 {
			a.addSymbol(d, outer, "function", a.text(name), "", exported, a.field(d, "body"))
			a.f.symbols[len(a.f.symbols)-1].returns = a.returnType(d)
			a.hookMethods(a.text(name), a.field(d, "body"), exported)
		}
	case "class_declaration", "abstract_class_declaration":
		a.classDecl(d, outer, exported)
	case "interface_declaration", "type_alias_declaration", "enum_declaration":
		if name := a.field(d, "name"); name >= 0 {
			kind := map[string]string{"interface_declaration": "interface", "type_alias_declaration": "type", "enum_declaration": "enum"}[a.kind(d)]
			a.addSymbol(d, outer, kind, a.text(name), "", exported, -1)
		}
	case "lexical_declaration", "variable_declaration":
		decls := a.named(d)
		for _, v := range decls {
			if a.kind(v) != "variable_declarator" {
				continue
			}
			r := v
			if len(decls) == 1 {
				r = outer
			}
			a.declarator(v, r, exported)
		}
	}
}

// declarator: const f = () => … is a function; other consts are symbols
// when exported or when they hold a drizzle table.
func (a *analyzer) declarator(v, outer int, exported bool) {
	name, val := a.field(v, "name"), a.field(v, "value")
	if name < 0 || a.kind(name) != "identifier" {
		return
	}
	n := a.text(name)
	a.topLevel[n] = true
	if val >= 0 {
		a.consts[n] = val
		if a.kind(val) == "call_expression" {
			if fn := a.callee(val); fn >= 0 && a.rules.SchemaFunctions[a.text(fn)] {
				a.schemaNames[n] = true
			}
		}
	}
	switch {
	case val >= 0 && a.isFunc(val):
		a.addSymbol(v, outer, "function", n, "", exported, a.field(val, "body"))
		a.f.symbols[len(a.f.symbols)-1].returns = a.returnType(val)
		a.hookMethods(n, a.field(val, "body"), exported)
	case exported || (val >= 0 && a.isTableCall(val)):
		a.addSymbol(v, outer, "const", n, "", exported, -1)
		if val >= 0 && a.kind(val) == "call_expression" {
			if as := a.args(val); len(as) > 0 && a.isFunc(as[len(as)-1]) {
				a.hookMethods(n, a.field(as[len(as)-1], "body"), exported) // defineStore(id, () => { … })
			}
		}
	}
}

// hookMethods: the functions a hook (use + a capital: a composable, a React
// hook, a setup store) declares in its body and returns in an object —
// `const save = async () => …; return { save }` — are its methods,
// Hook.save, so a caller's `useX().save()` reaches the work it does rather
// than the whole hook.
func (a *analyzer) hookMethods(hook string, body int, exported bool) {
	if body < 0 || a.kind(body) != "statement_block" || !isHookName(hook) {
		return
	}
	fns := map[string][2]int{} // name → declaring node, function body
	var ret int = -1
	for _, st := range a.named(body) {
		switch a.kind(st) {
		case "function_declaration":
			if nm := a.field(st, "name"); nm >= 0 {
				fns[a.text(nm)] = [2]int{st, a.field(st, "body")}
			}
		case "lexical_declaration", "variable_declaration":
			for _, v := range a.named(st) {
				nm, val := a.field(v, "name"), a.field(v, "value")
				if a.kind(v) == "variable_declarator" && nm >= 0 && a.kind(nm) == "identifier" && val >= 0 && a.isFunc(val) {
					fns[a.text(nm)] = [2]int{v, a.field(val, "body")}
				}
			}
		case "return_statement":
			ret = st
		}
	}
	if ret < 0 {
		return
	}
	hookSym := int32(len(a.f.symbols) - 1) // added just before
	obj := -1
	for _, c := range a.named(ret) {
		for a.kind(c) == "parenthesized_expression" && len(a.named(c)) > 0 {
			c = a.named(c)[0]
		}
		if a.kind(c) == "object" {
			obj = c
		}
	}
	if obj < 0 {
		return
	}
	for _, p := range a.named(obj) {
		var key, local string
		switch a.kind(p) {
		case "shorthand_property_identifier":
			key, local = a.text(p), a.text(p)
		case "pair":
			k, v := a.field(p, "key"), a.field(p, "value")
			if k < 0 || v < 0 || a.kind(v) != "identifier" {
				continue
			}
			key, local = a.text(k), a.text(v)
		default:
			continue
		}
		if fn, ok := fns[local]; ok && a.symNode[fn[0]] < 0 {
			a.addSymbol(fn[0], fn[0], "method", key, hook+"."+key, exported, fn[1])
			// the hook still does what its methods do: whoever holds only the
			// hook (a template's store.save) keeps reaching that work
			a.f.calls = append(a.f.calls, call{owner: hookSym, line: a.line(fn[0]), name: key, recv: hook})
		}
	}
}

func isHookName(n string) bool {
	return len(n) > 3 && strings.HasPrefix(n, "use") && n[3] >= 'A' && n[3] <= 'Z'
}

func (a *analyzer) classDecl(d, outer int, exported bool) {
	nameNode := a.field(d, "name")
	if nameNode < 0 {
		return
	}
	cls := a.text(nameNode)
	a.addSymbol(d, outer, "class", cls, "", exported, -1)
	for _, c := range a.named(d) {
		if a.kind(c) == "class_heritage" && strings.Contains(a.text(c), "extends") {
			a.f.symbols[len(a.f.symbols)-1].extends = true
		}
	}
	body := a.field(d, "body")
	if body < 0 {
		return
	}
	for _, m := range a.named(body) {
		var fnBody int
		switch a.kind(m) {
		case "method_definition":
			fnBody = a.field(m, "body")
		case "public_field_definition":
			val := a.field(m, "value")
			if val < 0 || !a.isFunc(val) {
				continue
			}
			fnBody = a.field(val, "body")
		default:
			continue
		}
		mn := a.field(m, "name")
		if mn < 0 || a.kind(mn) != "property_identifier" && a.kind(mn) != "private_property_identifier" {
			continue
		}
		a.addSymbol(m, m, "method", a.text(mn), cls+"."+a.text(mn), exported, fnBody)
	}
}

// addSymbol records a symbol for node at (range from outer). body is the
// function body for complexity, or -1.
func (a *analyzer) addSymbol(node, outer int, kind, name, qual string, exported bool, body int) {
	if qual == "" {
		qual = name
		a.topLevel[name] = true
	}
	start, end := a.line(outer), a.endLine(outer)
	cx := -1
	if body >= 0 {
		cx = a.complexity(body)
	} else if kind == "function" || kind == "method" {
		cx = 1
	}
	a.symNode[node] = int32(len(a.f.symbols))
	a.symDecl[int32(len(a.f.symbols))] = node
	a.f.symbols = append(a.f.symbols, symbol{kind: kind, name: name, qual: qual, start: start, end: end,
		exported: exported, complexity: cx, hash: evidence.SpanHash(a.src, start, end)})
}

// complexity is the cyclomatic complexity of a function body: 1 + the
// number of branch points (if, loops, case, catch, ?:, &&, ||, ??).
// Nested function literals count toward the enclosing symbol.
func (a *analyzer) complexity(body int) int {
	c := 1
	a.t.Walk(body, func(j int) bool {
		switch a.kind(j) {
		case "if_statement", "for_statement", "for_in_statement", "while_statement", "do_statement",
			"switch_case", "catch_clause", "ternary_expression":
			c++
		case "binary_expression":
			if op := a.field(j, "operator"); op >= 0 {
				switch a.text(op) {
				case "&&", "||", "??":
					c++
				}
			}
		}
		return true
	})
	return c
}

func (a *analyzer) exportStatement(c int) {
	src := a.field(c, "source")
	isDefault := a.hasToken(c, "default")
	if src >= 0 {
		a.reexportStatement(c, src)
		return
	}
	if d := a.field(c, "declaration"); d >= 0 {
		a.declaration(d, c, true)
		for _, n := range a.declaredNames(d) {
			a.f.exports[n] = n
			if isDefault {
				a.f.exports["default"] = n
			}
		}
		return
	}
	if v := a.field(c, "value"); v >= 0 && isDefault {
		a.exportDefaultValue(c, v)
		return
	}
	for _, cl := range a.named(c) {
		if a.kind(cl) != "export_clause" {
			continue
		}
		for _, s := range a.named(cl) {
			name, alias := a.field(s, "name"), a.field(s, "alias")
			if name < 0 {
				continue
			}
			exp := a.text(name)
			if alias >= 0 {
				exp = a.text(alias)
			}
			a.f.exports[exp] = a.text(name)
		}
	}
}

// exportDefaultValue: export default ident | function/class/arrow | other expression.
func (a *analyzer) exportDefaultValue(c, v int) {
	switch {
	case a.kind(v) == "identifier":
		a.f.exports["default"] = a.text(v)
	case a.isFunc(v) || a.kind(v) == "class":
		name := "default"
		if n := a.field(v, "name"); n >= 0 {
			name = a.text(n)
		}
		kind := "function"
		body := a.field(v, "body")
		if a.kind(v) == "class" {
			kind, body = "class", -1
		}
		a.addSymbol(v, c, kind, name, "", true, body)
		a.f.exports["default"] = name
	default:
		if _, ok := a.f.exports["default"]; !ok {
			a.f.exports["default"] = defaultLocal
		}
	}
}

// declaredNames lists the top-level names a declaration binds.
func (a *analyzer) declaredNames(d int) []string {
	switch a.kind(d) {
	case "lexical_declaration", "variable_declaration":
		var out []string
		for _, v := range a.named(d) {
			if n := a.field(v, "name"); n >= 0 && a.kind(n) == "identifier" {
				out = append(out, a.text(n))
			}
		}
		return out
	}
	if n := a.field(d, "name"); n >= 0 {
		return []string{a.text(n)}
	}
	return nil
}
