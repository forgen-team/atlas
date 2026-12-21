package extract

// facts is everything one file yields. The syntax tree is dropped as soon as
// the facts are taken (one file at a time), so only these stay in memory
// while a snapshot is linked. Indexes into symbols are file-local; -1 means
// "top level of the file".
type facts struct {
	path    string
	symbols []symbol
	imports []importStmt
	// exports maps an exported name ("default" included) to the top-level
	// local name it refers to; anonymous default exports map to defaultLocal.
	exports   map[string]string
	reexports []reexport
	calls     []call
	propFns   []propFn
	// refs: identifier name (import bindings and top-level names) → symbols using it.
	refs map[string][]int32
	// members: import binding local → names read on it (ns.x, ns.f(), a
	// default/require object's x.y); bare: bindings also used whole (passed
	// on, spread, shorthand) — then any export of the module may be used.
	members map[string][]string
	bare    map[string]bool
	unseen  []unseenFact

	routes      []routeFact
	mounts      []mountFact
	nestRoots   []string // setGlobalPrefix values
	clients     []clientDef
	http        []httpFact
	wrappers    []exportedWrapper // top-level request wrappers other files may call (wrapimport.go)
	wrapCalls   []wrapCall        // calls of imported names with a URL argument
	buildConsts map[string]string // bundler placeholders and the paths they stand for (buildconst.go)
	targets     []targetFact      // outside targets transports name (transport.go)
	tables      []tableDef
	tableStrs   []tableStr // kysely-style string table references
	// ORM uses: modelUses name a schema model by its client accessor
	// (prisma.user.findMany()), entityUses an entity class binding
	// (getRepository(User).find()).
	modelUses  []tableStr
	entityUses []tableStr
	// refOps: the query ops (select, insert, …) a symbol does on a name it
	// refers to (refs), when the use is a drizzle query builder argument.
	refOps     map[refUse][]string
	relQueries []tableStr // drizzle relational queries: db.query.<binding name>.findMany()

	// Vue: component tags of <template>, local registrations
	// (components: { Name: local }) and global app.component('Name', local).
	tags        []tagUse
	localComps  map[string]string // componentKey(registered name) → local binding
	globalComps []globalComp

	// Journey material (atlas.md §3-7-5): human-written screen and action
	// names, screen actions (button → handler) and branch conditions.
	labels   []uiLabel
	actions  []uiAction
	branches []branchFact
}

// uiLabel is a human-written screen name: a menu entry (label + client
// path, grp = the label of the menu group above it) or a heading of the
// file's template (<h1>, <title>).
type uiLabel struct {
	kind, path, label, grp string
	line                   int
}

// Label kinds.
const (
	LabelMenu    = "menu"
	LabelHeading = "heading"
)

// uiAction is a screen action: a click / submit binding and its button
// text. handler is the function the expression calls ("" = none, e.g. an
// assignment or emit); sym is that function's symbol (bound "name") or, in
// JSX, the symbol around the element (bound "owner"); -1 = none.
type uiAction struct {
	event, handler, label string
	line                  int
	sym                   int32
	bound                 string
}

// Action bindings.
const (
	BoundName  = "name"
	BoundOwner = "owner"
)

// branchFact is a condition inside a function: an if (guard when its
// consequence ends in return / throw) or a switch discriminant.
type branchFact struct {
	kind, cond string
	line       int
	sym        int32
}

// Branch kinds.
const (
	BranchIf     = "if"
	BranchGuard  = "guard"
	BranchSwitch = "switch"
)

type globalComp struct {
	name, local, spec string // spec: app.component('X', defineAsyncComponent(() => import('…')))
	line              int
}

// defaultLocal names an anonymous `export default <expr>`.
const defaultLocal = "#default"

type symbol struct {
	kind, name, qual string // qual: "Class.method" or the name
	start, end       int    // 1-based lines in the original file
	exported         bool
	complexity       int // -1: not a function-like symbol
	hash             string
	returns          string // a function's return type when written as a type name (Svc, Promise<Svc> → Svc)
	extends          bool   // a class extending another: it has methods it does not define
}

// importStmt is one module reference: import/export-from, require(), import().
type importStmt struct {
	spec     string
	line     int
	kind     string // static | reexport | require | dynamic
	typeOnly bool
	names    []binding
}

