// Package rulepack holds the extraction rules of the code extractor as
// declarative packs: which call shapes, argument positions and object keys
// make a route, an outgoing HTTP call, a table definition or a table use.
//
// A pack is one JSON file. The built-in packs are embedded (packs/*.json);
// user packs are read from <data>/rules/*.json (every workspace) and
// <data>/workspaces/<id>/rules/*.json (one workspace). A user pack with the
// name of a built-in pack replaces it; other packs add to the rule set.
//
// The extractor reads syntax trees itself (internal/parse); a rule names one
// of its matchers (the sections below) and gives the vocabulary and argument
// positions it applies to. Packs are per language; only "javascript"
// (TS/JS/Vue script) has a grammar today, see languages.
package rulepack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// SchemaVersion is the newest pack format this build reads ("schema" in a
// pack). Every older schema is still read.
//
// 2: tableRefs (query builder methods that take a table definition:
// db.insert(t), .from(t)) and relationalQueries (db.query.<t>.findMany()).
// Schema 1 had those for drizzle in the extractor itself, so a schema 1 pack
// that replaces a built-in pack keeps the built-in's schema 2 sections.
//
// 3: httpWrappers (project functions that send an HTTP request with an
// argument as the URL: request('/x', { method }), useUpdateQuery('/x')) and
// httpClients.clientHooks (const { get } = useApi(): a hook that returns a client).
//
// 4: testClients (a server test's own requests to the app under test:
// app.inject({ method, url }), app.inject().post(url), supertest
// request(app).post(url)), read in test files only.
//
// 5: httpClients.requestEvent (the keys of a request written as an object
// and handed to another transport: { httpMethod, path } in a function
// invoke payload).
const SchemaVersion = 5

