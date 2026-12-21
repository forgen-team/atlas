package flow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Origin limits.
const (
	originColumns  = 12  // columns of the chain's tables looked up, most read first: codes and keys named as often as values give no origin and take some
	originShared   = 2   // tables past which a column name is a convention (병원_pk, 메모), not a value of these rows
	originMinRunes = 3   // shorter column names match too much text
	originFiles    = 120 // files of the chain's repositories quoting a column read through
)

// Origins are where the values the chain reads are computed, away from the
// chain: for the columns of the chain's tables its functions name (the
// ones few tables have, most named first), the function of the chain's
// repositories assigning the column a computed value (`공제청구액: 총액 -
// 고객부담금`), and the function calling it that writes the column's table
// (the save storing the computed value). A computation no save of the
// table is seen storing (neither its own file nor a caller's writes the
// table) is another value of the same name, not the origin of the column,
// and is passed over for the next one. The chain's own functions and the
// files skip rejects are left out. At most limit places, in that order.
func Origins(ctx context.Context, db *sql.DB, tr Trace, limit int, skip func(path string) bool) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	_, onChain := chainMain(tr)
	if len(onChain) == 0 {
		return nil, nil
	}
	b := ix.bodies(ctx, db)
	var text strings.Builder
	sources := map[string]bool{}
	tables := map[string]string{} // table key → name, the tables the chain's functions use
	syms := make([]int64, 0, len(onChain))
	for sym := range onChain {
		syms = append(syms, sym)
	}
	slices.Sort(syms)
	for _, sym := range syms {
		s := ix.symbols[sym]
		if s == nil {
			continue
		}
		sources[ix.files[s.fileID].sourceID] = true
		body, err := b.of(sym)
		if err != nil {
			return nil, err
		}
		text.WriteString(body + "\n")
		for _, d := range ix.dbBySym[sym] {
			tables[tableKey(strconv.FormatInt(d.tableFile, 10), d.table)] = d.table
		}
	}
	cols := ix.readColumns(tables, text.String())
	up := ix.reverseCalls()
	var out []Place
	seen := map[int64]bool{}
	for _, c := range cols {
		if len(out) >= limit {
			break
		}
		hits, err := ix.computing(ctx, db, c.name, sources, onChain, skip)
		if err != nil {
			return nil, err
		}
		via := c.table + "." + c.name
		for _, h := range hits {
			if seen[h.sym] {
				continue
			}
			os := ix.symbols[h.sym]
			var saver int64
			if !ix.writes(os.fileID, c.table) {
				// the caller saving it: a function calling the origin whose file writes the table
				for _, u := range up[h.sym] {
					us := ix.symbols[u]
					if us != nil && !onChain[u] && !seen[u] && (skip == nil || !skip(ix.files[us.fileID].path)) && ix.writes(us.fileID, c.table) {
						saver = u
						break
					}
				}
				if saver == 0 {
					continue // nothing seen storing it in the table
				}
			}
			seen[h.sym] = true
			out = append(out, Place{Label: symLabel(os), Source: ix.sourceName(ix.files[os.fileID].sourceID), Path: ix.files[os.fileID].path, Line: h.line, Via: via})
			if us := ix.symbols[saver]; us != nil && len(out) < limit {
				seen[saver] = true
				out = append(out, Place{Label: symLabel(us), Source: ix.sourceName(ix.files[us.fileID].sourceID), Path: ix.files[us.fileID].path, Line: us.line, Via: "saves " + via})
			}
			break
		}
	}
	return out, nil
}

type readColumn struct {
	table, name string
	n           int // times the chain's functions name it
}

