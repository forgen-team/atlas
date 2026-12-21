package extract

import (
	"context"
	"path"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/parse"
)

// deps are the package.json dependency names that switch on framework patterns.
type deps map[string]bool

// analyzeFile parses one TS/JS/Vue file with the built-in rule packs.
func analyzeFile(ctx context.Context, pool *parse.Pool, p string, src []byte, d deps) (*facts, error) {
	return analyzeFileWith(ctx, pool, rulepack.Builtin(), p, src, d)
}

// analyzeFileWith parses one TS/JS/Vue file and returns its facts. src is the
// whole file (for Vue, the SFC); rs are the framework rules.
func analyzeFileWith(ctx context.Context, pool *parse.Pool, rs *rulepack.Set, p string, src []byte, d deps) (*facts, error) {
	f := &facts{path: p, exports: map[string]string{}, refs: map[string][]int32{}}
	text := string(src) // span hashes are computed over the whole (masked) file
	if strings.EqualFold(path.Ext(p), ".vue") {
		return f, analyzeVue(ctx, pool, rs, f, src, text, d)
	}
	if strings.EqualFold(path.Ext(p), ".prisma") {
		if rs.SchemaFormats[rulepack.SchemaPrisma] {
			analyzePrisma(f, text)
		}
		return f, nil
	}
	lang, ok := parse.LangForPath(p)
	if !ok {
		return f, nil
	}
	tr, err := pool.Parse(ctx, lang, src)
	if err != nil {
		return nil, err
	}
	newAnalyzer(rs, f, tr, 0, text, d).run()
	return f, nil
}

