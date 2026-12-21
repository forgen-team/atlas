package ask

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// The trace stops at the file whose http call reaches the route: an API
// client (apis/desk.ts#postReceiptV2) says nothing about what people type.
// The screen is a few calls further (a query hook, then the component that
// uses it), and the form is spread over the components its template nests.
const (
	screenHops    = 3   // calls climbed from the API client to a component
	screenRoots   = 4   // components compared when several call the client
	screenFiles   = 4   // component files of the chosen screen quoted
	screenDefs    = 30  // script definitions one file quotes for its template
	screenHelpers = 2   // payload helpers quoted (선수금줄분할 …)
	screenWidget  = 5   // screens using a component above which it is a widget, not a feature's form
	screenMax     = 140 // lines one screen file quotes at most
	screenFanout  = 40  // callers read per hop
	// a chain of functions named with the question's words (a save hook of
	// the feature) climbs this many hops further, to this many more roots
	screenNamedHops  = 2
	screenNamedRoots = 2
	screenViaScore   = 150 // a screen reached through such a chain
	screenAlts       = 2   // other screens sending the same request kept besides the picked one (root file only)
	screenEntryMax   = 4   // files opening a screen (its template users) listed
)

// screen is a component file of the form and the lines it is quoted by.
type screen struct {
	id     int64
	snap   string
	path   string
	lines  []string
	nums   []int
	hook   int      // line using the API hook (root only)
	vmods  int      // v-model bindings its parent passes it
	caller int      // index of the http caller it was reached from (root only)
	tag    string   // the tag its parent's template writes it with (templateKids)
	via    int      // concept weight of the named function it was reached through (root only)
	chain  []hookAt // those named functions (root only)
	far    bool     // reached past screenHops / screenRoots through them (root only)
	wide   bool     // a widget: used by more than screenWidget screens (templateKids)
	named  int      // concept weight of its file name (screenTree of a far root)
}

// screenStep is the flow step of the screen root (above the API client).
type screenStep struct {
	step    flow.Step
	item    int
	screens []FlowScreen // the picked screen and the others sending the request ("#<item>" refs)
}

// pageDir: the file sits under a directory of pages (views/, pages/,
// screens/, app/, routes/) — the frameworks' and teams' common layout for
// screens people navigate to, as opposed to components/ parts.
func pageDir(path string) bool {
	for _, seg := range strings.Split(strings.ToLower(filepath.ToSlash(path)), "/") {
		switch seg {
		case "views", "pages", "screens", "app", "routes":
			return true
		}
	}
	return false
}

func isScreenFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".vue", ".tsx", ".jsx", ".svelte":
		return true
	}
	return false
}

