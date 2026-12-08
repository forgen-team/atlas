package flow

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"
)

// 이걸 바꾸면 영향: 라우트 하나가 실제로 거치는 함수(흐름도와 같은
// 범위)에서 모은 표·칸 읽기·쓰기, 이 API 를 부르는 화면, 같은 데이터를 쓰는
// 다른 기능. 라우터 함수 전체에서 모으면 다른 API 의 표·규칙이 섞인다.

// FeatureImpact is what a change to the feature reaches.
type FeatureImpact struct {
	Data    []DataUse      `json:"data"`    // what the feature reads and writes, written first
	Screens []ImpactScreen `json:"screens"` // screens that call its APIs
	// Direct: features that write data it uses, or read data it writes.
	Direct []ImpactLink `json:"direct"`
	// Readers: features that only read the same tables (folded on the page).
	Readers []ImpactLink `json:"readers"`
}

// DataUse is one table the feature uses. Reads/Writes name business columns;
// ReadAll/WriteAll: it could not tell which (the whole row, set(variable)).
type DataUse struct {
	Table    string   `json:"table"`
	Source   string   `json:"source"`
	Read     bool     `json:"read"`
	Write    bool     `json:"write"`
	Reads    []string `json:"reads"`
	Writes   []string `json:"writes"`
	ReadAll  bool     `json:"readAll,omitempty"`
	WriteAll bool     `json:"writeAll,omitempty"`
}

// ImpactScreen is a screen calling one of the feature's APIs.
// Name is the business name (the screen's own or the narration's); empty
// when there is none — then the file stands in, small. Code is the function
// name for the unfolded path.
type ImpactScreen struct {
	Name string `json:"name"`
	File string `json:"file"`
	Code string `json:"code"`
	API  string `json:"api"`
}

// ImpactLink is another feature on the same data, with the path it takes:
// its screen → its API → table.columns.
type ImpactLink struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Op      string   `json:"op"` // write | read: what the other feature does on it
	Table   string   `json:"table"`
	Columns []string `json:"columns"` // the shared columns; empty = the table
	Screen  string   `json:"screen,omitempty"`
	API     string   `json:"api"`
}

// FeatureCheck is a rule card on the functions the feature's APIs run.
type FeatureCheck struct {
	Card  string       `json:"card"`
	Where []CheckPlace `json:"where"` // the functions holding it, nearest first
}

// CheckPlace is a function that checks a rule: the business name of the
// screen whose API runs it (empty when none is named), its file and the
// function name (shown only unfolded).
type CheckPlace struct {
	Name string `json:"name"`
	File string `json:"file"`
	Code string `json:"code"`
}

const (
	impactRoutes  = 12 // APIs of another feature looked at
	impactDirect  = 12
	impactReaders = 40
	impactScreens = 12
)

// usage is one feature's use of its tables, route by route.
type usage struct {
	tables map[string]*colUse // table key → use
	names  map[string]string  // table key → table name
	srcs   map[string]string  // table key → source name
	order  []string           // table keys, first seen first
	byRt   map[string]map[string]bool
	syms   []int64          // the functions its APIs run, nearest first
	symRt  map[int64]string // function → the first route (key) that runs it
}

// routeSyms are the functions a route runs: the calls on its own lines (or
// the whole handler), then what they call within featureTableHops, in the
// same repository.
func (ix *index) routeSyms(ctx context.Context, db *sql.DB, r *route) ([]int64, error) {
	return ix.routeSymsHops(ctx, db, r, featureTableHops)
}

