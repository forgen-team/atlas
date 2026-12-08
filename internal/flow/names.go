package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Human-written names and screen actions of journeys (atlas.md §3-7-5): a
// journey's business name comes from the words people wrote in the code —
// the client route title, the menu entry of the screen's path or the
// screen's heading, and the text of the button that starts it.

type menuLabel struct {
	label, group string
}

// parentHops is how far up the template tree (parent component → child)
// a component looks for a named screen it is drawn on.
const parentHops = 4

// action is a screen action (ui_actions) bound to a function by name.
type action struct {
	line         int
	event, label string
	sym          int64
}

// Action is a button (or form) that starts a journey.
type Action struct {
	Label string `json:"label"` // button text ("" = none found)
	Line  int    `json:"line"`
	Event string `json:"event"` // click | submit | press
}

// Journey kinds.
const (
	KindAction   = "action"   // a button's handler (버튼 하나)
	KindFunction = "function" // a screen function that calls http (load on open …)
)

func (ix *index) loadLabels(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT l.file_id, l.kind, COALESCE(l.path, ''), l.label, COALESCE(l.grp, '') FROM ui_labels l
		JOIN files f ON f.id = l.file_id WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY l.file_id, l.line, l.id`)
	if err != nil {
		return fmt.Errorf("flow labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var kind, p, label, group string
		if err := rows.Scan(&fid, &kind, &p, &label, &group); err != nil {
			return err
		}
		if ix.files[fid] == nil {
			continue
		}
		switch kind {
		case "menu":
			// first entry wins, but a sub-menu entry beats its group sharing the path
			if m, ok := ix.menus[menuKey(p)]; !ok || m.group == "" && group != "" {
				ix.menus[menuKey(p)] = menuLabel{label: label, group: group}
			}
		case "heading":
			if _, ok := ix.headings[fid]; !ok {
				ix.headings[fid] = label
			}
		}
	}
	return rows.Err()
}

func menuKey(p string) string {
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// loadParents reads the template edges (a component tag in an SFC → the
// component's file) as child → parents.
func (ix *index) loadParents(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT e.from_file, COALESCE(e.to_file, 0) FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND e.kind = 'import' AND e.certainty = 'static'
		AND json_extract(e.detail_json, '$.form') = 'template' ORDER BY e.id`)
	if err != nil {
		return fmt.Errorf("flow template edges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var from, to int64
		if err := rows.Scan(&from, &to); err != nil {
			return err
		}
		if from != to && ix.files[from] != nil && ix.files[to] != nil && !slices.Contains(ix.parents[to], from) {
			ix.parents[to] = append(ix.parents[to], from)
		}
	}
	return rows.Err()
}

