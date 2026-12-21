package ask

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
)

// PlaceValue is code naming the values a column takes ('현금', '카드'): a
// change adding a value (a new payment method) reaches every place that
// lists or branches on them, though none of them touches the table.
const PlaceValue = "value"

// Op of a value place: what it is besides code naming the values ("").
const (
	// ValuePrecedent is code of a sibling value kept apart (선수금: tables
	// named after it, branches on it): a new value of the same kind may need
	// the like.
	ValuePrecedent = "precedent"
	// ValueRegistry is code listing table names as data (the access log's
	// targets, the destruction registry): a new table is added there, though
	// no import or query leads there.
	ValueRegistry = "registry"
)

const (
	impactValueItems  = 8  // pack items the value places may take
	reachValueItems   = 12 // value places Reach hands to the change-impact answer (its own pack)
	valueMinHits      = 2  // values a file names to be a place (one alone is a word)
	precedentItems    = 3  // pack items the precedent may take (on top of impactValueItems)
	registryItems     = 2  // pack items the registries may take (on top of impactValueItems)
	precedentTables   = 3  // sibling tables listed
	precedentFiles    = 3  // files of sibling branches listed
	registryListed    = 4  // registries listed
	registryMinTables = 8  // table names a block lists to be a registry
	registryWindow    = 30 // lines a registry block is counted in
)

// valueTable is a lookup table of the chain's long function, its keys or
// entries the values of a column ("결제수단우선순위" → 현금, 카드, …), and the
// constants its computed keys come from ([선수금결제수단.현금] → 선수금결제수단):
// a family of values handled apart.
type valueTable struct {
	name     string
	values   []string
	families []string
}

var (
	// tableName is the name a lookup table is declared with.
	tableName = regexp.MustCompile(`^\s*(?:const|let)\s+([\p{L}_$][\p{L}\p{N}_$]*)`)
	// valueKey is a key of a lookup table ("현금: 1", "'선수금-현금': 4") or
	// an entry of a list ("'현금',").
	valueKey   = regexp.MustCompile(`^\s*(?:['"\x60]([^'"\x60]+)['"\x60]|([\p{L}_$][\p{L}\p{N}_$]*))\s*:`)
	valueEntry = regexp.MustCompile(`^\s*['"\x60]([^'"\x60]+)['"\x60]\s*,?\s*(?://.*)?$`)
	// familyKey is a key computed from a constant ("[선수금결제수단.현금]: 4").
	familyKey = regexp.MustCompile(`^\s*\[([\p{L}_$][\p{L}\p{N}_$]*)\.[^\]]+\]\s*:`)
)

// valueTablesOf lists the lookup tables of the lines start..end (1-based).
func valueTablesOf(lines []string, start, end int) []valueTable {
	var out []valueTable
	for i := start; i <= end; i++ {
		l := lines[i-1]
		if !bodyTable.MatchString(l) || !isTable(lines, i, end) {
			continue
		}
		m := tableName.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		t := valueTable{name: m[1]}
		seen := map[string]bool{}
		for j := i + 1; j < blockEnd(lines, i, end); j++ {
			v := ""
			if k := valueKey.FindStringSubmatch(lines[j-1]); k != nil {
				v = k[1] + k[2]
			} else if e := valueEntry.FindStringSubmatch(lines[j-1]); e != nil {
				v = e[1]
			} else if f := familyKey.FindStringSubmatch(lines[j-1]); f != nil && !slices.Contains(t.families, f[1]) {
				t.families = append(t.families, f[1])
			}
			if v != "" && !seen[v] {
				seen[v] = true
				t.values = append(t.values, v)
			}
		}
		if len(t.values) >= 3 {
			out = append(out, t)
		}
	}
	return out
}

// valueColumn is the column of a target table a lookup table is named after
// (결제수단우선순위 → 수금상세.결제수단): the longest column name in its name.
func valueColumn(t valueTable, columns map[string][]string) (table, column string) {
	for _, tbl := range sortedKeys(columns) {
		for _, c := range columns[tbl] {
			if utf8.RuneCountInString(c) >= 2 && strings.Contains(t.name, c) && len(c) > len(column) {
				table, column = tbl, c
			}
		}
	}
	return table, column
}

// valueMarks are what a value is named between: quotes, or the tags of a
// markup cell or label (<th>카드</th> in a print template).
var valueMarks = [][2]string{{"'", "'"}, {`"`, `"`}, {"`", "`"}, {">", "<"}}

