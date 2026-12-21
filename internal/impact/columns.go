package impact

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/filerole"
)

// A column target ("column:<table>.<column>") is a change to one field of a
// table: a new value of it (a payment method), or a new field shaped like it
// (a second contact number next to 보호자번호). The import and call graph
// reaches the code that calls the table's code, but the code a field change
// breaks is the code naming the field: list enrichers, statements, stats,
// screens, filters, exports, the shared schemas and the other repositories
// that copy it (an event payload, a mirror table). Those are found by the
// field's name in the code, not by a link.
//
// The table's definition is the seed, never walked on (every query of the
// table would come in). The files naming the field ("field users") are
// reached from it at depth 1, those about the table first: a file naming
// other columns of the table too (환불금액, 과세금액 next to 결제수단) is
// about that table, one naming the word alone is often another product's
// field of the same name. The walk goes on from the symbols of the files
// about the table that hold the mentions (their callers), not from whole
// files (every importer of a schema module would come in).

// ColumnPrefix marks a column target.
const ColumnPrefix = "column:"

// Column reach limits [실측 — I1~I3 정답 대조로 정함, 2026-12-11].
const (
	// columnRows bounds the files read per column (code_fts rows).
	columnRows = 3000
	// columnMain is how many field users a column puts in the main result;
	// the rest fold under "더 보기" (Graph.More), never walked on.
	columnMain = 150
	// referenceMain is columnMain for a reference column (a key: 수리의_pk,
	// the precedent a new field is shaped like): its users are the code
	// about the table naming the reference, each a leaf — the walk from
	// them reaches every screen of the referenced rows.
	referenceMain = 150
	// columnMinRunes: a shorter column name (이름, 메모) names too much.
	columnMinRunes = 3
	// affinityFull: a file naming this many other columns of the table is
	// about it; fewer count in proportion.
	affinityFull = 3
	// expandAffinity: the walk goes on from a field user naming at least
	// this many other columns of the table, from up to columnSymbols of its
	// symbols (the ones holding most mentions).
	expandAffinity = 3
	columnSymbols  = 3
	// shapeAffinity: a file naming this many telling columns of a table
	// builds or reads its rows (a row-shape target, no column named).
	shapeAffinity = 4
	// fieldFanout: the callers of a field user's symbol called from more
	// files than this (a shared schema object, a state type) fold: it is
	// the field's carrier, not one place handling it.
	fieldFanout = 8
	// commonColumnShare: a column name in this share of the tables or more
	// (created_at, 메모) tells nothing about which table a file is about.
	commonColumnShare = 0.1
)

// columnSeed is a column target resolved to its table's definition.
type columnSeed struct {
	table, column string
	// name is what the code calls the field: the column, or for a key
	// column (a reference: 수리의_pk) its stem ("수리의" — 수리의Id, 수리의_pk
	// and 수리의목록 are one reference in other code)
	name     string
	seed     string   // the definition's node id
	siblings []string // the table's other telling columns
}

// ColumnTarget is the target text of a column; with no column, of the
// table's row shape ("column:예약": a new field of 예약 — the code naming
// shapeAffinity or more of its columns builds or reads its rows).
func ColumnTarget(table, column string) string {
	if column == "" {
		return ColumnPrefix + table
	}
	return ColumnPrefix + table + "." + column
}

// match is the code_fts query of the column's users: the column, or any of
// the table's telling columns for its row shape.
func (c columnSeed) match() string {
	terms := make([]string, len(c.siblings))
	for i, s := range c.siblings {
		terms[i] = ftsPhrase(s)
	}
	if c.column == "" {
		return strings.Join(terms, " OR ")
	}
	return ftsPhrase(c.name)
}

// reference: the column is a key naming another table's row (수리의_pk).
func (c columnSeed) reference() bool { return c.column != "" && c.name != c.column }

// KeyStem is a key column's name without its key ending ("수리의_pk" →
// "수리의", "수리항목_pks" → "수리항목", "doctorId" → "doctor"); other
// names as they are.
func KeyStem(name string) string {
	for _, s := range []string{"_pks", "_pk", "_ids", "_id", "Ids", "Id"} {
		if t, ok := strings.CutSuffix(name, s); ok && t != "" {
			return t
		}
	}
	return name
}