func (ix *index) loadActions(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT a.file_id, a.line, a.event, COALESCE(a.label, ''), a.symbol FROM ui_actions a
		JOIN files f ON f.id = a.file_id WHERE f.snapshot_id IN (`+latestExtracted+`) AND a.bound = 'name' ORDER BY a.file_id, a.line, a.id`)
	if err != nil {
		return fmt.Errorf("flow actions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var a action
		if err := rows.Scan(&fid, &a.line, &a.event, &a.label, &a.sym); err != nil {
			return err
		}
		if ix.files[fid] != nil && ix.symbols[a.sym] != nil {
			ix.actions[fid] = append(ix.actions[fid], a)
		}
	}
	return rows.Err()
}

// screenName is the human-written name of the screen a file draws: its own
// name (ownName), else the one name of the nearest named screens it is drawn
// on (template tags, up to parentHops; own = false). Two different names at
// the same distance give none.
func (ix *index) screenName(fid int64, paths map[int64]string) (name, group string, own bool) {
	if n, g := ix.ownName(fid, paths[fid]); n != "" {
		return n, g, true
	}
	seen := map[int64]bool{fid: true}
	level := []int64{fid}
	for hop := 0; hop < parentHops && len(level) > 0; hop++ {
		var next []int64
		found := map[string]string{}
		for _, f := range level {
			for _, p := range ix.parents[f] {
				if seen[p] {
					continue
				}
				seen[p] = true
				next = append(next, p)
				if n, g := ix.ownName(p, paths[p]); n != "" {
					found[n] = g
				}
			}
		}
		if len(found) == 1 {
			for n, g := range found {
				return n, g, false
			}
		}
		if len(found) > 1 {
			return "", "", false
		}
		level = next
	}
	return "", "", false
}

// ownName is the human-written name of a screen file itself: the title of
// a client route that registers it, else the menu entry of its path, else
// its heading ("" = none).
func (ix *index) ownName(fid int64, clientPath string) (name, group string) {
	if r := ix.titled[fid]; r != nil { // built once in finish: this runs for every screen and its parents
		return r.title, ix.menus[menuKey(r.path)].group
	}
	if m, ok := ix.menus[menuKey(clientPath)]; ok && clientPath != "" {
		return m.label, m.group
	}
	return ix.headings[fid], ""
}

// symActions are the actions of a file bound to sym, in line order.
func (ix *index) symActions(fid, sym int64) []Action {
	var out []Action
	for _, a := range ix.actions[fid] {
		if a.sym == sym {
			out = append(out, Action{Label: a.label, Line: a.line, Event: a.event})
		}
	}
	return out
}

// humanName composes a journey's business name from people's words:
// "<screen> › <button>", the button alone, or the screen alone when it is
// the screen's only journey ("" = none; the model names it).
func humanName(screen string, actions []Action, only bool) string {
	button := ""
	for _, a := range actions {
		if a.Label != "" {
			button = a.Label
			break
		}
	}
	switch {
	case screen != "" && button != "" && screen != button:
		return screen + " › " + button
	case button != "":
		return button
	case only:
		return screen
	}
	return ""
}

// absorb folds the function journeys of one screen file that only button
// handlers reach into the first button journey that reaches them: a
// journey is one button (버튼 → 처리 함수 → HTTP). A function called at the
// file's top level (on open, onMounted …) or by another function of the
// file stays its own journey. The folded ids become aliases of the button
// journey (옛 id → 새 id).
func (ix *index) absorb(fid int64, list []JourneyStart) []JourneyStart {
	actionSyms := map[int64]bool{}
	for _, j := range list {
		if j.Kind == KindAction {
			actionSyms[j.sym] = true
		}
	}
	if len(actionSyms) == 0 {
		return list
	}
	callers := ix.fileCallers(fid)
	top := map[int64]bool{}
	for _, s := range ix.fileCalls[fid] {
		top[s] = true
	}
	folded := map[int64]bool{}
	for changed := true; changed; {
		changed = false
		for _, j := range list {
			if j.Kind == KindAction || folded[j.sym] || top[j.sym] || len(callers[j.sym]) == 0 {
				continue
			}
			if !slices.ContainsFunc(callers[j.sym], func(c int64) bool { return !actionSyms[c] && !folded[c] }) {
				folded[j.sym], changed = true, true
			}
		}
	}
	return ix.foldInto(list, folded)
}

// fileCallers maps each symbol of the file to the file's symbols calling it.
func (ix *index) fileCallers(fid int64) map[int64][]int64 {
	out := map[int64][]int64{}
	for _, s := range ix.fileSyms[fid] {
		for _, to := range ix.calls[s] {
			if to != s && ix.symbols[to] != nil && ix.symbols[to].fileID == fid {
				out[to] = append(out[to], s)
			}
		}
	}
	return out
}

// foldInto drops the folded journeys, adding each id to the first button
// journey whose reach (screenHops calls) holds its function.
func (ix *index) foldInto(list []JourneyStart, folded map[int64]bool) []JourneyStart {
	if len(folded) == 0 {
		return list
	}
	var out []JourneyStart
	for _, j := range list {
		if !folded[j.sym] {
			out = append(out, j)
		}
	}
	for _, j := range list {
		if !folded[j.sym] {
			continue
		}
		i := slices.IndexFunc(out, func(a JourneyStart) bool { return a.Kind == KindAction && ix.reaches(a.sym, j.sym, screenHops) })
		if i < 0 {
			out = append(out, j) // reached only beyond screenHops: keep it
			continue
		}
		out[i].Aliases = append(out[i].Aliases, j.ID)
	}
	slices.SortStableFunc(out, func(a, b JourneyStart) int { return a.Line - b.Line })
	return out
}

// reaches reports whether from calls to within hops calls.
func (ix *index) reaches(from, to int64, hops int) bool {
	seen := map[int64]bool{from: true}
	frontier := []int64{from}
	for hop := 0; hop < hops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, c := range ix.calls[s] {
				if c == to {
					return true
				}
				if !seen[c] {
					seen[c] = true
					next = append(next, c)
				}
			}
		}
		frontier = next
	}
	return false
}

// leadsOn reports whether a function's callees reach http or a table use
// within hops calls: the walk stopped there although the chain goes on.
func (ix *index) leadsOn(sym int64, hops int) bool {
	seen := map[int64]bool{sym: true}
	frontier := []int64{sym}
	for hop := 0; hop < hops && len(frontier) > 0 && len(seen) < reachCap; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, c := range ix.calls[s] {
				if seen[c] {
					continue
				}
				if len(ix.httpBySym[c]) > 0 || len(ix.dbBySym[c]) > 0 {
					return true
				}
				seen[c] = true
				next = append(next, c)
			}
		}
		frontier = next
	}
	return false
}

// Branch is a condition inside a function of a journey's chain
// (branch_points): an if, a guard (if … return / throw) or a switch.
type Branch struct {
	Node     string `json:"node"` // trace step id of the function
	Kind     string `json:"kind"` // if | guard | switch
	Cond     string `json:"cond"`
	Location string `json:"location"` // "<source>/<path>:<line>"
}

// branchMax is how many branch conditions one journey carries.
const branchMax = 30

// branches reads the branch conditions of the chain's functions and
// handlers (not repeats), in chain order.
func (ix *index) branches(ctx context.Context, db *sql.DB, tr Trace) ([]Branch, error) {
	var syms []int64
	node := map[int64]string{}
	for _, s := range tr.Steps {
		if s.Repeat || (s.Kind != "function" && s.Kind != "handler") || !strings.HasPrefix(s.Ref, "s") {
			continue
		}
		if sym := atoi(s.Ref[1:]); ix.symbols[sym] != nil && node[sym] == "" {
			node[sym] = s.ID
			syms = append(syms, sym)
		}
	}
	out := []Branch{}
	if len(syms) == 0 {
		return out, nil
	}
	ids, err := json.Marshal(syms)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT symbol, line, kind, cond FROM branch_points WHERE symbol IN (SELECT value FROM json_each(?)) ORDER BY symbol, line, id`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("journey branches: %w", err)
	}
	defer rows.Close()
	bySym := map[int64][]Branch{}
	for rows.Next() {
		var sym int64
		var line int
		var b Branch
		if err := rows.Scan(&sym, &line, &b.Kind, &b.Cond); err != nil {
			return nil, err
		}
		f := ix.files[ix.symbols[sym].fileID]
		b.Node, b.Location = node[sym], fmt.Sprintf("%s/%s:%d", ix.sourceName(f.sourceID), f.path, line)
		bySym[sym] = append(bySym[sym], b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, sym := range syms {
		out = append(out, bySym[sym]...)
	}
	return out[:min(len(out), branchMax)], nil
}
