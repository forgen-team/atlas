package impact

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// What the answer to a question needs besides the backward walk: the parts a
// reached screen renders, the shared code the changed code calls together
// with many others, and the forks the change has to settle first. None of
// them is "broken by the change" the way a walked node is, so they are kept
// apart from Nodes and scored by nothing.

// SharedUse is code the changed code calls that other code calls too (a
// common helper the change leans on): a change to what it gets reaches every
// other caller as well.
type SharedUse struct {
	Node     Node   `json:"node"`
	Callers  int    `json:"callers"`  // other calling symbols (the changed files left out)
	Reached  int    `json:"reached"`  // of them, in files of the shown result (Nodes)
	Examples []Node `json:"examples"` // a few of them, distinct files, reached ones first
}

// Fork is a choice the change has to settle before it is built, from code
// that already decides it for an existing case.
type Fork struct {
	// Kind: ForkValueBranch (the changed code calls a predicate that singles
	// out one value — the precedent of a value with a branch, and a table, of
	// its own) or ForkRewrite (rows the changed code inserts are rewritten
	// elsewhere — whether new rows fall under those rewrites is open).
	Kind    string `json:"kind"`
	Subject string `json:"subject"` // the predicate's name, or the table
	Nodes   []Node `json:"nodes"`
}

// Fork kinds.
const (
	ForkValueBranch = "value_branch"
	ForkRewrite     = "rewrite"
)

// Limits of the side lists [추정 — 첫 실측 뒤 조정].
const (
	partsMax       = 12 // screen parts kept
	partsPerScreen = 3  // parts one screen gives a level
	partsFanIn     = 3  // a child rendered by more screens than this is a shared widget, not a part
	partsLevels    = 2  // parts of parts
	sharedUseMin   = 3  // other callers that make a callee shared
	sharedUseKept  = 4
	sharedExamples = 3
	forkNodes      = 3
	forksKept      = 4
)

// screenParts lists the components the reached screens render in their
// templates (a payment screen's calculator): the reverse walk never reaches a
// child, yet it shows what the change shows. Only children few screens render
// are parts; widgets rendered everywhere are not. A screen gives at most
// partsPerScreen parts a level, the ones named most like the screen first
// (ShopOrderPaymentCheckOut → …CheckOutFooter before a shared side panel),
// and the screens take turns, so one screen with many panels does not fill
// the list.
func (w *walker) screenParts(nodes []Node) ([]Node, error) {
	out := []Node{}
	seen := map[int64]bool{}
	root := map[string]string{} // part or screen id → the reached screen's path
	var frontier []Node
	for _, n := range nodes {
		if !strings.HasSuffix(n.Path, ".vue") || seen[n.FileID] || n.Test {
			continue
		}
		seen[n.FileID], root[n.ID] = true, n.Path
		frontier = append(frontier, n)
	}
	for level := 0; level < partsLevels && len(frontier) > 0 && len(out) < partsMax; level++ {
		lists := make([][]Node, len(frontier))
		for i, screen := range frontier {
			children, err := w.templateChildren(screen.FileID)
			if err != nil {
				return nil, err
			}
			screenRoot := root[screen.ID]
			sort.SliceStable(children, func(a, b int) bool {
				sa, sb := nameShare(children[a].path, screenRoot), nameShare(children[b].path, screenRoot)
				if sa != sb {
					return sa > sb
				}
				return children[a].fanIn < children[b].fanIn
			})
			for _, c := range children {
				if len(lists[i]) >= partsPerScreen {
					break
				}
				if seen[c.file] || c.fanIn > partsFanIn {
					continue
				}
				seen[c.file] = true
				m, err := w.makeNode(c.file, c.sym)
				if err != nil {
					return nil, err
				}
				if _, known := w.nodes[m.ID]; known || m.Test {
					continue
				}
				m.Depth = screen.Depth + 1
				m.Via = &Via{From: screen.ID, Kind: "template", Certainty: "static", Line: c.line, Detail: c.tag, Cross: m.SourceID != screen.SourceID}
				root[m.ID] = screenRoot
				lists[i] = append(lists[i], m)
			}
		}
		var next []Node
		for round := 0; round < partsPerScreen && len(out) < partsMax; round++ {
			for _, list := range lists {
				if round < len(list) && len(out) < partsMax {
					out, next = append(out, list[round]), append(next, list[round])
				}
			}
		}
		frontier = next
	}
	return out, nil
}

type templateChild struct {
	file, sym int64
	path      string
	line      int
	tag       string
	fanIn     int
}