// readColumns are the columns of tables the chain's text names as words,
// the ones at most originShared tables have and that are not bookkeeping,
// most named first (originColumns at most).
func (ix *index) readColumns(tables map[string]string, text string) []readColumn {
	shared := map[string]int{}
	for _, def := range ix.tableDefs {
		for _, c := range slices.Compact(slices.Sorted(slices.Values(def.columns))) {
			shared[c]++
		}
	}
	keys := make([]string, 0, len(tables))
	for k := range tables {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []readColumn
	have := map[string]bool{}
	for _, k := range keys {
		name := tables[k]
		def, ok := ix.tableDefs[tableDefKey(ix, k, name)]
		if !ok {
			continue
		}
		for _, c := range def.columns {
			if have[c] || bookkeeping(c) || shared[c] > originShared || utf8.RuneCountInString(c) < originMinRunes {
				continue
			}
			if n := len(wordOf(c).FindAllStringIndex(text, -1)); n > 0 {
				have[c] = true
				out = append(out, readColumn{table: name, name: c, n: n})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b readColumn) int { return cmp.Compare(b.n, a.n) })
	return out[:min(len(out), originColumns)]
}

// tableDefKey is the tableDefs key of a db edge's table (keyed by the
// declaring file's source).
func tableDefKey(ix *index, edgeKey, name string) string {
	file, _, _ := strings.Cut(edgeKey, "\x00")
	id, err := strconv.ParseInt(file, 10, 64)
	if err != nil || ix.files[id] == nil {
		return ""
	}
	return tableKey(ix.files[id].sourceID, name)
}

// wordOf matches name as a whole word (letters, digits and _ around it are
// another word).
func wordOf(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$])` + regexp.QuoteMeta(name) + `(?:$|[^\p{L}\p{N}_$])`)
}

// originHit is a function assigning a column computed values: the line of
// its first and how many such lines it has.
type originHit struct {
	sym         int64
	line, count int
}

// computing are the functions of the sources (not the chain's, not
// skipped) assigning column a computed value, the most such lines first,
// then by path and line.
func (ix *index) computing(ctx context.Context, db *sql.DB, column string, sources map[string]bool, onChain map[int64]bool, skip func(string) bool) ([]originHit, error) {
	rows, err := db.QueryContext(ctx, `SELECT rowid FROM code_fts WHERE code_fts MATCH ?`, `"`+strings.ReplaceAll(column, `"`, `""`)+`"`)
	if err != nil {
		return nil, fmt.Errorf("flow origins %s: %w", column, err)
	}
	var files []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if f := ix.files[id]; f != nil && sources[f.sourceID] && (skip == nil || !skip(f.path)) {
			files = append(files, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b int64) int { return cmp.Compare(ix.files[a].path, ix.files[b].path) })
	files = files[:min(len(files), originFiles)]
	assign := assignOf(column)
	var hits []originHit
	for _, fid := range files {
		text, err := ix.content(ctx, db, fid)
		if err != nil {
			return nil, err
		}
		found := map[int64]*originHit{}
		var order []int64
		for i, l := range strings.Split(text, "\n") {
			if !computedAssign(assign, l, column) {
				continue
			}
			sym, err := enclosingFunc(ctx, db, fid, i+1)
			if err != nil {
				return nil, err
			}
			if sym == 0 || onChain[sym] || ix.symbols[sym] == nil {
				continue
			}
			if found[sym] == nil {
				found[sym] = &originHit{sym: sym, line: i + 1}
				order = append(order, sym)
			}
			found[sym].count++
		}
		for _, sym := range order {
			hits = append(hits, *found[sym])
		}
	}
	slices.SortStableFunc(hits, func(a, b originHit) int { return cmp.Compare(b.count, a.count) })
	return hits, nil
}

// assignOf matches column given a value: a key (`column: …`) or an
// assignment (`column = …`, `row.column = …`), not a comparison.
func assignOf(column string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$])` + regexp.QuoteMeta(column) + `\s*(?::|=[^=>])\s*(.+)$`)
}

// arith is an arithmetic operator between two operands.
var arith = regexp.MustCompile(`[\p{L}\p{N}_)\]]\s*[-+*/]\s*[\p{L}\p{N}_(]`)

// computedAssign: the line gives column a value computed from others (an
// arithmetic expression of two names or more not naming the column
// itself), outside comments and strings.
func computedAssign(assign *regexp.Regexp, line, column string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "#") {
		return false
	}
	m := assign.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	rhs := m[1]
	if i := strings.Index(rhs, "//"); i >= 0 {
		rhs = rhs[:i]
	}
	if strings.Contains(rhs, column) || strings.ContainsAny(rhs, "'\"`") {
		return false
	}
	names := 0
	for _, w := range strings.FieldsFunc(rhs, func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0xAC00 && r <= 0xD7A3)
	}) {
		if !(w[0] >= '0' && w[0] <= '9') {
			names++
		}
	}
	return names >= 2 && arith.MatchString(rhs)
}

// enclosingFunc is the innermost function or method of the file spanning line.
func enclosingFunc(ctx context.Context, db *sql.DB, fileID int64, line int) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE file_id = ? AND start_line <= ? AND end_line >= ? AND kind IN ('function', 'method')
		ORDER BY end_line - start_line, id LIMIT 1`, fileID, line, line).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// writes reports whether the file inserts into or updates table.
func (ix *index) writes(fileID int64, table string) bool {
	for _, d := range ix.dbByFile[fileID] {
		if d.table == table && (d.op == "insert" || d.op == "update") {
			return true
		}
	}
	for _, sym := range ix.fileSyms[fileID] {
		for _, d := range ix.dbBySym[sym] {
			if d.table == table && (d.op == "insert" || d.op == "update") {
				return true
			}
		}
	}
	return false
}