// KeyColumn: a key or id column ("pk", "id", "환자_pk", "sources_ids",
// "수리의Id") — never what a field change is about.
func KeyColumn(name string) bool {
	n := strings.ToLower(name)
	if n == "pk" || n == "id" {
		return true
	}
	for _, s := range []string{"_pk", "_pks", "_id", "_ids"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	for _, s := range []string{"Id", "Ids"} {
		if strings.HasSuffix(name, s) && len(name) > len(s) {
			return true
		}
	}
	return false
}

type tableColumns struct {
	file    int64
	line    int
	columns []string
}

// seedColumn resolves "<table>.<column>": the definitions of the table (in
// the latest snapshots) that have the column. Each is a seed the walk does
// not expand (a leaf).
func (w *walker) seedColumn(spec string) (bool, error) {
	table, column, _ := strings.Cut(spec, ".")
	if table == "" {
		return false, nil
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT t.file_id, t.name, t.columns_json, COALESCE(t.line, 0) FROM db_tables t
		JOIN files f ON f.id = t.file_id WHERE f.snapshot_id IN (`+w.in+`) ORDER BY t.id`, w.snaps...)
	if err != nil {
		return false, fmt.Errorf("resolve column %q: %w", spec, err)
	}
	var defs []tableColumns
	tables, uses := 0, map[string]int{}
	for rows.Next() {
		var t tableColumns
		var name, cols string
		if err := rows.Scan(&t.file, &name, &cols, &t.line); err != nil {
			rows.Close()
			return false, err
		}
		t.columns = columnNames(cols)
		tables++
		for _, c := range t.columns {
			uses[c]++
		}
		if name == table && (column == "" || contains(t.columns, column)) {
			defs = append(defs, t)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, d := range defs {
		var sym int64
		// the table's own symbol (a const or class named after it), the one nearest its line
		err := w.db.QueryRowContext(w.ctx, `SELECT COALESCE((SELECT id FROM symbols WHERE file_id = ? AND name = ?
			ORDER BY ABS(COALESCE(start_line, 0) - ?) LIMIT 1), 0)`, d.file, table, d.line).Scan(&sym)
		if err != nil {
			return false, err
		}
		if err := w.addSeed(d.file, sym); err != nil {
			return false, err
		}
		id := fmt.Sprintf("f%d", d.file)
		if sym != 0 {
			id = fmt.Sprintf("s%d", sym)
		}
		w.leaf[id] = true
		c := columnSeed{table: table, column: column, name: column, seed: id}
		if KeyColumn(column) {
			c.name = KeyStem(column)
		}
		for _, s := range d.columns {
			if s != column && !KeyColumn(s) && utf8.RuneCountInString(s) >= columnMinRunes && float64(uses[s]) < commonColumnShare*float64(tables) {
				c.siblings = append(c.siblings, s)
			}
		}
		w.columns = append(w.columns, c)
	}
	if column == "" && len(defs) > 0 {
		// a row shape: the code types and schemas carrying the table's row
		// by its name are changed with it, and walked on (their importers)
		if err := w.rowCarriers(table, defs); err != nil {
			return false, err
		}
	}
	return len(defs) > 0, nil
}

// rowCarriers seeds the symbols named after a table outside its
// definitions: its name alone (a request schema 수리견적) or followed by one
// capitalized word (수리견적Type, orderRow) — the types and schemas that
// carry its row through the code. Not a name going on in the table's
// language (수리견적조회 is a function about it, not its row).
func (w *walker) rowCarriers(table string, defs []tableColumns) error {
	own := map[int64]bool{}
	for _, d := range defs {
		own[d.file] = true
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT s.id, s.file_id, s.name, f.path FROM symbols s JOIN files f ON f.id = s.file_id
		WHERE f.snapshot_id IN (`+w.in+`) AND f.excluded_reason IS NULL AND s.name >= ? AND s.name < ?`,
		append(append([]any{}, w.snaps...), table, table+"\U0010FFFF")...)
	if err != nil {
		return fmt.Errorf("row carriers of %s: %w", table, err)
	}
	type carrier struct{ file, sym int64 }
	var list []carrier
	for rows.Next() {
		var c carrier
		var name, path string
		if err := rows.Scan(&c.sym, &c.file, &name, &path); err != nil {
			rows.Close()
			return err
		}
		if own[c.file] || filerole.IsTest(path) || !rowCarrierName(name, table) {
			continue
		}
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range list {
		if err := w.addSeed(c.file, c.sym); err != nil {
			return err
		}
	}
	return nil
}

// rowCarrierName: name is table, or table and one capitalized ASCII word.
func rowCarrierName(name, table string) bool {
	rest, ok := strings.CutPrefix(name, table)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	if len(rest) < 2 || rest[0] < 'A' || rest[0] > 'Z' {
		return false
	}
	for i := 1; i < len(rest); i++ {
		if rest[i] < 'a' || rest[i] > 'z' {
			return false
		}
	}
	return true
}

// columnNames lists the names of a db_tables columns_json.
func columnNames(columnsJSON string) []string {
	var cols []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(columnsJSON), &cols) != nil {
		return nil
	}
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name)
	}
	return out
}

