package mcpserver

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/impact"
)

// taskPackFiles bounds the code files of the question pack that compete
// as start points of a "what I want to do" sentence.
const taskPackFiles = 5

type impactInput struct {
	Files []string `json:"files,omitempty" jsonschema:"Files or symbols to change: \"path\", \"repo:path\" or \"path#symbol\". The end of a path in the repository or an absolute path also works"`
	Task  string   `json:"task,omitempty" jsonschema:"What you want to do, in a sentence or two, in any language (e.g. change the free-shipping threshold of the cart; 장바구니의 무료 배송 기준 금액을 바꾸고 싶다). Without files the start points are picked from its words"`
	Depth int      `json:"depth,omitempty" jsonschema:"How many steps to walk back through callers (default 2, at most 6)"`
	common
}

type impactFile struct {
	File   string   `json:"file"`
	Score  float64  `json:"score"`
	Reason []string `json:"why"`
}

type impactAPI struct {
	Route   string `json:"route"`
	File    string `json:"file"`
	Callers int    `json:"callers"`
}

type impactTable struct {
	Name string   `json:"name"`
	Ops  []string `json:"ops"`           // select, insert, update, delete …
	Via  string   `json:"via,omitempty"` // db_shared: reached as another user of the same table
}

type impactArea struct {
	Name    string `json:"name"`
	Files   int    `json:"files"`             // changed and reached nodes in the area
	Changed bool   `json:"changed,omitempty"` // a changed file is in it
	// Components are the area's components on the path (names repeat across repositories).
	Components []string `json:"components"`
	More       int      `json:"moreComponents,omitempty"`
}

// areaComponents bounds the component names shown per area.
const areaComponents = 8

type impactPolicy struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Grade      string `json:"grade"`
	GradeLabel string `json:"gradeLabel"`
	Status     string `json:"status"`
	On         string `json:"on"`
}

// impactStart is one start point of a task sentence and why it was picked.
type impactStart struct {
	Seed string `json:"seed"`
	Kind string `json:"kind"` // api | table | service | lib | screen
	Why  string `json:"why"`
}

type impactPerson struct {
	Name  string  `json:"name"`
	Share float64 `json:"share"`
	Files int     `json:"files"`
}

type impactCoupled struct {
	File       string  `json:"file"`
	With       string  `json:"with"`
	Confidence float64 `json:"confidence"`
}

type impactUnseen struct {
	Kind  string `json:"kind"`
	Where string `json:"where"`
	Note  string `json:"note,omitempty"`
}

type impactOutput struct {
	header
	Seeds    []string            `json:"seeds"`
	SeedFrom string              `json:"seedFrom"` // files | task
	Start    []impactStart       `json:"startedFrom,omitempty"`
	Files    list[impactFile]    `json:"files"`
	APIs     list[impactAPI]     `json:"apis"`
	Tables   list[impactTable]   `json:"tables"`
	Areas    list[impactArea]    `json:"areas"`
	Policies list[impactPolicy]  `json:"policies"`
	Cards    list[impactPolicy]  `json:"taskCards,omitempty"`
	People   []impactPerson      `json:"people"`
	Tests    impactTests         `json:"tests"`
	Coupled  list[impactCoupled] `json:"changedTogether"`
	Unseen   impactUnseenOut     `json:"unseen"`
	Stats    impactStats         `json:"stats"`
}

type impactTests struct {
	Files    list[string] `json:"files"`
	Untested []string     `json:"untested"`
}

type impactUnseenOut struct {
	Counts map[string]int     `json:"counts"`
	Items  list[impactUnseen] `json:"items"`
	Always []string           `json:"always"`
}

type impactStats struct {
	Reached   int  `json:"reached"`
	Files     int  `json:"files"`
	Sources   int  `json:"sources"`
	Truncated bool `json:"truncated"`
}

func (s *Server) addImpact() {
	t := readOnlyTool("impact", "Impact",
		"Takes the files to change (files) or a sentence of what you want to do (task), walks the static graph back through callers, and returns the affected files, APIs, DB tables, business areas, related policy cards, people to ask, tests, files that often change together and what static analysis could not see. No AI is used.")
	mcp.AddTool(s.mcp, t, func(ctx context.Context, _ *mcp.CallToolRequest, in impactInput) (*mcp.CallToolResult, any, error) {
		res, err := s.impact(ctx, in)
		if err != nil {
			return failure(err), nil, nil
		}
		return res, nil, nil
	})
}

