package extract

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// CallerLimit bounds a callers read.
const CallerLimit = 200

// callerKinds are the edges that mean "uses": imports, calls, http calls
// and submodule references (db and route edges are not callers).
const callerKinds = `('import','call_resolved','call_name_only','http','submodule')`

// LatestCodeSnapshots is the newest done, extracted snapshot of each
// enabled source at any extractor version (the rule of internal/flow and
// internal/graph): a copy extracted by an older version still answers.
// The impact walk reads the same set.
const LatestCodeSnapshots = `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
	WHERE src.enabled = 1 AND s.status = 'done' AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
	AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// certaintyRank orders edge certainties from the surest.
var certaintyRank = map[string]int{"static": 0, "scip": 0, "string_match": 1, "name_only": 2}

// Caller is a file or a symbol that imports, calls or http-calls a target
// (파일 대상 연결 탭의 "부르는 곳"). Target is the file target id of the
// caller ("<source>:<path>[#symbol]").
type Caller struct {
	Target    string   `json:"target"`
	Source    string   `json:"source"`
	Path      string   `json:"path"`
	Symbol    string   `json:"symbol,omitempty"` // symbol path inside the file, "" = file level
	Kinds     []string `json:"kinds"`            // edges.kind values, surest certainty first
	Certainty string   `json:"certainty"`        // the surest edge certainty
	Line      int      `json:"line,omitempty"`   // first call site
	Count     int      `json:"count"`
}

// Callers is the answer of a callers read.
type Callers struct {
	Found     bool     `json:"found"` // the target is in the latest snapshots
	Callers   []Caller `json:"callers"`
	Truncated bool     `json:"truncated"`
}

// FindCallers lists what uses a file or symbol of the latest snapshots.
// target is "[source:]path[#symbol]" (the impact/file target id): a file
// target gets one row per calling file (calls inside the file are left out),
// a symbol target one row per calling symbol (or file, for top-level use).
func FindCallers(ctx context.Context, db *sql.DB, target string) (Callers, error) {
	out := Callers{Callers: []Caller{}}
	source, file, name := splitTarget(strings.TrimSpace(target))
	if file == "" {
		return out, nil
	}
	fileIDs, symIDs, err := resolveTarget(ctx, db, source, file, name)
	if err != nil || len(fileIDs) == 0 || (name != "" && len(symIDs) == 0) {
		return out, err
	}
	out.Found = true
	cond, group, args := `e.to_file IN (%s) AND e.from_file <> e.to_file`, `e.from_file`, fileIDs
	if name != "" {
		cond, group, args = `e.to_symbol IN (%s) AND COALESCE(e.from_symbol, 0) <> e.to_symbol`, `e.from_file, COALESCE(e.from_symbol, 0)`, symIDs
	}
	q := `SELECT src.name, ff.path, CASE WHEN ? = '' THEN '' ELSE COALESCE(fs.symbol_path, '') END, e.kind, e.certainty, MIN(COALESCE(e.site_line, 0)), COUNT(*)
		FROM edges e JOIN files ff ON ff.id = e.from_file JOIN snapshots sn ON sn.id = ff.snapshot_id JOIN sources src ON src.id = sn.source_id
		LEFT JOIN symbols fs ON fs.id = e.from_symbol
		WHERE ` + fmt.Sprintf(cond, placeholders(len(args))) + ` AND e.kind IN ` + callerKinds + ` AND ff.snapshot_id IN (` + LatestCodeSnapshots + `)
		GROUP BY ` + group + `, e.kind, e.certainty`
	rows, err := db.QueryContext(ctx, q, append([]any{name}, args...)...)
	if err != nil {
		return out, fmt.Errorf("callers of %s: %w", target, err)
	}
	merged, err := mergeCallers(rows)
	if err != nil {
		return out, err
	}
	out.Truncated = len(merged) > CallerLimit
	out.Callers = merged[:min(len(merged), CallerLimit)]
	return out, nil
}

// splitTarget reads "[source:]path[#symbol]" (a source has no "/" or "#").
func splitTarget(t string) (source, file, name string) {
	if i := strings.IndexByte(t, ':'); i > 0 && !strings.ContainsAny(t[:i], "/#") {
		source, t = t[:i], t[i+1:]
	}
	file, name, _ = strings.Cut(t, "#")
	return source, file, name
}

// resolveTarget finds the latest file ids of the path (in the named source,
// by name or id) and, when name is set, the symbol ids "path#name" in them.
func resolveTarget(ctx context.Context, db *sql.DB, source, file, name string) (files, syms []any, err error) {
	rows, err := db.QueryContext(ctx, `SELECT f.id, COALESCE(s.id, 0) FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		LEFT JOIN symbols s ON s.file_id = f.id AND s.symbol_path = ? AND ? <> ''
		WHERE f.path = ? AND f.snapshot_id IN (`+LatestCodeSnapshots+`) AND (? = '' OR src.name = ? OR src.id = ?) ORDER BY f.id, s.id`,
		file+"#"+name, name, file, source, source, source)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve %s: %w", file, err)
	}
	defer rows.Close()
	seen := map[int64]bool{}
	for rows.Next() {
		var f, s int64
		if err := rows.Scan(&f, &s); err != nil {
			return nil, nil, err
		}
		if !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
		if s != 0 {
			syms = append(syms, s)
		}
	}
	return files, syms, rows.Err()
}

// mergeCallers folds the (caller, kind, certainty) rows into one row per
// caller: kinds listed, the surest certainty kept, counts summed.
func mergeCallers(rows *sql.Rows) ([]Caller, error) {
	defer rows.Close()
	idx := map[string]int{}
	var out []Caller
	for rows.Next() {
		var c Caller
		var kind, certainty string
		if err := rows.Scan(&c.Source, &c.Path, &c.Symbol, &kind, &certainty, &c.Line, &c.Count); err != nil {
			return nil, err
		}
		c.Symbol = strings.TrimPrefix(c.Symbol, c.Path+"#")
		c.Target = c.Source + ":" + c.Path
		if c.Symbol != "" {
			c.Target += "#" + c.Symbol
		}
		i, ok := idx[c.Target]
		if !ok {
			idx[c.Target] = len(out)
			c.Kinds, c.Certainty = []string{kind}, certainty
			out = append(out, c)
			continue
		}
		mergeInto(&out[i], c, kind, certainty)
	}
	slices.SortStableFunc(out, func(a, b Caller) int {
		return cmp.Or(cmp.Compare(certaintyRank[a.Certainty], certaintyRank[b.Certainty]), cmp.Compare(b.Count, a.Count),
			cmp.Compare(a.Source, b.Source), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Symbol, b.Symbol))
	})
	return out, rows.Err()
}

func mergeInto(dst *Caller, c Caller, kind, certainty string) {
	dst.Count += c.Count
	if c.Line > 0 && (dst.Line == 0 || c.Line < dst.Line) {
		dst.Line = c.Line
	}
	if certaintyRank[certainty] < certaintyRank[dst.Certainty] {
		dst.Certainty = certainty
		dst.Kinds = append([]string{kind}, slices.DeleteFunc(dst.Kinds, func(k string) bool { return k == kind })...)
	} else if !slices.Contains(dst.Kinds, kind) {
		dst.Kinds = append(dst.Kinds, kind)
	}
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