// fieldUser is a code file naming a column.
type fieldUser struct {
	file     int64
	source   string
	path     string
	lines    []int // the lines naming it (comments too)
	affinity int   // the table's other columns and the column's values it names
	// quoted are the words the file quotes, compared those it compares with
	// or assigns to the column (read while listing, then dropped)
	quoted, compared map[string]bool
	// names are the code names its comments give the field (codeNames)
	names []string
}

// columnUsers reaches, from each column seed, the code naming the column:
// up to columnMain files in the main result (the rest folded); each as the
// symbols holding its mentions when it is about the table, else as a file
// the walk does not go on from.
func (w *walker) columnUsers() error {
	for _, c := range w.columns {
		if c.column != "" && utf8.RuneCountInString(c.name) < columnMinRunes || c.column == "" && len(c.siblings) < shapeAffinity {
			continue
		}
		users, err := w.fieldUsers(c)
		if err != nil {
			return err
		}
		seed := w.nodes[c.seed]
		limit := columnMain
		if c.reference() {
			// the rest is not folded either: held back, it would keep room
			// in MaxNodes (reserve) the named field's users need
			limit = referenceMain
			users = users[:min(len(users), limit)]
		}
		for i, u := range users {
			main := i < limit
			syms := []int64{0}
			if main && c.column != "" && !c.reference() && u.affinity >= expandAffinity {
				got, err := w.mentionSymbols(u.file, u.lines)
				if err != nil {
					return err
				}
				if len(got) > 0 {
					syms = got
				}
			}
			for _, sym := range syms {
				n, err := w.makeNode(u.file, sym)
				if err != nil {
					return err
				}
				via := Via{Kind: "field", Certainty: "string_match", Line: firstWithin(u.lines, n), Detail: strings.TrimSuffix(c.table+"."+c.column, ".")}
				w.leaf[n.ID] = sym == 0
				if !main {
					w.reserve++
					w.pending = append(w.pending, pendingReach{node: n, parent: seed, via: via})
					continue
				}
				if r := w.reach(n, seed, via); r != nil {
					r.Score = fieldScore(len(u.lines), u.affinity)
				}
			}
		}
		if err := w.aliasUsers(c, users[:min(len(users), limit)]); err != nil {
			return err
		}
	}
	return nil
}

// firstWithin is the first of lines inside the symbol n, or the first of all
// for a file.
func firstWithin(lines []int, n Node) int {
	for _, l := range lines {
		if n.SymbolID != 0 && l >= n.Line && l <= n.EndLine {
			return l
		}
	}
	return lines[0]
}

// fieldScore: a file naming the field once, and no other column of the
// table, scores like a name-matched link; one naming it ten times among
// affinityFull other columns like a static import at depth 1.
func fieldScore(mentions, affinity int) float64 {
	m := math.Min(1, math.Log1p(float64(mentions))/math.Log(11))
	a := math.Min(1, float64(affinity)/affinityFull)
	return math.Round(0.8*(0.5+0.25*m+0.25*a)*1000) / 1000
}