// pickScreen finds the screen that sends the chain's request (from the
// http callers up call_resolved edges to the first component) and the
// components its template nests that the form's values are bound into
// (v-model), limit files at most. Of several screens it keeps the one
// quoting the most of the form, named with the question's words, and a
// page people open over a part embedded in another one's panel. A feature
// often has more than one form sending the same request (a desk's panel and
// a patient's tab): the others whose form feeds it and that score at least
// half the picked one's come back too (their root files, screenAlts at most).
func (s searcher) pickScreen(ctx context.Context, snaps map[string]string, callers []flow.Step, limit int) ([]*screen, []*screen, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	roots, err := s.screenRoots(ctx, snaps, callers)
	if err != nil || len(roots) == 0 {
		return nil, nil, err
	}
	var list []screenCand
	for _, r := range roots {
		files, err := s.screenTree(ctx, r, min(limit, screenFiles))
		if err != nil {
			return nil, nil, err
		}
		score, fed := s.screenScore(r, files)
		list = append(list, screenCand{files: files, score: score, fed: fed})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	best := list[0]
	if len(best.files) == 0 || len(best.files[0].nums) == 0 {
		return nil, nil, nil
	}
	if root := best.files[0]; root.far {
		// a large page found through the feature's named steps: its lines
		// naming the question's words, the rest of the page's form after
		root.nums = s.focusNums(root.lines, root.nums, screenMax/2)
	}
	return best.files, altScreens(best, list[1:]), nil
}

// screenScore ranks a screen root with its files: the form lines it
// quotes, the question's words in its path, a page people open over a part,
// the values its form feeds into the request — and the feature's own screen
// over a shortcut: one reached through a function named with the question's
// words, or one whose own path is so named (documentIssue/… for 서류 발급).
func (s searcher) screenScore(r *screen, files []*screen) (score, fed int) {
	for _, f := range files {
		score += len(f.nums)
	}
	_, w := matchConcepts(s.concepts, r.path)
	score += w * 10
	if r.via > 0 || w > 0 {
		score += screenViaScore // the feature's own screen, not a shortcut calling the client
	}
	if pageDir(r.path) {
		score += 200 // a page people open, not a part embedded in another one's panel
	}
	if len(files) > 0 {
		fed = formFed(files[0].lines, r.hook)
		score += fed * 50 // the form people fill sends it, not a paste or a shortcut
	}
	return score, fed
}

// focusNums keeps n of nums: the lines naming the question's words first,
// then the others in order; in line order.
func (s searcher) focusNums(lines []string, nums []int, n int) []int {
	if len(nums) <= n {
		return nums
	}
	var named, rest []int
	for _, l := range nums {
		if l >= 1 && l <= len(lines) {
			if _, w := matchConcepts(s.concepts, lines[l-1]); w > 0 {
				named = append(named, l)
				continue
			}
		}
		rest = append(rest, l)
	}
	out := append(named[:min(len(named), n)], rest[:min(len(rest), n-min(len(named), n))]...)
	sort.Ints(out)
	return out
}

// screenCand is a screen root with its files and score (pickScreen).
type screenCand struct {
	files []*screen
	score int
	fed   int // values the form feeds into the request (formFed)
}

// altScreens are the roots of the other candidates (score order) that are
// forms of their own: a form feeds the request, it quotes lines, it scores
// at least half the picked screen, and it is not one of the picked screen's
// files.
func altScreens(best screenCand, rest []screenCand) []*screen {
	in := map[int64]bool{}
	for _, f := range best.files {
		in[f.id] = true
	}
	var out []*screen
	for _, c := range rest {
		if len(out) >= screenAlts {
			break
		}
		if c.fed == 0 || len(c.files) == 0 || len(c.files[0].nums) == 0 || c.score*2 < best.score || in[c.files[0].id] {
			continue
		}
		in[c.files[0].id] = true
		out = append(out, c.files[0])
	}
	return out
}

// screenItems adds one lines item per file of the picked screen: inputs,
// labels, buttons, the conditions they show under, the defaults and
// handlers they bind, and in the root the payload it sends. A payload
// helper the root calls (a row splitter) is quoted too, budget items in all.
func (s searcher) screenItems(ctx context.Context, items *[]Item, byPlace map[string]int, snaps map[string]string, files, alts []*screen, budget int, matched []string) (*screenStep, error) {
	if len(files) == 0 || budget <= 0 {
		return nil, nil
	}
	// the other screens take one item each (their root), the picked one keeps one at least
	alts = alts[:min(len(alts), budget-1)]
	files = files[:min(len(files), budget-len(alts))]
	root := files[0]
	out := &screenStep{item: -1}
	for i, f := range files {
		idx, err := s.linesItem(ctx, items, byPlace, f.snap, f.path, f.lines, f.nums, matched)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			out.item = idx
		}
	}
	main, err := s.flowScreen(ctx, snaps, root, out.item)
	if err != nil {
		return nil, err
	}
	main.Main = true
	out.screens = append(out.screens, main)
	for _, a := range alts {
		idx, err := s.linesItem(ctx, items, byPlace, a.snap, a.path, a.lines, a.nums, matched)
		if err != nil {
			return nil, err
		}
		fs, err := s.flowScreen(ctx, snaps, a, idx)
		if err != nil {
			return nil, err
		}
		out.screens = append(out.screens, fs)
	}
	if room := budget - len(files) - len(alts); room > 0 {
		if err := s.payloadHelpers(ctx, items, byPlace, root, min(screenHelpers, room), matched); err != nil {
			return nil, err
		}
	}
	src := sourceOf(snaps, root.snap)
	out.step = flow.Step{ID: "s0", Kind: "screen", Label: filepath.Base(root.path), Sub: root.path + ":" + strconv.Itoa(max(root.hook, 1)), Source: src, Impact: src + ":" + root.path}
	return out, nil
}

// flowScreen is a screen root as the pack shows it, with the files opening it.
func (s searcher) flowScreen(ctx context.Context, snaps map[string]string, sc *screen, item int) (FlowScreen, error) {
	src := sourceOf(snaps, sc.snap)
	fs := FlowScreen{Label: filepath.Base(sc.path), Sub: sc.path + ":" + strconv.Itoa(max(sc.hook, 1)), Source: src, Target: src + ":" + sc.path}
	if item >= 0 {
		fs.Ref = "#" + strconv.Itoa(item)
	}
	var err error
	fs.Entries, err = s.screenEntries(ctx, sc.id)
	return fs, err
}

// screenEntries are the files whose template uses the screen (the panel,
// tab or page people open it from): tests and fixtures left out, pages
// first, screenEntryMax at most.
func (s searcher) screenEntries(ctx context.Context, fileID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT f.path FROM edges e JOIN files f ON f.id = e.from_file
		WHERE e.to_file = ? AND e.kind = 'import' AND json_extract(e.detail_json, '$.form') = 'template' AND f.excluded_reason IS NULL
		ORDER BY f.path`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if !filerole.Noise(filerole.Of(p)) {
			out = append(out, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entryOrder(out), nil
}

// entryOrder puts pages (views/, pages/ …) before parts and keeps screenEntryMax.
func entryOrder(paths []string) []string {
	sort.SliceStable(paths, func(i, j int) bool { return pageDir(paths[i]) && !pageDir(paths[j]) })
	return paths[:min(len(paths), screenEntryMax)]
}

// sourceOf is the source name of a snapshot ("" when none).
func sourceOf(snaps map[string]string, snap string) string {
	for name, id := range snaps {
		if id == snap {
			return name
		}
	}
	return ""
}

// screenRoots climbs from the http callers' functions to the components that call them.
func (s searcher) screenRoots(ctx context.Context, snaps map[string]string, callers []flow.Step) ([]*screen, error) {
	var out []*screen
	seen := map[int64]bool{}
	named := 0 // roots reached through a function named with the question's words
	for ci, c := range callers {
		snap := snaps[c.Source]
		path, at, ok := strings.Cut(c.Sub, ":")
		line, err := strconv.Atoi(at)
		if snap == "" || !ok || err != nil {
			continue
		}
		fileID, err := s.fileID(ctx, snap, path)
		if err != nil || fileID == 0 {
			return out, err
		}
		if isScreenFile(path) {
			if !seen[fileID] {
				seen[fileID] = true
				out = append(out, &screen{id: fileID, snap: snap, path: path, hook: line, caller: ci})
			}
			continue
		}
		sym, err := s.symbolIDAt(ctx, fileID, line)
		if err != nil {
			return nil, err
		}
		frontier := []climb{{symbol: sym}}
		visited := map[int64]bool{sym: true}
		for hop := 0; len(frontier) > 0; hop++ {
			// past the usual hops and roots only a chain named with the
			// question's words climbs on (use수리저장요청 → use수리저장 → the board)
			if hop >= screenHops || len(out) >= screenRoots {
				frontier = slices.DeleteFunc(frontier, func(c climb) bool { return c.via == 0 })
				if hop >= screenHops+screenNamedHops || named >= screenNamedRoots || len(frontier) == 0 {
					break
				}
			}
			syms := make([]int64, len(frontier))
			from := map[int64]climb{}
			for i, c := range frontier {
				syms[i] = c.symbol
				from[c.symbol] = c
			}
			ups, err := s.callersOfFrom(ctx, syms)
			if err != nil {
				return nil, err
			}
			frontier = nil
			for _, u := range ups {
				if u.snap != snap || filerole.Noise(filerole.Of(u.path)) {
					continue
				}
				up := from[u.to]
				v := up.via
				if isScreenFile(u.path) {
					if seen[u.file] {
						continue
					}
					if len(out) < screenRoots || (v > 0 && named < screenNamedRoots) {
						seen[u.file] = true
						far := hop >= screenHops || len(out) >= screenRoots
						out = append(out, &screen{id: u.file, snap: snap, path: u.path, hook: u.line, caller: ci, via: v, chain: up.chain, far: far && v > 0})
						if v > 0 {
							named++
						}
					}
					continue
				}
				next := u.symbol
				if next == 0 {
					if next, err = s.symbolIDAt(ctx, u.file, u.line); err != nil {
						return nil, err
					}
				}
				if next != 0 && !visited[next] {
					visited[next] = true
					_, w := matchConcepts(s.concepts, u.name)
					chain := up.chain
					if w > 0 {
						chain = append(slices.Clip(chain), hookAt{aroundFile{u.file, u.snap, u.path}, u.line, u.name})
					}
					frontier = append(frontier, climb{symbol: next, via: max(v, w), chain: chain})
				}
			}
		}
	}
	return out, nil
}

// climb is a function the screen search climbs from and the concept weight
// of the most named function on its way up (0: none named).
type climb struct {
	symbol int64
	via    int
	chain  []hookAt // the named functions on the way (outermost last)
}

type upCall struct {
	file, symbol int64
	line         int
	path, snap   string
	name         string // the calling function's name ("" at file level, callersOfFrom)
}

// upCallKinds are the call edges a climb from a function to its callers
// follows: resolved calls, and calls of an object property holding the
// function (schema.printApiFunction(p) — the extractor's name-only property
// edges). A bare name only matched by name is not a caller to climb through.
const upCallKinds = `(e.kind = 'call_resolved' OR (e.kind = 'call_name_only' AND json_extract(e.detail_json, '$.property') = 1))`

// callersOf are the resolved calls of the symbols (where, in which function).
func (s searcher) callersOf(ctx context.Context, symbols []int64) ([]upCall, error) {
	args := make([]any, len(symbols))
	for i, id := range symbols {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.from_file, COALESCE(e.from_symbol, 0), COALESCE(e.site_line, 0), f.path, f.snapshot_id
		FROM edges e JOIN files f ON f.id = e.from_file
		WHERE `+upCallKinds+` AND e.to_symbol IN (`+placeholders(len(args))+`) AND f.excluded_reason IS NULL
		ORDER BY f.path, e.site_line LIMIT ?`, append(args, screenFanout)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []upCall
	for rows.Next() {
		var u upCall
		if err := rows.Scan(&u.file, &u.symbol, &u.line, &u.path, &u.snap); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// callersOfFrom is callersOf with the calling function's name and the
// symbol each call reaches.
func (s searcher) callersOfFrom(ctx context.Context, symbols []int64) ([]upEdge, error) {
	args := make([]any, len(symbols))
	for i, id := range symbols {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.from_file, COALESCE(e.from_symbol, 0), COALESCE(e.site_line, 0), f.path, f.snapshot_id,
			COALESCE(fs.name, ''), e.to_symbol
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols fs ON fs.id = e.from_symbol
		WHERE `+upCallKinds+` AND e.to_symbol IN (`+placeholders(len(args))+`) AND f.excluded_reason IS NULL
		ORDER BY f.path, e.site_line LIMIT ?`, append(args, screenFanout)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []upEdge
	for rows.Next() {
		var u upEdge
		if err := rows.Scan(&u.file, &u.symbol, &u.line, &u.path, &u.snap, &u.name, &u.to); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s searcher) fileID(ctx context.Context, snap, path string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM files WHERE snapshot_id = ? AND path = ?`, snap, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// symbolIDAt is the innermost symbol of the file holding line (0: none).
func (s searcher) symbolIDAt(ctx context.Context, fileID int64, line int) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE file_id = ? AND start_line <= ? AND end_line >= ?
		ORDER BY end_line - start_line, id LIMIT 1`, fileID, line, line).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// screenTree is the root and the nested components the form's values are
// bound into, the more bindings first (a component taking ten v-models is
// the form; one taking a dialog's open flag is not), up to limit files.
func (s searcher) screenTree(ctx context.Context, root *screen, limit int) ([]*screen, error) {
	content, err := evidence.FileContent(ctx, s.db, root.snap, root.path)
	if errors.Is(err, evidence.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root.lines = strings.Split(content, "\n")
	root.nums = screenLines(root.lines, root.hook)
	files := []*screen{root}
	seen := map[int64]bool{root.id: true}
	var cands []*screen
	grow := func(parent *screen) error {
		kids, err := s.templateKids(ctx, parent, false)
		if err != nil {
			return err
		}
		for _, k := range kids {
			if seen[k.id] || !s.treeKid(root, k) {
				continue
			}
			seen[k.id] = true
			cands = append(cands, k)
		}
		return nil
	}
	if err := grow(root); err != nil {
		return nil, err
	}
	for len(files) < limit && len(cands) > 0 {
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].named != cands[j].named {
				return cands[i].named > cands[j].named
			}
			return cands[i].vmods > cands[j].vmods
		})
		k := cands[0]
		cands = cands[1:]
		content, err := evidence.FileContent(ctx, s.db, k.snap, k.path)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		k.lines = strings.Split(content, "\n")
		if k.nums = screenLines(k.lines, 0); len(k.nums) == 0 {
			continue
		}
		files = append(files, k)
		if err := grow(k); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// templateKids are the components parent's template uses, each with the
// v-model bindings parent passes it. Shared submodules (a design system's
// inputs) and components many screens use (a combobox, a date picker, a
// treeKid says whether part k of root's tree is the screen's form: one
// it binds values into (v-model), or under a far root (pickScreen, a large
// page doing much else) one named with the question's words (견적 → the
// board's QuotationV2 section) — k.named is set to that weight.
func (s searcher) treeKid(root, k *screen) bool {
	if !root.far {
		return k.vmods > 0
	}
	_, k.named = matchConcepts(s.concepts, filepath.Base(k.path))
	return k.named > 0
}

// download dialog) are widgets, not the feature's form.
func (s searcher) templateKids(ctx context.Context, parent *screen, widgets bool) ([]*screen, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.path, COALESCE(json_extract(e.detail_json, '$.tag'), ''),
		(SELECT COUNT(DISTINCT u.from_file) FROM edges u WHERE u.to_file = f.id AND u.kind = 'import' AND json_extract(u.detail_json, '$.form') = 'template')
		FROM edges e JOIN files f ON f.id = e.to_file
		WHERE e.from_file = ? AND e.kind = 'import' AND json_extract(e.detail_json, '$.form') = 'template' AND f.excluded_reason IS NULL
		ORDER BY e.site_line, f.id`, parent.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*screen
	for rows.Next() {
		var k screen
		var tag string
		var users int
		if err := rows.Scan(&k.id, &k.path, &tag, &users); err != nil {
			return nil, err
		}
		if strings.Contains(k.path, "submodules/") || strings.Contains(k.path, "node_modules/") || !isScreenFile(k.path) || tag == "" || users > screenWidget && !widgets {
			continue
		}
		k.snap, k.tag, k.wide = parent.snap, tag, users > screenWidget
		k.vmods = bindingsTo(parent.lines, tag)
		out = append(out, &k)
	}
	return out, rows.Err()
}

// bindingsTo counts the v-model attributes on the elements of tag that
// carry a value of the form: a dialog's v-model:open (whether it shows) is
// not one.
func bindingsTo(lines []string, tag string) int {
	open := regexp.MustCompile(`<` + regexp.QuoteMeta(tag) + `(?:\s|/?>|$)`)
	n := 0
	for i := 0; i < len(lines); i++ {
		if !open.MatchString(lines[i]) {
			continue
		}
		for j := i; j < len(lines) && j < i+60; j++ {
			for _, m := range vModelArg.FindAllStringSubmatch(lines[j], -1) {
				if !shownOnly.MatchString(m[1]) && !shownOnly.MatchString(m[2]) {
					n++
				}
			}
			if tagCloses(lines[j]) {
				break
			}
		}
	}
	return n
}

var (
	// vModelArg is a v-model with its argument and the bound expression.
	vModelArg = regexp.MustCompile(`\bv-model(?::([\p{L}\p{N}_-]+))?\s*=\s*"([^"]*)"`)
	// shownOnly names whether a part shows (open, visible, isDialogOpen), not a value.
	shownOnly = regexp.MustCompile(`(?i)^(?:open|opened|visible|show|shown|expanded|collapsed)$|(?:open|visible|shown|expanded)$`)
)

// tagCloses: the line ends an opening tag ("…>" or "…/>", not an arrow "=>").
func tagCloses(l string) bool {
	t := strings.TrimSpace(l)
	return strings.HasSuffix(t, ">") && !strings.HasSuffix(t, "=>")
}

var (
	tplOpen      = regexp.MustCompile(`^\s*<template\b`)
	tplClose     = regexp.MustCompile(`^</template>\s*$`)
	elemOpen     = regexp.MustCompile(`^\s*<[\p{L}][\p{L}\p{N}_.:-]*`)
	vModel       = regexp.MustCompile(`\bv-model(?::[\p{L}\p{N}_-]+)?\s*=\s*"([^"]*)"`)
	vEvent       = regexp.MustCompile(`(?:^|\s)@([\p{L}\p{N}_:.-]+)\s*=\s*"([^"]*)"`)
	vCond        = regexp.MustCompile(`(?:^|\s)v-(?:if|else-if|show)\s*=\s*"([^"]*)"|(?:^|\s)v-else(?:\s|>|$)`)
	vLimit       = regexp.MustCompile(`(?:^|\s):?(?:placeholder|disabled|max|min|maxlength|min-date|max-date|min-date-tooltip|required|items|options)\s*=\s*"([^"]*)"`)
	staticText   = regexp.MustCompile(`^\s*<[\p{L}][\p{L}\p{N}_.:-]*(?:\s[^>]*)?>([^<>{}]*\p{L}[^<>{}]*)</[\p{L}][\p{L}\p{N}_.:-]*>\s*$`)
	plainText    = regexp.MustCompile(`^\s*[^<>{}="'=:;()\[\]@#]*\p{L}[^<>{}="'=:;()\[\]@#]*$`)
	noiseEvent   = regexp.MustCompile(`(?i)mouse|pointer|focus|blur|key|scroll|highlight|hover|drag|wheel|touch|resize|animation|transition`)
	identWord    = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]*`)
	scriptDef    = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var|(?:async\s+)?function)\s+([\p{L}_$][\p{L}\p{N}_$]*)`)
	defineModelL = regexp.MustCompile(`\bdefineModel\b`)
	hookAlias    = regexp.MustCompile(`\b(?:mutateAsync|mutate)\s*:\s*([\p{L}_$][\p{L}\p{N}_$]*)|\bconst\s+\{\s*(mutateAsync|mutate)\s*[,}]|\bconst\s+([\p{L}_$][\p{L}\p{N}_$]*)\s*=\s*use`)
	callArg      = regexp.MustCompile(`\(\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*[,)]`)
)

// jsWords are not names a template binds.
var jsWords = map[string]bool{"true": true, "false": true, "null": true, "undefined": true, "props": true, "emit": true, "$event": true,
	"value": true, "length": true, "if": true, "else": true, "return": true, "const": true, "let": true, "new": true, "typeof": true, "in": true, "of": true}

// screenLines are the lines a component is quoted by: in its template the
// inputs (v-model), buttons and other actions (@click …), the labels and
// texts people read, the conditions they show under and the limits put on
// them; in its script the models it takes (defineModel) and the definitions
// those template lines bind (a default ref('실장'), a list of choices, a
// click handler) with the first line of their comment; for the root (hook >
// 0) the API hook, the call that sends and the payload it builds.
func screenLines(lines []string, hook int) []int {
	var inputs, more, defs, notes lineSet
	inTpl, inComment := false, false
	tplStart, tplEnd := 0, 0
	bound := map[string]bool{}
	var names []string
	bind := func(expr string) {
		for _, w := range identWord.FindAllString(expr, -1) {
			if !jsWords[w] && !bound[w] {
				bound[w] = true
				names = append(names, w)
			}
		}
	}
	texts := map[string]bool{}
	once := func(ls *lineSet, i int) {
		if i < 1 {
			return
		}
		t := strings.TrimSpace(lines[i-1])
		if !texts[t] {
			texts[t] = true
			ls.add(i)
		}
	}
	tagOf := func(i int) int {
		for j := i; j >= max(1, i-25); j-- {
			if elemOpen.MatchString(lines[j-1]) {
				return j
			}
		}
		return 0
	}
	for i := 1; i <= len(lines); i++ {
		l := lines[i-1]
		if !inTpl {
			if tplOpen.MatchString(l) && tplStart == 0 {
				inTpl, tplStart = true, i
			}
			continue
		}
		if tplClose.MatchString(l) {
			inTpl, tplEnd = false, i
			continue
		}
		if inComment || strings.Contains(l, "<!--") {
			inComment = !strings.Contains(l, "-->")
			continue
		}
		if m := vModel.FindStringSubmatch(l); m != nil {
			inputs.add(tagOf(i), i)
			bind(m[1])
			continue
		}
		if m := vEvent.FindStringSubmatch(l); m != nil && !noiseEvent.MatchString(m[1]) {
			once(&inputs, tagOf(i))
			inputs.add(i)
			bind(m[2])
			// a button's words follow its opening tag
			for j := i + 1; j <= min(i+6, len(lines)); j++ {
				if t := strings.TrimSpace(lines[j-1]); plainText.MatchString(lines[j-1]) && t != "" {
					once(&inputs, j)
					break
				} else if staticText.MatchString(lines[j-1]) {
					once(&inputs, j)
					break
				}
			}
			continue
		}
		switch {
		case staticText.MatchString(l):
			once(&inputs, i)
		case vCond.MatchString(l):
			if m := vCond.FindStringSubmatch(l); m != nil {
				bind(m[1])
			}
			once(&more, i)
		case vLimit.MatchString(l):
			if m := vLimit.FindStringSubmatch(l); m != nil && strings.HasPrefix(strings.TrimSpace(l), ":") {
				bind(m[1])
			}
			once(&more, i)
		}
	}
	if tplStart == 0 && !isVue(lines) {
		return nil // not a template component
	}
	inScript := func(i int) bool { return i < tplStart || (tplEnd > 0 && i > tplEnd) }
	// the root: the hook, the call that sends and the payload it builds
	if hook > 0 && hook <= len(lines) {
		inputs.add(hook)
		payloadLines(&inputs, lines, hook, inScript)
	}
	for i := 1; i <= len(lines); i++ {
		if inScript(i) && defineModelL.MatchString(lines[i-1]) {
			defs.add(i)
		}
	}
	defAt := map[string]int{}
	for i := 1; i <= len(lines); i++ {
		if !inScript(i) {
			continue
		}
		if m := scriptDef.FindStringSubmatch(lines[i-1]); m != nil {
			if _, ok := defAt[m[1]]; !ok {
				defAt[m[1]] = i
			}
		}
	}
	n := 0
	for _, name := range names {
		i, ok := defAt[name]
		if !ok || n >= screenDefs {
			continue
		}
		n++
		defs.add(i)
		commentAbove(&notes, lines, i, 1)
		// a short literal (the list of choices) is quoted whole
		if t := strings.TrimSpace(lines[i-1]); strings.HasSuffix(t, "[") || strings.HasSuffix(t, "{") {
			if e := blockEnd(lines, i, len(lines)); e-i <= 12 {
				for k := i + 1; k <= e; k++ {
					notes.add(k)
				}
			}
		}
	}
	// what is bound comes before the conditions it shows under, and a name's
	// definition before its comment and its literal
	var ls lineSet
	ls.add(inputs.order...)
	ls.add(defs.order...)
	ls.add(more.order...)
	ls.add(notes.order...)
	return ls.sorted(screenMax)
}

func isVue(lines []string) bool {
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "<script") {
			return true
		}
	}
	return false
}

// payloadLines adds, from the hook line's alias (mutateAsync: uploadPaymentData),
// the lines calling it and the object literal it is called with, and the
// lines assigning the names that object uses (const 결제정보 = 선수금줄분할(…)).
func payloadLines(ls *lineSet, lines []string, hook int, inScript func(int) bool) {
	var aliases []string
	// the destructuring may sit above the hook call it wraps onto
	for i := hook; i >= max(1, hook-2) && len(aliases) == 0; i-- {
		for _, m := range hookAlias.FindAllStringSubmatch(lines[i-1], -1) {
			for _, g := range m[1:] {
				if g != "" {
					aliases = append(aliases, g)
					ls.add(i)
				}
			}
		}
	}
	for _, a := range aliases {
		call := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$.])` + regexp.QuoteMeta(a) + `\s*\(`)
		for i := hook + 1; i <= len(lines); i++ {
			if !inScript(i) || !call.MatchString(lines[i-1]) {
				continue
			}
			ls.add(i)
			loc := call.FindStringIndex(lines[i-1])
			m := callArg.FindStringSubmatch(lines[i-1][loc[1]-1:])
			if m == nil {
				continue
			}
			def := regexp.MustCompile(`^\s*(?:const|let|var)\s+` + regexp.QuoteMeta(m[1]) + `(?:[^\p{L}\p{N}_$]|$)`)
			for j := i - 1; j > hook; j-- {
				if !def.MatchString(lines[j-1]) {
					continue
				}
				ls.add(j)
				e := j
				if t := strings.TrimSpace(lines[j-1]); strings.HasSuffix(t, "{") || strings.HasSuffix(t, "[") {
					e = min(blockEnd(lines, j, i), j+40)
				}
				used := map[string]bool{}
				// const payload = createPayload(): the builder of the same file is the payload
				if b := builderCall.FindStringSubmatch(lines[j-1]); b != nil && e == j {
					if at := defLine(lines, b[1]); at > 0 && at != j {
						ls.add(at)
						end := min(blockEnd(lines, at, len(lines)), at+60)
						for k := at + 1; k <= end; k++ {
							if !lineComment.MatchString(lines[k-1]) {
								ls.add(k)
							}
						}
					}
				}
				for k := j + 1; k <= e; k++ {
					if !lineComment.MatchString(lines[k-1]) {
						ls.add(k)
					}
					for _, w := range identWord.FindAllString(lines[k-1], -1) {
						used[w] = true
					}
				}
				// the names the payload is built from, assigned above it
				for k := j - 1; k > hook && k > j-300; k-- {
					if d := scriptDef.FindStringSubmatch(lines[k-1]); d != nil && used[d[1]] && strings.Contains(lines[k-1], "(") {
						ls.add(k)
						used[d[1]] = false
					}
				}
				break
			}
		}
	}
}

// formFed is how many names the screen's template binds with v-model its
// request payload reads: a form people fill sends it, while a screen
// re-sending a copied record (a paste in a calendar) binds none.
func formFed(lines []string, hook int) int {
	if hook <= 0 || hook > len(lines) {
		return 0
	}
	models := map[string]bool{}
	for _, l := range lines {
		for _, m := range vModelArg.FindAllStringSubmatch(l, -1) {
			if w := identWord.FindString(m[2]); w != "" && !jsWords[w] {
				models[w] = true
			}
		}
	}
	var ls lineSet
	payloadLines(&ls, lines, hook, func(int) bool { return true })
	fed := map[string]bool{}
	for _, n := range ls.order {
		for _, w := range identWord.FindAllString(lines[n-1], -1) {
			if models[w] {
				fed[w] = true
			}
		}
	}
	return len(fed)
}

// payloadHelpers quotes the functions of other files the root calls on the
// payload's assigned lines (a splitter turning one screen row into server rows).
func (s searcher) payloadHelpers(ctx context.Context, items *[]Item, byPlace map[string]int, root *screen, limit int, matched []string) error {
	if limit <= 0 || root.hook <= 0 {
		return nil
	}
	var at lineSet
	payloadLines(&at, root.lines, root.hook, func(int) bool { return true })
	sites := map[int]bool{}
	for _, n := range at.order {
		if n != root.hook && scriptDef.MatchString(root.lines[n-1]) {
			sites[n] = true
		}
	}
	if len(sites) == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(e.site_line, 0), f.path, y.start_line, y.end_line
		FROM edges e JOIN symbols y ON y.id = e.to_symbol JOIN files f ON f.id = y.file_id
		WHERE e.from_file = ? AND e.kind = 'call_resolved' AND f.id <> ? ORDER BY e.site_line, y.id`, root.id, root.id)
	if err != nil {
		return err
	}
	type helper struct {
		path       string
		start, end int
	}
	var found []helper
	for rows.Next() {
		var site, start, end int
		var path string
		if err := rows.Scan(&site, &path, &start, &end); err != nil {
			rows.Close()
			return err
		}
		if sites[site] && !isScreenFile(path) && !filerole.Noise(filerole.Of(path)) {
			found = append(found, helper{path, start, end})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range found[:min(len(found), limit)] {
		content, err := evidence.FileContent(ctx, s.db, root.snap, h.path)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		lines := strings.Split(content, "\n")
		start := h.start
		for start > 1 && lineComment.MatchString(lines[start-2]) {
			start-- // its doc comment says what it is for
		}
		end := min(h.end, h.start+12, len(lines))
		place := root.snap + ":" + h.path + ":" + strconv.Itoa(start)
		if _, ok := byPlace[place]; ok {
			continue
		}
		ev, ok, err := s.codeSpan(ctx, root.snap, h.path, start, end, "")
		if err != nil {
			return err
		}
		if ok {
			byPlace[place] = len(*items)
			*items = append(*items, Item{Source: SourceFlow, Score: flowScore - len(*items), Matched: matched, Evidence: ev})
		}
	}
	return nil
}

// builderCall is an assignment from a call with no argument object (const payload = createPayload()).
var builderCall = regexp.MustCompile(`=\s*(?:await\s+)?([\p{L}_$][\p{L}\p{N}_$]*)\s*\([^{}]*\)\s*;?\s*$`)

// defLine is the line defining name in lines (const name = / function name), 0 when none.
func defLine(lines []string, name string) int {
	def := regexp.MustCompile(`^\s*(?:export\s+)?(?:(?:const|let|var)\s+` + regexp.QuoteMeta(name) + `\s*[=:]|(?:async\s+)?function\s+` + regexp.QuoteMeta(name) + `\s*[(<])`)
	for i, l := range lines {
		if def.MatchString(l) {
			return i + 1
		}
	}
	return 0
}
