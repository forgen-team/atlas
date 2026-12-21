package impactask

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
)

// A question giving the values a thing has now in a list ("환자 상태를
// 지금(대기·정비·수금·수금완료)에 더해 …") changes the code listing those
// values together: the type or the constant holding them (DeskStatusType =
// '대기' | '정비' | …), whose users are what a new value reaches. The values
// are not tables or columns of their own (수금 is also a table).
const (
	valueListMin    = 3  // values a list gives at least
	valueMaxRunes   = 10 // a value is a short word, not a phrase
	valueListTarget = 4  // declarations taken at most
)

// valueListRe is a parenthesized list of the question.
var valueListRe = regexp.MustCompile(`\(([^()]*)\)`)

// valueList is the values the question lists in parentheses, separated by
// · or , (each a short word without spaces), and the question without the
// list; nil when it lists none.
func valueList(question string) ([]string, string) {
	for _, m := range valueListRe.FindAllStringSubmatchIndex(question, -1) {
		inner := question[m[2]:m[3]]
		var vals []string
		for _, p := range strings.FieldsFunc(inner, func(r rune) bool { return r == '·' || r == ',' || r == '、' }) {
			p = strings.TrimSpace(p)
			if p == "" || strings.ContainsAny(p, " \t") || utf8.RuneCountInString(p) > valueMaxRunes {
				vals = nil
				break
			}
			vals = append(vals, p)
		}
		if len(vals) >= valueListMin {
			return vals, question[:m[0]] + " " + question[m[1]:]
		}
	}
	return nil, question
}

// quotedRe is a quoted literal on a line.
var quotedRe = regexp.MustCompile("['\"`]([^'\"`\\s]+)['\"`]")

// valueListTargets are the data declarations (a type, a constant) of the
// latest snapshots quoting all the values on one line, outside tests, the
// most values quoted first, types before constants.
func valueListTargets(ctx context.Context, db *sql.DB, values []string) ([]Target, error) {
	if len(values) < valueListMin {
		return nil, nil
	}
	// the index is of trigrams: a value of three letters or more narrows the
	// files through it, every value is then looked for in the text
	var match []string
	var where []string
	var args []any
	for _, v := range values {
		if utf8.RuneCountInString(v) >= 3 {
			match = append(match, `"`+strings.ReplaceAll(v, `"`, `""`)+`"`)
		}
		where = append(where, "instr(c.content, ?) > 0")
		args = append(args, v)
	}
	if len(match) > 0 {
		where = append(where, "code_fts MATCH ?")
		args = append(args, strings.Join(match, " AND "))
	}
	rows, err := db.QueryContext(ctx, `SELECT c.rowid, c.content FROM code_fts c JOIN files f ON f.id = c.rowid
		WHERE `+strings.Join(where, " AND ")+` AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) ORDER BY c.rowid`, args...)
	if err != nil {
		return nil, fmt.Errorf("value list: %w", err)
	}
	type line struct {
		file int64
		no   int
		n    int
	}
	var lines []line
	for rows.Next() {
		var id int64
		var content string
		if err := rows.Scan(&id, &content); err != nil {
			rows.Close()
			return nil, err
		}
		for i, l := range strings.Split(content, "\n") {
			quoted := map[string]bool{}
			for _, q := range quotedRe.FindAllStringSubmatch(l, -1) {
				quoted[q[1]] = true
			}
			n := 0
			for _, v := range values {
				if quoted[v] {
					n++
				}
			}
			if n == len(values) {
				lines = append(lines, line{id, i + 1, n})
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	type hit struct {
		t    Target
		kind string
		path string
	}
	var hits []hit
	seen := map[string]bool{}
	for _, l := range lines {
		var src, path, symbol, kind string
		err := db.QueryRowContext(ctx, `SELECT s.name, f.path, y.symbol_path, y.kind FROM symbols y JOIN files f ON f.id = y.file_id
			JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources s ON s.id = sn.source_id
			WHERE y.file_id = ? AND y.start_line <= ? AND y.end_line >= ? AND y.kind IN ('type', 'const', 'enum')
			ORDER BY y.end_line - y.start_line LIMIT 1`, l.file, l.no, l.no).Scan(&src, &path, &symbol, &kind)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if filerole.IsTest(path) || filerole.Noise(filerole.Of(path)) || leftOutOfFind(path, "") {
			continue
		}
		// a declaration copied into another source (a submodule, the old
		// app) is the same list: the first one stands for it
		_, name, _ := strings.Cut(symbol, "#")
		if seen[name] {
			continue
		}
		seen[name] = true
		key := src + ":" + symbol
		hits = append(hits, hit{Target{Key: key, Label: key}, kind, path})
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if (a.kind == "type") != (b.kind == "type") {
			if a.kind == "type" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	var out []Target
	for _, h := range hits[:min(len(hits), valueListTarget)] {
		out = append(out, h.t)
	}
	return out, nil
}