// routeSymsHops is routeSyms within hops calls.
func (ix *index) routeSymsHops(ctx context.Context, db *sql.DB, r *route, hops int) ([]int64, error) {
	calls, whole, err := ix.routeCalls(ctx, db, r)
	if err != nil {
		return nil, err
	}
	var frontier []int64
	if whole && r.handler != 0 {
		frontier = []int64{r.handler}
	} else {
		for _, c := range calls {
			frontier = append(frontier, c.sym)
		}
	}
	seen := map[int64]bool{}
	var out []int64
	for _, s := range frontier {
		if ix.symbols[s] != nil && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	frontier = slices.Clone(out)
	src := ix.files[r.fileID].sourceID
	for hop := 0; hop < hops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, to := range ix.calls[s] {
				if sy := ix.symbols[to]; sy != nil && !seen[to] && ix.files[sy.fileID].sourceID == src {
					seen[to] = true
					next = append(next, to)
				}
			}
		}
		out = append(out, next...)
		frontier = next
	}
	return out, nil
}

// usageOf reads the table and column use of routes (route keys).
func (ix *index) usageOf(b *bodies, routes []*route) (*usage, error) {
	u := &usage{tables: map[string]*colUse{}, names: map[string]string{}, srcs: map[string]string{}, byRt: map[string]map[string]bool{}, symRt: map[int64]string{}}
	seenSym := map[int64]bool{}
	for _, r := range routes {
		syms, err := ix.routeSyms(b.ctx, b.db, r)
		if err != nil {
			return nil, err
		}
		rk := ix.routeKey(r)
		for _, s := range syms {
			if !seenSym[s] {
				seenSym[s] = true
				u.syms = append(u.syms, s)
				u.symRt[s] = rk
			}
			var body string
			for _, d := range ix.dbBySym[s] {
				tf := ix.files[d.tableFile]
				if tf == nil {
					continue
				}
				k := tableKey(tf.sourceID, d.table)
				if body == "" {
					if body, err = b.of(s); err != nil {
						return nil, err
					}
				}
				one := queryColumns(body, d.table, d.op, ix.tableDefs[k].columns)
				if d.op == "" { // identifier use: the op is not known
					one = colUse{read: true, readAll: true}
				}
				if u.tables[k] == nil {
					u.tables[k] = &colUse{}
					u.names[k], u.srcs[k] = d.table, ix.sourceName(tf.sourceID)
					u.order = append(u.order, k)
				}
				u.tables[k].merge(one)
				if u.byRt[k] == nil {
					u.byRt[k] = map[string]bool{}
				}
				u.byRt[k][rk] = true
			}
		}
	}
	return u, nil
}

// featureRoutes are the server routes of a feature (by key), the main API first.
func (ix *index) featureRoutes(f Feature, byKey map[string]*route, limit int) []*route {
	var out []*route
	if r := byKey[f.Main]; r != nil {
		out = append(out, r)
	}
	for _, fr := range f.Routes {
		if limit > 0 && len(out) >= limit {
			break
		}
		if r := byKey[fr.Key]; r != nil && fr.Key != f.Main {
			out = append(out, r)
		}
	}
	return out
}

func (ix *index) routesByKey() map[string]*route {
	out := map[string]*route{}
	for _, id := range sortedIDs(ix.routes) {
		if r := ix.routes[id]; r.server && ix.files[r.fileID] != nil {
			if k := ix.routeKey(r); out[k] == nil {
				out[k] = r
			}
		}
	}
	return out
}

var impactCache = struct {
	sync.Mutex
	key string
	by  map[string]featureExtra
}{by: map[string]featureExtra{}}

type featureExtra struct {
	impact FeatureImpact
	checks []FeatureCheck
}