// mentionSymbols are the innermost symbols of file holding the lines, the
// ones holding most of them first (at most columnSymbols).
func (w *walker) mentionSymbols(file int64, lines []int) ([]int64, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT id, start_line, COALESCE(end_line, start_line) FROM symbols
		WHERE file_id = ? AND start_line IS NOT NULL`, file)
	if err != nil {
		return nil, fmt.Errorf("symbols of file %d: %w", file, err)
	}
	type span struct {
		id         int64
		start, end int
	}
	var spans []span
	for rows.Next() {
		var sp span
		if err := rows.Scan(&sp.id, &sp.start, &sp.end); err != nil {
			rows.Close()
			return nil, err
		}
		spans = append(spans, sp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	hits := map[int64]int{}
	var order []int64
	for _, l := range lines {
		best := -1
		for i, sp := range spans {
			if sp.start <= l && l <= sp.end && (best < 0 || sp.end-sp.start < spans[best].end-spans[best].start) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		id := spans[best].id
		if hits[id] == 0 {
			order = append(order, id)
		}
		hits[id]++
	}
	sort.SliceStable(order, func(i, j int) bool { return hits[order[i]] > hits[order[j]] })
	if len(order) > columnSymbols {
		order = order[:columnSymbols]
	}
	return order, nil
}

// fieldUsers lists the code files (latest snapshots, not tests, not the
// definition's own file) naming the column, one copy of a shared module:
// those about the table first (affinity, up to affinityFull), then those
// naming it most.
func (w *walker) fieldUsers(c columnSeed) ([]fieldUser, error) {
	seed := w.nodes[c.seed]
	rows, err := w.db.QueryContext(w.ctx, `SELECT f.id, src.name, f.path, COALESCE(f.lang, ''), x.content FROM code_fts x
		JOIN files f ON f.id = x.rowid JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+w.in+`) AND f.excluded_reason IS NULL LIMIT ?`,
		append(append([]any{c.match()}, w.snaps...), columnRows)...)
	if err != nil {
		return nil, fmt.Errorf("users of column %s.%s: %w", c.table, c.column, err)
	}
	defer rows.Close()
	var out []fieldUser
	for rows.Next() {
		var u fieldUser
		var lang, content string
		if err := rows.Scan(&u.file, &u.source, &u.path, &lang, &content); err != nil {
			return nil, err
		}
		if u.file == seed.FileID || !CodeLangs[lang] || filerole.IsTest(u.path) {
			continue
		}
		switch {
		case c.reference():
			// a reference is named all over (every screen of 수리의): its
			// users are the lines naming it with the table (예약.수리의Id)
			u.lines = coLines(content, c.name, c.table)
		case c.column != "":
			u.lines = mentionLines(content, c.name)
		}
		for _, s := range c.siblings {
			if strings.Contains(content, s) {
				u.affinity++
				if c.column == "" {
					u.lines = append(u.lines, mentionLines(content, s)...)
				}
			}
		}
		if len(u.lines) == 0 || c.column == "" && u.affinity < shapeAffinity {
			continue
		}
		sort.Ints(u.lines)
		if c.column != "" {
			u.quoted, u.compared = quotedWords(content), comparedValues(content, c.name)
		}
		if c.column != "" && !c.reference() {
			u.names = codeNames(content, c.name)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// the values of the column: words compared with it or assigned to it in
	// more than one file ('현금' in `결제수단 === '현금'`); a file listing
	// them is about the column even with no other column of the table
	// (a label map, a stats bucket table)
	files := map[string]int{}
	for _, u := range out {
		for v := range u.compared {
			files[v]++
		}
	}
	for i := range out {
		for v := range out[i].quoted {
			if files[v] >= 2 && v != c.name && !contains(c.siblings, v) {
				out[i].affinity++
			}
		}
		out[i].quoted, out[i].compared = nil, nil
	}
	// the definition's source first: its copy of a shared module is the one kept
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.source == seed.Source) != (b.source == seed.Source) {
			return a.source == seed.Source
		}
		return a.source+a.path < b.source+b.path
	})
	seen := map[string]bool{}
	kept := out[:0]
	for _, u := range out {
		if k := sharedKey(u.source, u.path); !seen[k] {
			seen[k] = true
			kept = append(kept, u)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if c.reference() {
			return len(kept[i].lines) > len(kept[j].lines)
		}
		a, b := kept[i].affinity, kept[j].affinity
		if c.column != "" {
			a, b = min(a, affinityFull), min(b, affinityFull)
		}
		if a != b {
			return a > b
		}
		return len(kept[i].lines) > len(kept[j].lines)
	})
	return kept, nil
}

// sharedKey is one key for every copy of a shared module
// ("…/submodules/<name>/<rest>" → "<name>/<rest>"), else source:path.
func sharedKey(source, p string) string {
	if i := strings.LastIndex(p, "submodules/"); i >= 0 {
		return p[i+len("submodules/"):]
	}
	return source + ":" + p
}

