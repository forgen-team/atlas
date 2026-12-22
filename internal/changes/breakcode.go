package changes

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ShownWas is how many lines of a breaking change's code are kept.
const ShownWas = 8

// lineText is line n of a snapshot's file, trimmed ("" when it is not there).
func (u *usage) lineText(ctx context.Context, snap, p string, n int) (string, error) {
	l, ok, err := u.t.lines(ctx, snap, p)
	if err != nil || !ok || n < 1 || n > len(l) {
		return "", err
	}
	return strings.TrimSpace(l[n-1]), nil
}

// codeAt is lines from–to of a snapshot's file as op lines (at most
// ShownWas) and how many were left out.
func (u *usage) codeAt(ctx context.Context, snap, p string, from, to int, op string) ([]Line, int, error) {
	l, ok, err := u.t.lines(ctx, snap, p)
	if err != nil || !ok || from < 1 {
		return nil, 0, err
	}
	to = max(to, from)
	more := 0
	if to-from+1 > ShownWas {
		more, to = to-from+1-ShownWas, from+ShownWas-1
	}
	var out []Line
	for i, text := range span(l, from, to) {
		x := Line{Op: op, Text: text}
		if op == "-" {
			x.Old = from + i
		} else {
			x.New = from + i
		}
		out = append(out, x)
	}
	return out, more, nil
}

// place is where a route, table, column or exported name is defined in a
// snapshot: its file and lines (0 when it is not there).
type place struct {
	path     string
	from, to int
}

func (u *usage) placeOf(ctx context.Context, snap, kind, name, near string) (place, error) {
	var p place
	switch kind {
	case "export":
		err := u.db.QueryRowContext(ctx, `SELECT f.path, COALESCE(y.start_line, 0), COALESCE(y.end_line, 0) FROM symbols y JOIN files f ON f.id = y.file_id
			WHERE f.snapshot_id = ? AND y.name = ? AND y.exported = 1 ORDER BY f.path = ? DESC, y.start_line LIMIT 1`, snap, name, near).Scan(&p.path, &p.from, &p.to)
		if errors.Is(err, sql.ErrNoRows) {
			return place{}, nil
		}
		return p, err
	case "route":
		method, pattern, ok := strings.Cut(name, " ")
		if !ok {
			method, pattern = "", name
		}
		var handler int
		err := u.db.QueryRowContext(ctx, `SELECT f.path, COALESCE(y.start_line, 0) FROM routes r JOIN files f ON f.id = r.file_id LEFT JOIN symbols y ON y.id = r.handler_symbol
			WHERE f.snapshot_id = ? AND UPPER(COALESCE(r.method, '')) = ? AND r.path_pattern = ? ORDER BY f.path = ? DESC LIMIT 1`, snap, method, pattern, near).Scan(&p.path, &handler)
		if errors.Is(err, sql.ErrNoRows) {
			return place{}, nil
		}
		if err != nil {
			return p, err
		}
		l, _, err := u.t.lines(ctx, snap, p.path)
		if err != nil {
			return p, err
		}
		p.from = routeLine(l, method, pattern)
		if p.from == 0 {
			p.from = handler
		}
		p.to = p.from
		return p, nil
	case "table", "column":
		table, col, _ := strings.Cut(name, ".")
		err := u.db.QueryRowContext(ctx, `SELECT f.path, COALESCE(t.line, 0) FROM db_tables t JOIN files f ON f.id = t.file_id
			WHERE f.snapshot_id = ? AND t.name = ? ORDER BY f.path = ? DESC, t.line LIMIT 1`, snap, table, near).Scan(&p.path, &p.from)
		if errors.Is(err, sql.ErrNoRows) {
			return place{}, nil
		}
		if err != nil {
			return p, err
		}
		p.to = p.from + ShownWas - 1
		if kind == "column" {
			l, _, err := u.t.lines(ctx, snap, p.path)
			if err != nil {
				return p, err
			}
			if at := named(strings.Join(l, "\n"), col, true); len(at) > 0 {
				p.from, p.to = at[0], at[0]
			} else if at := named(strings.Join(l, "\n"), col, false); len(at) > 0 {
				p.from, p.to = at[0], at[0]
			}
		}
		return p, nil
	}
	return p, nil
}

// routeLine is the first code line naming the route's path in quotes — the
// whole pattern, else its end (a router mounted under a prefix names less)
// — on a line naming its method when there is one.
func routeLine(l []string, method, pattern string) int {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	m := strings.ToLower(method)
	for _, withMethod := range []bool{true, false} {
		if withMethod && m == "" {
			continue
		}
		for k := 0; k < len(segs); k++ {
			tail := "/" + strings.Join(segs[k:], "/")
			if tail == "/" {
				break
			}
			for i, line := range l {
				if withMethod && !strings.Contains(strings.ToLower(line), m) {
					continue
				}
				for _, q := range []string{"'", `"`, "`"} {
					if strings.Contains(line, q+tail+q) || strings.Contains(line, q+strings.TrimPrefix(tail, "/")+q) {
						return i + 1
					}
				}
			}
		}
	}
	return 0
}

// code gives a breaking change its code before (and a renamed one's code now).
func (u *usage) code(ctx context.Context, b *Break) error {
	prev, now := u.prevOf(), u.nowOf[u.repo]
	near := pathOf(b.File)
	was, err := u.placeOf(ctx, prev, b.Kind, b.Name, near)
	if err != nil {
		return err
	}
	if was.path != "" && was.from > 0 {
		if b.Was, b.WasMore, err = u.codeAt(ctx, prev, was.path, was.from, was.to, "-"); err != nil {
			return err
		}
	}
	if b.Change != "renamed" || b.To == "" {
		return nil
	}
	is, err := u.placeOf(ctx, now, b.Kind, b.To, near)
	if err != nil || is.path == "" || is.from == 0 {
		return err
	}
	b.Is, _, err = u.codeAt(ctx, now, is.path, is.from, is.from+min(is.to-is.from, 2), "+")
	return err
}