// quotedValues counts the values line names in quotes (or as the whole text
// of a markup element).
func quotedValues(line string, values []string, hit map[string]bool) int {
	n := 0
	for _, v := range values {
		for _, q := range valueMarks {
			if strings.Contains(line, q[0]+v+q[1]) {
				if hit != nil {
					hit[v] = true
				}
				n++
				break
			}
		}
	}
	return n
}

// valuePlace finds where content names the values: the line naming most of
// them (the column with one of them counts as two). ok is false when the
// file names fewer than valueMinHits values and never the column with one.
func valuePlace(content, column string, values []string) (line, hits int, ok bool) {
	all := map[string]bool{}
	best, colHit := 0, false
	for i, l := range strings.Split(content, "\n") {
		n := quotedValues(l, values, all)
		if n > 0 && strings.Contains(l, column) {
			colHit = true
			n++
		}
		if n > best {
			best, line = n, i+1
		}
	}
	return line, len(all), len(all) >= valueMinHits || colHit
}

// codeLangs are the languages a value place is read in (not docs or data).
var codeLangs = map[string]bool{"typescript": true, "tsx": true, "javascript": true, "jsx": true, "vue": true, "go": true, "python": true, "sql": true}

// valuePlaces lists the places naming the values of the column the chain's
// long function keeps a lookup table of (the first of each layer before the
// rest: valueNamers), then the precedent (a sibling value kept apart: its tables and
// branches) and the registries listing table names. nil when no table is
// named after a target's column.
func (s searcher) valuePlaces(ctx context.Context, vts []valueTable, targets []tableCand, taken []Item, nf *filerole.Filter) (*ImpactTable, error) {
	if len(vts) == 0 || len(targets) == 0 {
		return nil, nil
	}
	columns, err := s.targetColumns(ctx, targets)
	if err != nil {
		return nil, err
	}
	var vt valueTable
	var table, column string
	for _, t := range vts {
		if tb, c := valueColumn(t, columns); c != "" {
			vt, table, column = t, tb, c
			break
		}
	}
	if column == "" {
		return nil, nil
	}
	names, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, err
	}
	sourceOf := map[string]string{}
	for name, id := range names {
		sourceOf[id] = name
	}
	values, err := s.valueNamers(ctx, vt, column, sourceOf, nf)
	if err != nil {
		return nil, err
	}
	sibling, siblingTables, prec, err := s.precedent(ctx, vt, table, column, sourceOf, nf)
	if err != nil {
		return nil, err
	}
	// the sibling's tables first (where they are listed, a table of the new
	// value goes), then the column's; not every target: a table as common as
	// 수리 names too many files for the search to keep the registries
	regs, err := s.registries(ctx, append(siblingTables, table), sourceOf, nf)
	if err != nil {
		return nil, err
	}
	it := &ImpactTable{Name: table + "." + column, Why: []string{"value: " + vt.name}}
	if sibling != "" {
		it.Why = append(it.Why, "precedent: "+sibling)
	}
	for _, p := range values {
		if inTaken(p, taken) {
			continue
		}
		if err := s.spanOf(ctx, &p); err != nil {
			return nil, err
		}
		it.Places = append(it.Places, p)
	}
	if len(it.Places) > impactListed {
		it.More, it.Places = len(it.Places)-impactListed, it.Places[:impactListed]
	}
	it.Places = append(append(it.Places, prec...), regs...)
	if len(it.Places) == 0 {
		return nil, nil
	}
	return it, nil
}

// spanOf widens p to the function holding its line when it is short.
func (s searcher) spanOf(ctx context.Context, p *ImpactPlace) error {
	sym, err := evidence.SymbolAt(ctx, s.db, p.snapshot, p.Path, p.Line)
	switch {
	case err == nil && sym.EndLine-sym.StartLine < maxSpanLines:
		p.start, p.end, p.Symbol = sym.StartLine, sym.EndLine, sym.SymbolPath
	case err != nil && !errors.Is(err, evidence.ErrNotFound):
		return err
	}
	return nil
}