// featureImpact is the impact and rule checks of list[at] (cached per index).
func featureImpact(ctx context.Context, db *sql.DB, list []Feature, at int) (FeatureImpact, []FeatureCheck, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return FeatureImpact{}, nil, err
	}
	me := list[at]
	impactCache.Lock()
	defer impactCache.Unlock()
	if impactCache.key != ix.key {
		impactCache.key, impactCache.by = ix.key, map[string]featureExtra{}
	}
	if x, ok := impactCache.by[me.ID]; ok {
		return x.impact, x.checks, nil
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return FeatureImpact{}, nil, err
	}
	b := ix.bodies(ctx, db)
	byKey := ix.routesByKey()
	mine, err := ix.usageOf(b, ix.featureRoutes(me, byKey, 0))
	if err != nil {
		return FeatureImpact{}, nil, err
	}
	out := FeatureImpact{Data: dataOf(mine), Screens: screensOf(me), Direct: []ImpactLink{}, Readers: []ImpactLink{}}
	// 이름이 같은 기능(모델이 같은 이름을 준 두 묶음)은 한 번만 — 바로 영향인 쪽을 남긴다
	byName := map[string]int{}
	var links []ImpactLink
	var directs []bool
	for j, o := range list {
		if j == at || o.Name == me.Name || !sharesTable(o, mine) {
			continue
		}
		theirs, err := ix.usageOf(b, ix.featureRoutes(o, byKey, impactRoutes))
		if err != nil {
			return FeatureImpact{}, nil, err
		}
		link, direct, ok := linkOf(o, mine, theirs)
		if !ok {
			continue
		}
		if i, dup := byName[o.Name]; dup {
			if direct && !directs[i] {
				links[i], directs[i] = link, true
			}
			continue
		}
		byName[o.Name] = len(links)
		links, directs = append(links, link), append(directs, direct)
	}
	for i, l := range links {
		if directs[i] {
			out.Direct = append(out.Direct, l)
		} else {
			out.Readers = append(out.Readers, l)
		}
	}
	slices.SortStableFunc(out.Direct, func(a, b ImpactLink) int {
		return cmp.Or(cmp.Compare(len(b.Columns), len(a.Columns)), cmp.Compare(opRank(a.Op), opRank(b.Op)))
	})
	out.Direct = out.Direct[:min(len(out.Direct), impactDirect)]
	out.Readers = out.Readers[:min(len(out.Readers), impactReaders)]
	checks, err := featureChecks(ctx, db, ix, pol, list, at)
	if err != nil {
		return FeatureImpact{}, nil, err
	}
	impactCache.by[me.ID] = featureExtra{out, checks}
	return out, checks, nil
}

func opRank(op string) int {
	if op == "write" {
		return 0
	}
	return 1
}

func sharesTable(o Feature, u *usage) bool {
	for _, k := range o.tableKeys {
		if u.tables[k] != nil {
			return true
		}
	}
	return false
}

// dataOf is the feature's data, written tables first.
func dataOf(u *usage) []DataUse {
	out := []DataUse{}
	for _, k := range u.order {
		t := u.tables[k]
		out = append(out, DataUse{Table: u.names[k], Source: u.srcs[k], Read: t.read, Write: t.write,
			Reads: business(t.reads), Writes: business(t.writes), ReadAll: t.readAll, WriteAll: t.writeAll})
	}
	slices.SortStableFunc(out, func(a, b DataUse) int { return cmp.Compare(boolRank(b.Write), boolRank(a.Write)) })
	return out
}

// screensOf are the screens calling the feature, one per name and file.
func screensOf(f Feature) []ImpactScreen {
	out := []ImpactScreen{}
	seen := map[string]bool{}
	label := map[string]string{}
	for _, r := range f.Routes {
		label[r.Key] = r.Label
	}
	for _, j := range f.Journeys {
		if seen[j.Name] || seen[j.File] || len(out) >= impactScreens {
			continue
		}
		seen[j.Name], seen[j.File] = true, true
		api := ""
		if slices.Contains(j.Routes, f.Main) {
			api = label[f.Main]
		}
		for _, k := range j.Routes {
			if api == "" && label[k] != "" {
				api = label[k]
			}
		}
		name, code := businessName(j)
		out = append(out, ImpactScreen{Name: name, File: j.File, Code: code, API: api})
	}
	return out
}

