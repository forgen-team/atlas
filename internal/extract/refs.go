package extract

import (
	"regexp"
	"strings"
)

func (a *analyzer) importStatement(c int) {
	src := a.field(c, "source")
	im := importStmt{line: a.line(c), kind: "static", typeOnly: a.hasToken(c, "type")}
	for _, ch := range a.named(c) {
		switch a.kind(ch) {
		case "import_clause":
			im.names = a.importClause(ch)
		case "import_require_clause": // import x = require('y')
			parts := a.named(ch)
			if len(parts) >= 2 {
				im.names = []binding{{imported: "default", local: a.text(parts[0])}}
				src = parts[1]
			}
		}
	}
	if src < 0 {
		return
	}
	spec, ok := a.stringValue(src)
	if !ok {
		return
	}
	im.spec = spec
	for _, b := range im.names {
		a.imported[b.local] = true
		a.noteClientImport(spec, b)
	}
	a.f.imports = append(a.f.imports, im)
}

func (a *analyzer) importClause(cl int) []binding {
	var out []binding
	for _, ch := range a.named(cl) {
		switch a.kind(ch) {
		case "identifier":
			out = append(out, binding{imported: "default", local: a.text(ch)})
		case "namespace_import":
			if ids := a.named(ch); len(ids) == 1 {
				out = append(out, binding{imported: "*", local: a.text(ids[0])})
			}
		case "named_imports":
			for _, s := range a.named(ch) {
				name, alias := a.field(s, "name"), a.field(s, "alias")
				if name < 0 {
					continue
				}
				local := a.text(name)
				if alias >= 0 {
					local = a.text(alias)
				}
				imp := a.text(name)
				if v, ok := a.stringValue(name); ok {
					imp = v
				}
				out = append(out, binding{imported: imp, local: local})
			}
		}
	}
	return out
}

// reexportStatement: export { a as b } from 'x' | export * from 'x' | export * as ns from 'x'.
func (a *analyzer) reexportStatement(c, src int) {
	spec, ok := a.stringValue(src)
	if !ok {
		return
	}
	re := reexport{spec: spec, names: map[string]string{}}
	var names []binding
	star := true
	for _, ch := range a.named(c) {
		switch a.kind(ch) {
		case "export_clause":
			star = false
			for _, s := range a.named(ch) {
				name, alias := a.field(s, "name"), a.field(s, "alias")
				if name < 0 {
					continue
				}
				exp := a.text(name)
				if alias >= 0 {
					exp = a.text(alias)
				}
				re.names[exp] = a.text(name)
				names = append(names, binding{imported: a.text(name), local: exp})
			}
		case "namespace_export":
			star = false
			if ids := a.named(ch); len(ids) == 1 {
				re.names[a.text(ids[0])] = "*"
				names = append(names, binding{imported: "*", local: a.text(ids[0])})
			}
		}
	}
	re.star = star
	a.f.reexports = append(a.f.reexports, re)
	a.f.imports = append(a.f.imports, importStmt{spec: spec, line: a.line(c), kind: "reexport",
		typeOnly: a.hasToken(c, "type"), names: names})
}

// eventProps are method names of string-keyed event buses.
var eventProps = map[string]bool{"emit": true, "$emit": true, "on": true, "$on": true, "once": true, "$once": true,
	"off": true, "$off": true, "publish": true, "subscribe": true}

var busReceiver = regexp.MustCompile(`(?i)bus|emitter|events?$|mitt|pubsub|hub`)

