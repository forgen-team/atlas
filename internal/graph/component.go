package graph

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
)

// List caps of a component's detail.
const (
	MaxRoutes      = 200 // routes listed (RouteCount has them all)
	MaxTables      = 100
	MaxEntrypoints = 10 // exported symbols used from other components
	MaxDeps        = 50
	MaxHTTPCalls   = 100
)

// Component is one components row with its stored detail.
type Component struct {
	ID       string   `json:"id"`
	SourceID string   `json:"sourceId"`
	Source   string   `json:"source"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Rule     string   `json:"rule"`
	Paths    []string `json:"paths"`
	Files    int      `json:"files"`
	Lines    int      `json:"lines"`
	Cohesion *float64 `json:"cohesion,omitempty"`
	AreaID   string   `json:"areaId,omitempty"`
	// AreaBasis is why it is in its area (Basis*).
	AreaBasis string `json:"areaBasis,omitempty"`
	// Role is fe | be | lib | other: its repository's, except in a full-stack
	// repository (server routes and screens or outgoing calls, as a Next.js
	// app) where each component has its own (componentRole).
	Role string `json:"role"`
	// Noise says why the component is left out of the map by default
	// (filerole reasons: test, generated, excluded, doc_repo, config_repo).
	Noise  string `json:"noise,omitempty"`
	Detail Detail `json:"-"`

	snapshotID  string
	routePrefix string
	routeFiles  int // files registering server routes
	fileIDs     []int64
}

// Detail is what components.detail_json holds (design §3 S3 node detail, §4.3 system).
type Detail struct {
	Role        string         `json:"role"`
	SnapshotID  string         `json:"snapshotId"`
	Commit      string         `json:"commit"`
	Entrypoints []Entrypoint   `json:"entrypoints"`
	Routes      []Route        `json:"routes"`
	RouteCount  int            `json:"routeCount"`
	Tables      []Table        `json:"tables"`
	TableCount  int            `json:"tableCount"`
	HTTPCalls   []HTTPCall     `json:"httpCalls"`
	HTTPCount   int            `json:"httpCallCount"`
	DependsOn   []Dep          `json:"dependsOn"`
	DependedBy  []Dep          `json:"dependedBy"`
	People      []Person       `json:"people"`
	Risk        Risk           `json:"risk"`
	Unseen      map[string]int `json:"unseen"`
	// Roles counts its files by filerole role; Noise is set when most of
	// them are test or generated files (or excluded paths) — repository
	// roles are applied when the map is read.
	Roles map[string]int `json:"roles,omitempty"`
	Noise string         `json:"noise,omitempty"`
}

// Entrypoint is a route or an exported symbol other components use.
type Entrypoint struct {
	Kind    string `json:"kind"` // route | export
	Name    string `json:"name"`
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Callers int    `json:"callers,omitempty"` // edges from other components
}

// Route is a route registered in the component.
type Route struct {
	Method    string `json:"method,omitempty"`
	Path      string `json:"path"`
	Framework string `json:"framework"`
	File      string `json:"file"`
	Handler   string `json:"handler,omitempty"`
}

// Table is a DB table defined in the component.
type Table struct {
	Name string `json:"name"`
	File string `json:"file"`
	Line int    `json:"line"`
}

// HTTPCall is an HTTP request the component's code sends.
type HTTPCall struct {
	Method string `json:"method,omitempty"`
	URL    string `json:"url"`
	File   string `json:"file"`
	Line   int    `json:"line"`
}

// Dep is a neighbour component with the file edges between them.
type Dep struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Source    string         `json:"source"`
	Weights   map[string]int `json:"weights"`   // edge kind → count
	Certainty map[string]int `json:"certainty"` // certainty → count
}

// edgeKey is one component edge row.
type edgeKey struct{ from, to, kind, certainty string }

// stableID is a deterministic id ("cmp_…", "area_…") so reruns keep ids.
func stableID(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + "_" + hex.EncodeToString(sum[:10])
}

// buildComponents groups every source and maps each code file to its component.
func buildComponents(in *inputs, nf *filerole.Filter) ([]*Component, map[int64]*Component) {
	roles := sourceRoles(in)
	mixed := fullStackSources(in, roles)
	fileComp := map[int64]*Component{}
	var out []*Component
	for i, si := range in.sourceInputs() {
		s := in.snaps[i]
		si.library = roles[si.id] == "lib"
		for _, g := range groupSource(si) {
			c := &Component{ID: stableID("cmp", si.id, g.key), SourceID: si.id, Source: si.name, Name: g.name, Kind: g.kind,
				Rule: g.rule, Paths: g.prefixes, Role: roles[si.id], snapshotID: s.id}
			if g.kind == KindRoute {
				c.routePrefix = strings.SplitN(strings.TrimPrefix(g.key, "route:"), "@", 2)[0]
			}
			c.Detail = Detail{Role: c.Role, SnapshotID: s.id, Commit: s.commit, Unseen: map[string]int{}, Roles: map[string]int{}}
			noise := map[string]int{}
			serves := false // a code file of it declares a server route
			for _, fi := range g.files {
				f := si.files[fi]
				c.Files, c.Lines = c.Files+1, c.Lines+f.lines
				c.fileIDs = append(c.fileIDs, f.id)
				fileComp[f.id] = c
				c.Detail.Roles[filerole.Of(f.path)]++
				if r := nf.File(f.path); r != "" {
					noise[r]++
				} else if slices.ContainsFunc(in.routes[f.id], func(r routeRow) bool { return serverFrameworks(r.framework) }) {
					serves = true
				}
			}
			if mixed[si.id] {
				c.Role = componentRole(in, c.fileIDs, c.Role)
				c.Detail.Role = c.Role
			}
			// an API folder is code even when generated contracts and tests
			// beside each route file outnumber it (umami: route.ts ·
			// contract.generated.ts · route.test.ts)
			if !serves {
				c.Detail.Noise = majorityNoise(noise, c.Files)
			}
			c.Noise = c.Detail.Noise
			out = append(out, c)
		}
	}
	return out, fileComp
}

// majorityNoise is the most common noise reason when noise files are more
// than half of a component's files ("" otherwise).
func majorityNoise(noise map[string]int, files int) string {
	best, total := "", 0
	for _, r := range []string{filerole.ReasonTest, filerole.ReasonGenerated, filerole.ReasonExcluded} {
		total += noise[r]
		if best == "" || noise[r] > noise[best] {
			best = r
		}
	}
	if 2*total <= files {
		return ""
	}
	return best
}

// sourceRoles: be (server routes) > fe (client routes or http calls out) >
// lib (another repository uses it as a submodule) > other. Code roles win
// over lib because a spec repository may hold every service as a submodule.
func sourceRoles(in *inputs) map[string]string {
	be, fe, lib := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for fid, rs := range in.routes {
		for _, r := range rs {
			if serverFrameworks(r.framework) {
				be[in.byID[fid].sourceID] = true
			} else {
				fe[in.byID[fid].sourceID] = true
			}
		}
	}
	for _, e := range in.edges {
		if e.kind == "http" {
			fe[in.byID[e.from].sourceID] = true
		}
	}
	for _, s := range in.snaps {
		for _, id := range s.linked {
			lib[id] = true
		}
	}
	out := map[string]string{}
	for _, s := range in.snaps {
		switch id := s.sourceID; {
		case be[id]:
			out[id] = "be"
		case fe[id]:
			out[id] = "fe"
		case lib[id]:
			out[id] = "lib"
		default:
			out[id] = "other"
		}
	}
	return out
}

// fullStackSources are the back-end repositories that also hold a front end:
// screen routes or outgoing http calls (a Next.js / Nuxt app with its API).
func fullStackSources(in *inputs, roles map[string]string) map[string]bool {
	out := map[string]bool{}
	for fid, rs := range in.routes {
		for _, r := range rs {
			if src := in.byID[fid].sourceID; !serverFrameworks(r.framework) && roles[src] == "be" {
				out[src] = true
			}
		}
	}
	for _, e := range in.edges {
		if src := in.byID[e.from].sourceID; e.kind == "http" && roles[src] == "be" {
			out[src] = true
		}
	}
	return out
}

// componentRole is a component's role in a full-stack repository: be when a
// file of it declares a server route, fe when one declares a screen route,
// sends an http call or is a UI file (.tsx, .jsx, .vue, .svelte), else the
// repository's role.
func componentRole(in *inputs, files []int64, repoRole string) string {
	fe := false
	for _, fid := range files {
		for _, r := range in.routes[fid] {
			if serverFrameworks(r.framework) {
				return "be"
			}
			fe = true
		}
		switch strings.ToLower(path.Ext(in.byID[fid].path)) {
		case ".tsx", ".jsx", ".vue", ".svelte":
			fe = true
		}
	}
	if !fe {
		froms := map[int64]bool{}
		for _, fid := range files {
			froms[fid] = true
		}
		for _, e := range in.edges {
			if e.kind == "http" && froms[e.from] {
				fe = true
				break
			}
		}
	}
	if fe {
		return "fe"
	}
	return repoRole
}

// liftEdges turns file edges into component edges and sets each
// component's cohesion (import edges inside it / its import edges into the
// same repository).
func liftEdges(in *inputs, fileComp map[int64]*Component) map[edgeKey]int {
	out := map[edgeKey]int{}
	inside, sameRepo := map[*Component]int{}, map[*Component]int{}
	for _, e := range in.edges {
		a, b := fileComp[e.from], fileComp[e.to]
		if a == nil || b == nil {
			continue
		}
		if e.kind == "import" && a.SourceID == b.SourceID {
			sameRepo[a] += e.count
			if a == b {
				inside[a] += e.count
			}
		}
		if a != b {
			out[edgeKey{a.ID, b.ID, e.kind, e.certainty}] += e.count
		}
	}
	for c, n := range sameRepo {
		v := float64(inside[c]) / float64(n)
		c.Cohesion = &v
	}
	return out
}

// viaCalls counts, per (component, called component), the files of the
// component that import a file of another component of the same
// repository (an API module) which sends http calls to it: a screen calls
// the API through the module.
func viaCalls(in *inputs, fileComp map[int64]*Component) map[[2]string]int {
	calls := map[int64]map[string]bool{} // file → components it sends http calls to
	for _, e := range in.edges {
		if to := fileComp[e.to]; e.kind == "http" && to != nil {
			if calls[e.from] == nil {
				calls[e.from] = map[string]bool{}
			}
			calls[e.from][to.ID] = true
		}
	}
	seen := map[[3]string]bool{} // (importing file, component, called component)
	out := map[[2]string]int{}
	for _, e := range in.edges {
		a, b := fileComp[e.from], fileComp[e.to]
		if e.kind != "import" || a == nil || b == nil || a == b || a.SourceID != b.SourceID {
			continue
		}
		for to := range calls[e.to] {
			k := [3]string{fmt.Sprint(e.from), a.ID, to}
			if !seen[k] {
				seen[k] = true
				out[[2]string{a.ID, to}]++
			}
		}
	}
	return out
}

// setDeps fills dependsOn / dependedBy, heaviest first.
func setDeps(comps []*Component, cedges map[edgeKey]int) {
	byID := map[string]*Component{}
	for _, c := range comps {
		byID[c.ID] = c
	}
	out, in := map[string]map[string]*Dep{}, map[string]map[string]*Dep{}
	for k, n := range cedges {
		addDep(out, k.from, byID[k.to], k, n)
		addDep(in, k.to, byID[k.from], k, n)
	}
	for _, c := range comps {
		c.Detail.DependsOn = sortDeps(out[c.ID])
		c.Detail.DependedBy = sortDeps(in[c.ID])
	}
}

func addDep(m map[string]map[string]*Dep, at string, other *Component, k edgeKey, n int) {
	if m[at] == nil {
		m[at] = map[string]*Dep{}
	}
	d := m[at][other.ID]
	if d == nil {
		d = &Dep{ID: other.ID, Name: other.Name, Source: other.Source, Weights: map[string]int{}, Certainty: map[string]int{}}
		m[at][other.ID] = d
	}
	d.Weights[k.kind] += n
	d.Certainty[k.certainty] += n
}

func depTotal(d Dep) int {
	n := 0
	for _, v := range d.Weights {
		n += v
	}
	return n
}

func sortDeps(m map[string]*Dep) []Dep {
	out := make([]Dep, 0, len(m))
	for _, d := range m {
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Dep) int { return cmp.Or(cmp.Compare(depTotal(b), depTotal(a)), cmp.Compare(a.ID, b.ID)) })
	return out[:min(MaxDeps, len(out))]
}

// setRoutes lists each component's routes; server routes are its entrypoints.
func setRoutes(in *inputs, fileComp map[int64]*Component) {
	for _, fid := range sortedIDs(in.routes) {
		c := fileComp[fid]
		if c == nil {
			continue
		}
		if slices.ContainsFunc(in.routes[fid], func(r routeRow) bool { return serverFrameworks(r.framework) }) {
			c.routeFiles++
		}
		for _, r := range in.routes[fid] {
			c.Detail.RouteCount++
			if len(c.Detail.Routes) < MaxRoutes {
				c.Detail.Routes = append(c.Detail.Routes, Route{Method: r.method, Path: r.path, Framework: r.framework,
					File: in.byID[fid].path, Handler: r.handler})
			}
		}
	}
}

func sortedIDs[V any](m map[int64]V) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// setHTTPCalls lists the HTTP requests sent from each component.
func setHTTPCalls(ctx context.Context, db *sql.DB, in *inputs, fileComp map[int64]*Component) error {
	rows, err := db.QueryContext(ctx, `SELECT h.file_id, COALESCE(h.method, ''), h.url_pattern, COALESCE(h.line, 0) FROM http_calls h
		JOIN files f ON f.id = h.file_id WHERE f.snapshot_id IN (`+latestExtracted+`) AND h.test = 0 ORDER BY h.file_id, h.line, h.id`)
	if err != nil {
		return fmt.Errorf("list http calls: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var h HTTPCall
		if err := rows.Scan(&fid, &h.Method, &h.URL, &h.Line); err != nil {
			return err
		}
		c := fileComp[fid]
		if c == nil {
			continue
		}
		h.File = in.byID[fid].path
		c.Detail.HTTPCount++
		if len(c.Detail.HTTPCalls) < MaxHTTPCalls {
			c.Detail.HTTPCalls = append(c.Detail.HTTPCalls, h)
		}
	}
	return rows.Err()
}

// setTables lists the DB tables defined in each component.
func setTables(ctx context.Context, db *sql.DB, in *inputs, fileComp map[int64]*Component) error {
	rows, err := db.QueryContext(ctx, `SELECT t.file_id, t.name, COALESCE(t.line, 0) FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY t.file_id, t.line, t.name`)
	if err != nil {
		return fmt.Errorf("list tables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var t Table
		if err := rows.Scan(&fid, &t.Name, &t.Line); err != nil {
			return err
		}
		c := fileComp[fid]
		if c == nil {
			continue
		}
		t.File = in.byID[fid].path
		c.Detail.TableCount++
		if len(c.Detail.Tables) < MaxTables {
			c.Detail.Tables = append(c.Detail.Tables, t)
		}
	}
	return rows.Err()
}