// linkOf is how another feature meets this one's data: direct when it
// writes what this one uses (the columns, when both are known), or reads
// what this one writes; else a reader of the same tables. ok false: no table shared.
func linkOf(o Feature, mine, theirs *usage) (ImpactLink, bool, bool) {
	var reader *ImpactLink
	for _, k := range mine.order {
		my, their := mine.tables[k], theirs.tables[k]
		if their == nil {
			continue
		}
		link := ImpactLink{ID: o.ID, Name: o.Name, Table: mine.names[k], Columns: []string{}}
		link.API, link.Screen = pathOf(o, theirs.byRt[k])
		if their.write {
			uses := addAll(slices.Clone(my.reads), my.writes)
			cols, all := shared(business(their.writes), their.writeAll, business(uses), my.readAll || my.writeAll)
			if all || len(cols) > 0 {
				link.Op, link.Columns = "write", cols
				return link, true, true
			}
		}
		if my.write {
			cols, all := shared(business(their.reads), their.readAll, business(my.writes), my.writeAll)
			if all || len(cols) > 0 {
				link.Op, link.Columns = "read", cols
				return link, true, true
			}
		}
		if reader == nil {
			link.Op = "read"
			reader = &link
		}
	}
	if reader == nil {
		return ImpactLink{}, false, false
	}
	return *reader, false, true
}

// shared are the columns both sides name; all: one side could not tell
// (then the whole table counts, and no columns are named).
func shared(a []string, aAll bool, b []string, bAll bool) ([]string, bool) {
	if aAll || bAll {
		return []string{}, true
	}
	out := []string{}
	for _, c := range a {
		if slices.Contains(b, c) {
			out = append(out, c)
		}
	}
	return out, false
}

// pathOf is the API (of routes) and a screen of the feature calling it.
func pathOf(o Feature, routes map[string]bool) (api, screen string) {
	key := ""
	if routes[o.Main] {
		key = o.Main
	}
	for _, r := range o.Routes {
		if key == "" && routes[r.Key] {
			key = r.Key
		}
	}
	for _, r := range o.Routes {
		if r.Key == key {
			api = r.Label
		}
	}
	for _, j := range o.Journeys {
		if slices.Contains(j.Routes, key) {
			return api, j.Name
		}
	}
	return api, ""
}

// checksOf are the rule cards on the functions, each with where it sits.
// rtOf and named (route key → screen name) give the business name; nil is fine.
func checksOf(ix *index, pol policies, syms []int64, rtOf map[int64]string, named map[string]string) []FeatureCheck {
	out := []FeatureCheck{}
	at := map[string]int{}
	for _, s := range syms {
		sy := ix.symbols[s]
		if sy == nil {
			continue
		}
		for _, c := range pol.bySym[sy.path] {
			i, ok := at[c]
			if !ok {
				i = len(out)
				at[c] = i
				out = append(out, FeatureCheck{Card: c, Where: []CheckPlace{}})
			}
			cut := strings.LastIndexByte(sy.path, '#')
			file := sy.path
			if cut >= 0 {
				file = sy.path[:cut]
			}
			place := CheckPlace{Name: named[rtOf[s]], File: file, Code: sy.path[cut+1:]}
			if !slices.Contains(out[i].Where, place) {
				out[i].Where = append(out[i].Where, place)
			}
		}
	}
	return out
}

// businessName is a screen journey's name in people's words (the narration's,
// the code's labels, else the screen's route title or menu) and the function
// name when that is all the journey has.
func businessName(j FeatureJourney) (name, code string) {
	if j.Named {
		return j.Name, ""
	}
	return j.Screen, j.Name
}

// screenNames maps each API (route key) to the first screen calling it that
// has a business name.
func screenNames(f Feature) map[string]string {
	out := map[string]string{}
	for _, j := range f.Journeys {
		name, _ := businessName(j)
		if name == "" {
			continue
		}
		for _, k := range j.Routes {
			if out[k] == "" {
				out[k] = name
			}
		}
	}
	return out
}
