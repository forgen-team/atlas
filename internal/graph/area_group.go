package graph

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/outlang"
)

// Area bases (components.area_basis): why a component is in its area.
const (
	BasisPin   = "pin"   // a person chose it (area_pins)
	BasisToken = "token" // a folder word two repositories share, or a screen and an API folder of one repository
	BasisRoute = "route" // the first path word of its routes, which another repository calls
	BasisHTTP  = "http"  // the area most of its http edges (direct or through an API module) go to
	BasisRepo  = "repo"  // the word its repository is named after
)

// Area is an area candidate (areas row).
type Area struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Rule      string `json:"rule"`
	Confirmed bool   `json:"confirmed"`
	// Role, Band, Order: 제품 지도의 역할 한 줄 · 띠(BandCore…) · 핵심 흐름 줄 순서 — 사람이 영역 정하기에서 정한다.
	Role    string   `json:"role"`
	Band    string   `json:"band"`
	Order   int      `json:"order"`
	Members []string `json:"-"`

	basis   string // basis of the component that made it
	outside int    // evidence repositories without a member (calling its routes, named after it)
}

// keptArea is an area people decided on: confirmed, or chosen for a component.
type keptArea struct {
	id, name  string
	confirmed bool
}

// decisions are people's area decisions, which a rerun keeps.
type decisions struct {
	areas map[string]keptArea // area id → area
	pins  map[string]string   // component id → area id
}