// onCall handles every call_expression: module references, calls,
// unseen patterns, and the framework patterns (routes, HTTP, drizzle).
func (a *analyzer) onCall(i int) {
	fn := a.callee(i)
	if fn < 0 {
		return
	}
	line := a.line(i)
	switch a.kind(fn) {
	case "import":
		a.dynamicImport(i, "dynamic")
		return
	case "identifier":
		name := a.text(fn)
		if name == "require" {
			a.dynamicImport(i, "require")
			return
		}
		// `const { save } = useStore(); save()`: the hook's method save, when it has one
		a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: name, recv: a.hookOf(fn, name)})
		for _, t := range a.aliasOf(fn, name) {
			a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: t})
		}
		if prop, ok := a.propAlias(fn, name); ok {
			a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: prop, prop: true})
		}
		if h := a.hookOf(fn, name); h != "" && h != name {
			// `const { mutate: save } = useSaveMutation(); save()` runs the hook's work
			a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: h})
		}
	case "member_expression":
		o, prop, _ := a.memberParts(fn)
		base := a.baseName(o)
		recv := a.receiverType(o, a.owner[i])
		if recv == "" && base != "" && base != "this" && a.kind(o) == "identifier" {
			recv = a.hookOf(fn, base) // `const s = useStore(); s.save()`: the hook's method save
		}
		a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: prop, base: base, recv: recv})
		if base != "" && base != "this" {
			if h := a.hookOf(fn, base); h != "" {
				// `const m = useSaveMutation(); m.mutate()` runs the hook's work
				a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: line, name: h})
			}
		}
		if prop == "component" && !a.test {
			a.globalComponent(i)
		}
		if eventProps[prop] && a.isEventBus(o, prop) {
			if as := a.args(i); len(as) > 0 {
				if s, ok := a.stringValue(as[0]); ok {
					a.f.unseen = append(a.f.unseen, unseenFact{line: line, kind: UnseenEventString, note: prop + " " + s})
				}
			}
		}
	case "subscript_expression":
		if idx := a.field(fn, "index"); idx >= 0 && a.kind(idx) != "string" && a.kind(idx) != "number" {
			a.f.unseen = append(a.f.unseen, unseenFact{line: line, kind: UnseenComputedCall, note: clip(a.text(fn), 80)})
		}
	}
	if !a.test {
		routes, calls := len(a.f.routes), len(a.f.http)
		a.serverCall(i, fn)
		a.httpCall(i, fn)
		if len(a.f.routes) == routes && len(a.f.http) == calls {
			a.verbPathCall(i)
		}
	} else if a.testCode {
		a.testHTTPCall(i, fn)
	}
	a.tableCall(i, fn)
	a.repoCall(i, fn)
	a.modelCall(i, fn)
	a.relationalQuery(i, fn)
}

func (a *analyzer) isEventBus(o int, prop string) bool {
	if strings.HasPrefix(prop, "$") {
		return true
	}
	return busReceiver.MatchString(a.text(o))
}

// dynamicImport records import('x') / require('x'); a non-literal argument is unseen.
func (a *analyzer) dynamicImport(i int, kind string) {
	as := a.args(i)
	if len(as) == 0 {
		return
	}
	spec, ok := a.stringValue(as[0])
	if !ok {
		a.f.unseen = append(a.f.unseen, unseenFact{line: a.line(i), kind: UnseenDynamicImport, note: clip(a.text(i), 80)})
		return
	}
	im := importStmt{spec: spec, line: a.line(i), kind: kind}
	if kind == "require" {
		if p := a.parent(i); p >= 0 && a.kind(p) == "variable_declarator" {
			if n := a.field(p, "name"); n >= 0 && a.kind(n) == "identifier" {
				im.names = []binding{{imported: "default", local: a.text(n)}}
				a.imported[a.text(n)] = true
			}
		}
	}
	a.f.imports = append(a.f.imports, im)
}

// callbackOptions are option keys whose function the library calls for the
// code that declares them: useMutation({ mutationFn: postReceiptV2 }) runs
// postReceiptV2 when the screen mutates, as if the hook called it.
var callbackOptions = map[string]bool{"mutationFn": true, "queryFn": true}

// onCallbackOption records `mutationFn: fn` as a call of fn by the owner.
func (a *analyzer) onCallbackOption(i int) {
	k, v := a.field(i, "key"), a.field(i, "value")
	if k < 0 || v < 0 || !callbackOptions[a.text(k)] {
		return
	}
	switch a.kind(v) {
	case "identifier":
		a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: a.line(i), name: a.text(v)})
	case "member_expression":
		o, prop, ok := a.memberParts(v)
		if ok {
			a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: a.line(i), name: prop, base: a.baseName(o), recv: a.receiverType(o, a.owner[i])})
		}
	}
}

// onPropFunction records an object literal property holding a function of
// the file's scope — `printApiFunction: postX` or shorthand `{ postX }` —
// so a call of that property elsewhere (schema.printApiFunction()) can reach
// it. Computed keys and inline functions are not bindings to a name.
func (a *analyzer) onPropFunction(k, v int) {
	if a.test || k < 0 || v < 0 || callbackOptions[a.text(k)] {
		return
	}
	if kk := a.kind(k); kk != "property_identifier" && kk != "shorthand_property_identifier" {
		return
	}
	if vk := a.kind(v); vk != "identifier" && vk != "shorthand_property_identifier" {
		return
	}
	name := a.text(v)
	if !a.imported[name] && !a.topLevel[name] {
		return
	}
	a.f.propFns = append(a.f.propFns, propFn{prop: a.text(k), name: name})
}

// propAlias: a call of a local that holds an object property
// (`const send = schema.printApiFunction; send(p)`) calls that property.
func (a *analyzer) propAlias(fn int, name string) (string, bool) {
	v, ok := a.locals[ownedName{a.owner[fn], name}]
	if !ok || a.kind(v) != "member_expression" {
		return "", false
	}
	_, prop, ok := a.memberParts(v)
	return prop, ok
}