// binding: imported "default", "*" (namespace) or a name, bound to local.
type binding struct{ imported, local string }

type reexport struct {
	spec  string
	star  bool              // export * from
	names map[string]string // exported → imported ("*" for export * as ns)
}

type call struct {
	owner int32
	line  int
	name  string // callee identifier, or the member property
	base  string // member object identifier ("this" for this.x()), "" for plain calls
	recv  string // declared or constructed type of the receiver (svc.m(), this.svc.m()), "" if unknown
	isNew bool
	// prop: name is an object property holding a function, called through
	// a local alias (`const f = schema.print; f()`): resolved only by the
	// property bindings of the repository (propFns), never as a bare name.
	prop bool
}

// propFn: an object literal binds property prop to function name (an import
// binding or a top-level name of the file): `{ printApiFunction: postX }`.
type propFn struct{ prop, name string }

type unseenFact struct {
	line       int
	kind, note string
}

// Unseen kinds (design §5.3 "보지 못한 것").
const (
	UnseenParseError       = "parse_error"
	UnseenDynamicImport    = "dynamic_import"
	UnseenComputedCall     = "computed_call"
	UnseenEventString      = "event_string"
	UnseenImportUnresolved = "import_unresolved"
	UnseenSubmoduleUnlink  = "submodule_unlinked"
	UnseenRouteDynamic     = "route_dynamic_path"
	UnseenRoutePrefix      = "route_prefix_unknown" // setGlobalPrefix(config value)
	UnseenHTTPDynamic      = "http_dynamic_url"
	UnseenHTTPUnmatched    = "http_unmatched"
	UnseenDynamicComponent = "dynamic_component" // <component :is="…">
)

// routeFact is a route registration. Server routes belong to an owner (the
// plugin / router binding, a top-level local name of the file) whose mount
// prefixes are prepended when linking.
type routeFact struct {
	framework string // "" for server routes (filled from package deps), nest, vue-router, react-router
	method    string
	path      string
	line      int
	owner     string // server routes: owner binding
	handler   string // local name of the handler / component, if an identifier
	spec      string // lazy component import specifier
	sym       int32  // enclosing (or Nest method) symbol
	title     string // client routes: human-written name (meta.title, a name in people's words)
}

// mountFact: parent binding mounts child (a local name, or an import spec) at prefix.
type mountFact struct {
	parent, child, spec, prefix string
	line                        int
}

// clientDef is an HTTP client instance: const api = axios.create({ baseURL }).
type clientDef struct {
	local, base string
}

// httpFact is one outgoing HTTP call. client is the local binding the call
// goes through ("" for axios/fetch/ky themselves or a heuristic receiver).
type httpFact struct {
	method, url, client string
	line                int
	sym                 int32
	viaInstance         bool   // client must be resolved to a clientDef for its base
	prefix              string // put before a URL starting with "/" (httpWrappers prefix); not stored
	test                bool   // a test's request to the app under test (testClients), kept apart from the app's calls
}

type tableDef struct {
	local, name string
	columns     []column
	line        int
	// orm: "entity" (a decorated class, local is the class) or "model" (a
	// schema model, local is the model name); "" for table functions.
	orm string
}

type column struct {
	Name    string  `json:"name"`
	Type    string  `json:"type,omitempty"`
	DBName  string  `json:"dbName,omitempty"`
	PK      bool    `json:"pk,omitempty"`      // .primaryKey() or a primaryKey({ columns }) member
	NotNull bool    `json:"notNull,omitempty"` // .notNull()
	Ref     *colRef `json:"ref,omitempty"`     // .references(() => t.id) / foreignKey(…), resolved by the linker

	refLocal, refCol string // the binding and property a reference names, before linking
}

// colRef is the table (its db name) and column a foreign key points at.
type colRef struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

type refUse struct {
	name string
	sym  int32
}

func (f *facts) addRefOp(name string, sym int32, op string) {
	k := refUse{name, sym}
	for _, o := range f.refOps[k] {
		if o == op {
			return
		}
	}
	if f.refOps == nil {
		f.refOps = map[refUse][]string{}
	}
	f.refOps[k] = append(f.refOps[k], op)
}

type tableStr struct {
	name, op string
	line     int
	sym      int32
}
