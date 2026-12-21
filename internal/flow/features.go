package flow

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/forgen-team/atlas/internal/terms"
	"hash/fnv"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// 업무 기능(재설계 시안 v2): 서버 API 를 자원(경로의 이름 마디: /shop/v2/orders → order)으로 묶고,
// 그 API 를 부르는 화면의 사람 말(메뉴·제목·버튼·여정 이름)에서 가장 그 기능다운 낱말로 이름을 붙인다.
// 기능 하나 = 그 자원의 API · 부르는 화면 여정 · 닿는 표 · 걸린 규칙 카드 · 담당 사람.

// Feature is one business feature.
type Feature struct {
	ID       string           `json:"id"`     // resource key ("order")
	Name     string           `json:"name"`   // business word from the screens ("주문"), else ID
	Named    bool             `json:"named"`  // Name comes from people's words
	NameBy   string           `json:"nameBy"` // table | screen | ai | path (its path word in plain words) | "" (the code word)
	Line     string           `json:"line,omitempty"`
	Words    []string         `json:"words"`           // other strong words of its screens
	Aliases  []string         `json:"aliases"`         // other words of its API paths people search for ("Register", "Sign up")
	Terms    []string         `json:"terms,omitempty"` // other words people look it up by: its files' and the dictionary's (SearchTerms, list API only)
	AreaID   string           `json:"areaId,omitempty"`
	AreaName string           `json:"areaName,omitempty"`
	Main     string           `json:"main"` // main route key
	Routes   []FeatureRoute   `json:"routes"`
	Journeys []FeatureJourney `json:"journeys"`
	// Logic are the screen-logic journeys (a button's own logic, no API) of
	// the screens using the feature, for its explanation (L12)
	Logic   []FeatureJourney `json:"logic,omitempty"`
	Sources []string         `json:"sources"`
	Files   []string         `json:"files"`   // file keys: server files, then screens
	Tables  []FeatureTable   `json:"tables"`  // tables its APIs read or write
	Cards   []string         `json:"cards"`   // policy card ids on its code
	Owners  []string         `json:"owners"`  // people of its components, heaviest first
	Changes int              `json:"changes"` // commits to its files within Window
	// Window is the period Changes and People's commits count ("90d").
	Window string `json:"window"`
	// People to tell when it changes: who committed to its files within
	// Window (most commits first); else its components' owners on record (Commits 0).
	People []FeaturePerson `json:"people"`
	// MainTables are the tables its main API reaches (what "how it works" writes and reads).
	MainTables []FeatureTable `json:"mainTables"`

	tableKeys  []string
	tableHits  []int           // per table: APIs of the feature that reach it
	tableUses  []int           // per table: its uses in what the APIs' handlers call themselves
	routeFiles []string        // the files its APIs are declared in
	repo       string          // the repository, when its resource word is a feature of another repository too
	logicOnly  map[string]bool // files only its screen-logic journeys brought (not for its area)
}

// FeatureRoute is one API of a feature.
type FeatureRoute struct {
	Key     string `json:"key"`   // "<source>:<METHOD> <path>"
	Label   string `json:"label"` // "POST /shop/v2/orders"
	Target  string `json:"target"`
	Callers int    `json:"callers"` // journeys that call it
}

// FeatureJourney is a screen journey that calls the feature.
type FeatureJourney struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Screen  string   `json:"screen,omitempty"`
	Named   bool     `json:"named"` // Name is in people's words (narration or code labels), not the function
	Group   string   `json:"group,omitempty"`
	Actions []string `json:"actions,omitempty"`
	File    string   `json:"file"`
	Routes  []string `json:"routes"`
}

// FeaturePerson is someone to tell when the feature changes, and why.
type FeaturePerson struct {
	Name    string `json:"name"`
	Commits int    `json:"commits"` // commits to its files within the feature's Window; 0 = the component's owner on record
}

const featurePeople = 3

// RecentDays is the period of "recently changed": the feature page's
// people and commit count. The impact analysis tries the same period first
// (impact.RecentWindow), so both say the same thing about the same code.
const RecentDays = 90

// FeatureTable is a table an API of the feature reaches.
type FeatureTable struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Write  bool   `json:"write"`

	log bool // an append-only record (logTables): it names no feature that has another table
}