func (s *Server) impact(ctx context.Context, in impactInput) (*mcp.CallToolResult, error) {
	task := strings.TrimSpace(in.Task)
	if len(in.Files) == 0 && task == "" {
		return nil, errors.New("give either files or task")
	}
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	sd, err := pickSeeds(ctx, h, in, task)
	if err != nil {
		return nil, err
	}
	input, notes := sd.input, sd.notes
	g, err := impact.Analyze(ctx, h.db, input)
	if err != nil {
		return nil, err
	}
	notes = append(notes, g.Notes...)
	apis, err := apisOf(ctx, h.db, g)
	if err != nil {
		return nil, err
	}
	areas, err := areasOf(ctx, h.db, g)
	if err != nil {
		return nil, err
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		out := impactOutput{header: h.header(ctx, notes...), SeedFrom: sd.from, Seeds: nodeNames(g.Seeds), Start: sd.start,
			Files: topN(rankedFiles(g.Ranked), n), APIs: topN(apis, n), Tables: topN(tablesOf(g), n), Areas: topN(areas, n),
			Policies: topN(policiesOf(g), n), People: peopleOf(g.AskPeople),
			Tests:   impactTests{Files: topN(nodeNames(g.Tests.Files), n), Untested: g.Tests.Untested},
			Coupled: topN(coupledOf(g.Coupled), n),
			Unseen:  impactUnseenOut{Counts: g.Unseen.Counts, Items: topN(unseenOf(g.Unseen.Items), n), Always: g.Unseen.Always},
			Stats:   impactStats{Reached: g.Stats.Nodes, Files: g.Stats.Files, Sources: g.Stats.Sources, Truncated: g.Truncated}}
		if sd.cards != nil {
			out.Cards = topN(sd.cards, n)
		}
		unseen := 0
		for _, c := range g.Unseen.Counts {
			unseen += c
		}
		areaNames := make([]string, len(out.Areas.Items))
		for i, a := range out.Areas.Items {
			areaNames[i] = a.Name
		}
		sum := fmt.Sprintf("Start points %d%s → affected files %d · APIs %d · tables %d · areas %d (%s) · policy cards %d · people %d · tests %d · co-changed %d · not visible %d",
			len(g.Seeds), startKinds(sd.start), out.Files.Total, out.APIs.Total, out.Tables.Total, out.Areas.Total, strings.Join(areaNames, ", "),
			out.Policies.Total, len(out.People), out.Tests.Files.Total, out.Coupled.Total, unseen)
		if g.Truncated {
			sum += " (graph too large, truncated)"
		}
		return rendered{summary: sum, body: out}, nil
	})
}

// seeds is where an impact run starts.
type seeds struct {
	input impact.Input
	from  string         // files | task
	cards []impactPolicy // task: the cards of the sentence's evidence pack
	start []impactStart  // task: the picked start points and why
	notes []string
}

// pickSeeds resolves the given files, or picks files from the task sentence.
func pickSeeds(ctx context.Context, h *wsHandle, in impactInput, task string) (seeds, error) {
	sd := seeds{input: impact.Input{Kind: impact.KindSymbols, Depth: in.Depth}, from: "files"}
	var err error
	if len(in.Files) > 0 {
		var missed []string
		if sd.input.Targets, sd.input.FileIDs, missed, err = resolveTargets(ctx, h.db, in.Files); err != nil {
			return sd, err
		}
		for _, m := range missed {
			sd.notes = append(sd.notes, "Files not found in the latest snapshot: "+m)
		}
		if len(sd.input.Targets) == 0 && len(sd.input.FileIDs) == 0 {
			return sd, errors.New("none of the given files were found in the latest snapshot; check the paths with find_code")
		}
		return sd, nil
	}
	sd.from = "task"
	tp, err := taskPack(ctx, h.db, h.info.ID, task)
	if err != nil {
		return sd, err
	}
	sd.cards = tp.cards
	picked, err := flow.Seeds(ctx, h.db, flow.SeedQuery{Terms: tp.terms, Cards: tp.cardIDs, Files: tp.files})
	if err != nil {
		return sd, err
	}
	if len(picked) == 0 {
		return sd, fmt.Errorf("no code matched the sentence '%s'; find files with find_code and pass them as files", clip(task, 80))
	}
	titles := map[string]string{}
	for _, c := range tp.cards {
		titles[c.ID] = c.Title
	}
	for _, p := range picked {
		sd.input.Targets = append(sd.input.Targets, p.Target)
		sd.start = append(sd.start, impactStart{Seed: p.Target, Kind: p.Kind, Why: seedWhy(p, titles)})
	}
	sd.notes = append(sd.notes, "The start points are a guess from the words of the sentence (the reason is in startedFrom). If they are wrong, find them with find_code and ask again with files")
	return sd, nil
}

