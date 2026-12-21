package rulepack

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// languages are the pack languages with a grammar in internal/parse, by the
// file extensions the extractor reads for them. To open a new language: add
// its grammar to internal/parse (parse.LangForPath), an analyzer to
// internal/extract, and an entry here.
var languages = map[string][]string{
	"javascript": {".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".vue"},
	"prisma":     {".prisma"}, // read by a small schema reader, not a tree-sitter grammar
}

func knownLanguages() map[string]bool {
	m := map[string]bool{}
	for k := range languages {
		m[k] = true
	}
	return m
}

// Extensions returns the file extensions of a pack language.
func Extensions(language string) []string { return slices.Clone(languages[language]) }

func keys(m map[string]bool) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// Set is the merged rules of a list of packs, ready for lookups. Maps merge
// (a later pack's entry wins), lists append without duplicates, frameworks
// keep pack order.
type Set struct {
	Packs []*Pack

	ServerFrameworks []Framework
	ServerExtraDeps  []string
	MethodCalls      map[string]MethodCall // by router property
	Receivers        map[string]bool
	Mounts           map[string]Mount // by property
	GlobalPrefix     map[string]bool

	Decorators []DecoratorRoutes

	ClientFrameworks []ClientFramework
	ClientPathKey    string
	ChildrenKey      string
	RouteKeys        []string
	ComponentKeys    []string

	ClientModules     []ClientModule
	ClientGlobals     map[string]string
	ClientFunctions   map[string]bool
	Verbs             map[string]string
	RequestProperty   string
	MethodKey, URLKey string
	InstanceFactories map[string]string
	HeuristicReceiver *regexp.Regexp
	ClientHooks       *regexp.Regexp // functions that return a client (useApi)
	HTTPWrappers      []HTTPWrapper
	TestClientMethods map[string]bool // testClients.methods (app.inject)
	TestClientModules []TestClientModule

	// EventMethodKeys / EventPathKeys: httpClients.requestEvent
	EventMethodKeys, EventPathKeys []string

	TableModulePrefixes []string
	TableFunctions      map[string]TableArgs // by function
	SchemaFunctions     map[string]bool
	SchemaMethods       map[string]TableArgs // by method of a schema object

	TableStringOps map[string]TableStringOp // by query builder property
	TableRefOps    map[string]TableStringOp // by query builder property: a table binding as the argument
	RelationalProp map[string]bool          // relationalQueries properties (db.query)
	RelationalOps  Ops                      // relationalQueries methods

	FileRoutes []FileRoute

	Entities      *Entities // merged: maps and lists of every entities section
	Repositories  *Repositories
	ModelClients  *ModelClients
	SchemaFormats map[string]bool // schemaTables formats
}

// MethodCall is one router method: its HTTP method and argument positions.
type MethodCall struct {
	Method              string
	PathArg, HandlerArg int
}

// TableArgs are the argument positions of a table definition call.
type TableArgs struct {
	NameArg, ColumnsArg int
	Columns             string
}

// TableStringOp is the op of a table reference (a string or a table
// binding) and the argument that holds it.
type TableStringOp struct {
	Op       string
	TableArg int
}

func appendNew(dst []string, xs ...string) []string {
	for _, x := range xs {
		if !slices.Contains(dst, x) {
			dst = append(dst, x)
		}
	}
	return dst
}

func putAll[V any](dst map[string]V, src map[string]V) {
	for k, v := range src {
		dst[k] = v
	}
}

func flags(dst map[string]bool, xs []string) {
	for _, x := range xs {
		dst[x] = true
	}
}

// Merge builds the Set of packs (in order).
func Merge(packs []*Pack) *Set {
	s := &Set{Packs: packs, MethodCalls: map[string]MethodCall{}, Receivers: map[string]bool{}, Mounts: map[string]Mount{},
		GlobalPrefix: map[string]bool{}, ClientGlobals: map[string]string{}, ClientFunctions: map[string]bool{},
		Verbs: map[string]string{}, InstanceFactories: map[string]string{}, TestClientMethods: map[string]bool{},
		TableFunctions:  map[string]TableArgs{},
		SchemaFunctions: map[string]bool{}, SchemaMethods: map[string]TableArgs{}, TableStringOps: map[string]TableStringOp{},
		TableRefOps: map[string]TableStringOp{}, RelationalProp: map[string]bool{}, RelationalOps: Ops{},
		SchemaFormats: map[string]bool{}}
	var heuristics, hooks []string
	for _, p := range packs {
		s.HTTPWrappers = append(s.HTTPWrappers, p.HTTPWrappers...)
		if t := p.TestClients; t != nil {
			flags(s.TestClientMethods, t.Methods)
			s.TestClientModules = append(s.TestClientModules, t.Modules...)
		}
		if r := p.ServerRoutes; r != nil {
			s.ServerFrameworks = append(s.ServerFrameworks, r.Frameworks...)
			s.ServerExtraDeps = appendNew(s.ServerExtraDeps, r.ExtraDeps...)
			for prop, m := range r.MethodCalls {
				s.MethodCalls[prop] = MethodCall{Method: m, PathArg: r.PathArg, HandlerArg: r.HandlerArg}
			}
			flags(s.Receivers, r.Receivers)
			for _, m := range r.Mounts {
				s.Mounts[m.Property] = m
			}
			flags(s.GlobalPrefix, r.GlobalPrefix)
		}
		if d := p.DecoratorRoutes; d != nil {
			s.Decorators = append(s.Decorators, *d)
		}
		if c := p.ClientRoutes; c != nil {
			s.ClientFrameworks = append(s.ClientFrameworks, c.Frameworks...)
			s.ClientPathKey, s.ChildrenKey = c.PathKey, c.ChildrenKey
			s.RouteKeys = appendNew(s.RouteKeys, c.RouteKeys...)
			s.ComponentKeys = appendNew(s.ComponentKeys, c.ComponentKeys...)
		}
		if h := p.HTTPClients; h != nil {
			s.ClientModules = append(s.ClientModules, h.Modules...)
			putAll(s.ClientGlobals, h.Globals)
			flags(s.ClientFunctions, h.Functions)
			putAll(s.Verbs, h.Verbs)
			putAll(s.InstanceFactories, h.InstanceFactories)
			if h.RequestProperty != "" {
				s.RequestProperty = h.RequestProperty
			}
			if h.MethodKey != "" {
				s.MethodKey = h.MethodKey
			}
			if h.URLKey != "" {
				s.URLKey = h.URLKey
			}
			if e := h.RequestEvent; e != nil {
				s.EventMethodKeys = appendNew(s.EventMethodKeys, e.MethodKeys...)
				s.EventPathKeys = appendNew(s.EventPathKeys, e.PathKeys...)
			}
			if h.HeuristicReceiver != "" {
				heuristics = append(heuristics, "(?:"+h.HeuristicReceiver+")")
			}
			if h.ClientHooks != "" {
				hooks = append(hooks, "(?:"+h.ClientHooks+")")
			}
		}
		if t := p.Tables; t != nil {
			if t.ModulePrefix != "" {
				s.TableModulePrefixes = appendNew(s.TableModulePrefixes, t.ModulePrefix)
			}
			args := TableArgs{NameArg: t.NameArg, ColumnsArg: t.ColumnsArg, Columns: t.Columns}
			for _, f := range t.Functions {
				s.TableFunctions[f] = args
			}
			flags(s.SchemaFunctions, t.SchemaFunctions)
			if t.SchemaMethod != "" {
				s.SchemaMethods[t.SchemaMethod] = args
			}
		}
		s.FileRoutes = append(s.FileRoutes, p.FileRoutes...)
		s.mergeORM(p)
		if t := p.TableStrings; t != nil {
			for prop, op := range t.Ops {
				s.TableStringOps[prop] = TableStringOp{Op: op, TableArg: t.TableArg}
			}
		}
		if t := p.TableRefs; t != nil {
			for prop, op := range t.Ops {
				s.TableRefOps[prop] = TableStringOp{Op: op, TableArg: t.TableArg}
			}
		}
		if q := p.RelationalQuery; q != nil {
			flags(s.RelationalProp, q.Properties)
			putAll(s.RelationalOps, q.Ops)
		}
	}
	if len(heuristics) > 0 {
		s.HeuristicReceiver = regexp.MustCompile(strings.Join(heuristics, "|"))
	}
	if len(hooks) > 0 {
		s.ClientHooks = regexp.MustCompile(strings.Join(hooks, "|"))
	}
	return s
}

// Server reports whether the server route rules apply to a package with deps.
func (s *Set) Server(deps map[string]bool) bool {
	for _, d := range s.ServerExtraDeps {
		if deps[d] {
			return true
		}
	}
	for _, f := range s.ServerFrameworks {
		for _, d := range f.Deps {
			if deps[d] {
				return true
			}
		}
	}
	return false
}

// ServerFramework names the server framework of a package with deps ("unknown" if none).
func (s *Set) ServerFramework(deps map[string]bool) string {
	for _, f := range s.ServerFrameworks {
		for _, d := range f.Deps {
			if deps[d] {
				return f.Name
			}
		}
	}
	return "unknown"
}

// Client reports whether the client route rules apply to a package with deps.
func (s *Set) Client(deps map[string]bool) bool {
	for _, f := range s.ClientFrameworks {
		for _, d := range f.Deps {
			if deps[d] {
				return true
			}
		}
	}
	return false
}

// ClientFramework names the client router of a route record with keys in a package with deps.
func (s *Set) ClientFramework(deps map[string]bool, has func(key string) bool) string {
	for _, f := range s.ClientFrameworks {
		for _, k := range f.MarkerKeys {
			if has(k) {
				return f.Name
			}
		}
	}
	for _, f := range s.ClientFrameworks {
		for _, d := range f.Deps {
			if deps[d] {
				return f.Name
			}
		}
	}
	return ""
}

// IsDecoratorFramework reports whether name is the framework of a decorator rule.
func (s *Set) IsDecoratorFramework(name string) bool {
	return name != "" && slices.ContainsFunc(s.Decorators, func(d DecoratorRoutes) bool { return d.Framework == name })
}

// IsClientFramework reports whether name is a client router of this set.
func (s *Set) IsClientFramework(name string) bool {
	return slices.ContainsFunc(s.ClientFrameworks, func(f ClientFramework) bool { return f.Name == name })
}

// MountProperty reports whether prop mounts a child (or registers a route object).
func (s *Set) MountProperty(prop string) bool {
	_, ok := s.Mounts[prop]
	return ok
}

// DecoratorMethod finds the HTTP method of a method decorator among the
// decorator rules whose class decorator is cls.
func (s *Set) DecoratorMethod(cls, name string) (framework, method string, ok bool) {
	for _, d := range s.Decorators {
		if !slices.Contains(d.ClassDecorators, cls) {
			continue
		}
		if m, found := d.Methods[name]; found {
			return d.Framework, m, true
		}
	}
	return "", "", false
}

// VerbDecorator finds the HTTP method of a method decorator of any decorator
// rule (a controller read by its shape, under a class decorator of another name).
func (s *Set) VerbDecorator(name string) (framework, method string, ok bool) {
	for _, d := range s.Decorators {
		if m, found := d.Methods[name]; found {
			return d.Framework, m, true
		}
	}
	return "", "", false
}

// ClassDecorator reports whether name is a route class decorator for a package with deps.
func (s *Set) ClassDecorator(name string, deps map[string]bool) bool {
	for _, d := range s.Decorators {
		if !slices.Contains(d.ClassDecorators, name) {
			continue
		}
		if len(d.Deps) == 0 || slices.ContainsFunc(d.Deps, func(x string) bool { return deps[x] }) {
			return true
		}
	}
	return false
}

// Names lists "name@version" of the packs, in order.
func (s *Set) Names() []string {
	out := make([]string, 0, len(s.Packs))
	for _, p := range s.Packs {
		out = append(out, p.Name+"@"+p.Version)
	}
	return out
}

func (s *Set) mergeORM(p *Pack) {
	if e := p.Entities; e != nil {
		if s.Entities == nil {
			s.Entities = &Entities{Columns: map[string]string{}, Relations: map[string]string{}}
		}
		m := s.Entities
		m.ClassDecorators = appendNew(m.ClassDecorators, e.ClassDecorators...)
		putAll(m.Columns, e.Columns)
		putAll(m.Relations, e.Relations)
		for _, kv := range [][2]*string{{&m.TableNaming, &e.TableNaming}, {&m.JoinColumn, &e.JoinColumn}, {&m.NameKey, &e.NameKey},
			{&m.TypeKey, &e.TypeKey}, {&m.NullableKey, &e.NullableKey}, {&m.PrimaryKey, &e.PrimaryKey}, {&m.ReferencedColumn, &e.ReferencedColumn}} {
			if *kv[1] != "" {
				*kv[0] = *kv[1]
			}
		}
	}
	if r := p.Repositories; r != nil {
		if s.Repositories == nil {
			s.Repositories = &Repositories{Ops: Ops{}}
		}
		m := s.Repositories
		putAll(m.Ops, r.Ops)
		m.Factories = appendNew(m.Factories, r.Factories...)
		m.Types = appendNew(m.Types, r.Types...)
		m.InjectDecorators = appendNew(m.InjectDecorators, r.InjectDecorators...)
		m.Managers = appendNew(m.Managers, r.Managers...)
		m.ActiveRecord = m.ActiveRecord || r.ActiveRecord
	}
	if c := p.ModelClients; c != nil {
		if s.ModelClients == nil {
			s.ModelClients = &ModelClients{Ops: Ops{}}
		}
		s.ModelClients.Receivers = appendNew(s.ModelClients.Receivers, c.Receivers...)
		putAll(s.ModelClients.Ops, c.Ops)
	}
	if st := p.SchemaTables; st != nil {
		s.SchemaFormats[st.Format] = true
	}
}
