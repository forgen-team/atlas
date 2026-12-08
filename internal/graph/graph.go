// Package graph groups code files into components and builds the component
// graph and the map reads (design §3 S3, §5.3 "컴포넌트 묶기", §10 S6).
//
// Grouping is deterministic, per repository (latest extracted snapshot):
//   - source roots (src, app) and container folders (views, features,
//     pages, screens, modules, domains, apps, packages, submodules) are
//     opened: each subfolder is a unit; files directly in them form a rest
//     component;
//   - a submodule folder is its own component; every component of a
//     repository another one uses as a submodule is marked submodule:<repo>;
//   - a unit with more than MaxFiles code files is split into its
//     subfolders (judged the same way), the rest stays with the unit;
//   - a unit with fewer than MinFiles files joins the component it shares
//     most import edges with (import density, ≥ MergeShare), else the rest
//     component of its parent;
//   - a flat route folder (routes, controllers, …) is split by route prefix
//     when its files serve two or more prefixes.
//
// File edges (import, call, http, db, submodule) are lifted to component
// edges with counts per kind and certainty. Each component gets its
// routes, tables, entry points, top owners, risk counts and unseen counts
// (stored in components.detail_json), area candidates are made from path
// tokens two repositories share, route path words, the repository's name and
// http edges (people's pins and confirmed areas stay), one extracted system
// card per component is kept in sync, and the relation view's materials are
// stored (flow.StoreRelation). A rerun replaces the analysis rows and
// keeps the ids (hashes of repository and rule key).
package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/outlang"
)

// JobKind is the jobs.kind of a graph job (one workspace).
const JobKind = graphjob.Kind

// Version is the grouping rules' version (job input hash).
// 2: file roles and noise components (no area for tests, generated code, doc repositories).
// 3: area rules — route path word, http majority through API modules, repository name, people's pins.
// 4: one full-stack repository's screen and API folders of a word make an area; a folder with its own server routes is not noise.
const Version = "4"

// Result is what a graph run reports.
type Result struct {
	SnapshotGroup string         `json:"snapshotGroup"`
	Sources       []SourceCount  `json:"sources"`
	Components    int            `json:"components"`
	Kinds         map[string]int `json:"kinds"`
	Areas         int            `json:"areas"`
	AreaMembers   int            `json:"areaMembers"`
	Edges         int            `json:"edges"`
	Cards         CardStats      `json:"cards"`
	// RuleAreas: policy cards given the area of their code evidence (cards.LinkAreas).
	RuleAreas  cards.AreaLinks `json:"ruleAreas"`
	DurationMS int64           `json:"durationMs"`
}

// SourceCount is one repository's component count and size spread.
type SourceCount struct {
	Source     string `json:"source"`
	Role       string `json:"role"`
	Files      int    `json:"files"`
	Components int    `json:"components"`
	MinFiles   int    `json:"minFiles"`
	MedFiles   int    `json:"medianFiles"`
	MaxFiles   int    `json:"maxFiles"`
}