const (
	featureTableHops = 3
	featureMinRoutes = 2 // a resource with one API and no screen is not a feature
)

var featureCache = struct {
	sync.Mutex
	key  string
	list []Feature
}{}

// Features lists the workspace's business features, most used first.
// names are the generated journey names (journey id → name, "" = none).
func Features(ctx context.Context, db *sql.DB, names map[string]string) ([]Feature, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	key := ix.key + "|" + namesKey(names)
	featureCache.Lock()
	defer featureCache.Unlock()
	if featureCache.key == key {
		return featureCache.list, nil
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return nil, err
	}
	list := ix.features(names, pol)
	if err := ix.featureChanges(ctx, db, list); err != nil {
		return nil, err
	}
	// 주의할 점이 붙는 범위는 feature_checks.go — 라우터 함수 전체의 규칙을 모으면 다른 API 의 것이 섞인다
	reach, err := ix.ruleReaches(ctx, db, pol, list)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Cards = []string{}
		for _, c := range checksOf(ix, pol, reach[list[i].ID].syms, nil, nil) {
			list[i].Cards = append(list[i].Cards, c.Card)
		}
	}
	// 카드의 한 줄 흐름('씀·읽음')도 기능 페이지 흐름도와 같은 사슬에서
	for i := range list {
		tr, err := ix.trace(ctx, db, pol, "", list[i].Main, min(chartDepth, MaxDepth))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil {
			list[i].MainTables = chartTables(chartOf(list[i].Main, tr, chartMaxSteps))
		}
	}
	featureCache.key, featureCache.list = key, list
	return list, nil
}