// valueNamers lists the code naming two of the values (or the column with
// one): the first of each layer (valueLayer), then the rest; each in the
// order of one repository in turn, most values first, one-off scripts last.
func (s searcher) valueNamers(ctx context.Context, vt valueTable, column string, sourceOf map[string]string, nf *filerole.Filter) ([]ImpactPlace, error) {
	var phrases []string
	for _, v := range vt.values {
		for _, q := range valueMarks {
			phrases = append(phrases, q[0]+v+q[1])
		}
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 400`,
		append([]any{ftsQuery(phrases)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type cand struct {
		p    ImpactPlace
		hits int
	}
	var cands []cand
	copies := map[string]bool{}
	for rows.Next() {
		var p ImpactPlace
		var lang, content string
		if err := rows.Scan(&p.snapshot, &p.Path, &lang, &content); err != nil {
			return nil, err
		}
		if !codeLangs[lang] || (nf != nil && nf.Evidence(nf.SnapshotSource(p.snapshot), p.Path) != "") {
			continue
		}
		line, hits, ok := valuePlace(content, column, vt.values)
		if !ok || sharedCopy(p.Path, copies) {
			continue
		}
		p.Kind, p.Source, p.Line = PlaceValue, sourceOf[p.snapshot], line
		p.start, p.end = max(line-4, 1), line+11
		cands = append(cands, cand{p, hits})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if a, b := oneOff(cands[i].p.Path), oneOff(cands[j].p.Path); a != b {
			return b
		}
		return cands[i].hits > cands[j].hits
	})
	// one per repository in turn: the frontend's list, the stats, the documents
	bySource := map[string]int{}
	type ranked struct {
		p   ImpactPlace
		nth int
	}
	rs := make([]ranked, 0, len(cands))
	for _, c := range cands {
		rs = append(rs, ranked{c.p, bySource[c.p.Source]})
		bySource[c.p.Source]++
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].nth < rs[j].nth })
	// then the first of each layer before the rest: a print template naming
	// fewer values still comes before a third stats file
	var first, rest []ImpactPlace
	layers := map[string]bool{}
	for _, r := range rs {
		if k := valueLayer(r.p.Source, r.p.Path); k != "" && !layers[k] {
			layers[k] = true
			first = append(first, r.p)
		} else {
			rest = append(rest, r.p)
		}
	}
	return append(first, rest...), nil
}

// sharedCopy: a copy of a shared module (submodules/…) already seen; one
// shared copy is one place.
func sharedCopy(path string, seen map[string]bool) bool {
	i := strings.LastIndex(path, "submodules/")
	if i < 0 {
		return false
	}
	if seen[path[i:]] {
		return true
	}
	seen[path[i:]] = true
	return false
}

// valueLayer is the layer of the app a value place is in, by its path
// (print, document, stats, screen, code): the places a new value reaches are
// spread over them. "" for a one-off script.
func valueLayer(source, path string) string {
	low := strings.ToLower(path)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch ext := filepath.Ext(low); {
	case oneOff(path):
		return ""
	case has("template", "print"):
		return "print"
	case has("document"):
		return "document"
	case strings.Contains(source, "bi-") || strings.HasPrefix(low, "bi/") || has("/bi/", "analytic", "statistic", "dashboard", "report"):
		return "stats"
	case ext == ".vue" || ext == ".tsx" || ext == ".jsx" || has("/views/", "/components/", "/pages/"):
		return "screen"
	default:
		return "code"
	}
}

// siblingNames are the sibling values a lookup table may keep apart: the
// families of its computed keys (선수금결제수단 → 선수금 for column 결제수단),
// the heads of its hyphened values ('선수금-현금' → 선수금), then its values.
func siblingNames(vt valueTable, column string) []string {
	var out []string
	add := func(n string) {
		if utf8.RuneCountInString(n) >= 2 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, f := range vt.families {
		if n, ok := strings.CutSuffix(f, column); ok {
			add(n)
		}
	}
	for _, v := range vt.values {
		if n, _, ok := strings.Cut(v, "-"); ok {
			add(n)
		}
	}
	for _, v := range vt.values {
		add(v)
	}
	return out
}

// precedent is the first sibling value kept apart: tables named after it
// (선수금, 선수금거래내역 …) and code named after it and the column, one of
// them the two joined (선수금결제수단: the sibling's own name for the
// column's values). It gives the sibling, its tables and their places: the
// tables' definitions, then the files of its branches. The table of the
// column is no sibling (예약 among the values of 예약.상태).
func (s searcher) precedent(ctx context.Context, vt valueTable, table, column string, sourceOf map[string]string, nf *filerole.Filter) (string, []string, []ImpactPlace, error) {
	for _, name := range siblingNames(vt, column) {
		if strings.HasPrefix(table, name) {
			continue
		}
		tables, err := s.tablesNamed(ctx, name)
		if err != nil || len(tables) == 0 {
			if err != nil {
				return "", nil, nil, err
			}
			continue
		}
		branches, err := s.branches(ctx, name, column, sourceOf, nf)
		if err != nil {
			return "", nil, nil, err
		}
		if len(branches) == 0 {
			continue
		}
		var out []ImpactPlace
		for _, t := range tables[:min(len(tables), precedentTables)] {
			defs, err := s.tableDefs(ctx, t, sourceOf)
			if err != nil {
				return "", nil, nil, err
			}
			if len(defs) > 0 {
				p := defs[0]
				p.Kind, p.Op = PlaceValue, ValuePrecedent
				out = append(out, p)
			}
		}
		return name, tables, append(out, branches...), nil
	}
	return "", nil, nil, nil
}

// tablesNamed are the tables whose name starts with name, in the order they
// are defined.
func (s searcher) tablesNamed(ctx context.Context, name string) ([]string, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT t.name FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL AND substr(t.name, 1, length(?)) = ? ORDER BY t.id`, append(args, name, name)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// branches are the files whose functions or constants are named after the
// sibling and the column (선수금계열By수금결제수단, is선수금결제수단), most such
// names first: one span per file, its first names up to maxSpanLines. None
// unless one name joins the two (선수금결제수단): 현금 and 상태 in one name
// (현금상태표시) are two words, not a family.
func (s searcher) branches(ctx context.Context, name, column string, sourceOf map[string]string, nf *filerole.Filter) ([]ImpactPlace, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), y.symbol_path, y.start_line, y.end_line FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL AND instr(y.name, ?) > 0 AND instr(y.name, ?) > 0 AND y.start_line > 0
		ORDER BY f.path, y.start_line`, append(args, name, column)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type file struct {
		p     ImpactPlace
		names int
		syms  []string
	}
	var files []*file
	byKey := map[string]*file{}
	copies := map[string]bool{}
	joined := false
	for rows.Next() {
		var snapshot, path, lang, sym string
		var start, end int
		if err := rows.Scan(&snapshot, &path, &lang, &sym, &start, &end); err != nil {
			return nil, err
		}
		if _, n, _ := strings.Cut(sym, "#"); strings.Contains(n, name+column) {
			joined = true
		}
		if !codeLangs[lang] || oneOff(path) || (nf != nil && nf.Evidence(nf.SnapshotSource(snapshot), path) != "") {
			continue
		}
		f := byKey[snapshot+":"+path]
		if f == nil {
			if sharedCopy(path, copies) {
				continue
			}
			f = &file{p: ImpactPlace{Kind: PlaceValue, Op: ValuePrecedent, Source: sourceOf[snapshot], Path: path, Line: start, snapshot: snapshot, start: start, end: end}}
			byKey[snapshot+":"+path] = f
			files = append(files, f)
		} else if end-f.p.start < maxSpanLines && start > f.p.end {
			f.p.end = end
		}
		if start <= f.p.end {
			f.syms = append(f.syms, sym)
		}
		f.names++
	}
	if err := rows.Err(); err != nil || !joined {
		return nil, err
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].names > files[j].names })
	var out []ImpactPlace
	for _, f := range files[:min(len(files), precedentFiles)] {
		if len(f.syms) == 1 {
			f.p.Symbol = f.syms[0]
		}
		out = append(out, f.p)
	}
	return out, nil
}

var (
	// registryQuoted is a table name listed as a string, alone or after one
	// key (`'수금',`, `{ 테이블: '수금'`, `테이블: '수금',`).
	registryQuoted = regexp.MustCompile(`^\s*\{?\s*(?:[\p{L}_$][\p{L}\p{N}_$]*\s*:\s*)?['"\x60]([^'"\x60]+)['"\x60]`)
	// registryKey is a table name listed as a key (`수금상세: '차트_pk',`).
	registryKey = regexp.MustCompile(`^\s*['"\x60]?([\p{L}_$][\p{L}\p{N}_$]*)['"\x60]?\s*:`)
)

// registries lists the code listing table names as data (the access log's
// targets, the destruction registry, the tables deleted with a patient):
// blocks naming registryMinTables tables or more within registryWindow lines,
// one of them an anchor. No import or query leads there, yet a new table is
// added there. Those naming the most anchors first.
func (s searcher) registries(ctx context.Context, anchors []string, sourceOf map[string]string, nf *filerole.Filter) ([]ImpactPlace, error) {
	if len(anchors) == 0 {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT t.name, t.file_id FROM db_tables t JOIN files f ON f.id = t.file_id WHERE `+snap+` AND f.excluded_reason IS NULL`, args...)
	if err != nil {
		return nil, err
	}
	tables, defines := map[string]bool{}, map[int64]bool{}
	for rows.Next() {
		var name string
		var file int64
		if err := rows.Scan(&name, &file); err != nil {
			rows.Close()
			return nil, err
		}
		tables[name], defines[file] = true, true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	var phrases []string
	for _, a := range anchors {
		phrases = append(phrases, a+":", "'"+a+"',", `"`+a+`",`)
	}
	rows, err = s.db.QueryContext(ctx, `SELECT f.id, f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 400`,
		append([]any{ftsQuery(phrases)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type cand struct {
		p       ImpactPlace
		n, hits int
	}
	var cands []cand
	copies := map[string]bool{}
	for rows.Next() {
		var p ImpactPlace
		var lang, content string
		if err := rows.Scan(&p.file, &p.snapshot, &p.Path, &lang, &content); err != nil {
			return nil, err
		}
		if !codeLangs[lang] || defines[p.file] || oneOff(p.Path) || strings.Contains(strings.ToLower(p.Path), "generated") ||
			(nf != nil && nf.Evidence(nf.SnapshotSource(p.snapshot), p.Path) != "") {
			continue
		}
		line, n, hits := registryBlock(strings.Split(content, "\n"), tables, anchors)
		if n < registryMinTables || sharedCopy(p.Path, copies) {
			continue
		}
		p.Kind, p.Op, p.Source, p.Line = PlaceValue, ValueRegistry, sourceOf[p.snapshot], line
		p.start, p.end = max(line-4, 1), line+11
		cands = append(cands, cand{p, n, hits})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].hits != cands[j].hits {
			return cands[i].hits > cands[j].hits
		}
		return cands[i].n > cands[j].n
	})
	var out []ImpactPlace
	for _, c := range cands[:min(len(cands), registryListed)] {
		if err := s.spanOf(ctx, &c.p); err != nil {
			return nil, err
		}
		out = append(out, c.p)
	}
	return out, nil
}

// registryBlock finds the lines listing most table names (as a key, an entry
// or `{ 테이블: '수금' }`) within registryWindow lines, among the windows
// naming an anchor: n the names, hits the anchors and line the first anchor's
// line (the earliest in anchors).
func registryBlock(lines []string, tables map[string]bool, anchors []string) (line, n, hits int) {
	names := make([]string, len(lines))
	for i, l := range lines {
		for _, re := range []*regexp.Regexp{registryQuoted, registryKey} {
			if m := re.FindStringSubmatch(l); m != nil && tables[m[1]] {
				names[i] = m[1]
				break
			}
		}
	}
	for i := range lines {
		if names[i] == "" {
			continue
		}
		seen, anchored := map[string]bool{}, map[string]bool{}
		rank, at := len(anchors), 0
		for j := i; j < min(i+registryWindow, len(lines)); j++ {
			if names[j] == "" {
				continue
			}
			seen[names[j]] = true
			if k := slices.Index(anchors, names[j]); k >= 0 {
				anchored[names[j]] = true
				if k < rank {
					rank, at = k, j+1
				}
			}
		}
		if len(anchored) > 0 && (len(seen) > n || len(seen) == n && len(anchored) > hits) {
			line, n, hits = at, len(seen), len(anchored)
		}
	}
	return line, n, hits
}

// inTaken: the place's line is already evidence (the chain's own table).
func inTaken(p ImpactPlace, taken []Item) bool {
	for _, t := range taken {
		l := t.Evidence.Locator
		if t.Evidence.Kind == evidence.KindCodeSpan && l.SnapshotID == p.snapshot && l.Path == p.Path && p.Line >= l.StartLine && p.Line <= l.EndLine {
			return true
		}
	}
	return false
}

// targetColumns are the column names of the target tables.
func (s searcher) targetColumns(ctx context.Context, targets []tableCand) (map[string][]string, error) {
	want := map[string]string{}
	for _, t := range targets {
		want[strings.ToLower(t.name)] = t.name
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT t.name, t.columns_json FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var name, cols string
		if err := rows.Scan(&name, &cols); err != nil {
			return nil, err
		}
		tn, ok := want[strings.ToLower(name)]
		if !ok || out[tn] != nil {
			continue
		}
		out[tn] = strings.Fields(columnNames(cols))
	}
	return out, rows.Err()
}

// valueItems turns the value places into pack items: up to n naming the
// values, and on top of them up to precedentItems of the precedent and
// registryItems of the registries (they take from the search's share of the
// pack, not the impact map's).
func (s searcher) valueItems(ctx context.Context, it *ImpactTable, taken []Item, n int) ([]Item, error) {
	limit := map[string]int{"": n, ValuePrecedent: precedentItems, ValueRegistry: registryItems}
	got := map[string]int{}
	var items []Item
	for i := range it.Places {
		p := &it.Places[i]
		if got[p.Op] >= limit[p.Op] {
			continue
		}
		ev, ok, err := s.codeSpan(ctx, p.snapshot, p.Path, p.start, p.end, p.Symbol)
		if err != nil {
			return nil, err
		}
		if !ok {
			// the window ran past the file's end: its last lines
			ev, ok, err = s.codeSpan(ctx, p.snapshot, p.Path, p.start, p.Line, p.Symbol)
			if err != nil || !ok {
				continue
			}
		}
		item := Item{Source: SourceImpact, Score: impactScore - 50 - len(items), Matched: []string{it.Name}, Evidence: ev}
		p.Ref = "#" + item.key()
		if overlapsAny(item, taken) || overlapsAny(item, items) {
			continue
		}
		got[p.Op]++
		items = append(items, item)
	}
	return items, nil
}

// ValueReach is what a change question reaches through the values of a
// column (a new payment method and every place listing the methods), for
// the 변경 영향 screen whose graph follows imports and calls only: the column
// ("수금상세.결제수단"), the lookup table it was found by, the sibling value
// kept apart ("선수금", "" when none), and the code of its places with what
// each is (Kinds[i] for Code[i]: "" naming the values, ValuePrecedent or
// ValueRegistry). Empty when the question's flow keeps no such table.
type ValueReach struct {
	// Literal is the number the question changes ("8" of "8자에서 12자로")
	// when code holding it was found (Kinds ValueLiteral).
	Literal string
	Column  string
	Table   string
	Sibling string
	Places  []ImpactPlace
	Code    []evidence.Evidence
	Kinds   []string
}

// addLiteral adds the code holding the number the question changes
// (literalCode), when it says one.
func (r *ValueReach) addLiteral(ctx context.Context, db *sql.DB, workspaceID string, p Pack, question string) error {
	s := searcher{db: db, ws: workspaceID, concepts: p.Concepts, snapshots: splitGroup(p.SnapshotGroup), question: question, impact: true}
	code, err := s.literalCode(ctx, question)
	if err != nil || len(code) == 0 {
		return err
	}
	r.Literal = changedNumber(question)
	for _, ev := range code {
		r.Code = append(r.Code, ev)
		r.Kinds = append(r.Kinds, ValueLiteral)
	}
	return nil
}

// Reach builds the impact pack of question and keeps its value places.
func Reach(ctx context.Context, db *sql.DB, workspaceID, question string) (ValueReach, error) {
	p, err := buildPack(ctx, db, workspaceID, question, true, reachValueItems, nil)
	if err != nil {
		return ValueReach{}, err
	}
	var r ValueReach
	if p.Impact == nil {
		return r, r.addLiteral(ctx, db, workspaceID, p, question)
	}
	for _, t := range p.Impact.Tables {
		if len(t.Why) == 0 || !strings.HasPrefix(t.Why[0], "value: ") {
			continue
		}
		r.Column, r.Table, r.Places = t.Name, strings.TrimPrefix(t.Why[0], "value: "), t.Places
		for _, w := range t.Why[1:] {
			if v, ok := strings.CutPrefix(w, "precedent: "); ok {
				r.Sibling = v
			}
		}
	}
	if r.Column == "" {
		return r, r.addLiteral(ctx, db, workspaceID, p, question)
	}
	kindOf := map[string]string{}
	for _, pl := range r.Places {
		if _, ok := kindOf[pl.Ref]; pl.Ref != "" && !ok {
			kindOf[pl.Ref] = pl.Op
		}
	}
	for _, it := range p.Items {
		if it.Source == SourceImpact && len(it.Matched) == 1 && it.Matched[0] == r.Column {
			r.Code = append(r.Code, it.Evidence)
			r.Kinds = append(r.Kinds, kindOf[it.Ref])
		}
	}
	return r, nil
}