// Run rebuilds the workspace's components, areas, component edges and system cards.
func Run(ctx context.Context, db *sql.DB, workspaceID string, now time.Time) (Result, error) {
	started := time.Now()
	in, err := loadInputs(ctx, db)
	if err != nil {
		return Result{}, err
	}
	if len(in.snaps) == 0 {
		return Result{}, errors.New("no extracted snapshot: run atlas extract first")
	}
	if in.lang, err = outlang.Load(ctx, db); err != nil {
		return Result{}, err
	}
	if _, err := filerole.Sync(ctx, db); err != nil {
		return Result{}, err
	}
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		return Result{}, err
	}
	comps, fileComp := buildComponents(in, nf)
	cedges := liftEdges(in, fileComp)
	if err := fillDetails(ctx, db, in, comps, fileComp, cedges, now); err != nil {
		return Result{}, err
	}
	kept, err := loadDecisions(ctx, db)
	if err != nil {
		return Result{}, err
	}
	// noise components (tests, generated code, doc repositories) take no
	// area of their own and are no evidence; a context asking for the noise
	// keeps the grouping before that rule. A person's pin still places them.
	var areaComps, pinOnly []*Component
	for _, c := range comps {
		switch {
		case filerole.IncludeNoise(ctx) || c.Noise == "" && nf.RepoRole(c.SourceID) == filerole.RepoCode:
			areaComps = append(areaComps, c)
		case kept.pins[c.ID] != "":
			pinOnly = append(pinOnly, c)
		}
	}
	areas := groupAreas(areaComps, pinOnly, cedges, viaCalls(in, fileComp), kept, in.lang)
	res := summarize(in, comps, areas, cedges)
	if err := write(ctx, db, workspaceID, res.SnapshotGroup, comps, areas, cedges, res); err != nil {
		return Result{}, err
	}
	if res.Cards, err = syncSystemCards(ctx, db, workspaceID, comps, in.lang); err != nil {
		return Result{}, err
	}
	if res.RuleAreas, err = cards.LinkAreas(ctx, db); err != nil {
		return Result{}, err
	}
	res.DurationMS = time.Since(started).Milliseconds()
	raw, err := json.Marshal(res)
	if err != nil {
		return res, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE graph_runs SET result_json = ? WHERE workspace_id = ?`, string(raw), workspaceID); err != nil {
		return res, err
	}
	// the relation view's materials, for the data this run just finished
	return res, flow.StoreRelation(ctx, db)
}

func fillDetails(ctx context.Context, db *sql.DB, in *inputs, comps []*Component, fileComp map[int64]*Component, cedges map[edgeKey]int, now time.Time) error {
	setDeps(comps, cedges)
	setRoutes(in, fileComp)
	if err := setTables(ctx, db, in, fileComp); err != nil {
		return err
	}
	if err := setHTTPCalls(ctx, db, in, fileComp); err != nil {
		return err
	}
	if err := setEntrypoints(ctx, db, in, fileComp); err != nil {
		return err
	}
	px := newPathIndex(in, fileComp)
	routeEntrypoints(comps, px)
	if err := setPeople(ctx, db, px, now); err != nil {
		return err
	}
	if err := setRisk(ctx, db, px); err != nil {
		return err
	}
	if err := setShallow(ctx, db, comps); err != nil {
		return err
	}
	return setUnseen(ctx, db, fileComp)
}

func summarize(in *inputs, comps []*Component, areas []*Area, cedges map[edgeKey]int) Result {
	ids := make([]string, 0, len(in.snaps))
	for _, s := range in.snaps {
		ids = append(ids, s.id)
	}
	res := Result{SnapshotGroup: strings.Join(ids, ","), Components: len(comps), Kinds: map[string]int{}, Areas: len(areas)}
	sizes := map[string][]int{}
	roles := sourceRoles(in)
	for _, c := range comps {
		res.Kinds[c.Kind]++
		sizes[c.SourceID] = append(sizes[c.SourceID], c.Files)
		if c.AreaID != "" {
			res.AreaMembers++
		}
	}
	pairs := map[[2]string]bool{}
	for k := range cedges {
		pairs[[2]string{k.from, k.to}] = true
	}
	res.Edges = len(pairs)
	for _, s := range in.snaps {
		res.Sources = append(res.Sources, sourceCount(s.sourceName, roles[s.sourceID], sizes[s.sourceID]))
	}
	return res
}

func sourceCount(name, role string, sizes []int) SourceCount {
	sc := SourceCount{Source: name, Role: role, Components: len(sizes)}
	if len(sizes) == 0 {
		return sc
	}
	sorted := append([]int(nil), sizes...)
	slices.Sort(sorted)
	for _, n := range sorted {
		sc.Files += n
	}
	sc.MinFiles, sc.MedFiles, sc.MaxFiles = sorted[0], sorted[len(sorted)/2], sorted[len(sorted)-1]
	return sc
}

// JobHandler runs a graph job; the jobs.Follow rules start it only once no
// snapshot or extract job of the workspace is queued or running.
func JobHandler(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	ws := job.WorkspaceID
	if ws == "" {
		return nil, errors.New("graph job needs a workspace")
	}
	return Run(ctx, db, ws, time.Now())
}