// kindNames are the start-point kinds in words.
var kindNames = map[string]string{flow.SeedAPI: "API", flow.SeedTable: "table", flow.SeedService: "service", flow.SeedLib: "shared library", flow.SeedScreen: "screen"}

// seedWhy says in words why a start point was picked.
func seedWhy(p flow.Seed, cardTitles map[string]string) string {
	words := "'" + strings.Join(p.Matched, "', '") + "'"
	switch p.Via {
	case flow.ViaCard:
		return fmt.Sprintf("code that policy card '%s' points to (%s)", cmp.Or(cardTitles[p.Card], p.Card), p.Label)
	case flow.ViaWiden:
		if p.Kind == flow.SeedTable {
			return fmt.Sprintf("table %s used by API %s (widened: only the screen side matched)", p.From, p.Label)
		}
		return fmt.Sprintf("API %s called by screen %s (widened: only the screen side matched)", p.From, p.Label)
	case flow.ViaPack:
		return fmt.Sprintf("words %[2]s in the content of the %[1]s file", kindNames[p.Kind], words)
	}
	where := map[string]string{flow.SeedAPI: "API path or handler", flow.SeedTable: "table name"}[p.Kind]
	if where == "" {
		where = kindNames[p.Kind] + " code name" // a function, class or rule constant
	}
	return fmt.Sprintf("words %[3]s in %[1]s %[2]s", where, p.Label, words)
}

// startKinds is " (API 2 · table 1 …)": the start points by kind, in pick order.
func startKinds(start []impactStart) string {
	if len(start) == 0 {
		return ""
	}
	n := map[string]int{}
	for _, s := range start {
		n[s.Kind]++
	}
	var parts []string
	for _, k := range flow.SeedKinds {
		if n[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", kindNames[k], n[k]))
		}
	}
	return "(" + strings.Join(parts, " · ") + ")"
}

// resolveTargets turns user paths into impact targets: "path#symbol" stays a
// target; a path is looked up in the latest snapshots exactly, then as a
// suffix in either direction ("payment/service.ts", an absolute checkout path).
func resolveTargets(ctx context.Context, db *sql.DB, in []string) (targets []string, fileIDs []int64, missed []string, err error) {
	for _, raw := range in {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if strings.Contains(t, "#") {
			targets = append(targets, t)
			continue
		}
		ids, err := lookupFile(ctx, db, t)
		if err != nil {
			return nil, nil, nil, err
		}
		if len(ids) == 0 {
			missed = append(missed, t)
		}
		fileIDs = append(fileIDs, ids...)
	}
	return targets, fileIDs, missed, nil
}

