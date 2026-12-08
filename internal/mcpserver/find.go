package mcpserver

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/terms"
)

// latestSnapshots are the latest done snapshot of each source with a current
// code index (the same set the extract queries read).
const latestSnapshots = `SELECT s.id FROM snapshots s JOIN extract_runs r ON r.snapshot_id = s.id
	WHERE s.status = 'done' AND r.version = '` + extract.Version + `' AND s.id = (SELECT s2.id FROM snapshots s2
	WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// maxTerms bounds the search words of one query (the query and its synonyms).
const maxTerms = 16

var findKinds = []string{"file", "symbol", "api", "table", "area"}

type findInput struct {
	Query string   `json:"query" jsonschema:"What to find: part of a file path, a function or class name, an API path, a DB table name, or a business word (e.g. payment, booking; Korean words such as 결제 work too)"`
	Kinds []string `json:"kinds,omitempty" jsonschema:"Kinds to find (file, symbol, api, table, area). Empty: all"`
	common
}

type fileHit struct {
	File string `json:"file"`
	Test bool   `json:"test,omitempty"`
}

type symbolHit struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Lines    string `json:"lines"`
}

type apiHit struct {
	Route   string `json:"route"` // METHOD path
	Kind    string `json:"kind"`  // server | client (front-end router)
	Handler string `json:"handler,omitempty"`
	File    string `json:"file"`
	Callers int    `json:"callers"`
}

type tableHit struct {
	Name  string `json:"name"`
	File  string `json:"file"`
	Users int    `json:"users"`
}

type areaHit struct {
	Name       string     `json:"name"`
	Confirmed  bool       `json:"confirmed"`
	Matched    string     `json:"matched"` // area | component
	Components []compHint `json:"components"`
}

type compHint struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}

type findOutput struct {
	header
	Query  string           `json:"query"`
	Terms  []string         `json:"terms"`
	Files  *list[fileHit]   `json:"files,omitempty"`
	Symbol *list[symbolHit] `json:"symbols,omitempty"`
	APIs   *list[apiHit]    `json:"apis,omitempty"`
	Tables *list[tableHit]  `json:"tables,omitempty"`
	Areas  *list[areaHit]   `json:"areas,omitempty"`
}

func (s *Server) addFindCode() {
	t := readOnlyTool("find_code", "Find code",
		"Finds files, symbols (functions/classes), APIs (routes), DB tables and business areas by name. Korean business words are widened to code names (e.g. 결제 → payment) through term cards and the dictionary. A location is \"repository:path[:line]\".")
	mcp.AddTool(s.mcp, t, func(ctx context.Context, _ *mcp.CallToolRequest, in findInput) (*mcp.CallToolResult, any, error) {
		res, err := s.findCode(ctx, in)
		if err != nil {
			return failure(err), nil, nil
		}
		return res, nil, nil
	})
}

func (s *Server) findCode(ctx context.Context, in findInput) (*mcp.CallToolResult, error) {
	q := strings.TrimSpace(in.Query)
	if q == "" {
		return nil, errors.New("query is empty")
	}
	kinds := map[string]bool{}
	for _, k := range in.Kinds {
		if !slices.Contains(findKinds, k) {
			return nil, fmt.Errorf("kinds must be one of %s: %q", strings.Join(findKinds, ", "), k)
		}
		kinds[k] = true
	}
	want := func(k string) bool { return len(kinds) == 0 || kinds[k] }
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	terms, err := searchTerms(ctx, h.db, q)
	if err != nil {
		return nil, err
	}
	var all struct {
		files   []fileHit
		symbols []symbolHit
		apis    []apiHit
		tables  []tableHit
		areas   []areaHit
	}
	if want("file") {
		if all.files, err = findFiles(ctx, h.db, terms); err != nil {
			return nil, err
		}
	}
	if want("symbol") {
		if all.symbols, err = findSymbols(ctx, h.db, terms); err != nil {
			return nil, err
		}
	}
	if want("api") {
		if all.apis, err = findAPIs(ctx, h.db, terms); err != nil {
			return nil, err
		}
	}
	if want("table") {
		if all.tables, err = findTables(ctx, h.db, terms); err != nil {
			return nil, err
		}
	}
	if want("area") {
		if all.areas, err = findAreas(ctx, h.db, terms); err != nil {
			return nil, err
		}
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		out := findOutput{header: h.header(ctx), Query: q, Terms: terms}
		var parts []string
		add := func(name string, total int) { parts = append(parts, fmt.Sprintf("%s %d", name, total)) }
		if want("file") {
			l := topN(all.files, n)
			out.Files = &l
			add("files", l.Total)
		}
		if want("symbol") {
			l := topN(all.symbols, n)
			out.Symbol = &l
			add("symbols", l.Total)
		}
		if want("api") {
			l := topN(all.apis, n)
			out.APIs = &l
			add("API", l.Total)
		}
		if want("table") {
			l := topN(all.tables, n)
			out.Tables = &l
			add("tables", l.Total)
		}
		if want("area") {
			l := topN(all.areas, n)
			out.Areas = &l
			add("areas", l.Total)
		}
		sum := fmt.Sprintf("Find '%s' (%s): %s — top %d of each list", q, strings.Join(terms, ", "), strings.Join(parts, " · "), n)
		return rendered{summary: sum, body: out}, nil
	})
}

// searchTerms are the lower-cased query and the code names its words map to
// — the same expansion the question pack uses (internal/terms: term cards,
// document glosses, the built-in dictionary, identifier spellings).
func searchTerms(ctx context.Context, db *sql.DB, q string) ([]string, error) {
	out := []string{strings.ToLower(q)}
	x, err := terms.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	// Take the concepts' terms in turns, so a cut at maxTerms keeps some of each.
	lists := [][]string{}
	for _, c := range x.Concepts(q) {
		lists = append(lists, append([]string{c.Key}, c.Terms...))
	}
	for i := 0; len(out) < maxTerms; i++ {
		more := false
		for _, l := range lists {
			if i >= len(l) {
				continue
			}
			more = true
			if t := strings.ToLower(strings.TrimSpace(l[i])); len([]rune(t)) >= 2 && !slices.Contains(out, t) && len(out) < maxTerms {
				out = append(out, t)
			}
		}
		if !more {
			break
		}
	}
	return out, nil
}

func matchesAny(terms []string, texts ...string) bool {
	for _, x := range texts {
		x = strings.ToLower(x)
		for _, t := range terms {
			if strings.Contains(x, t) {
				return true
			}
		}
	}
	return false
}

func findFiles(ctx context.Context, db *sql.DB, terms []string) ([]fileHit, error) {
	var conds []string
	var args []any
	for _, t := range terms {
		conds, args = append(conds, "instr(lower(f.path), ?) > 0"), append(args, t)
	}
	rows, err := db.QueryContext(ctx, `SELECT f.path, src.name FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+latestSnapshots+`) AND (`+strings.Join(conds, " OR ")+`) ORDER BY length(f.path), f.path LIMIT 2000`, args...)
	if err != nil {
		return nil, fmt.Errorf("find files: %w", err)
	}
	defer rows.Close()
	out := []fileHit{}
	for rows.Next() {
		var path, source string
		if err := rows.Scan(&path, &source); err != nil {
			return nil, err
		}
		out = append(out, fileHit{File: where(source, path, 0), Test: filerole.Noise(filerole.Of(path))})
	}
	slices.SortStableFunc(out, func(a, b fileHit) int { // implementation files first
		if a.Test != b.Test {
			if a.Test {
				return 1
			}
			return -1
		}
		return 0
	})
	return out, rows.Err()
}