// loadDecisions reads confirmed areas and component pins.
func loadDecisions(ctx context.Context, db *sql.DB) (decisions, error) {
	d := decisions{areas: map[string]keptArea{}, pins: map[string]string{}}
	rows, err := db.QueryContext(ctx, `SELECT id, name, confirmed FROM areas WHERE confirmed = 1 OR id IN (SELECT area_id FROM area_pins)`)
	if err != nil {
		return d, fmt.Errorf("kept areas: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a keptArea
		if err := rows.Scan(&a.id, &a.name, &a.confirmed); err != nil {
			return d, err
		}
		d.areas[a.id] = a
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	pins, err := db.QueryContext(ctx, `SELECT component_id, area_id FROM area_pins`)
	if err != nil {
		return d, fmt.Errorf("area pins: %w", err)
	}
	defer pins.Close()
	for pins.Next() {
		var c, a string
		if err := pins.Scan(&c, &a); err != nil {
			return d, err
		}
		d.pins[c] = a
	}
	return d, pins.Err()
}

// areaGrouper assigns components to areas, one rule after the other; a
// component keeps the first area it gets.
type areaGrouper struct {
	comps    []*Component
	byID     map[string]*Component
	cedges   map[edgeKey]int
	kept     decisions
	areas    map[string]*Area // id → area
	byName   map[string]*Area
	named    map[string]map[string]bool // token → repositories with a folder of it or named after it
	folders  map[string]map[string]bool // token → repositories with a folder of it
	sides    map[string]map[string]bool // token → repository+role (fe, be) of components with a folder of it
	repoOf   map[string]string          // repository id → its token
	called   map[string]map[string]bool // token → repositories calling routes that start with it
	routeTok map[*Component]string
	dead     map[string]bool   // tokens whose area was dropped
	via      map[[2]string]int // (component, back-end component) → files calling it through an imported API module
}

// tokenRounds bounds the retries after dropping areas.
const tokenRounds = 4

// groupAreas assigns areas: people's pins; then per component the first of
// its folder token, (back ends) its repository's name and its route token
// that two repositories use; then the majority of its http edges; then the
// repository's name. Areas whose evidence spans one repository are
// dropped (unless a person decided on them) and their components try their
// next token.
//
// pinOnly components (noise) take only their pin: they are no evidence.
func groupAreas(comps, pinOnly []*Component, cedges map[edgeKey]int, via map[[2]string]int, kept decisions, l outlang.Lang) []*Area {
	g := &areaGrouper{comps: comps, byID: map[string]*Component{}, cedges: cedges, via: via, kept: kept, areas: map[string]*Area{},
		byName: map[string]*Area{}, named: map[string]map[string]bool{}, folders: map[string]map[string]bool{}, sides: map[string]map[string]bool{}, repoOf: map[string]string{}, called: map[string]map[string]bool{},
		routeTok: map[*Component]string{}, dead: map[string]bool{}}
	for _, c := range comps {
		g.byID[c.ID] = c
	}
	g.repoNames()
	g.evidence()
	g.pin(comps)
	g.pin(pinOnly)
	for range tokenRounds {
		g.byToken()
		if g.prune() == 0 {
			break
		}
	}
	g.byHTTP()
	g.byRepo()
	g.prune()
	areas := make([]*Area, 0, len(g.areas))
	for _, id := range sortedKeys(g.areas) {
		areas = append(areas, g.areas[id])
	}
	describe(append(slices.Clip(comps), pinOnly...), areas, l)
	return areas
}

// area returns the area named name, made on first use: a confirmed area of
// that name keeps its id.
func (g *areaGrouper) area(name, basis string) *Area {
	if a := g.byName[name]; a != nil {
		return a
	}
	id := stableID("area", name)
	if a := g.areas[id]; a != nil { // a pinned area renamed since (its id is its old name's)
		g.byName[name] = a
		return a
	}
	if _, ok := g.kept.areas[id]; !ok {
		for _, kid := range sortedKeys(g.kept.areas) {
			if k := g.kept.areas[kid]; k.confirmed && k.name == name {
				id = kid
				break
			}
		}
	}
	a := &Area{ID: id, Name: name, Confirmed: g.kept.areas[id].confirmed, basis: basis}
	g.areas[id], g.byName[name] = a, a
	return a
}

func (g *areaGrouper) join(c *Component, a *Area, basis string) {
	c.AreaID, c.AreaBasis = a.ID, basis
	a.Members = append(a.Members, c.ID)
}

// pin puts the components people chose an area for in that area.
func (g *areaGrouper) pin(comps []*Component) {
	for _, c := range comps {
		k, ok := g.kept.areas[g.kept.pins[c.ID]]
		if !ok {
			continue
		}
		a := g.areas[k.id]
		if a == nil {
			a = &Area{ID: k.id, Name: k.name, Confirmed: k.confirmed, basis: BasisPin}
			g.areas[k.id] = a
			if g.byName[k.name] == nil {
				g.byName[k.name] = a
			}
		}
		g.join(c, a, BasisPin)
	}
}

// repoNames notes each repository's token, unless it names more than half
// of the repositories (acme-web, acme-api: the organisation, not a business).
func (g *areaGrouper) repoNames() {
	repos := map[string]string{}
	count := map[string]int{}
	for _, c := range g.comps {
		if _, ok := repos[c.SourceID]; !ok {
			repos[c.SourceID] = repoToken(c.Source)
			count[repos[c.SourceID]]++
		}
	}
	for id, t := range repos {
		if t != "" && 2*count[t] <= len(repos) {
			g.repoOf[id] = t
		}
	}
}

// evidence notes which repositories use each token: by a folder word or
// the repository's name (named), or by calling routes that start with it
// (called; only for repositories not named after one business).
func (g *areaGrouper) evidence() {
	for _, c := range g.comps {
		for _, t := range areaTokens(c) {
			addSet(g.named, t, c.SourceID)
			addSet(g.folders, t, c.SourceID)
			if c.Role == "fe" || c.Role == "be" {
				addSet(g.sides, t, side(c))
			}
		}
		if t := g.repoOf[c.SourceID]; t != "" {
			addSet(g.named, t, c.SourceID)
		}
		// a repository named after a business keeps its components together
		if t := routeToken(c); t != "" && g.repoOf[c.SourceID] == "" {
			g.routeTok[c] = t
			addSet(g.called, t, c.SourceID)
			for repo := range g.callerRepos(c) {
				addSet(g.called, t, repo)
			}
		}
	}
}

// byToken puts each component without an area in the area of its first
// folder token two repositories have (or one full-stack repository has in
// a screen folder and an API folder: app/(main)/websites · app/api/websites,
// or one has and the repository named after it is called by the component), else — for a back end, as a service
// repository is about one business — of its repository's name, else of its
// route token when another repository names or calls it.
func (g *areaGrouper) byToken() {
	for _, c := range g.comps {
		if c.AreaID != "" || c.Kind == KindRest {
			continue
		}
		if t, basis := g.tokenOf(c); t != "" {
			g.join(c, g.area(t, basis), basis)
		}
	}
}

func (g *areaGrouper) tokenOf(c *Component) (string, string) {
	for _, t := range areaTokens(c) {
		if !g.dead[t] && (len(g.folders[t]) >= 2 || bothSides(g.sides[t]) || len(g.named[t]) >= 2 && g.callsRepoNamed(c, t)) {
			return t, BasisToken
		}
	}
	if t := g.repoTokenOf(c); t != "" && c.Role == "be" && !g.dead[t] && len(g.named[t]) >= 2 {
		return t, BasisRepo
	}
	if t := g.routeTok[c]; t != "" && !g.dead[t] && len(union(g.named[t], g.called[t])) >= 2 {
		return t, BasisRoute
	}
	return "", ""
}

// callsRepoNamed: the component sends http calls (directly or through an
// API module) to a repository named after t — a folder word alone is too
// weak against a repository name (carInsurance is not the insurance service).
func (g *areaGrouper) callsRepoNamed(c *Component, t string) bool {
	for k := range g.cedges {
		if to := g.byID[k.to]; k.kind == "http" && k.from == c.ID && to != nil && g.repoOf[to.SourceID] == t {
			return true
		}
	}
	for k := range g.via {
		if to := g.byID[k[1]]; k[0] == c.ID && to != nil && g.repoOf[to.SourceID] == t {
			return true
		}
	}
	return false
}

// repoTokenOf is the component's repository token, "" for a submodule or
// a dot folder (a vendored copy or generated files are not the repository's
// business).
func (g *areaGrouper) repoTokenOf(c *Component) string {
	if c.Kind == KindSubmodule || c.Kind == KindRest {
		return ""
	}
	for _, seg := range strings.Split(c.Paths[0], "/") {
		if seg == "submodules" || strings.HasPrefix(seg, ".") {
			return ""
		}
	}
	return g.repoOf[c.SourceID]
}

// byRepo puts the components still without an area into the area named
// after their repository: an existing one, or a new one when two
// repositories are named after it.
func (g *areaGrouper) byRepo() {
	for _, c := range g.comps {
		t := g.repoTokenOf(c)
		if c.AreaID != "" || t == "" || g.dead[t] {
			continue
		}
		if g.byName[t] != nil || len(g.named[t]) >= 2 {
			g.join(c, g.area(t, BasisRepo), BasisRepo)
		}
	}
}

func union(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// callerRepos are the other repositories with at least AreaHTTPMin http
// edges into the component.
func (g *areaGrouper) callerRepos(c *Component) map[string]bool {
	n := map[string]int{}
	for k, v := range g.cedges {
		if from := g.byID[k.from]; k.kind == "http" && k.to == c.ID && from != nil && from.SourceID != c.SourceID {
			n[from.SourceID] += v
		}
	}
	out := map[string]bool{}
	for repo, v := range n {
		if v >= AreaHTTPMin {
			out[repo] = true
		}
	}
	return out
}

// byHTTP puts a component without an area into the area most of its http
// edges connect it to (at least AreaHTTPShare of them and AreaHTTPMin): the
// calls a front end sends, directly or through the API module files it
// imports (via; only via needs AreaViaMin files), the calls a back end gets (a back end calling another
// service is not in its area), either for others.
func (g *areaGrouper) byHTTP() {
	votes, direct, totals := map[string]map[string]int{}, map[string]map[string]bool{}, map[string]int{}
	add := func(cid, other string, n int, sends, viaModule bool) {
		c, o := g.byID[cid], g.byID[other]
		if c == nil || o == nil || c.AreaID != "" || c.Kind == KindRest || !votesHTTP(c, sends) {
			return
		}
		totals[cid] += n
		if o.AreaID == "" {
			return
		}
		if votes[cid] == nil {
			votes[cid] = map[string]int{}
		}
		votes[cid][o.AreaID] += n
		if !viaModule {
			addSet(direct, cid, o.AreaID)
		}
	}
	for k, n := range g.cedges {
		if k.kind == "http" {
			add(k.from, k.to, n, true, false)
			add(k.to, k.from, n, false, false)
		}
	}
	for k, n := range g.via {
		add(k[0], k[1], n, true, true)
	}
	for _, cid := range sortedKeys(votes) {
		best, n := "", 0
		for _, aid := range sortedKeys(votes[cid]) {
			if votes[cid][aid] > n {
				best, n = aid, votes[cid][aid]
			}
		}
		if n >= AreaHTTPMin && (direct[cid][best] || n >= AreaViaMin) && float64(n) >= AreaHTTPShare*float64(totals[cid]) {
			g.join(g.byID[cid], g.areas[best], BasisHTTP)
		}
	}
}

// votesHTTP: a front end's area follows the calls it sends, a back end's
// the calls it gets.
func votesHTTP(c *Component, sends bool) bool {
	switch c.Role {
	case "fe":
		return sends
	case "be":
		return !sends
	}
	return true
}

// side is a component's repository and role: a full-stack repository's
// screen and API folders are two sides of one business.
func side(c *Component) string { return c.SourceID + "\x00" + c.Role }

// bothSides: one repository has both a screen (fe) and an API (be) side.
func bothSides(set map[string]bool) bool {
	for s := range set {
		if repo, role, _ := strings.Cut(s, "\x00"); role == "fe" && set[repo+"\x00be"] {
			return true
		}
	}
	return false
}

func addSet(m map[string]map[string]bool, k, v string) {
	if m[k] == nil {
		m[k] = map[string]bool{}
	}
	m[k][v] = true
}

// prune drops the areas nobody decided on whose evidence spans one
// repository — member repositories, repositories named after the area,
// and those calling the routes of a member whose route token it is —
// unless a screen and an API component of that repository share its folder
// token (a full-stack repository is evidence for itself), and
// returns how many it dropped; their members lose the area.
func (g *areaGrouper) prune() int {
	ev := map[string]map[string]bool{} // area id → repositories
	for _, c := range g.comps {
		a := g.areas[c.AreaID]
		if a == nil {
			continue
		}
		addSet(ev, a.ID, c.SourceID)
		if g.routeTok[c] == a.Name {
			for repo := range g.called[a.Name] {
				addSet(ev, a.ID, repo)
			}
		}
	}
	for _, c := range g.comps {
		if a := g.byName[g.repoOf[c.SourceID]]; a != nil && a.Name != "" {
			addSet(ev, a.ID, c.SourceID)
		}
	}
	members, sides := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, c := range g.comps {
		if c.AreaID != "" {
			addSet(members, c.AreaID, c.SourceID)
		}
		if c.AreaID != "" && c.AreaBasis == BasisToken && (c.Role == "fe" || c.Role == "be") {
			addSet(sides, c.AreaID, side(c))
		}
	}
	drop := map[string]bool{}
	for _, id := range sortedKeys(g.areas) {
		g.areas[id].outside = len(ev[id]) - len(members[id])
		if _, decided := g.kept.areas[id]; !decided && len(ev[id]) < 2 && !bothSides(sides[id]) {
			a := g.areas[id]
			drop[id], g.dead[a.Name] = true, true
			delete(g.areas, id)
			delete(g.byName, a.Name)
		}
	}
	for _, c := range g.comps {
		if drop[c.AreaID] {
			c.AreaID, c.AreaBasis = "", ""
		}
	}
	return len(drop)
}

// describe writes each area's rule: its strongest basis and name, how many
// components of which roles, how many joined by each other rule, and the
// evidence repositories without a member.
func describe(comps []*Component, areas []*Area, l outlang.Lang) {
	labels := []struct{ basis, label string }{{BasisRoute, pick(l, "by the API path's first segment", "API 경로 첫 마디")},
		{BasisHTTP, pick(l, "joined by http", "http 로 이어진")}, {BasisRepo, pick(l, "by repository name", "저장소 이름")},
		{BasisPin, pick(l, "placed by a person", "사람이 고른")}}
	for _, a := range areas {
		roles, srcs, bases := map[string]int{}, map[string]bool{}, map[string]int{}
		for _, c := range comps {
			if c.AreaID == a.ID {
				roles[c.Role]++
				srcs[c.SourceID] = true
				bases[c.AreaBasis]++
			}
		}
		parts := []string{}
		for _, r := range sortedKeys(roles) {
			parts = append(parts, fmt.Sprintf("%s %d", strings.ToUpper(r), roles[r]))
		}
		prefix := a.basis
		for _, b := range []string{BasisToken, BasisRoute, BasisRepo} {
			if bases[b] > 0 {
				prefix = b
				break
			}
		}
		a.Rule = fmt.Sprintf(pick(l, "%s:%s (%d repositories, %s)", "%s:%s (저장소 %d곳, %s)"), prefix, a.Name, len(srcs), strings.Join(parts, "·"))
		for _, lb := range labels {
			if bases[lb.basis] > 0 {
				a.Rule += fmt.Sprintf(pick(l, " + %[2]d components %[1]s", " + %[1]s 컴포넌트 %[2]d개"), lb.label, bases[lb.basis])
			}
		}
		if a.outside > 0 {
			a.Rule += fmt.Sprintf(pick(l, " + %d repositories that call it or share its name", " + 부르거나 이름이 같은 저장소 %d곳"), a.outside)
		}
	}
}