// Pack is one rule pack file.
type Pack struct {
	Schema      int    `json:"schema"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Language    string `json:"language"`
	Description string `json:"description,omitempty"`

	ServerRoutes    *ServerRoutes    `json:"serverRoutes,omitempty"`
	DecoratorRoutes *DecoratorRoutes `json:"decoratorRoutes,omitempty"`
	ClientRoutes    *ClientRoutes    `json:"clientRoutes,omitempty"`
	HTTPClients     *HTTPClients     `json:"httpClients,omitempty"`
	HTTPWrappers    []HTTPWrapper    `json:"httpWrappers,omitempty"`
	TestClients     *TestClients     `json:"testClients,omitempty"`
	Tables          *Tables          `json:"tables,omitempty"`
	TableStrings    *TableStrings    `json:"tableStrings,omitempty"`
	TableRefs       *TableRefs       `json:"tableRefs,omitempty"`
	RelationalQuery *RelationalQuery `json:"relationalQueries,omitempty"`
	FileRoutes      []FileRoute      `json:"fileRoutes,omitempty"`
	Entities        *Entities        `json:"entities,omitempty"`
	Repositories    *Repositories    `json:"repositories,omitempty"`
	ModelClients    *ModelClients    `json:"modelClients,omitempty"`
	SchemaTables    *SchemaTables    `json:"schemaTables,omitempty"`

	// Origin is where the pack was read from ("builtin:x.json" or a file path).
	Origin string `json:"-"`
}

// Framework names a framework and the package.json dependencies that switch it on.
type Framework struct {
	Name string   `json:"name"`
	Deps []string `json:"deps"`
}

// ServerRoutes: router method calls (app.get('/p', handler)), mounts with
// prefixes (app.use('/p', sub), instance.register(plugin, { prefix })) and
// route objects (instance.route({ method, url, handler })). The rules apply
// to a file whose package has a dependency of any of the frameworks; the
// first framework (in pack order) whose dependency it has names its routes.
type ServerRoutes struct {
	Frameworks []Framework `json:"frameworks"`
	// ExtraDeps also switch the rules on; their routes name no framework ("unknown").
	ExtraDeps []string `json:"extraDeps,omitempty"`
	// MethodCalls maps a router property to its HTTP method: router.get → GET.
	MethodCalls map[string]string `json:"methodCalls"`
	// PathArg is the argument holding the path; HandlerArg the handler
	// (-1 = the last argument). A call needs more arguments than PathArg.
	PathArg    int `json:"pathArg"`
	HandlerArg int `json:"handlerArg"`
	// Receivers are receiver names taken as routers even when the handler
	// is not an inline function (app.get('/p', handler)).
	Receivers []string `json:"receivers"`
	// Mounts are the properties that mount a child router, by form.
	Mounts []Mount `json:"mounts"`
	// GlobalPrefix are properties whose first string argument prefixes every
	// decorator route of the package (Nest app.setGlobalPrefix('api')).
	GlobalPrefix []string `json:"globalPrefix"`
}

// Mount forms.
const (
	MountUse          = "use"           // x.use('/p', mw, child) / x.use(child) / x.use(child.routes())
	MountPrefixOption = "prefix-option" // x.register(child, { <prefixKey>: '/p' })
	MountRoute        = "route"         // x.route('/p', child) or x.route({ method, url, handler })
	MountRouteMap     = "route-map"     // x.registerRoutes({ <baseKey>: '/', <mapKey>: { prefix: child } })
)

// Mount is one mounting property.
type Mount struct {
	Property string `json:"property"`
	Form     string `json:"form"`
	// use: properties of a call child that stand for the child itself (koa router.routes()).
	Unwrap []string `json:"unwrap,omitempty"`
	// prefix-option: the option key of the prefix.
	PrefixKey string `json:"prefixKey,omitempty"`
	// route: keys of the route object.
	PathKeys   []string `json:"pathKeys,omitempty"`
	MethodKey  string   `json:"methodKey,omitempty"`
	HandlerKey string   `json:"handlerKey,omitempty"`
	// route-map: keys of the map object.
	BaseKey string `json:"baseKey,omitempty"`
	MapKey  string `json:"mapKey,omitempty"`
}

// DecoratorRoutes: a class decorator with a path prefix and method
// decorators with paths (Nest @Controller('p') + @Get(':id')).
type DecoratorRoutes struct {
	Framework       string            `json:"framework"`
	Deps            []string          `json:"deps,omitempty"` // empty: every file
	ClassDecorators []string          `json:"classDecorators"`
	Methods         map[string]string `json:"methods"` // decorator name → HTTP method
}

// ClientRoutes: route record objects { path, component, children } of a
// client router. The rules apply to a file whose package has a dependency of
// any of the frameworks. A record with a marker key of a framework belongs to
// it; else to the first framework (pack order) whose dependency is present.
type ClientRoutes struct {
	Frameworks []ClientFramework `json:"frameworks"`
	PathKey    string            `json:"pathKey"`
	// ChildrenKey holds nested records whose relative paths join the parent's.
	ChildrenKey string `json:"childrenKey"`
	// RouteKeys: an object with a string path and one of these is a route record.
	RouteKeys []string `json:"routeKeys"`
	// ComponentKeys: the first present names the screen component.
	ComponentKeys []string `json:"componentKeys"`
}

// ClientFramework is a client router.
type ClientFramework struct {
	Name       string   `json:"name"`
	Deps       []string `json:"deps"`
	MarkerKeys []string `json:"markerKeys,omitempty"`
}

// HTTP client roles: how a call through the binding reads.
const (
	RoleAxios = "axios" // axios(url|config), axios.get(url), axios.request(config); calls name the client
	RoleKy    = "ky"    // ky(url), ky.get(url)
	RoleFetch = "fetch" // fetch(url, init), $fetch(url, opts)
)

// HTTPClients: modules whose bindings make HTTP calls, instance factories
// (axios.create({ baseURL })) and the call vocabulary.
type HTTPClients struct {
	Modules []ClientModule `json:"modules"`
	// Globals are names that are HTTP functions without an import (fetch).
	Globals map[string]string `json:"globals"` // name → role
	// Functions are plain functions called with a URL first (Nuxt useFetch).
	Functions []string `json:"functions"`
	// Verbs: client properties that send one method: api.get(url) → GET.
	Verbs map[string]string `json:"verbs"`
	// RequestProperty takes a config object: api.request({ method, url }).
	RequestProperty string `json:"requestProperty"`
	// MethodKey and URLKey are the keys of a config object.
	MethodKey string `json:"methodKey"`
	URLKey    string `json:"urlKey"`
	// RequestEvent (schema 5): the keys of a request written as an object
	// literal and passed on to another transport (a function invoke whose
	// payload is { httpMethod, path, body }) — not a client call itself.
	RequestEvent *RequestEvent `json:"requestEvent,omitempty"`
	// InstanceFactories make a new instance of an instance: api.extend({ prefixUrl }).
	InstanceFactories map[string]string `json:"instanceFactories"` // property → base URL option key
	// HeuristicReceiver: an unknown receiver whose text matches is taken as a
	// client when the call's first argument looks like a URL.
	HeuristicReceiver string `json:"heuristicReceiver"`
	// ClientHooks (schema 3): a function whose name matches returns a
	// client — const api = useApi() makes api a client, and
	// const { get, post } = useApi() makes get / post its verbs (verbs).
	ClientHooks string `json:"clientHooks,omitempty"`
}

// RequestEvent: a request object is one with a method key and a path key
// (the first of each list present); its other values are its own.
type RequestEvent struct {
	MethodKeys []string `json:"methodKeys"`
	PathKeys   []string `json:"pathKeys"`
}

// TestClients (schema 4): how a server test sends a request to the app it
// tests, without a network client. Read in test files only (the extractor
// keeps them apart from the application's calls, as test calls); the verbs,
// method and url keys are those of httpClients.
type TestClients struct {
	// Methods are app methods that take the URL or a { method, url } config
	// (Fastify / light-my-request app.inject(…)); called with no argument
	// they start a chain whose verb takes the URL: app.inject().post('/x').
	Methods []string `json:"methods,omitempty"`
	// Modules are test client modules whose imported function, called with
	// the app, has verbs that take the URL: supertest request(app).post('/x').
	Modules []TestClientModule `json:"modules,omitempty"`
}

// TestClientModule is a test client module and the imports that start a request chain.
type TestClientModule struct {
	Module  string   `json:"module"`
	Imports []string `json:"imports"` // "default" for the default import
}

// HTTPWrapper (schema 3) is a project function that sends an HTTP request
// with one argument as the URL — generated OpenAPI clients'
// request('/api/x', { method: 'POST' }), a hook like useUpdateQuery('/x').
// A call of a binding imported under Function from one of Modules is an
// HTTP call. The extractor finds a wrapper in the same file by itself; this
// declares one that lives in another file or calls a client it cannot read.
type HTTPWrapper struct {
	// Function is the exported name ("default" for the default export).
	Function string `json:"function"`
	// Modules are import specifiers; "*/request" matches any specifier
	// ending in "/request" (@/utils/request, ../utils/request). Empty: any.
	Modules []string `json:"modules,omitempty"`
	// URLArg is the argument position of the URL. An object there is read
	// as the config (url and method keys of httpClients).
	URLArg int `json:"urlArg"`
	// ConfigArg is the argument position of a config object with the method
	// key (request(url, { method: 'POST' })); nil = none.
	ConfigArg *int `json:"configArg,omitempty"`
	// MethodArg is the argument position of the method string; nil = none.
	MethodArg *int `json:"methodArg,omitempty"`
	// Method is the method when no argument names one (default GET).
	Method string `json:"method,omitempty"`
	// Prefix is put before a URL that starts with "/" (the base the
	// wrapper adds: "/api").
	Prefix string `json:"prefix,omitempty"`
}

// Matches reports whether an import of name from spec binds this wrapper.
func (w HTTPWrapper) Matches(spec, name string) bool {
	if name != w.Function {
		return false
	}
	if len(w.Modules) == 0 {
		return true
	}
	for _, m := range w.Modules {
		if suffix, ok := strings.CutPrefix(m, "*"); ok {
			if strings.HasSuffix(spec, suffix) {
				return true
			}
		} else if m == spec {
			return true
		}
	}
	return false
}

// ClientModule binds the imports of a module to a role.
type ClientModule struct {
	Module    string            `json:"module"`
	Imports   []string          `json:"imports"` // "default" for the default import
	Role      string            `json:"role"`
	Factories map[string]string `json:"factories,omitempty"` // property → base URL option key
}

// Column readers of Tables.
const ColumnsDrizzle = "drizzle-builder" // { col: type('db').notNull() } or (t) => ({ … })

// Tables: table definitions by a table function (pgTable('t', { … })) or a
// schema object's method (pgSchema('s').table('t', { … })).
type Tables struct {
	ModulePrefix    string   `json:"modulePrefix"` // imports of these functions from modules with this prefix are aliased
	Functions       []string `json:"functions"`
	SchemaFunctions []string `json:"schemaFunctions"`
	SchemaMethod    string   `json:"schemaMethod"`
	NameArg         int      `json:"nameArg"`
	ColumnsArg      int      `json:"columnsArg"`
	Columns         string   `json:"columns"`
}

// Ops maps a query method to its db op: select, insert, update, delete or
// merge (insert or update). Every section that reads queries (tableStrings,
// tableRefs, relationalQueries, repositories, modelClients) names its
// methods with one.
type Ops map[string]string

// TableStrings: query builder methods that name a table by a string (kysely db.selectFrom('t')).
type TableStrings struct {
	Ops      Ops `json:"ops"` // property → op
	TableArg int `json:"tableArg"`
}

// TableRefs: query builder methods that take a table definition (the
// binding of a tables rule) as an argument: drizzle db.select().from(t),
// .innerJoin(t, …), db.insert(t), db.update(t), db.delete(t). (schema 2)
type TableRefs struct {
	Ops      Ops `json:"ops"` // property → op
	TableArg int `json:"tableArg"`
}

// RelationalQuery: <client>.<property>.<table>.<method>() where the table is
// named by the key of a table definition in the schema object (its exported
// binding name): drizzle db.query.users.findMany(). (schema 2)
type RelationalQuery struct {
	Properties []string `json:"properties"` // "query"
	Ops        Ops      `json:"ops"`        // method → op
}

// File route kinds.
const (
	KindScreen = "screen" // a page: routes.framework is a screen framework
	KindServer = "server" // an endpoint the HTTP linker matches calls to
)

// FileRoute: files under a root folder of a package are routes, their path
// from the folders and file name (Next.js app/ and pages/, Nuxt pages/ and
// server/api/). Segments: [id] → :id, [...slug] and [[...slug]] → :slug*,
// (group) and @slot are dropped.
type FileRoute struct {
	Framework string   `json:"framework"` // routes.framework
	Kind      string   `json:"kind"`      // screen | server
	Deps      []string `json:"deps"`
	// Roots are folders relative to the package root (the nearest package.json).
	Roots      []string `json:"roots"`
	Prefix     string   `json:"prefix,omitempty"` // URL prefix ("/api")
	Extensions []string `json:"extensions"`
	// Files are the file names (no extension) that make a route of their
	// folder (Next app router page, route); empty: every file is a route.
	Files []string `json:"files,omitempty"`
	// Index is the file name that stands for its folder (index).
	Index string `json:"index,omitempty"`
	// Ignore are first-level names under the root that are not routes (api).
	Ignore []string `json:"ignore,omitempty"`
	// PrivatePrefix: a folder or file starting with it is not a route (Next _app, _components).
	PrivatePrefix string `json:"privatePrefix,omitempty"`
	// Method of every route; MethodExports: one route per exported HTTP
	// method name (export function GET); MethodSuffix: a file suffix names
	// it (users.get.ts), else Method.
	Method        string `json:"method,omitempty"`
	MethodExports bool   `json:"methodExports,omitempty"`
	MethodSuffix  bool   `json:"methodSuffix,omitempty"`
}

// Entities: decorated classes are tables (TypeORM @Entity('users') class
// User { @PrimaryGeneratedColumn() id; @Column({ nullable: true }) name;
// @ManyToOne(() => Org) org }). Column keys go into db_tables.columns_json:
// pk, notNull, ref { table, column }.
type Entities struct {
	ClassDecorators []string `json:"classDecorators"`
	// TableNaming names a table whose decorator gives no name: snake_case (UserProfile → user_profile) or class.
	TableNaming string `json:"tableNaming"`
	// Columns: decorator → flags ("" plain, "pk" primary key, "nullable" nullable by default).
	Columns map[string]string `json:"columns"`
	// Relations: decorator → "owner" (always holds the foreign key, ManyToOne)
	// or "join-column" (holds it with the join column decorator, OneToOne).
	Relations        map[string]string `json:"relations"`
	JoinColumn       string            `json:"joinColumn"`
	NameKey          string            `json:"nameKey"`          // option key of the table / column name
	TypeKey          string            `json:"typeKey"`          // option key of the column type
	NullableKey      string            `json:"nullableKey"`      // option key that makes a column nullable
	PrimaryKey       string            `json:"primaryKey"`       // option key that makes a column a primary key
	ReferencedColumn string            `json:"referencedColumn"` // join column option naming the referenced column (default id)
}

// Repositories: calls that use an entity's table and their op —
// getRepository(User).find(), this.repo.save() with repo: Repository<User>
// or @InjectRepository(User), manager.find(User, …), User.find().
type Repositories struct {
	Ops              Ops      `json:"ops"`              // method → op
	Factories        []string `json:"factories"`        // getRepository(Entity)
	Types            []string `json:"types"`            // Repository<Entity>
	InjectDecorators []string `json:"injectDecorators"` // @InjectRepository(Entity) param
	// Managers are receiver names whose op calls take the entity first: manager.find(User, …).
	Managers []string `json:"managers"`
	// ActiveRecord: Entity.find() on an entity class.
	ActiveRecord bool `json:"activeRecord"`
}

// ModelClients: client.<model>.<op>() calls (Prisma prisma.user.findMany()),
// matched to a schema model by its accessor (model name with a lower case first letter).
type ModelClients struct {
	Receivers []string `json:"receivers"` // client names, also as a property (this.prisma)
	Ops       Ops      `json:"ops"`       // method → op
}

// Schema file formats of SchemaTables.
const SchemaPrisma = "prisma" // model blocks with @id, @map, @@map, @relation

// SchemaTables: a schema file language whose models are tables.
type SchemaTables struct {
	Format string `json:"format"`
}

var (
	httpMethods = set("GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD", "ALL")
	dbOps       = set("select", "insert", "update", "delete", "merge")
	mountForms  = set(MountUse, MountPrefixOption, MountRoute, MountRouteMap)
	roles       = set(RoleAxios, RoleKy, RoleFetch)
	routeKinds  = set(KindScreen, KindServer)
	colFlags    = set("", "pk", "nullable")
	relKinds    = set("owner", "join-column")
	namings     = set("snake_case", "class")
	schemaForms = set(SchemaPrisma)
	columnForms = set(ColumnsDrizzle)
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// Parse reads and validates one pack. origin names it in error messages.
func Parse(origin string, data []byte) (*Pack, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Pack
	if err := dec.Decode(&p); err != nil {
		return nil, &Error{Origin: origin, Problems: []string{"JSON: " + err.Error()}}
	}
	if dec.More() {
		return nil, &Error{Origin: origin, Problems: []string{"JSON: extra data after the pack object"}}
	}
	p.Origin = origin
	if probs := p.validate(); len(probs) > 0 {
		return nil, &Error{Origin: origin, Pack: p.Name, Problems: probs}
	}
	return &p, nil
}

// Error lists every problem of one pack.
type Error struct {
	Origin   string
	Pack     string
	Problems []string
}

func (e *Error) Error() string {
	name := e.Origin
	if e.Pack != "" {
		name += " (" + e.Pack + ")"
	}
	return "rule pack " + name + ": " + strings.Join(e.Problems, "; ")
}

// ErrNoRules is reported for a pack without any rule section.
var ErrNoRules = errors.New("no rule section (serverRoutes, decoratorRoutes, clientRoutes, httpClients, tables, tableStrings, tableRefs, relationalQueries, fileRoutes, entities, repositories, modelClients, schemaTables)")

type checker struct{ probs []string }

func (c *checker) addf(format string, args ...any) {
	c.probs = append(c.probs, fmt.Sprintf(format, args...))
}

func (c *checker) need(field, v string) {
	if strings.TrimSpace(v) == "" {
		c.addf("%s: required", field)
	}
}

func (c *checker) nonEmpty(field string, n int) {
	if n == 0 {
		c.addf("%s: needs at least one entry", field)
	}
}

func (c *checker) argPos(field string, n int, allowLast bool) {
	if n < 0 && !(allowLast && n == -1) {
		if allowLast {
			c.addf("%s: %d is not an argument position (0, 1, … or -1 for the last)", field, n)
		} else {
			c.addf("%s: %d is not an argument position (0, 1, …)", field, n)
		}
	}
}

func (c *checker) methods(field string, m map[string]string) {
	for k, v := range m {
		if k == "" {
			c.addf("%s: empty name", field)
		}
		if !httpMethods[v] {
			c.addf("%s[%q]: %q is not an HTTP method (%s)", field, k, v, keys(httpMethods))
		}
	}
}

// ops checks an op map: at least one entry, every value a db op.
func (c *checker) ops(field string, m Ops) {
	c.nonEmpty(field, len(m))
	for k, v := range m {
		if !dbOps[v] {
			c.addf("%s[%q]: %q is not a db op (%s)", field, k, v, keys(dbOps))
		}
	}
}

func (c *checker) frameworks(field string, fws []Framework) {
	c.nonEmpty(field, len(fws))
	for i, f := range fws {
		c.need(fmt.Sprintf("%s[%d].name", field, i), f.Name)
		c.nonEmpty(fmt.Sprintf("%s[%d].deps", field, i), len(f.Deps))
	}
}

func (p *Pack) validate() []string {
	c := &checker{}
	switch {
	case p.Schema == 0:
		c.addf("schema: required (this build reads schema %d)", SchemaVersion)
	case p.Schema > SchemaVersion:
		c.addf("schema: %d is newer than this build reads (%d) — update atlas", p.Schema, SchemaVersion)
	case p.Schema < 0:
		c.addf("schema: %d is not a schema version", p.Schema)
	}
	if !namePattern.MatchString(p.Name) {
		c.addf("name: %q must be lower case letters, digits, '.', '_' or '-'", p.Name)
	}
	c.need("version", p.Version)
	if _, ok := languages[p.Language]; !ok {
		c.addf("language: %q has no grammar (known: %s)", p.Language, keys(knownLanguages()))
	}
	if p.Schema < 3 {
		if len(p.HTTPWrappers) > 0 {
			c.addf("httpWrappers: needs schema 3 (the pack says %d)", p.Schema)
		}
		if p.HTTPClients != nil && p.HTTPClients.ClientHooks != "" {
			c.addf("httpClients.clientHooks: needs schema 3 (the pack says %d)", p.Schema)
		}
	}
	if p.Schema < 4 && p.TestClients != nil {
		c.addf("testClients: needs schema 4 (the pack says %d)", p.Schema)
	}
	if p.Schema < 5 && p.HTTPClients != nil && p.HTTPClients.RequestEvent != nil {
		c.addf("httpClients.requestEvent: needs schema 5 (the pack says %d)", p.Schema)
	}
	if p.Schema == 1 {
		if p.TableRefs != nil {
			c.addf("tableRefs: needs schema 2 (the pack says 1)")
		}
		if p.RelationalQuery != nil {
			c.addf("relationalQueries: needs schema 2 (the pack says 1)")
		}
	}
	if p.ServerRoutes == nil && p.DecoratorRoutes == nil && p.ClientRoutes == nil && p.HTTPClients == nil && len(p.HTTPWrappers) == 0 && p.TestClients == nil &&
		p.Tables == nil && p.TableStrings == nil && p.TableRefs == nil && p.RelationalQuery == nil && len(p.FileRoutes) == 0 &&
		p.Entities == nil && p.Repositories == nil && p.ModelClients == nil && p.SchemaTables == nil {
		c.addf("%s", ErrNoRules.Error())
	}
	if s := p.ServerRoutes; s != nil {
		c.frameworks("serverRoutes.frameworks", s.Frameworks)
		c.methods("serverRoutes.methodCalls", s.MethodCalls)
		c.argPos("serverRoutes.pathArg", s.PathArg, false)
		c.argPos("serverRoutes.handlerArg", s.HandlerArg, true)
		for i, m := range s.Mounts {
			f := fmt.Sprintf("serverRoutes.mounts[%d]", i)
			c.need(f+".property", m.Property)
			if !mountForms[m.Form] {
				c.addf("%s.form: %q is not a mount form (%s)", f, m.Form, keys(mountForms))
			}
			switch m.Form {
			case MountPrefixOption:
				c.need(f+".prefixKey", m.PrefixKey)
			case MountRoute:
				c.nonEmpty(f+".pathKeys", len(m.PathKeys))
				c.need(f+".methodKey", m.MethodKey)
			case MountRouteMap:
				c.need(f+".mapKey", m.MapKey)
			}
		}
	}
	if d := p.DecoratorRoutes; d != nil {
		c.need("decoratorRoutes.framework", d.Framework)
		c.nonEmpty("decoratorRoutes.classDecorators", len(d.ClassDecorators))
		c.nonEmpty("decoratorRoutes.methods", len(d.Methods))
		c.methods("decoratorRoutes.methods", d.Methods)
	}
	if cr := p.ClientRoutes; cr != nil {
		c.nonEmpty("clientRoutes.frameworks", len(cr.Frameworks))
		for i, f := range cr.Frameworks {
			c.need(fmt.Sprintf("clientRoutes.frameworks[%d].name", i), f.Name)
			c.nonEmpty(fmt.Sprintf("clientRoutes.frameworks[%d].deps", i), len(f.Deps))
		}
		c.need("clientRoutes.pathKey", cr.PathKey)
		c.nonEmpty("clientRoutes.routeKeys", len(cr.RouteKeys))
	}
	if h := p.HTTPClients; h != nil {
		for i, m := range h.Modules {
			f := fmt.Sprintf("httpClients.modules[%d]", i)
			c.need(f+".module", m.Module)
			c.nonEmpty(f+".imports", len(m.Imports))
			if !roles[m.Role] {
				c.addf("%s.role: %q is not a client role (%s)", f, m.Role, keys(roles))
			}
		}
		for n, r := range h.Globals {
			if !roles[r] {
				c.addf("httpClients.globals[%q]: %q is not a client role (%s)", n, r, keys(roles))
			}
		}
		for k, v := range h.Verbs {
			if !httpMethods[v] || v == "ALL" {
				c.addf("httpClients.verbs[%q]: %q is not an HTTP method", k, v)
			}
		}
		if h.HeuristicReceiver != "" {
			if _, err := regexp.Compile(h.HeuristicReceiver); err != nil {
				c.addf("httpClients.heuristicReceiver: %v", err)
			}
		}
		if h.ClientHooks != "" {
			if _, err := regexp.Compile(h.ClientHooks); err != nil {
				c.addf("httpClients.clientHooks: %v", err)
			}
		}
	}
	if t := p.TestClients; t != nil {
		if len(t.Methods) == 0 && len(t.Modules) == 0 {
			c.addf("testClients: needs methods or modules")
		}
		for i, m := range t.Modules {
			f := fmt.Sprintf("testClients.modules[%d]", i)
			c.need(f+".module", m.Module)
			c.nonEmpty(f+".imports", len(m.Imports))
		}
	}
	for i, w := range p.HTTPWrappers {
		f := fmt.Sprintf("httpWrappers[%d]", i)
		c.need(f+".function", w.Function)
		c.argPos(f+".urlArg", w.URLArg, false)
		if w.ConfigArg != nil {
			c.argPos(f+".configArg", *w.ConfigArg, false)
		}
		if w.MethodArg != nil {
			c.argPos(f+".methodArg", *w.MethodArg, false)
		}
		if w.Method != "" && (!httpMethods[w.Method] || w.Method == "ALL") {
			c.addf("%s.method: %q is not an HTTP method", f, w.Method)
		}
		if w.Prefix != "" && !strings.HasPrefix(w.Prefix, "/") {
			c.addf("%s.prefix: %q must start with /", f, w.Prefix)
		}
		for _, m := range w.Modules {
			if strings.TrimSpace(strings.TrimPrefix(m, "*")) == "" {
				c.addf("%s.modules: empty module", f)
			}
		}
	}
	if t := p.Tables; t != nil {
		if len(t.Functions) == 0 && t.SchemaMethod == "" {
			c.addf("tables: needs functions or schemaMethod")
		}
		if len(t.SchemaFunctions) > 0 {
			c.need("tables.schemaMethod", t.SchemaMethod)
		}
		c.argPos("tables.nameArg", t.NameArg, false)
		c.argPos("tables.columnsArg", t.ColumnsArg, false)
		if t.Columns != "" && !columnForms[t.Columns] {
			c.addf("tables.columns: %q is not a column reader (%s)", t.Columns, keys(columnForms))
		}
	}
	for i, r := range p.FileRoutes {
		f := fmt.Sprintf("fileRoutes[%d]", i)
		c.need(f+".framework", r.Framework)
		if !routeKinds[r.Kind] {
			c.addf("%s.kind: %q is not a route kind (%s)", f, r.Kind, keys(routeKinds))
		}
		c.nonEmpty(f+".deps", len(r.Deps))
		c.nonEmpty(f+".roots", len(r.Roots))
		c.nonEmpty(f+".extensions", len(r.Extensions))
		for j, e := range r.Extensions {
			if !strings.HasPrefix(e, ".") {
				c.addf("%s.extensions[%d]: %q must start with '.'", f, j, e)
			}
		}
		for j, root := range r.Roots {
			if root == "" || strings.HasPrefix(root, "/") || strings.HasSuffix(root, "/") || strings.Contains(root, "..") {
				c.addf("%s.roots[%d]: %q must be a relative folder without a leading or trailing '/'", f, j, root)
			}
		}
		if r.Prefix != "" && !strings.HasPrefix(r.Prefix, "/") {
			c.addf("%s.prefix: %q must start with '/'", f, r.Prefix)
		}
		if r.MethodExports && r.MethodSuffix {
			c.addf("%s: methodExports and methodSuffix exclude each other", f)
		}
		if !r.MethodExports && !httpMethods[r.Method] {
			c.addf("%s.method: %q is not an HTTP method (%s)", f, r.Method, keys(httpMethods))
		}
	}
	if e := p.Entities; e != nil {
		c.nonEmpty("entities.classDecorators", len(e.ClassDecorators))
		c.nonEmpty("entities.columns", len(e.Columns))
		if !namings[e.TableNaming] {
			c.addf("entities.tableNaming: %q is not a naming (%s)", e.TableNaming, keys(namings))
		}
		for k, v := range e.Columns {
			if !colFlags[v] {
				c.addf("entities.columns[%q]: %q is not a column flag (\"\", pk, nullable)", k, v)
			}
		}
		for k, v := range e.Relations {
			if !relKinds[v] {
				c.addf("entities.relations[%q]: %q is not a relation kind (%s)", k, v, keys(relKinds))
			}
			if v == "join-column" && e.JoinColumn == "" {
				c.addf("entities.joinColumn: required by relations[%q]", k)
			}
		}
	}
	if r := p.Repositories; r != nil {
		c.ops("repositories.ops", r.Ops)
	}
	if m := p.ModelClients; m != nil {
		c.nonEmpty("modelClients.receivers", len(m.Receivers))
		c.ops("modelClients.ops", m.Ops)
	}
	if st := p.SchemaTables; st != nil && !schemaForms[st.Format] {
		c.addf("schemaTables.format: %q is not a schema format (%s)", st.Format, keys(schemaForms))
	}
	codeRules := p.ServerRoutes != nil || p.DecoratorRoutes != nil || p.ClientRoutes != nil || p.HTTPClients != nil || p.TestClients != nil ||
		p.Tables != nil || p.TableStrings != nil || p.TableRefs != nil || p.RelationalQuery != nil || len(p.FileRoutes) > 0 ||
		p.Entities != nil || p.Repositories != nil || p.ModelClients != nil
	switch {
	case p.Language == "javascript" && p.SchemaTables != nil:
		c.addf("schemaTables: belongs to a schema language pack (prisma), not javascript")
	case p.Language != "javascript" && p.Language != "" && codeRules:
		c.addf("language %q: only schemaTables (code rules need javascript)", p.Language)
	}
	if ts := p.TableStrings; ts != nil {
		c.ops("tableStrings.ops", ts.Ops)
		c.argPos("tableStrings.tableArg", ts.TableArg, false)
	}
	if tr := p.TableRefs; tr != nil {
		c.ops("tableRefs.ops", tr.Ops)
		c.argPos("tableRefs.tableArg", tr.TableArg, false)
	}
	if rq := p.RelationalQuery; rq != nil {
		c.nonEmpty("relationalQueries.properties", len(rq.Properties))
		c.ops("relationalQueries.ops", rq.Ops)
	}
	return c.probs
}