// templateChildren are the components file renders in its template, with
// how many files render each.
func (w *walker) templateChildren(file int64) ([]templateChild, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT e.to_file, COALESCE(e.to_symbol, 0), tf.path, MIN(COALESCE(e.site_line, 0)), COALESCE(json_extract(e.detail_json, '$.tag'), ''),
		(SELECT COUNT(DISTINCT u.from_file) FROM edges u JOIN files uf ON uf.id = u.from_file WHERE u.to_file = e.to_file AND u.kind = 'import'
			AND json_extract(u.detail_json, '$.form') = 'template' AND uf.snapshot_id IN (`+w.in+`))
		FROM edges e JOIN files tf ON tf.id = e.to_file WHERE e.from_file = ? AND e.kind = 'import' AND e.to_file IS NOT NULL AND json_extract(e.detail_json, '$.form') = 'template'
		GROUP BY e.to_file ORDER BY MIN(e.id)`, append(append([]any{}, w.snaps...), file)...)
	if err != nil {
		return nil, fmt.Errorf("template children of file %d: %w", file, err)
	}
	defer rows.Close()
	var out []templateChild
	for rows.Next() {
		var c templateChild
		if err := rows.Scan(&c.file, &c.sym, &c.path, &c.line, &c.tag, &c.fanIn); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// sharedUses finds, among the functions the changed code calls (uses), the
// ones other code calls too: at least sharedUseMin other callers, no more
// than the common-vocabulary cap. A helper whose callers sit on the change's
// own paths (their files are in the shown result, not folded) is what the change leans on with
// them; one called from everywhere else (a logger, a channel) says little —
// so they rank by reached callers and their share, and one with none is left out.
func (w *walker) sharedUses(nodes, uses []Node) ([]SharedUse, error) {
	limit, err := w.tableUserCap()
	if err != nil {
		return nil, err
	}
	seedFiles, reached := map[int64]bool{}, map[int64]bool{}
	for id, n := range w.nodes {
		if w.seeds[id] {
			seedFiles[n.FileID] = true
		}
	}
	for _, n := range nodes {
		reached[n.FileID] = true
	}
	out := []SharedUse{}
	for _, u := range uses {
		if u.SymbolID == 0 || u.Via == nil || !strings.HasPrefix(u.Via.Kind, "call") || !callable[u.SymbolKind] {
			continue
		}
		callers, err := w.callersOf(u.SymbolID, seedFiles)
		if err != nil {
			return nil, err
		}
		if len(callers) < sharedUseMin || limit > 0 && len(callers) > limit {
			continue
		}
		s := SharedUse{Node: u, Callers: len(callers), Examples: []Node{}}
		sort.SliceStable(callers, func(i, j int) bool { return reached[callers[i][0]] && !reached[callers[j][0]] })
		files := map[int64]bool{}
		for _, c := range callers {
			if reached[c[0]] {
				s.Reached++
			}
			if len(s.Examples) >= sharedExamples || files[c[0]] {
				continue
			}
			m, err := w.makeNode(c[0], c[1])
			if err != nil {
				return nil, err
			}
			if m.Test {
				continue
			}
			files[m.FileID] = true
			m.Depth, m.Via = 1, &Via{From: u.ID, Kind: "call_resolved", Certainty: "static", Cross: m.SourceID != u.SourceID}
			s.Examples = append(s.Examples, m)
		}
		if s.Reached > 0 {
			out = append(out, s)
		}
	}
	// reached × share of reached: many callers on the change's paths, and
	// few elsewhere (a channel helper with 13 of 38 ranks below a ledger
	// helper with 10 of 12).
	weight := func(s SharedUse) float64 { return float64(s.Reached*s.Reached) / float64(s.Callers) }
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := weight(out[i]), weight(out[j]); a != b {
			return a > b
		}
		return out[i].Callers > out[j].Callers
	})
	if len(out) > sharedUseKept {
		out = out[:sharedUseKept]
	}
	return out, nil
}

// callable are the symbol kinds whose callers share behaviour (not a type,
// nor a class whose name every importer writes).
var callable = map[string]bool{"function": true, "method": true, "const": true}

// callersOf lists the symbols calling sym outside skip files, first edge first.
func (w *walker) callersOf(sym int64, skip map[int64]bool) ([][2]int64, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT e.from_file, e.from_symbol FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+w.in+`) AND e.to_symbol = ? AND e.kind IN ('call_resolved','call_name_only') AND e.from_symbol IS NOT NULL
		GROUP BY e.from_symbol ORDER BY MIN(e.id)`, append(append([]any{}, w.snaps...), sym)...)
	if err != nil {
		return nil, fmt.Errorf("callers of symbol %d: %w", sym, err)
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var c [2]int64
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			return nil, err
		}
		if !skip[c[0]] {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// predicateName is a function that singles out one case: isX, hasX (X not a
// lower-case word, so "issue" or "hash" are not predicates).
var predicateName = regexp.MustCompile(`^(is|has)[^a-z_]`)

// forks finds what the change has to settle first:
//   - ForkValueBranch: the changed code calls a predicate (is선수금결제수단):
//     an existing value has its own branch — and, when code of the
//     predicate's file the change also calls writes a table, its own table.
//     A new value faces the same choice.
//   - ForkRewrite: other code updates rows of a table the changed code
//     inserts into (공제 recalculations of 수금상세): whether new rows fall
//     under those rewrites is open. Updaters in another component than the
//     change come first (those are the ones its author does not see).
func (w *walker) forks(uses []Node) ([]Fork, error) {
	out := []Fork{}
	byFile := map[int64][]Node{}
	for _, u := range uses {
		if u.SymbolID != 0 {
			byFile[u.FileID] = append(byFile[u.FileID], u)
		}
	}
	for _, u := range uses {
		_, name := symbolName(u)
		if u.SymbolID == 0 || !callable[u.SymbolKind] || !predicateName.MatchString(name) {
			continue
		}
		f := Fork{Kind: ForkValueBranch, Subject: name, Nodes: []Node{u}}
		for _, m := range byFile[u.FileID] {
			if len(f.Nodes) >= forkNodes {
				break
			}
			if m.ID == u.ID {
				continue
			}
			tables, err := w.writtenTables("from_symbol", m.SymbolID, "'insert','update'")
			if err != nil {
				return nil, err
			}
			if len(tables) > 0 {
				m.Via = &Via{From: m.Via.From, Kind: "db", Certainty: "string_match", Detail: "insert/update " + strings.Join(tables, ", ")}
				f.Nodes = append(f.Nodes, m)
			}
		}
		out = append(out, f)
	}
	rewrites, err := w.rewriteForks()
	if err != nil {
		return nil, err
	}
	out = append(out, rewrites...)
	if len(out) > forksKept {
		out = out[:forksKept]
	}
	return out, nil
}

// symbolName is a node's own name: the last part of its symbol path.
func symbolName(n Node) (string, string) {
	_, name, _ := strings.Cut(n.Symbol, "#")
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[:i], name[i+1:]
	}
	return "", name
}

// writtenTables are the tables code col = id writes with ops (a SQL list).
func (w *walker) writtenTables(col string, id int64, ops string) ([]string, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT json_extract(detail_json, '$.table') FROM edges WHERE kind = 'db' AND `+col+` = ?
		AND json_extract(detail_json, '$.op') IN (`+ops+`) AND json_extract(detail_json, '$.table') IS NOT NULL ORDER BY 1`, id)
	if err != nil {
		return nil, fmt.Errorf("tables written by %s %d: %w", col, id, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// rewriteForks: for each table a seed inserts into, the other code that
// updates it.
func (w *walker) rewriteForks() ([]Fork, error) {
	out := []Fork{}
	seedFiles, seedComps := map[int64]bool{}, map[string]bool{}
	tables := map[string]bool{}
	var order []string
	for _, id := range w.order {
		if !w.seeds[id] {
			continue
		}
		n := w.nodes[id]
		seedFiles[n.FileID], seedComps[n.SourceID+"|"+n.Component] = true, true
		col, arg := "from_file", n.FileID
		if n.SymbolID != 0 {
			col, arg = "from_symbol", n.SymbolID
		}
		list, err := w.writtenTables(col, arg, "'insert'")
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			if !tables[t] {
				tables[t] = true
				order = append(order, t)
			}
		}
	}
	for _, table := range order {
		updaters, err := w.tableUpdaters(table, seedFiles)
		if err != nil {
			return nil, err
		}
		sort.SliceStable(updaters, func(i, j int) bool {
			return !seedComps[updaters[i].SourceID+"|"+updaters[i].Component] && seedComps[updaters[j].SourceID+"|"+updaters[j].Component]
		})
		f := Fork{Kind: ForkRewrite, Subject: table}
		for _, m := range updaters {
			if len(f.Nodes) < forkNodes {
				f.Nodes = append(f.Nodes, m)
			}
		}
		if len(f.Nodes) > 0 {
			out = append(out, f)
		}
	}
	return out, nil
}

// tableUpdaters are the code symbols outside skip files that update table.
func (w *walker) tableUpdaters(table string, skip map[int64]bool) ([]Node, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT e.from_file, e.from_symbol, MIN(COALESCE(e.site_line, 0)), MIN(e.certainty) FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+w.in+`) AND e.kind = 'db' AND e.from_symbol IS NOT NULL AND json_extract(e.detail_json, '$.table') = ?
		AND json_extract(e.detail_json, '$.op') = 'update' GROUP BY e.from_symbol ORDER BY MIN(e.id)`, append(append([]any{}, w.snaps...), table)...)
	if err != nil {
		return nil, fmt.Errorf("updaters of table %s: %w", table, err)
	}
	type row struct {
		file, sym int64
		line      int
		certainty string
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.file, &r.sym, &r.line, &r.certainty); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Node{}
	for _, r := range list {
		if skip[r.file] {
			continue
		}
		m, err := w.makeNode(r.file, r.sym)
		if err != nil {
			return nil, err
		}
		if m.Test {
			continue
		}
		m.Via = &Via{Kind: "db", Certainty: r.certainty, Line: r.line, Detail: "update " + table}
		out = append(out, m)
	}
	return out, nil
}