func namesKey(names map[string]string) string {
	h := fnv.New64a()
	for _, k := range sortedKeys(names) {
		h.Write([]byte(k + "=" + names[k] + "\x00"))
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

func (ix *index) features(names map[string]string, pol policies) []Feature {
	keys, repos := ix.featureKeys()
	byKey := map[string]*Feature{}
	routeOf := map[string]string{} // route key → feature id
	for _, id := range sortedIDs(ix.routes) {
		r := ix.routes[id]
		f := ix.files[r.fileID]
		if !r.server || f == nil {
			continue
		}
		res, ok := keys[id]
		if !ok {
			continue
		}
		ft := byKey[res]
		if ft == nil {
			ft = &Feature{ID: res, Name: res, repo: repos[res]}
			byKey[res] = ft
		}
		target := ix.fileKey(f)
		if h := ix.symbols[r.handler]; h != nil && h.fileID == r.fileID {
			target = ix.sourceName(f.sourceID) + ":" + h.path
		}
		rk := ix.routeKey(r)
		ft.Routes = append(ft.Routes, FeatureRoute{Key: rk, Label: routeLabel(r), Target: target})
		routeOf[rk] = res
		ix.featureServer(ft, r, pol)
	}
	// screens: journeys calling the feature's APIs
	journeys := ix.journeys()
	onFile := map[int64]map[string]int{} // screen file → feature → its API journeys there
	apiJourneys := 0
	for _, j := range journeys {
		if j.host != 0 {
			continue
		}
		apiJourneys++
		hit := map[string][]string{}
		for _, rk := range j.Routes {
			if res, ok := routeOf[rk]; ok {
				hit[res] = append(hit[res], rk)
			}
		}
		for res, rks := range hit {
			ft := byKey[res]
			name := names[j.ID]
			if name == "" {
				name = j.HumanName
			}
			named := name != ""
			if name == "" {
				name = j.Function
			}
			fj := FeatureJourney{ID: j.ID, Name: name, Screen: j.ScreenName, Named: named, Group: j.MenuGroup, File: j.FileKey, Routes: rks}
			for _, a := range j.Actions {
				if a.Label != "" && !slices.Contains(fj.Actions, a.Label) {
					fj.Actions = append(fj.Actions, a.Label)
				}
			}
			ft.Journeys = append(ft.Journeys, fj)
			if onFile[j.fileID] == nil {
				onFile[j.fileID] = map[string]int{}
			}
			onFile[j.fileID][res]++
			for i := range ft.Routes {
				if slices.Contains(rks, ft.Routes[i].Key) {
					ft.Routes[i].Callers++
				}
			}
			ft.addFile(j.FileKey)
		}
	}
	// screen-logic journeys: with the features having the most API journeys
	// on their host screen (all of a tie), apart from Journeys so the names,
	// groups and order made from the journeys stay as they were
	for _, j := range journeys {
		most := 0
		for _, n := range onFile[j.host] {
			most = max(most, n)
		}
		if j.host == 0 || most == 0 {
			continue
		}
		name := cmp.Or(names[j.ID], j.HumanName)
		fj := FeatureJourney{ID: j.ID, Name: cmp.Or(name, j.Function), Screen: j.ScreenName, Named: name != "", Group: j.MenuGroup, File: j.FileKey, Routes: []string{}}
		for _, a := range j.Actions {
			if a.Label != "" && !slices.Contains(fj.Actions, a.Label) {
				fj.Actions = append(fj.Actions, a.Label)
			}
		}
		for res, n := range onFile[j.host] {
			if n == most {
				ft := byKey[res]
				ft.Logic = append(ft.Logic, fj)
				if !slices.Contains(ft.Files, j.FileKey) {
					if ft.logicOnly == nil {
						ft.logicOnly = map[string]bool{}
					}
					ft.logicOnly[j.FileKey] = true
					ft.addFile(j.FileKey)
				}
			}
		}
	}
	var out []Feature
	for _, ft := range byKey {
		if len(ft.Journeys) == 0 && len(ft.Routes) < featureMinRoutes {
			continue
		}
		ix.finishFeature(ft)
		out = append(out, *ft)
	}
	nameFeatures(out, apiJourneys) // screen-logic journeys left out, as from the names
	slices.SortStableFunc(out, func(a, b Feature) int {
		return cmp.Or(cmp.Compare(len(b.Journeys), len(a.Journeys)), cmp.Compare(len(b.Routes), len(a.Routes)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// featureServer adds a route's server side: its files, tables, cards and owners' components.
func (ix *index) featureServer(ft *Feature, r *route, pol policies) {
	f := ix.files[r.fileID]
	ft.addFile(ix.fileKey(f))
	if k := ix.fileKey(f); !slices.Contains(ft.routeFiles, k) {
		ft.routeFiles = append(ft.routeFiles, k)
	}
	ft.addSource(ix.sourceName(f.sourceID))
	set := cardSet{}
	for _, c := range ft.Cards {
		set[c] = true
	}
	if h := ix.symbols[r.handler]; h != nil {
		ix.symCards(pol, set, h.id)
		near := map[string]int{} // uses by the handler itself or what it calls: these name the feature
		for _, d := range ix.dbReachAll(h.id, 1) {
			if tf := ix.files[d.tableFile]; tf != nil {
				near[tableKey(tf.sourceID, d.table)]++
			}
		}
		// a table is written when any use within reach writes it, not
		// only its first (POST /:rid/save reads 수리 before updating it)
		var reach []dbEdge
		wrote := map[string]bool{}
		for _, d := range ix.dbReachAll(h.id, featureTableHops) {
			tf := ix.files[d.tableFile]
			if tf == nil {
				continue
			}
			k := tableKey(tf.sourceID, d.table)
			if _, ok := wrote[k]; !ok {
				reach = append(reach, d)
			}
			wrote[k] = wrote[k] || d.op != "" && d.op != "select"
		}
		for _, d := range reach {
			tf := ix.files[d.tableFile]
			k := tableKey(tf.sourceID, d.table)
			write := wrote[k]
			hit := 0
			if near[k] > 0 {
				hit = 1
			}
			if i := slices.Index(ft.tableKeys, k); i >= 0 {
				ft.Tables[i].Write = ft.Tables[i].Write || write
				ft.tableHits[i] += hit
				ft.tableUses[i] += near[k]
				continue
			}
			ft.tableKeys, ft.tableHits, ft.tableUses = append(ft.tableKeys, k), append(ft.tableHits, hit), append(ft.tableUses, near[k])
			ft.Tables = append(ft.Tables, FeatureTable{Name: d.table, Source: ix.sourceName(tf.sourceID), Write: write, log: ix.logTables()[k]})
		}
		for _, to := range ix.calls[h.id] {
			if s := ix.symbols[to]; s != nil && ix.files[s.fileID].sourceID == f.sourceID {
				ft.addFile(ix.fileKey(ix.files[s.fileID]))
				ix.symCards(pol, set, to)
			}
		}
	}
	ft.Cards = sortedKeys(map[string]bool(set))
}

func (ft *Feature) addFile(k string) {
	if !slices.Contains(ft.Files, k) {
		ft.Files = append(ft.Files, k)
	}
}

func (ft *Feature) addSource(s string) {
	if !slices.Contains(ft.Sources, s) {
		ft.Sources = append(ft.Sources, s)
	}
}

// finishFeature picks the main API, the sources of its screens, its area and owners.
func (ix *index) finishFeature(ft *Feature) {
	slices.SortStableFunc(ft.Routes, func(a, b FeatureRoute) int {
		return cmp.Or(cmp.Compare(b.Callers, a.Callers), cmp.Compare(methodRank(a.Label), methodRank(b.Label)), cmp.Compare(a.Label, b.Label))
	})
	ft.Main = ft.Routes[0].Key
	// "어떻게 동작해"는 만드는 API 로 — POST 가 있으면 그것
	// 여럿이면 경로가 가장 짧은 것(만들기 그 자체: /shop/v2/orders, …/:id/refund 가 아니라).
	// 버전 칸(v2)은 깊이로 세지 않는다: /v2/receipts 는 수금 그 자체, /after/receipts 는 뒤에 붙는 다른 일.
	bestLen := 0
	for _, r := range ft.Routes {
		if !strings.HasPrefix(r.Label, "POST ") {
			continue
		}
		n := pathDepth(r.Label)
		if bestLen == 0 || n < bestLen {
			ft.Main, bestLen = r.Key, n
		}
	}
	ft.MainTables = ix.mainTables(ft.Main)
	weights := map[string]int{}
	areas := map[string]int{}
	for _, k := range ft.Files {
		src, p, _ := strings.Cut(k, ":")
		s := ix.srcByName[src]
		if s == nil {
			continue
		}
		f := ix.files[ix.fileByPath[pathKey(s.id, p)]]
		if f == nil {
			continue
		}
		ft.addSource(src)
		ix.addOwners(weights, f.comp, 1)
		if c := ix.comps[f.comp]; c != nil && c.areaID != "" && !ft.logicOnly[k] {
			areas[c.areaID]++
		}
	}
	ft.Owners = topOwners(weights, 8)
	best := ""
	for id, n := range areas {
		if best == "" || n > areas[best] || n == areas[best] && id < best {
			best = id
		}
	}
	if a := ix.areas[best]; a != nil {
		ft.AreaID, ft.AreaName = a.id, a.name
	}
	slices.SortStableFunc(ft.Journeys, func(a, b FeatureJourney) int {
		return cmp.Or(cmp.Compare(len(b.Actions), len(a.Actions)), cmp.Compare(a.Name, b.Name))
	})
}

// pathDepth counts a route's path segments, its version segments (v1, v2) aside.
func pathDepth(label string) int {
	_, path, _ := strings.Cut(label, " ")
	n := 0
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || isVersionSegment(seg) {
			continue
		}
		n++
	}
	return n
}

func isVersionSegment(seg string) bool {
	if len(seg) < 2 || (seg[0] != 'v' && seg[0] != 'V') {
		return false
	}
	for _, c := range seg[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func methodRank(label string) int {
	m, _, _ := strings.Cut(label, " ")
	return map[string]int{"POST": 0, "PUT": 1, "PATCH": 2, "DELETE": 3, "GET": 4}[m]
}

// featureChanges counts the commits of the last RecentDays that touched each feature's files.
func (ix *index) featureChanges(ctx context.Context, db *sql.DB, list []Feature) error {
	rows, err := db.QueryContext(ctx, `SELECT cf.source_id, cf.path, cf.sha, COALESCE(i.display_name, '') FROM commit_files cf
		JOIN commits c ON c.source_id = cf.source_id AND c.sha = cf.sha
		LEFT JOIN identities i ON i.id = c.author_identity
		WHERE c.authored_at >= strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?) AND c.is_merge = 0`, fmt.Sprintf("-%d days", RecentDays))
	if err != nil {
		return err
	}
	defer rows.Close()
	type commit struct{ sha, author string }
	byFile := map[string][]commit{}
	for rows.Next() {
		var src, p, sha, author string
		if err := rows.Scan(&src, &p, &sha, &author); err != nil {
			return err
		}
		k := ix.sourceName(src) + ":" + p
		byFile[k] = append(byFile[k], commit{sha, author})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range list {
		seen := map[string]bool{}
		by := map[string]int{}
		for _, f := range list[i].Files {
			for _, c := range byFile[f] {
				if seen[c.sha] {
					continue
				}
				seen[c.sha] = true
				if c.author != "" {
					by[c.author]++
				}
			}
		}
		list[i].Changes, list[i].Window = len(seen), fmt.Sprintf("%dd", RecentDays)
		list[i].People = topPeople(by, list[i].Owners)
	}
	return nil
}

// topPeople: the most committing people of the last RecentDays, else the
// components' owners on record.
func topPeople(by map[string]int, owners []string) []FeaturePerson {
	out := make([]FeaturePerson, 0, featurePeople)
	for name, n := range by {
		out = append(out, FeaturePerson{Name: name, Commits: n})
	}
	slices.SortFunc(out, func(a, b FeaturePerson) int {
		return cmp.Or(cmp.Compare(b.Commits, a.Commits), cmp.Compare(a.Name, b.Name))
	})
	out = out[:min(len(out), featurePeople)]
	if len(out) == 0 {
		for _, o := range owners[:min(len(owners), featurePeople)] {
			out = append(out, FeaturePerson{Name: o})
		}
	}
	return out
}

// routePrefixes are first path parts that only group resources (/shop/…,
// /settings/…): four or more different named parts follow them. Parts that
// say what is done (/files/copy, /files/rename) are not resources.
func (ix *index) routePrefixes() map[string]bool {
	next := map[string]map[string]bool{}
	for _, r := range ix.routes {
		if !r.server {
			continue
		}
		segs := pathWords(r.path)
		if len(segs) < 2 || genericSeg[segs[1]] || actionSeg[segs[1]] {
			continue
		}
		if next[segs[0]] == nil {
			next[segs[0]] = map[string]bool{}
		}
		next[segs[0]][segs[1]] = true
	}
	out := map[string]bool{}
	for k, v := range next {
		if len(v) >= 4 {
			out[k] = true
		}
	}
	return out
}

var reVersion = regexp.MustCompile(`^v\d+$`)

// genericSeg are path parts that name no resource.
var genericSeg = map[string]bool{"api": true, "search": true, "list": true, "detail": true, "details": true, "count": true, "counts": true,
	"export": true, "import": true, "bulk": true, "batch": true, "me": true, "check": true, "checks": true, "status": true, "summary": true,
	"internal": true, "external": true, "public": true, "admin": true, "all": true, "new": true, "latest": true, "info": true}

// pathWords are the named parts of a route path (no params, versions, "api").
func pathWords(p string) []string {
	var out []string
	for _, s := range strings.Split(strings.ToLower(p), "/") {
		if s == "" || strings.HasPrefix(s, ":") || strings.HasPrefix(s, "{") || strings.HasPrefix(s, "*") || reVersion.MatchString(s) || s == "api" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// resourceOf is the resource a route path is about: /shop/v2/orders →
// order, /users/:id/addresses → address, /auth/login → auth, and under a
// grouping part an action stays with it: /files/copy → file.
func resourceOf(p string, prefixes map[string]bool) string {
	segs := pathWords(p)
	if len(segs) == 0 {
		return ""
	}
	s := segs[0]
	if prefixes[s] && len(segs) > 1 && !genericSeg[segs[1]] && !actionSeg[segs[1]] {
		s = segs[1]
	}
	if genericSeg[s] {
		return ""
	}
	return singular(s)
}

func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 4:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "sses"), strings.HasSuffix(s, "ches"), strings.HasSuffix(s, "shes"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "s") && !strings.HasSuffix(s, "ss") && len(s) > 3:
		return s[:len(s)-1]
	}
	return s
}

// nameFeatures names each feature by its own table (the table names of this
// code base are business words: 주문, 배송내역), else by the word of its
// screens that is most its own. Both are tf·idf: many of its APIs (screens)
// use it, few other features do.
func nameFeatures(list []Feature, journeys int) {
	nameByTables(list)
	nameByScreens(list, journeys)
	nameByPath(list)
}

func nameByTables(list []Feature) {
	df := map[string]int{}
	for _, ft := range list {
		for _, k := range ft.tableKeys {
			df[k]++
		}
	}
	total := float64(len(list))
	for i := range list {
		ft := &list[i]
		scores := make([]float64, len(ft.Tables))
		best := -1
		near := 0 // tables its APIs reach themselves
		for _, h := range ft.tableHits {
			if h > 0 {
				near++
			}
		}
		records := 0 // append-only records among its tables
		for _, t := range ft.Tables {
			if t.log {
				records++
			}
		}
		for j, t := range ft.Tables {
			if !hasHangulRune(t.Name) || !ownTable(t, ft.tableHits[j], near) {
				continue
			}
			if t.log && records < len(ft.Tables) {
				// what every API appends to on the side (an access log) is
				// not what the feature is about
				continue
			}
			w := 1.0
			if t.Write {
				w = 2
			}
			// how much its code uses the table, not only how many APIs do: an
			// API saving a chart record updates and reads 수리 ten times beside
			// the one insert into a rare log table (단체보험조회기록)
			scores[j] = float64(ft.tableUses[j]) * w * math.Log(1+total/float64(df[ft.tableKeys[j]]))
			if best < 0 || scores[j] > scores[best] {
				best = j
			}
		}
		if best < 0 || scores[best] < 2 {
			continue
		}
		name := ft.Tables[best].Name
		// 주문상세가 이겼어도 그 앞말인 표(주문)도 이 기능이 비슷하게 쓰면 짧은 쪽
		for j, t := range ft.Tables {
			if scores[j] >= scores[best]/2 && len(t.Name) < len(name) && strings.HasPrefix(name, t.Name) && len([]rune(t.Name)) >= 2 {
				name = t.Name
			}
		}
		ft.Name, ft.Named, ft.NameBy = name, true, "table"
	}
}

func hasHangulRune(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// nameByScreens: features no table named, by their screens' words.
func nameByScreens(list []Feature, journeys int) {
	docs := map[string]int{} // word → journeys that use it (over every feature's journeys, distinct)
	seen := map[string]bool{}
	perFeature := make([]map[string]int, len(list))
	for i, ft := range list {
		perFeature[i] = map[string]int{}
		for _, j := range ft.Journeys {
			words := journeyWords(j)
			for _, w := range words {
				perFeature[i][w]++
				if !seen[j.ID+"\x00"+w] {
					seen[j.ID+"\x00"+w] = true
					docs[w]++
				}
			}
		}
	}
	total := float64(max(journeys, 1))
	for i := range list {
		type scored struct {
			w string
			s float64
		}
		var ws []scored
		for w, n := range perFeature[i] {
			if n < 2 && len(list[i].Journeys) > 1 {
				continue
			}
			ws = append(ws, scored{w, float64(n) * math.Log(1+total/float64(docs[w]))})
		}
		slices.SortStableFunc(ws, func(a, b scored) int { return cmp.Or(cmp.Compare(b.s, a.s), cmp.Compare(a.w, b.w)) })
		start := 0
		if !list[i].Named && len(ws) > 0 {
			// the word the dictionary gives for the code resource (문자 for
			// message), when nearly as frequent, over what is done to it (발송)
			res, _, _ := strings.Cut(list[i].ID, "~")
			res = strings.ReplaceAll(res, "-", " ")
			for k, w := range ws {
				if w.s*2 < ws[0].s {
					break
				}
				if k > 0 && terms.Means(w.w, res) {
					ws[0], ws[k] = ws[k], ws[0]
					break
				}
			}
			list[i].Name, list[i].Named, list[i].NameBy = ws[0].w, true, "screen"
			start = 1
		}
		for _, w := range ws[start:min(len(ws), start+4)] {
			list[i].Words = append(list[i].Words, w.w)
		}
	}
}

// journeyWords are the distinct business words of a journey's name, screen and buttons.
func journeyWords(j FeatureJourney) []string {
	var out []string
	add := func(text string) {
		for _, w := range hangulWords(text) {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	add(j.Name)
	add(j.Screen)
	for _, a := range j.Actions {
		add(a)
	}
	return out
}

// wordSuffix are endings cut off a word ("주문하기" → "주문", "배송내역" → "배송").
var wordSuffix = []string{"하기", "완료", "내역", "기록", "목록", "설정", "관리", "등록", "수정", "삭제", "조회", "상세", "정보", "현황", "화면", "추가", "변경", "취소", "확인", "저장", "선택", "보기", "하는"}

// stopWords are words of nearly every screen or no subject at all.
var stopWords = map[string]bool{"정보": true, "보기": true, "등록": true, "수정": true, "삭제": true, "저장": true, "선택": true, "완료": true,
	"취소": true, "확인": true, "닫기": true, "추가": true, "조회": true, "목록": true, "검색": true, "설정": true, "열기": true, "내역": true, "전체": true,
	"다시": true, "신규": true, "변경": true, "관리": true, "상세": true, "화면": true, "버튼": true, "불러오기": true, "새로": true, "적용": true,
	"초기화": true, "이동": true, "시작": true, "모두": true, "여러": true, "중": true, "후": true, "및": true, "의": true, "한": true, "새": true,
	"페이지": true, "목록에서": true, "있는": true, "없는": true, "위한": true, "때": true, "자동": true, "준비": true, "표시": true}

// hangulWords are the Hangul words of a text (two letters or more, suffix cut, no stop words).
func hangulWords(text string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.Is(unicode.Hangul, r) }) {
		w := f
		for _, suf := range wordSuffix {
			if s := strings.TrimSuffix(w, suf); s != w && len([]rune(s)) >= 2 {
				w = s
				break
			}
		}
		if len([]rune(w)) < 2 || stopWords[w] {
			continue
		}
		out = append(out, w)
	}
	return out
}

// FeatureView is one feature's page: the feature, the chain of its main API
// for the chart, and the features it is linked with.
type FeatureView struct {
	Feature
	Chart *Chart `json:"chart"`
	// ChartFull is the whole chain when Chart hides steps ("N more"): the page
	// unfolds it in place.
	ChartFull *Chart `json:"chartFull,omitempty"`
	// Impact: its data, the screens calling it and the features on the same data.
	Impact FeatureImpact `json:"impact"`
	// Checks: the rule cards on the functions its APIs run, with where.
	Checks []FeatureCheck `json:"checks"`
}

// Chart is a call chain in the answer chart's shape (ask PackFlow).
type Chart struct {
	Start string      `json:"start"`
	Label string      `json:"label"`
	Steps []ChartStep `json:"steps"`
	More  int         `json:"more"`
}

// ChartStep is one box of the chart.
type ChartStep struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Sub    string `json:"sub,omitempty"`
	Source string `json:"source"`
	Op     string `json:"op,omitempty"`
	Target string `json:"target,omitempty"`
	Caller bool   `json:"caller,omitempty"`
}

const (
	chartDepth    = 4
	chartMaxSteps = 16
)

// FindFeature is one feature of list by id with its chart and links.
func FindFeature(ctx context.Context, db *sql.DB, list []Feature, id string) (FeatureView, error) {
	i := slices.IndexFunc(list, func(f Feature) bool { return f.ID == id })
	if i < 0 {
		return FeatureView{}, ErrNotFound
	}
	v := FeatureView{Feature: list[i]}
	tr, err := TraceFeature(ctx, db, "", v.Main, chartDepth)
	switch {
	case err == nil:
		v.Chart = chartOf(v.Main, tr, chartMaxSteps)
		if v.Chart.More > 0 {
			v.ChartFull = chartOf(v.Main, tr, 0)
		}
		// 한 줄 흐름의 '씀·읽음'은 흐름도에 보이는 표에서 — 둘이 어긋나지 않게
		v.MainTables = chartTables(v.Chart)
	case !errors.Is(err, ErrNotFound):
		return v, err
	}
	v.Impact, v.Checks, err = featureImpact(ctx, db, list, i)
	return v, err
}

// chartOf is the chart of a trace with at most max steps (0 = all).
func chartOf(start string, tr Trace, max int) *Chart {
	_, label, _ := strings.Cut(start, ":")
	steps := append([]Step{}, tr.Callers[:min(1, len(tr.Callers))]...)
	callers := len(steps)
	steps = append(steps, tr.Steps...)
	keep := chartKeep(steps, callers, max)
	c := &Chart{Start: start, Label: label, More: len(steps) - len(keep)}
	for n, st := range steps {
		if !keep[st.ID] {
			continue
		}
		c.Steps = append(c.Steps, ChartStep{ID: st.ID, Parent: st.Parent, Kind: st.Kind, Label: st.Label, Sub: st.Sub, Source: st.Source,
			Op: st.Op, Target: st.Impact, Caller: n < callers})
	}
	return c
}

// chartKeep picks the steps the chart shows (at most max, 0 = all): the
// callers, every written table with the chain down to it (what the feature
// changes must not hide under "N more"), then the rest in call order — a
// step only when its parent is shown, so the chart stays one tree.
func chartKeep(steps []Step, callers, max int) map[string]bool {
	keep := map[string]bool{}
	if max <= 0 || len(steps) <= max {
		for _, st := range steps {
			keep[st.ID] = true
		}
		return keep
	}
	byID := make(map[string]Step, len(steps))
	for _, st := range steps {
		byID[st.ID] = st
	}
	add := func(id string) bool {
		var chain []string
		for at := id; at != "" && !keep[at]; at = byID[at].Parent {
			if _, ok := byID[at]; !ok {
				break
			}
			chain = append(chain, at)
		}
		if len(keep)+len(chain) > max {
			return false
		}
		for _, x := range chain {
			keep[x] = true
		}
		return true
	}
	for _, st := range steps[:callers] {
		add(st.ID)
	}
	for _, st := range steps {
		if st.Kind == "table" && st.Op != "" && st.Op != "select" {
			add(st.ID)
		}
	}
	for _, st := range steps {
		if len(keep) >= max {
			break
		}
		if !keep[st.ID] && (st.Parent == "" || keep[st.Parent]) {
			keep[st.ID] = true
		}
	}
	return keep
}

// mainTables are the tables the API with this route key reaches, the ones it
// writes first.
func (ix *index) mainTables(key string) []FeatureTable {
	out := []FeatureTable{}
	for _, r := range ix.routes {
		if !r.server || ix.routeKey(r) != key {
			continue
		}
		h := ix.symbols[r.handler]
		if h == nil {
			break
		}
		at := map[string]int{}
		for _, d := range ix.dbReach(h.id, featureTableHops) {
			tf := ix.files[d.tableFile]
			if tf == nil {
				continue
			}
			k := tableKey(tf.sourceID, d.table)
			write := d.op != "" && d.op != "select"
			if i, ok := at[k]; ok {
				out[i].Write = out[i].Write || write
				continue
			}
			at[k] = len(out)
			out = append(out, FeatureTable{Name: d.table, Source: ix.sourceName(tf.sourceID), Write: write})
		}
		break
	}
	slices.SortStableFunc(out, func(a, b FeatureTable) int { return cmp.Compare(boolRank(b.Write), boolRank(a.Write)) })
	return out
}

// traceTab// chartTables are the tables the chart shows, the written ones first — the
// card's one-line flow names only what the feature page's chart draws.
func chartTables(c *Chart) []FeatureTable {
	out := []FeatureTable{}
	at := map[string]int{}
	for _, st := range c.Steps {
		if st.Kind != "table" {
			continue
		}
		write := st.Op != "" && st.Op != "select"
		if i, ok := at[st.Label]; ok {
			out[i].Write = out[i].Write || write
			continue
		}
		at[st.Label] = len(out)
		out = append(out, FeatureTable{Name: st.Label, Source: st.Source, Write: write})
	}
	slices.SortStableFunc(out, func(a, b FeatureTable) int { return cmp.Compare(boolRank(b.Write), boolRank(a.Write)) })
	return out
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