// analyzeVue adds a component symbol for the whole SFC, then analyzes each
// <script> block with its line offset (both blocks share one module scope).
func analyzeVue(ctx context.Context, pool *parse.Pool, rs *rulepack.Set, f *facts, src []byte, text string, d deps) error {
	lines := countLines(src)
	name := strings.TrimSuffix(path.Base(f.path), path.Ext(f.path))
	f.symbols = append(f.symbols, symbol{kind: "component", name: name, qual: name, start: 1, end: max(lines, 1),
		exported: true, complexity: -1, hash: evidence.SpanHash(text, 1, max(lines, 1))})
	f.exports["default"] = name
	f.tags, f.unseen = templateTags(src)
	f.localComps = map[string]string{}
	for _, b := range parse.VueScripts(src) {
		tr, err := pool.Parse(ctx, b.Lang, b.Src)
		if err != nil {
			return err
		}
		newAnalyzer(rs, f, tr, int(b.LineOffset), text, d).run()
	}
	if !filerole.IsTest(f.path) {
		acts, heads := templateUI(src)
		f.actions, f.labels = append(f.actions, acts...), append(f.labels, heads...)
		bindActions(f)
	}
	return nil
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := strings.Count(string(b), "\n")
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// analyzer walks one tree (a file or one Vue script block).
type analyzer struct {
	f       *facts
	t       *parse.Tree
	lineOff int
	src     string // whole file, for evidence.SpanHash
	deps    deps
	rules   *rulepack.Set
	test    bool // filerole.IsTest: no routes / HTTP calls
	// testCode: filerole.IsTestCode — a test a runner runs, whose requests
	// to the app under test (testClients) are kept as test HTTP calls
	testCode bool
	owner    []int32 // innermost symbol of each node
	symNode  []int32 // symbol starting at node, else -1
	// names bound at the top level: imports and declarations.
	imported map[string]bool
	topLevel map[string]bool
	// HTTP clients and drizzle schema objects seen so far (by local name).
	axiosNames, kyNames, fetchNames map[string]bool
	clientNames, schemaNames        map[string]bool
	testClientNames                 map[string]bool // testClients.modules bindings (supertest request)
	// declared HTTP wrappers (httpWrappers) and verbs taken from a client
	// hook (const { get } = useApi()), by local name
	wrapperFns map[string]rulepack.HTTPWrapper
	verbCalls  map[int]bool // a.f.http indices verbPathCall made
	hookVerbs  map[string]hookVerb
	tableFns   map[string]rulepack.TableArgs // table function bindings
	consts     map[string]int                // top-level const name → value node
	// read by collectBindings before the main walk
	locals     map[ownedName]int    // const/let value nodes per declaring symbol
	varTypes   map[ownedName]string // declared / constructed type of locals and parameters
	hookVars   map[ownedName]string // locals holding what a hook call handed back → the hook's name
	fieldTypes map[string]string    // "Class.field" → type
	symDecl    map[int32]int        // symbol → its declaration node
	wrappers   []wrapperDef         // functions that pass a parameter as the URL of an HTTP call
	// functions that pass a parameter as the outside target of a transport
	targetWrappers []targetWrapper
	// repositories (repositories rules): local / "Class.field" → entity
	repoLocals map[ownedName]string
	repoFields map[string]string
}

func newAnalyzer(rs *rulepack.Set, f *facts, t *parse.Tree, lineOff int, src string, d deps) *analyzer {
	a := &analyzer{f: f, t: t, lineOff: lineOff, src: src, deps: d, rules: rs,
		imported: map[string]bool{}, topLevel: map[string]bool{},
		axiosNames: map[string]bool{}, kyNames: map[string]bool{}, fetchNames: map[string]bool{},
		clientNames: map[string]bool{}, schemaNames: map[string]bool{}, testClientNames: map[string]bool{},
		wrapperFns: map[string]rulepack.HTTPWrapper{}, hookVerbs: map[string]hookVerb{},
		tableFns: map[string]rulepack.TableArgs{}, consts: map[string]int{}, test: filerole.IsTest(f.path), // tests, mocks and stories declare routes and calls that are not the application's
		testCode: filerole.IsTestCode(f.path),
		locals:   map[ownedName]int{}, varTypes: map[ownedName]string{}, hookVars: map[ownedName]string{}, fieldTypes: map[string]string{}, symDecl: map[int32]int{}}
	for n, role := range rs.ClientGlobals {
		a.roleNames(role)[n] = true
	}
	for n, ta := range rs.TableFunctions {
		a.tableFns[n] = ta
	}
	a.owner = make([]int32, len(t.Nodes))
	a.symNode = make([]int32, len(t.Nodes))
	for i := range a.symNode {
		a.symNode[i] = -1
	}
	return a
}

func (a *analyzer) run() {
	if len(a.t.Nodes) == 0 {
		return
	}
	for _, r := range parse.ErrorRanges(a.t) {
		a.f.unseen = append(a.f.unseen, unseenFact{line: a.lineAt(r[0]), kind: UnseenParseError,
			note: "bytes " + itoa(int(r[1]-r[0]))})
	}
	for _, c := range a.t.Children(0) {
		a.topLevelNode(c)
	}
	a.computeOwners()
	a.collectBindings()
	a.collectRepos()
	for i := range a.t.Nodes {
		a.visit(i)
	}
	if !a.test || a.testCode {
		a.expandWrappers() // in a test: its helpers around a test client (only test calls are read there)
	}
	if !a.test {
		a.expandTargetWrappers()
		a.dropWrappedVerbCalls()
		a.keepWrappers()
		a.collectWrapCalls()
	}
}

func (a *analyzer) computeOwners() {
	for i := range a.t.Nodes {
		switch {
		case a.symNode[i] >= 0:
			a.owner[i] = a.symNode[i]
		case a.t.Nodes[i].Parent >= 0:
			a.owner[i] = a.owner[a.t.Nodes[i].Parent]
		default:
			a.owner[i] = -1
		}
	}
}

// visit dispatches one node of the main walk.
func (a *analyzer) visit(i int) {
	n := &a.t.Nodes[i]
	switch n.Kind {
	case "call_expression":
		a.onCall(i)
		if !a.test {
			a.noteTargets(i)
		}
	case "new_expression":
		a.onNew(i)
		if !a.test {
			a.noteTargets(i)
		}
	case "identifier", "shorthand_property_identifier":
		a.onIdent(i)
		if a.kind(i) == "shorthand_property_identifier" {
			a.onPropFunction(i, i)
		}
	case "class_declaration", "abstract_class_declaration":
		if !a.test {
			a.onClassRoutes(i)
		}
		a.onEntityClass(i)
	case "object":
		if !a.test {
			a.onRouteObject(i)
			a.onMenuObject(i)
			a.onRequestObject(i)
		}
	case "jsx_attribute":
		if !a.test && a.deps.ui() {
			a.onJSXAttribute(i)
		}
	case "jsx_element":
		if !a.test && a.deps.ui() {
			a.onJSXHeading(i)
		}
	case "if_statement", "switch_statement":
		if !a.test {
			a.onBranch(i)
		}
	case "variable_declarator":
		a.onDeclarator(i)
	case "pair":
		a.onBuildConst(i)
		a.onComponentsOption(i)
		a.onCallbackOption(i)
		a.onPropFunction(a.field(i, "key"), a.field(i, "value"))
	}
}

// --- tree helpers ---

func (a *analyzer) kind(i int) string { return a.t.Nodes[i].Kind }

func (a *analyzer) text(i int) string { return a.t.Text(i) }

func (a *analyzer) field(i int, name string) int { return a.t.ChildByField(i, name) }

func (a *analyzer) line(i int) int { return int(a.t.Nodes[i].StartRow) + 1 + a.lineOff }

func (a *analyzer) endLine(i int) int { return int(a.t.Nodes[i].EndRow) + 1 + a.lineOff }

func (a *analyzer) lineAt(off uint32) int {
	return strings.Count(string(a.t.Src[:min(int(off), len(a.t.Src))]), "\n") + 1 + a.lineOff
}

// named returns the named, non-extra children of i.
func (a *analyzer) named(i int) []int {
	var out []int
	for _, c := range a.t.Children(i) {
		if n := &a.t.Nodes[c]; n.Named && !n.Extra {
			out = append(out, c)
		}
	}
	return out
}

// hasToken reports whether i has an anonymous child with exactly this text.
func (a *analyzer) hasToken(i int, tok string) bool {
	for _, c := range a.t.Children(i) {
		if !a.t.Nodes[c].Named && a.text(c) == tok {
			return true
		}
	}
	return false
}

func (a *analyzer) parent(i int) int { return int(a.t.Nodes[i].Parent) }

// args returns the argument nodes of a call.
func (a *analyzer) args(call int) []int {
	if as := a.field(call, "arguments"); as >= 0 && a.kind(as) == "arguments" {
		return a.named(as)
	}
	return nil
}

// callee returns the function node of a call, looking through
// `(await f)<T>()` (grammar limit, see parse/GRAMMARS.md).
func (a *analyzer) callee(call int) int {
	fn := a.field(call, "function")
	if fn >= 0 && a.kind(fn) == "await_expression" {
		if inner := a.named(fn); len(inner) == 1 {
			return inner[0]
		}
	}
	return fn
}

// stringValue returns the value of a string literal (or a template without
// substitutions).
func (a *analyzer) stringValue(i int) (string, bool) {
	switch a.kind(i) {
	case "string":
		var b strings.Builder
		for _, c := range a.named(i) {
			switch a.kind(c) {
			case "string_fragment":
				b.WriteString(a.text(c))
			case "escape_sequence":
				b.WriteString(unescape(a.text(c)))
			}
		}
		return b.String(), true
	case "template_string":
		var b strings.Builder
		for _, c := range a.named(i) {
			switch a.kind(c) {
			case "string_fragment":
				b.WriteString(a.text(c))
			case "escape_sequence":
				b.WriteString(unescape(a.text(c)))
			default:
				return "", false
			}
		}
		return b.String(), true
	}
	return "", false
}

func unescape(s string) string {
	if len(s) < 2 {
		return s
	}
	switch s[1] {
	case 'n':
		return "\n"
	case 't':
		return "\t"
	}
	return s[1:]
}

// objectProps maps the keys of an object literal to their value nodes.
func (a *analyzer) objectProps(obj int) map[string]int {
	out := map[string]int{}
	for _, c := range a.named(obj) {
		switch a.kind(c) {
		case "pair":
			k, v := a.field(c, "key"), a.field(c, "value")
			if k < 0 || v < 0 {
				continue
			}
			key := a.text(k)
			if s, ok := a.stringValue(k); ok {
				key = s
			}
			out[key] = v
		case "shorthand_property_identifier":
			out[a.text(c)] = c
		}
	}
	return out
}

// memberParts splits a member call target into object and property text.
func (a *analyzer) memberParts(fn int) (obj int, prop string, ok bool) {
	if fn < 0 || a.kind(fn) != "member_expression" {
		return -1, "", false
	}
	o, p := a.field(fn, "object"), a.field(fn, "property")
	if o < 0 || p < 0 {
		return -1, "", false
	}
	return o, a.text(p), true
}

// baseName is the identifier text of a call receiver ("this" for this), or "".
func (a *analyzer) baseName(o int) string {
	switch a.kind(o) {
	case "identifier":
		return a.text(o)
	case "this":
		return "this"
	}
	return ""
}

// isFunc reports whether i is a function literal.
func (a *analyzer) isFunc(i int) bool {
	switch a.kind(i) {
	case "arrow_function", "function_expression", "function", "generator_function":
		return true
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }
