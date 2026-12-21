package ask

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

const (
	// readerShare: a file reading the subject table that names this share of
	// its telling columns reads the stored row back as a whole (the claim
	// builder, the document, the record lookup), not one value of it
	readerShare = 0.5
	// readerMinColumns: with fewer telling columns a share of them says
	// nothing
	readerMinColumns = 6
	// readerMax: reading files listed, most columns first
	readerMax = 5
	// subjectTypeMax: type and constant files of the subject listed
	subjectTypeMax = 3
)

// storedAround lists the places around the rows the chain stores, by place
// only: the type and constant files the main function imports under the
// subject's word (the quotation types, the category codes) and the other
// code reading the subject table back (tableReaders). known holds the
// "snapshot:path" keys already in the pack; the places listed join it.
func (s searcher) storedAround(ctx context.Context, snaps map[string]string, tr flow.Trace, subject flowSubject, known map[string]bool) ([]FlowPlace, error) {
	if subject.table == "" {
		return nil, nil
	}
	sourceOf := map[string]string{}
	for name, id := range snaps {
		sourceOf[id] = name
	}
	var out []FlowPlace
	put := func(p FlowPlace) {
		k := snaps[p.Source] + ":" + p.Path
		if snaps[p.Source] == "" || known[k] {
			return
		}
		known[k] = true
		out = append(out, p)
	}
	types, err := s.subjectTypes(ctx, snaps, tr, subject.word)
	if err != nil {
		return nil, err
	}
	for _, p := range types {
		put(p)
	}
	readers, err := s.tableReaders(ctx, sourceOf, subject.table, subject.columns, known)
	if err != nil {
		return nil, err
	}
	for _, p := range readers {
		put(p)
	}
	return out, nil
}

// subjectTypes are the files of types and constants the chain's main
// function file imports by names carrying word (견적카테고리,
// 단보부속견적데이터타입 for "견적"): the shapes and codes of what it stores,
// whatever the files are called. Most such names first, subjectTypeMax at most.
func (s searcher) subjectTypes(ctx context.Context, snaps map[string]string, tr flow.Trace, word string) ([]FlowPlace, error) {
	main := chainMainStep(tr)
	if main == nil || word == "" {
		return nil, nil
	}
	snap := snaps[main.Source]
	path, _, _ := strings.Cut(main.Sub, ":")
	if snap == "" || path == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.path, e.detail_json FROM edges e
		JOIN files f ON f.id = e.from_file JOIN files t ON t.id = e.to_file
		WHERE e.kind = 'import' AND f.snapshot_id = ? AND f.path = ? AND t.excluded_reason IS NULL`, snap, path)
	if err != nil {
		return nil, err
	}
	names := map[string]map[string]bool{} // target path → imported names carrying word
	for rows.Next() {
		var target, detail string
		if err := rows.Scan(&target, &detail); err != nil {
			rows.Close()
			return nil, err
		}
		var d struct {
			Names []string `json:"names"`
		}
		_ = json.Unmarshal([]byte(detail), &d)
		for _, n := range d.Names {
			if strings.Contains(n, word) {
				if names[target] == nil {
					names[target] = map[string]bool{}
				}
				names[target][n] = true
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type hit struct {
		path, label string
		line, n     int
	}
	var hits []hit
	for _, target := range sortedKeys(names) {
		// only types and constants: a function carrying the word is a step
		// of the work, not the shape of what is stored
		h := hit{path: target}
		for _, n := range sortedKeys(names[target]) {
			var kind string
			var line int
			err := s.db.QueryRowContext(ctx, `SELECT s.kind, COALESCE(s.start_line, 0) FROM symbols s JOIN files f ON f.id = s.file_id
				WHERE f.snapshot_id = ? AND f.path = ? AND s.name = ? ORDER BY s.start_line LIMIT 1`, snap, target, n).Scan(&kind, &line)
			if err != nil || !shapeKind(kind) {
				continue
			}
			if h.n == 0 {
				h.label, h.line = n, line
			}
			h.n++
		}
		if h.n > 0 {
			hits = append(hits, h)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].n > hits[j].n })
	var out []FlowPlace
	for _, h := range hits[:min(len(hits), subjectTypeMax)] {
		out = append(out, FlowPlace{Kind: "type", Label: h.label, Source: main.Source, Path: h.path, Line: h.line, Via: "imported by " + main.Label})
	}
	return out, nil
}

// shapeKind: a symbol kind declaring a shape or a value set, not behavior.
func shapeKind(kind string) bool {
	switch kind {
	case "type", "interface", "enum", "const":
		return true
	}
	return false
}

// tableReaders are the files reading table (db edges) that name at least
// readerShare of its telling columns — the code reading the stored rows back
// as a whole: claims, documents, the record lookup. Tests and one-off scripts
// are left out, as are the known files; most columns first, then most reads,
// readerMax at most.
func (s searcher) tableReaders(ctx context.Context, sourceOf map[string]string, table string, columns []string, known map[string]bool) ([]FlowPlace, error) {
	if len(columns) < readerMinColumns {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, b.content, COUNT(*), MIN(COALESCE(e.from_symbol, 0))
		FROM edges e JOIN files f ON f.id = e.from_file JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE e.kind = 'db' AND json_extract(e.detail_json, '$.table') = ? AND json_extract(e.detail_json, '$.op') = 'select'
		AND `+snap+` AND f.excluded_reason IS NULL
		GROUP BY f.id`, append([]any{table}, args...)...)
	if err != nil {
		return nil, err
	}
	type reader struct {
		snap, path  string
		hits, reads int
		sym         int64
	}
	var list []reader
	need := int(float64(len(columns))*readerShare + 0.5)
	for rows.Next() {
		var r reader
		var content string
		if err := rows.Scan(&r.snap, &r.path, &content, &r.reads, &r.sym); err != nil {
			rows.Close()
			return nil, err
		}
		if known[r.snap+":"+r.path] || oneOff(r.path) || filerole.Noise(filerole.Of(r.path)) {
			continue
		}
		if r.hits = columnHits([]string{content}, columns); r.hits >= need {
			list = append(list, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].hits != list[j].hits {
			return list[i].hits > list[j].hits
		}
		if list[i].reads != list[j].reads {
			return list[i].reads > list[j].reads
		}
		return list[i].path < list[j].path
	})
	var out []FlowPlace
	for _, r := range list[:min(len(list), readerMax)] {
		p := FlowPlace{Kind: "reader", Label: filepath.Base(r.path), Source: sourceOf[r.snap], Path: r.path, Via: "reads " + table + " (" + strconv.Itoa(r.hits) + " columns)"}
		var name string
		var line int
		if r.sym > 0 && s.db.QueryRowContext(ctx, `SELECT name, COALESCE(start_line, 0) FROM symbols WHERE id = ?`, r.sym).Scan(&name, &line) == nil {
			p.Label, p.Line = name, line
		}
		out = append(out, p)
	}
	return out, nil
}

// branchOf is the other chain standing for a part of the question the
// picked chain leaves out ("약이나 도장 쪽은 어떻게 저장돼?": the record save
// stores the quotations, POST /dojang/quotations the dojang
// ones): of the traced others fitting the question's verb (a write for a
// question not about reading), the one whose path says the most of the
// question's words that the picked chain's path and subject table do not,
// the better scored first, writing a table the picked chain does not (its
// own rows, not another way to the same ones). Only for a question naming a
// stored thing (a subject table); nil when the picked chain says it all.
func branchOf(best traced, others []traced, terms []flow.SeedTerm, subject flowSubject, want intent) *traced {
	if subject.table == "" {
		return nil
	}
	own := writtenTables(best.tr)
	said := best.path + " " + subject.table
	var left []flow.SeedTerm
	for _, t := range terms {
		if coveredBy([]flow.SeedTerm{t}, said, true) == 0 {
			left = append(left, t)
		}
	}
	var pick *traced
	most := 0
	for i := range others {
		o := &others[i]
		method, _, _ := strings.Cut(o.seed.Label, " ")
		if want != intentRead && method == "GET" {
			continue
		}
		if !slices.ContainsFunc(sortedKeys(writtenTables(o.tr)), func(t string) bool { return !own[t] }) {
			continue
		}
		if n := coveredBy(left, o.path, true); n > most {
			pick, most = o, n
		}
	}
	return pick
}

// writtenTables are the tables the chain's steps insert into or update.
func writtenTables(tr flow.Trace) map[string]bool {
	out := map[string]bool{}
	for _, st := range tr.Steps {
		if st.Kind == "table" && (st.Op == "insert" || st.Op == "update" || st.Op == "merge") {
			out[st.Label] = true
		}
	}
	return out
}

// hookFile: a composable's file (useX.ts, use견적작성폼.ts).
var hookFile = regexp.MustCompile(`^use[A-Z\p{Hangul}]`)

// branchAround lists the branch chain (branchOf) by place: its route file,
// the screen sending its request, the page of the screen's own module
// opening it (of the pages using it, the one sharing the most folders with
// it), and the form's state — of the hooks the screen imports named with
// the question's words, the one naming the most telling columns of the
// tables the branch writes. known holds the places already in the pack;
// the places listed join it.
func (s searcher) branchAround(ctx context.Context, snaps map[string]string, br *traced, known map[string]bool) ([]FlowPlace, error) {
	if br == nil {
		return nil, nil
	}
	var out []FlowPlace
	put := func(kind, source, path string, line int, label, via string) {
		k := snaps[source] + ":" + path
		if snaps[source] == "" || known[k] {
			return
		}
		known[k] = true
		if label == "" {
			label = filepath.Base(path)
		}
		out = append(out, FlowPlace{Kind: kind, Label: label, Source: source, Path: path, Line: line, Via: via})
	}
	via := "stores through " + br.path
	written := writtenTables(br.tr)
	for _, st := range br.tr.Steps {
		if st.Kind == "route" && st.Impact != "" {
			source, path, _ := strings.Cut(st.Impact, ":")
			put("branch", source, path, 0, st.Label, via)
			break
		}
	}
	screens, _, err := s.pickScreen(ctx, snaps, br.tr.Callers, 1)
	if err != nil || len(screens) == 0 {
		return out, err
	}
	root := screens[0]
	source := sourceOf(snaps, root.snap)
	put("branch", source, root.path, root.hook, "", via)
	a := &around{s: s, ctx: ctx, snaps: snaps, text: map[int64][]string{}}
	rf := aroundFile{root.id, root.snap, root.path}
	users, err := a.importers(rf, []string{"template", "static", "dynamic"})
	if err != nil {
		return nil, err
	}
	var page *aroundFile
	best := 0
	for i, u := range users {
		if n := sharedDirs(u.path, root.path); pageDir(u.path) && n > best {
			page, best = &users[i], n
		}
	}
	if page != nil {
		put("branch", source, page.path, 0, "", "opens "+filepath.Base(root.path))
	}
	var columns []string
	for _, t := range sortedKeys(written) {
		cs, err := s.subjectColumns(ctx, t)
		if err != nil {
			return nil, err
		}
		columns = append(columns, cs...)
	}
	imports, err := a.importsOf(rf)
	if err != nil {
		return nil, err
	}
	var state *aroundFile
	most := 0
	for i, f := range imports {
		base := filepath.Base(f.path)
		if _, w := matchConcepts(s.concepts, base); w == 0 || !hookFile.MatchString(base) {
			continue
		}
		lines, err := a.lines(f)
		if err != nil {
			return nil, err
		}
		if n := columnHits(lines, columns); n > most {
			state, most = &imports[i], n
		}
	}
	if state != nil && most >= focusColumns {
		put("branch", source, state.path, 0, "", "form state of "+filepath.Base(root.path))
	}
	return out, nil
}

// sharedDirs counts the leading folders two paths share.
func sharedDirs(a, b string) int {
	x, y := strings.Split(filepath.Dir(a), "/"), strings.Split(filepath.Dir(b), "/")
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	return n
}
