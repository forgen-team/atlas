package changes

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Part is a piece of an added or removed feature: a screen (a component),
// an API route, a function or a table, with its line of code.
type Part struct {
	Kind string `json:"kind"` // screen | route | function | table
	Name string `json:"name"`
	File string `json:"file"` // "<repo>:<path>"
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

const (
	// ShownParts is how many parts a feature lists (MoreParts: the rest) —
	// the screen shows a dozen and the rest on asking.
	ShownParts = 200
	// partFiles bounds the files of a feature read for its parts.
	partFiles = 40
)

var partOrder = map[string]int{"screen": 0, "route": 1, "function": 2, "table": 3}

// parts are the screens, routes, exported functions and tables of the
// files (file keys of the repository) in the snapshot.
func (t *texts) parts(ctx context.Context, snap, repo string, files []string) ([]Part, int, error) {
	if snap == "" {
		return nil, 0, nil
	}
	noise := noiseOf{}
	var out []Part
	for i, k := range files {
		if i >= partFiles {
			break
		}
		p := pathOf(k)
		if noise.is(p) {
			continue
		}
		l, ok, err := t.lines(ctx, snap, p)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			continue
		}
		text := func(n int) string {
			if n < 1 || n > len(l) {
				return ""
			}
			return strings.TrimSpace(l[n-1])
		}
		rows, err := t.db.QueryContext(ctx, `SELECT 'route', UPPER(COALESCE(r.method, '')) || ' ' || r.path_pattern, COALESCE(r.method, '') || ' ' || r.path_pattern, COALESCE(y.start_line, 0)
			FROM routes r JOIN files f ON f.id = r.file_id LEFT JOIN symbols y ON y.id = r.handler_symbol WHERE f.snapshot_id = ? AND f.path = ?
			UNION ALL SELECT CASE y.kind WHEN 'component' THEN 'screen' ELSE 'function' END, y.name, ' ', COALESCE(y.start_line, 0)
			FROM symbols y JOIN files f ON f.id = y.file_id WHERE f.snapshot_id = ? AND f.path = ? AND y.exported = 1 AND y.kind IN ('component', 'function', 'class')
			UNION ALL SELECT 'table', t.name, ' ', COALESCE(t.line, 0) FROM db_tables t JOIN files f ON f.id = t.file_id WHERE f.snapshot_id = ? AND f.path = ?`,
			snap, p, snap, p, snap, p)
		if err != nil {
			return nil, 0, fmt.Errorf("parts: %w", err)
		}
		for rows.Next() {
			var x Part
			var pattern string
			if err := rows.Scan(&x.Kind, &x.Name, &pattern, &x.Line); err != nil {
				rows.Close()
				return nil, 0, err
			}
			x.Name = strings.TrimSpace(x.Name)
			if x.Kind == "route" {
				method, path, _ := strings.Cut(pattern, " ")
				if n := routeLine(l, method, path); n > 0 {
					x.Line = n
				}
			}
			x.File, x.Text = repo+":"+p, text(x.Line)
			out = append(out, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return partOrder[out[i].Kind] < partOrder[out[j].Kind] })
	if len(out) > ShownParts {
		return out[:ShownParts], len(out) - ShownParts, nil
	}
	return out, 0, nil
}

// usersOfRemoved are the places that used what the removed files offered:
// the users of the breaking changes defined in them, still using ones first.
func usersOfRemoved(files []string, breaks []Break) ([]User, int) {
	in := map[string]bool{}
	for _, k := range files {
		in[k] = true
	}
	var all []User
	seen := map[string]bool{}
	for _, b := range breaks {
		if b.Change != "removed" || !in[b.File] {
			continue
		}
		for _, x := range b.Users {
			if k := x.File + "#" + fmt.Sprint(x.Line); !seen[k] {
				seen[k] = true
				all = append(all, x)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Still && !all[j].Still })
	if len(all) > ShownUsers {
		return all[:ShownUsers], len(all) - ShownUsers
	}
	return all, 0
}