// lookupFile finds the latest files a user path names (at most 3 when only a suffix matches).
func lookupFile(ctx context.Context, db *sql.DB, p string) ([]int64, error) {
	source := ""
	if i := strings.IndexByte(p, ':'); i > 0 && !strings.ContainsAny(p[:i], "/\\") {
		source, p = p[:i], p[i+1:]
	}
	p = strings.TrimPrefix(strings.TrimPrefix(p, "./"), "/")
	rows, err := db.QueryContext(ctx, `SELECT f.id, f.path FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+latestSnapshots+`) AND (? = '' OR src.name = ? OR src.id = ?)
		AND (f.path = ? OR substr(f.path, -length(?) - 1) = '/' || ? OR substr(?, -length(f.path) - 1) = '/' || f.path)
		ORDER BY f.path = ? DESC, length(f.path), f.id LIMIT 4`, source, source, source, p, p, p, p, p, p)
	if err != nil {
		return nil, fmt.Errorf("find file %q: %w", p, err)
	}
	defer rows.Close()
	var ids []int64
	exact := false
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		if path == p {
			exact = true
		} else if exact {
			break
		}
		ids = append(ids, id)
	}
	return ids[:min(len(ids), 3)], rows.Err()
}

// dataExts hold data, not logic: a translation table or a fixture names every
// word of a sentence without being where a rule is kept.
var dataExts = map[string]bool{".json": true, ".yaml": true, ".yml": true, ".toml": true, ".csv": true, ".txt": true, ".po": true, ".properties": true}

// logicFile: a pack file that can be a start point — code, not data, and not
// a seed or fixture script.
func logicFile(p string) bool {
	if dataExts[strings.ToLower(path.Ext(p))] {
		return false
	}
	for _, dir := range strings.Split(path.Dir(p), "/") {
		switch strings.ToLower(dir) {
		case "seed", "seeds", "seeders", "fixtures", "intl", "locales", "i18n":
			return false
		}
	}
	return true
}

// taskInputs is what a task sentence's question pack gives the start-point pick.
type taskInputs struct {
	terms   []flow.SeedTerm
	files   []flow.SeedFile // code files of the pack, best first (at most taskPackFiles)
	cards   []impactPolicy  // the pack's cards, once each
	cardIDs []string
}

// taskPack builds ask's evidence pack for the sentence (no AI): its concepts
// (term cards, the dictionary and identifier spellings), the files of its
// code evidence, best first, and its cards.
func taskPack(ctx context.Context, db *sql.DB, workspaceID, task string) (taskInputs, error) {
	pack, err := ask.BuildPack(ctx, db, workspaceID, task)
	if err != nil {
		return taskInputs{}, err
	}
	tp := taskInputs{cards: []impactPolicy{}}
	for _, c := range pack.Concepts {
		w := 1
		if c.Ident {
			w = 2
		}
		tp.terms = append(tp.terms, flow.SeedTerm{Key: c.Key, Terms: c.Terms, Weight: w})
	}
	seen := map[string]bool{}
	seenCard := map[string]bool{}
	for _, it := range pack.Items {
		if it.CardID != "" && !seenCard[it.CardID] {
			seenCard[it.CardID] = true
			tp.cards = append(tp.cards, impactPolicy{ID: it.CardID, Title: it.CardTitle, Status: it.CardStatus, On: it.Label})
			tp.cardIDs = append(tp.cardIDs, it.CardID)
		}
		loc := it.Evidence.Locator
		if it.Evidence.Kind != evidence.KindCodeSpan || loc.SnapshotID == "" || len(tp.files) >= taskPackFiles || filerole.Of(loc.Path) != filerole.Code || !logicFile(loc.Path) {
			continue
		}
		key := loc.SnapshotID + "\x00" + loc.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		var id int64
		err := db.QueryRowContext(ctx, `SELECT id FROM files WHERE snapshot_id = ? AND path = ? AND snapshot_id IN (`+latestSnapshots+`)`,
			loc.SnapshotID, loc.Path).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return taskInputs{}, err
		}
		tp.files = append(tp.files, flow.SeedFile{FileID: id, Matched: it.Matched})
	}
	return tp, nil
}

func nodeNames(nodes []impact.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = where(n.Source, n.Path, 0)
		if n.Symbol != "" {
			if _, sym, ok := strings.Cut(n.Symbol, "#"); ok {
				out[i] += "#" + sym
			}
		}
	}
	return out
}

func rankedFiles(r []impact.Ranked) []impactFile {
	out := make([]impactFile, len(r))
	for i, x := range r {
		out[i] = impactFile{File: where(x.Source, x.Path, 0), Score: float64(int(x.Score*1000)) / 1000, Reason: x.Reasons}
	}
	return out
}

// allNodes are the seeds and every reached or listed node.
func allNodes(g impact.Graph) []impact.Node {
	return slices.Concat(g.Seeds, g.Nodes, g.More, g.Uses)
}

// apisOf lists the server routes defined in the changed files and the files
// one step away (deeper route files list every route of a module, unrelated ones too).
func apisOf(ctx context.Context, db *sql.DB, g impact.Graph) ([]impactAPI, error) {
	ids := map[int64]bool{}
	for _, n := range slices.Concat(g.Seeds, g.Nodes) {
		if n.Depth <= 1 {
			ids[n.FileID] = true
		}
	}
	out := []impactAPI{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids))
	for id := range ids {
		args = append(args, id)
	}
	rows, err := db.QueryContext(ctx, `SELECT r.method, r.path_pattern, f.path, src.name,
		(SELECT COUNT(*) FROM edges e WHERE e.kind = 'http' AND json_extract(e.detail_json, '$.route') = r.id)
		FROM routes r JOIN files f ON f.id = r.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE r.method IS NOT NULL AND r.file_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)
		ORDER BY src.name, r.path_pattern, r.method`, args...)
	if err != nil {
		return nil, fmt.Errorf("impact routes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var method, path, file, source string
		var callers int
		if err := rows.Scan(&method, &path, &file, &source, &callers); err != nil {
			return nil, err
		}
		out = append(out, impactAPI{Route: method + " " + path, File: where(source, file, 0), Callers: callers})
	}
	slices.SortStableFunc(out, func(a, b impactAPI) int { return cmp.Compare(b.Callers, a.Callers) })
	return out, rows.Err()
}

// tablesOf lists the DB tables on the walked db edges (detail "op table"), with their operations.
func tablesOf(g impact.Graph) []impactTable {
	idx := map[string]int{}
	out := []impactTable{}
	for _, n := range allNodes(g) {
		v := n.Via
		if v == nil || !strings.HasPrefix(v.Kind, "db") || v.Detail == "" {
			continue
		}
		op, table, ok := strings.Cut(v.Detail, " ")
		if !ok {
			op, table = "", v.Detail
		}
		i, seen := idx[table]
		if !seen {
			i, idx[table] = len(out), len(out)
			out = append(out, impactTable{Name: table, Ops: []string{}, Via: v.Kind})
		}
		t := &out[i]
		if op != "" && !slices.Contains(t.Ops, op) {
			t.Ops = append(t.Ops, op)
		}
		if v.Kind == "db" {
			t.Via = ""
		}
	}
	return out
}

// noArea groups the files whose component no business area holds.
const noArea = "(no area)"

// areasOf counts the changed and reached files per business area (by the
// file's component in its own source), the areas of the changed files first.
func areasOf(ctx context.Context, db *sql.DB, g impact.Graph) ([]impactArea, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.source_id, c.name, COALESCE(a.name, '') FROM components c LEFT JOIN areas a ON a.id = c.area_id`)
	if err != nil {
		return nil, fmt.Errorf("impact areas: %w", err)
	}
	defer rows.Close()
	areaOf := map[[2]string]string{}
	for rows.Next() {
		var src, comp, area string
		if err := rows.Scan(&src, &comp, &area); err != nil {
			return nil, err
		}
		areaOf[[2]string{src, comp}] = area
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byName := map[string]*impactArea{}
	seen := map[string]bool{}
	add := func(n impact.Node, seed bool) {
		if n.Component == "" || seen[n.ID] {
			return
		}
		seen[n.ID] = true
		name := areaOf[[2]string{n.SourceID, n.Component}]
		if name == "" {
			name = noArea
		}
		a := byName[name]
		if a == nil {
			a = &impactArea{Name: name, Components: []string{}}
			byName[name] = a
		}
		a.Files++
		a.Changed = a.Changed || seed
		if !slices.Contains(a.Components, n.Component) {
			a.Components = append(a.Components, n.Component)
		}
	}
	for _, n := range g.Seeds {
		add(n, true)
	}
	for _, n := range slices.Concat(g.Nodes, g.More) {
		add(n, false)
	}
	out := make([]impactArea, 0, len(byName))
	for _, a := range byName {
		if len(a.Components) > areaComponents {
			a.More, a.Components = len(a.Components)-areaComponents, a.Components[:areaComponents]
		}
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b impactArea) int {
		return cmp.Or(cmp.Compare(boolInt(a.Name == noArea), boolInt(b.Name == noArea)), cmp.Compare(boolInt(!a.Changed), boolInt(!b.Changed)),
			cmp.Compare(b.Files, a.Files), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// policiesOf lists the linked policy cards once each, with the node they are on by name.
func policiesOf(g impact.Graph) []impactPolicy {
	nodes := allNodes(g)
	names := map[string]string{}
	for i, name := range nodeNames(nodes) {
		names[nodes[i].ID] = name
	}
	out := []impactPolicy{}
	seen := map[string]bool{}
	for _, p := range g.Policies {
		if seen[p.CardID] {
			continue
		}
		seen[p.CardID] = true
		out = append(out, impactPolicy{ID: p.CardID, Title: p.Title, Grade: p.Grade, GradeLabel: gradeNames[p.Grade], Status: p.Status, On: cmp.Or(names[p.Node], p.Node)})
	}
	return out
}

func peopleOf(ps []impact.AskPerson) []impactPerson {
	out := make([]impactPerson, len(ps))
	for i, p := range ps {
		out[i] = impactPerson{Name: p.DisplayName, Share: p.Share, Files: p.Files}
	}
	return out
}

func coupledOf(cs []impact.Coupled) []impactCoupled {
	out := []impactCoupled{}
	for _, c := range cs {
		if !c.StaticAlso {
			out = append(out, impactCoupled{File: where(c.Source, c.Path, 0), With: c.With, Confidence: c.Confidence})
		}
	}
	return out
}

func unseenOf(items []impact.UnseenItem) []impactUnseen {
	out := make([]impactUnseen, len(items))
	for i, u := range items {
		out[i] = impactUnseen{Kind: u.Kind, Where: where(u.Source, u.Path, u.Line), Note: clip(u.Note, 120)}
	}
	return out
}