func (a *analyzer) onNew(i int) {
	c := a.field(i, "constructor")
	if c < 0 || a.kind(c) != "identifier" {
		return
	}
	a.f.calls = append(a.f.calls, call{owner: a.owner[i], line: a.line(i), name: a.text(c), isNew: true})
}

// onIdent records which symbols use an imported or top-level name (for db edges).
func (a *analyzer) onIdent(i int) {
	if a.t.Nodes[i].Field == "name" || a.t.Nodes[i].Field == "alias" {
		return
	}
	if p := a.parent(i); p >= 0 {
		switch a.kind(p) {
		case "import_clause", "namespace_import", "import_require_clause", "namespace_export":
			return
		}
	}
	name := a.text(i)
	if !a.imported[name] && !a.topLevel[name] || a.inTypeQuery(i) {
		return
	}
	if a.imported[name] {
		a.noteBindingUse(i, name)
	}
	o := a.owner[i]
	if op := a.tableOp(i); op != "" {
		a.f.addRefOp(name, o, op)
	}
	list := a.f.refs[name]
	for _, x := range list {
		if x == o {
			return
		}
	}
	a.f.refs[name] = append(list, o)
}

// noteBindingUse records how import binding name is used at node i: a member
// read (ns.x, ns.f(), `ns.T` in a type) or the whole binding (bare).
func (a *analyzer) noteBindingUse(i int, name string) {
	prop := -1
	if p := a.parent(i); p >= 0 {
		switch {
		case a.field(p, "object") == i:
			prop = a.field(p, "property")
		case a.field(p, "module") == i:
			prop = a.field(p, "name")
		}
	}
	if prop < 0 {
		if a.f.bare == nil {
			a.f.bare = map[string]bool{}
		}
		a.f.bare[name] = true
		return
	}
	if a.f.members == nil {
		a.f.members = map[string][]string{}
	}
	m := a.text(prop)
	for _, x := range a.f.members[name] {
		if x == m {
			return
		}
	}
	a.f.members[name] = append(a.f.members[name], m)
}

// inTypeQuery: i is inside a type position `typeof t` / `typeof t.$inferSelect`
// (a type, not a use of the value).
func (a *analyzer) inTypeQuery(i int) bool {
	for p, n := a.parent(i), 0; p >= 0 && n < 3; p, n = a.parent(p), n+1 {
		switch a.kind(p) {
		case "type_query":
			return true
		case "member_expression", "nested_identifier":
			continue
		}
		return false
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// globalComponent records app.component('Name', Comp) (global registration).
func (a *analyzer) globalComponent(i int) {
	as := a.args(i)
	if len(as) < 2 {
		return
	}
	name, ok := a.stringValue(as[0])
	if !ok {
		return
	}
	g := globalComp{name: name, line: a.line(i)}
	switch {
	case a.kind(as[1]) == "identifier":
		g.local = a.text(as[1])
	default:
		var r routeFact
		a.routeComponent(&r, as[1]) // defineAsyncComponent(() => import('./X.vue'))
		g.local, g.spec = r.handler, r.spec
	}
	if g.local != "" || g.spec != "" {
		a.f.globalComps = append(a.f.globalComps, g)
	}
}

// onComponentsOption records Options API local registration in a Vue SFC:
// components: { Foo, Bar: Baz }.
func (a *analyzer) onComponentsOption(i int) {
	if a.f.localComps == nil {
		return // not a .vue file
	}
	k, v := a.field(i, "key"), a.field(i, "value")
	if k < 0 || v < 0 || a.text(k) != "components" || a.kind(v) != "object" {
		return
	}
	for name, val := range a.objectProps(v) {
		if a.kind(val) == "identifier" || a.kind(val) == "shorthand_property_identifier" {
			a.f.localComps[componentKey(name)] = a.text(val)
		}
	}
}

// aliasOf: the functions a local const called by name stands for — an
// imported or top-level function it is bound to, itself or as the default
// of an injected one (const send = deps.send ?? sendMail): a call of the
// const calls that function.
func (a *analyzer) aliasOf(fn int, name string) []string {
	v, ok := a.locals[ownedName{a.owner[fn], name}]
	if !ok {
		return nil
	}
	var out []string
	var add func(n, depth int)
	add = func(n, depth int) {
		if n <= 0 || depth > 2 {
			return
		}
		switch a.kind(n) {
		case "identifier":
			if t := a.text(n); t != name && (a.imported[t] || a.topLevel[t]) {
				out = append(out, t)
			}
		case "binary_expression":
			if op := a.field(n, "operator"); op >= 0 && (a.text(op) == "??" || a.text(op) == "||") {
				add(a.field(n, "left"), depth+1)
				add(a.field(n, "right"), depth+1)
			}
		case "parenthesized_expression":
			if c := a.named(n); len(c) > 0 {
				add(c[0], depth+1)
			}
		}
	}
	add(v, 0)
	return out
}