// ftsPhrase quotes s as one FTS5 phrase.
func ftsPhrase(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// quotedWord is a word in quotes: letters, digits, '-' and '_' (a value
// like '현금', '환불-현금', 'CARD'), no spaces or paths.
var quotedWord = regexp.MustCompile("['\"`]([\\p{L}\\p{N}_-]{1,30})['\"`]")

// quotedWords are the words content quotes.
func quotedWords(content string) map[string]bool {
	out := map[string]bool{}
	for _, m := range quotedWord.FindAllStringSubmatch(content, -1) {
		out[m[1]] = true
	}
	return out
}

// comparedValues are the quoted words content compares with the column or
// assigns to it: after it (`결제수단 === '현금'`, `결제수단: '현금'`,
// `where('결제수단', '=', '현금')`), before it (`'현금' === x.결제수단`), or
// in a list on a line naming it (`['현금', '카드'].includes(x.결제수단)`,
// `결제수단 in ['현금', '카드']`).
func comparedValues(content, column string) map[string]bool {
	out := map[string]bool{}
	q := regexp.QuoteMeta(column)
	after := regexp.MustCompile(q + "['\"`\\]]?\\s*(?:===|!==|==|!=|:|=|,\\s*['\"`](?:=|!=|<>)['\"`]\\s*,)\\s*['\"`]([\\p{L}\\p{N}_-]{1,30})['\"`]")
	before := regexp.MustCompile("['\"`]([\\p{L}\\p{N}_-]{1,30})['\"`]\\s*(?:===|!==|==|!=)\\s*[\\p{L}\\p{N}_.?]*" + q)
	list := regexp.MustCompile(`\[([^\[\]]*)\]`)
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, column) {
			continue
		}
		for _, re := range []*regexp.Regexp{after, before} {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				out[m[1]] = true
			}
		}
		for _, m := range list.FindAllStringSubmatch(line, -1) {
			words := quotedWord.FindAllStringSubmatch(m[1], -1)
			if len(words) < 2 {
				continue // one quoted word in brackets is an index (row['결제수단'])
			}
			for _, w := range words {
				out[w[1]] = true
			}
		}
	}
	return out
}

// coLines are the lines (1-based) of content naming both a and b.
func coLines(content, a, b string) []int {
	var out []int
	for i, line := range strings.Split(content, "\n") {
		if strings.Contains(line, a) && strings.Contains(line, b) {
			out = append(out, i+1)
		}
	}
	return out
}

// mentionLines are the lines (1-based) of content naming name, a line
// naming it twice there twice.
func mentionLines(content, name string) []int {
	var out []int
	line, at := 1, 0
	for {
		i := strings.Index(content[at:], name)
		if i < 0 {
			return out
		}
		line += strings.Count(content[at:at+i], "\n")
		out = append(out, line)
		at += i + len(name)
	}
}

// CodeMentions counts the code lines of content naming name — comments
// left out (// and /* */ of C-like code, <!-- --> of markup): whether a
// piece of code is about a field, not prose that mentions it.
func CodeMentions(content, name string) int {
	return len(CodeMentionLines(content, name))
}

// CodeMentionLines are the lines (1-based) of content's code naming name
// (comments left out).
func CodeMentionLines(content, name string) []int {
	return mentionLines(stripComments(content), name)
}

// stripComments blanks the comments of content (keeping its newlines, so
// lines keep their numbers). Quotes are followed so "http://" stays code.
func stripComments(s string) string {
	b := []byte(s)
	var quote byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote || c == '\n' && quote != '`' {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i = blank(b, i, "*/")
		case c == '<' && strings.HasPrefix(string(b[i:min(i+4, len(b))]), "<!--"):
			i = blank(b, i, "-->")
		}
	}
	return string(b)
}

// blank spaces b from i through the end marker (newlines kept) and returns
// the index of the marker's last byte.
func blank(b []byte, i int, end string) int {
	j := strings.Index(string(b[i+2:]), end)
	stop := len(b)
	if j >= 0 {
		stop = i + 2 + j + len(end)
	}
	for k := i; k < stop; k++ {
		if b[k] != '\n' {
			b[k] = ' '
		}
	}
	return stop - 1
}

// fieldFanout: n is a field user whose callers come from more than
// fieldFanout files; they fold (Graph.More) with their walk.
func (w *walker) fieldFanout(n *Node, edges []edgeRow) bool {
	if n.Via == nil || n.Via.Kind != "field" || w.main != nil {
		return false
	}
	files := map[int64]bool{}
	for _, e := range edges {
		if e.fromFile != n.FileID {
			files[e.fromFile] = true
		}
	}
	return len(files) > fieldFanout
}

// SharedKey is one key for every copy of a shared module (sharedKey).
func SharedKey(source, p string) string { return sharedKey(source, p) }
