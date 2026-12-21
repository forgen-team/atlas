package impactask

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
)

// A question adding a new thing of a kind by example ("'gclid' 같은 새
// 조건을 추가") changes where the things of that kind are listed: the code
// listing the example's siblings — the other columns of its table — under a
// name of the kind the question names (FILTER_COLUMNS lists url_path,
// referrer_domain, utm_source… for "필터"). The example is not listed there
// yet; that is the change.
const (
	registryMinSiblings = 3 // sibling columns a list names at least
	registryMax         = 2 // lists taken at most
	siblingMinLen       = 4 // shorter column names (id, os) are in every text
)

// registryTargets are the symbols whose name spells a question concept and
// whose code names registryMinSiblings columns or more of an example
// column's table, the most columns first.
func registryTargets(ctx context.Context, db *sql.DB, question string, examples []columnRef) ([]Target, error) {
	if len(examples) == 0 {
		return nil, nil
	}
	concepts, err := ask.ConceptsFor(ctx, db, question)
	if err != nil {
		return nil, fmt.Errorf("concepts: %w", err)
	}
	var kinds []string
	for _, c := range concepts {
		kinds = append(kinds, codeTerms(c)...)
	}
	siblings := map[string]bool{}
	for _, e := range examples {
		cols, err := tableColumns(ctx, db, e.source, e.path, e.table)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			if len(c) >= siblingMinLen && c != e.column {
				siblings[c] = true
			}
		}
	}
	if len(kinds) == 0 || len(siblings) == 0 {
		return nil, nil
	}
	// a list is data — a const, a type, an enum — not code that queries
	// the columns (a function, a method) nor the table's own definition
	rows, err := db.QueryContext(ctx, `SELECT s.name, f.path, y.symbol_path, y.name, y.start_line, y.end_line, f.id FROM symbols y
		JOIN files f ON f.id = y.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources s ON s.id = sn.source_id
		WHERE f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) AND y.end_line > y.start_line AND y.kind NOT IN ('function', 'method', 'class', 'model') ORDER BY y.id`)
	if err != nil {
		return nil, fmt.Errorf("symbols: %w", err)
	}
	type cand struct {
		source, path, symbol string
		start, end           int
		file                 int64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var name string
		if err := rows.Scan(&c.source, &c.path, &c.symbol, &name, &c.start, &c.end, &c.file); err != nil {
			rows.Close()
			return nil, err
		}
		if filerole.IsTest(c.path) || !spells(normIdent(name), kinds) {
			continue
		}
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	type hit struct {
		t Target
		n int
	}
	var hits []hit
	content := map[int64][]string{}
	for _, c := range cands {
		lines, ok := content[c.file]
		if !ok {
			var text string
			if err := db.QueryRowContext(ctx, `SELECT content FROM code_fts WHERE rowid = ?`, c.file).Scan(&text); err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			lines = strings.Split(text, "\n")
			content[c.file] = lines
		}
		if c.start < 1 || c.end > len(lines) {
			continue
		}
		body := strings.Join(lines[c.start-1:c.end], "\n")
		n := 0
		for s := range siblings {
			if wordRe(s).MatchString(body) {
				n++
			}
		}
		if n >= registryMinSiblings {
			key := c.source + ":" + c.symbol
			hits = append(hits, hit{Target{Key: key, Label: key}, n})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.n - a.n })
	var out []Target
	for _, h := range hits[:min(len(hits), registryMax)] {
		out = append(out, h.t)
	}
	return out, nil
}

var wordRes = map[string]*regexp.Regexp{}

func wordRe(w string) *regexp.Regexp {
	if r, ok := wordRes[w]; ok {
		return r
	}
	r := regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)
	wordRes[w] = r
	return r
}

// tableColumns are the column names of a defined table.
func tableColumns(ctx context.Context, db *sql.DB, source, path, table string) ([]string, error) {
	var js string
	err := db.QueryRowContext(ctx, `SELECT t.columns_json FROM db_tables t JOIN files f ON f.id = t.file_id
		JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources s ON s.id = sn.source_id
		WHERE s.name = ? AND f.path = ? AND t.name = ? AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) LIMIT 1`, source, path, table).Scan(&js)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("table columns: %w", err)
	}
	var cols []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(js), &cols) != nil {
		return nil, nil
	}
	var out []string
	for _, c := range cols {
		out = append(out, c.Name)
	}
	return out, nil
}