func findSymbols(ctx context.Context, db *sql.DB, terms []string) ([]symbolHit, error) {
	seen := map[int64]bool{}
	var found []extract.SymbolInfo
	for _, t := range terms {
		list, err := extract.Symbols(ctx, db, t, "", 200)
		if err != nil {
			return nil, err
		}
		for _, sy := range list {
			if !seen[sy.ID] {
				seen[sy.ID] = true
				found = append(found, sy)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b extract.SymbolInfo) int {
		return cmp.Or(cmp.Compare(boolInt(filerole.Noise(filerole.Of(a.File.Path))), boolInt(filerole.Noise(filerole.Of(b.File.Path)))),
			cmp.Compare(boolInt(!a.Exported), boolInt(!b.Exported)), cmp.Compare(len(a.Name), len(b.Name)), cmp.Compare(a.SymbolPath, b.SymbolPath))
	})
	out := make([]symbolHit, len(found))
	for i, sy := range found {
		out[i] = symbolHit{Name: sy.Name, Kind: sy.Kind, Location: where(sy.File.Source, sy.SymbolPath, 0), Lines: fmt.Sprintf("%d-%d", sy.StartLine, sy.EndLine)}
	}
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func findAPIs(ctx context.Context, db *sql.DB, terms []string) ([]apiHit, error) {
	routes, err := extract.Routes(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []apiHit{}
	for _, r := range routes {
		if !matchesAny(terms, r.Path, r.Handler) {
			continue
		}
		kind := "server"
		if r.Method == "" {
			kind = "client"
		}
		out = append(out, apiHit{Route: strings.TrimSpace(r.Method + " " + r.Path), Kind: kind, Handler: r.Handler, File: where(r.File.Source, r.File.Path, 0), Callers: r.Callers})
	}
	slices.SortStableFunc(out, func(a, b apiHit) int {
		return cmp.Or(cmp.Compare(boolInt(a.Kind == "client"), boolInt(b.Kind == "client")), cmp.Compare(b.Callers, a.Callers))
	})
	return out, nil
}

func findTables(ctx context.Context, db *sql.DB, terms []string) ([]tableHit, error) {
	tables, err := extract.Tables(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []tableHit{}
	for _, t := range tables {
		if matchesAny(terms, t.Name) {
			out = append(out, tableHit{Name: t.Name, File: where(t.File.Source, t.File.Path, t.Line), Users: t.Users})
		}
	}
	slices.SortStableFunc(out, func(a, b tableHit) int { return cmp.Compare(b.Users, a.Users) })
	return out, nil
}

// findAreas matches business areas by their name or the name of one of their components.
func findAreas(ctx context.Context, db *sql.DB, terms []string) ([]areaHit, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.id, a.name, a.confirmed, COALESCE(c.name, ''),
		COALESCE((SELECT group_concat(src.name || ':' || cf.path_prefix, char(10)) FROM component_files cf JOIN sources src ON src.id = cf.source_id
			WHERE cf.component_id = c.id), '')
		FROM areas a LEFT JOIN components c ON c.area_id = a.id ORDER BY a.name, a.id, c.name`)
	if err != nil {
		return nil, fmt.Errorf("find areas: %w", err)
	}
	defer rows.Close()
	byID := map[string]*areaHit{}
	var order []string
	for rows.Next() {
		var id, name, comp, paths string
		var confirmed bool
		if err := rows.Scan(&id, &name, &confirmed, &comp, &paths); err != nil {
			return nil, err
		}
		a := byID[id]
		if a == nil {
			a = &areaHit{Name: name, Confirmed: confirmed, Components: []compHint{}}
			if matchesAny(terms, name) {
				a.Matched = "area"
			}
			byID[id] = a
			order = append(order, id)
		}
		if comp == "" {
			continue
		}
		hit := matchesAny(terms, comp, paths)
		if hit && a.Matched == "" {
			a.Matched = "component"
		}
		if hit || a.Matched == "area" {
			a.Components = append(a.Components, compHint{Name: comp, Paths: splitLines(paths)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []areaHit{}
	for _, id := range order {
		if a := byID[id]; a.Matched != "" {
			a.Components = a.Components[:min(len(a.Components), 8)]
			out = append(out, *a)
		}
	}
	slices.SortStableFunc(out, func(a, b areaHit) int { return cmp.Compare(boolInt(a.Matched != "area"), boolInt(b.Matched != "area")) })
	return out, nil
}

func splitLines(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}
