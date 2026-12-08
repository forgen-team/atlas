package graph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// claimSpecs makes the card's claims: a summary sentence, then one sentence
// per route (its registration line), table (its definition line), HTTP
// request (its call line) and exported entry symbol (its first line); a
// component with none of these gets one exported symbol of its own. A
// route whose line cannot be found is left out. files caches file lines.
func claimSpecs(ctx context.Context, db *sql.DB, workspaceID string, c *Component, files map[[2]string][]string, l outlang.Lang) ([]claimSpec, error) {
	base := claimSpec{snapshotID: c.snapshotID, workspaceID: workspaceID}
	specs, err := routeSpecs(ctx, db, base, c, files, l)
	if err != nil {
		return nil, err
	}
	at := func(text, path string, line int, symbolPath string) {
		s := base
		s.text, s.path, s.start, s.end, s.symbolPath = text, path, line, line, symbolPath
		specs = append(specs, s)
	}
	for _, t := range c.Detail.Tables[:min(MaxTableClaims, len(c.Detail.Tables))] {
		if t.Line > 0 {
			at(fmt.Sprintf(pick(l, "Defines DB table `%s`.", "DB 표 `%s` 를 정의한다."), t.Name), t.File, t.Line, "")
		}
	}
	for _, h := range c.Detail.HTTPCalls[:min(MaxHTTPClaims, len(c.Detail.HTTPCalls))] {
		if h.Line > 0 {
			at(fmt.Sprintf(pick(l, "Sends HTTP request `%s` (%s).", "HTTP 요청 `%s` 를 보낸다 (%s)."), h.URL, strings.TrimSpace(h.Method+" "+h.URL)), h.File, h.Line, "")
		}
	}
	n := 0
	for _, e := range c.Detail.Entrypoints {
		if e.Kind == "export" && e.Line > 0 && n < MaxExportClaims {
			at(fmt.Sprintf(pick(l, "Exports `%s`, used by other components.", "`%s` 를 내보내고 다른 컴포넌트가 쓴다."), e.Name), e.Path, e.Line, e.Path+"#"+e.Name)
			n++
		}
	}
	if len(specs) == 0 {
		name, path, line, err := ownExport(ctx, db, c)
		if err != nil || line == 0 {
			return nil, err
		}
		at(fmt.Sprintf(pick(l, "Exports `%s`.", "`%s` 를 내보낸다."), name), path, line, path+"#"+name)
	}
	specs = uniqueTexts(specs)
	sum := specs[0]
	sum.text = fmt.Sprintf(pick(l, "This component has %d code files, %d routes, %d DB tables and %d HTTP requests.", "이 컴포넌트는 코드 파일 %d개, 라우트 %d개, DB 표 %d개, HTTP 요청 %d개를 가진다."),
		c.Files, c.Detail.RouteCount, c.Detail.TableCount, c.Detail.HTTPCount)
	sum.symbolPath = ""
	return append([]claimSpec{sum}, specs...), nil
}

// uniqueTexts keeps the first claim of each sentence (two routes can read the same).
func uniqueTexts(specs []claimSpec) []claimSpec {
	seen := map[string]bool{}
	out := specs[:0]
	for _, s := range specs {
		if !seen[s.text] {
			seen[s.text] = true
			out = append(out, s)
		}
	}
	return out
}

func routeSpecs(ctx context.Context, db *sql.DB, base claimSpec, c *Component, files map[[2]string][]string, l outlang.Lang) ([]claimSpec, error) {
	var specs []claimSpec
	for _, r := range c.Detail.Routes {
		if len(specs) >= MaxRouteClaims {
			break
		}
		lines, err := fileLines(ctx, db, c.snapshotID, r.File, files)
		if err != nil {
			return nil, err
		}
		line, lit := routeLine(lines, r.Path)
		if line == 0 {
			continue
		}
		s := base
		s.path, s.start, s.end = r.File, line, line
		s.text = fmt.Sprintf(pick(l, "Registers route `%s` (%s).", "라우트 `%s` 를 등록한다 (%s)."), lit, strings.TrimSpace(r.Method+" "+r.Path))
		specs = append(specs, s)
	}
	return specs, nil
}

// ownExport is the component's exported top-level symbol with the most
// callers (any component), first by path when none is called.
func ownExport(ctx context.Context, db *sql.DB, c *Component) (name, path string, line int, err error) {
	if len(c.fileIDs) == 0 {
		return "", "", 0, nil
	}
	ids := make([]any, len(c.fileIDs))
	for i, v := range c.fileIDs {
		ids[i] = v
	}
	err = db.QueryRowContext(ctx, `SELECT y.name, f.path, y.start_line FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE y.file_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`) AND y.exported = 1 AND y.start_line > 0
		AND y.symbol_path = f.path || '#' || y.name
		ORDER BY (SELECT COUNT(*) FROM edges e WHERE e.to_symbol = y.id) DESC, f.path, y.start_line LIMIT 1`, ids...).Scan(&name, &path, &line)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, nil
	}
	return name, path, line, err
}

func fileLines(ctx context.Context, db *sql.DB, snapshotID, path string, cache map[[2]string][]string) ([]string, error) {
	key := [2]string{snapshotID, path}
	if l, ok := cache[key]; ok {
		return l, nil
	}
	content, err := evidence.FileContent(ctx, db, snapshotID, path)
	if errors.Is(err, evidence.ErrNotFound) {
		cache[key] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l := strings.Split(content, "\n")
	cache[key] = l
	return l, nil
}

// routeLine finds the line registering a route: the first line holding a
// quoted suffix of the pattern, longest suffix first (a mounted router
// file only names the part after its prefix). It returns the line number
// (1-based, 0 = not found) and the quoted text.
func routeLine(lines []string, pattern string) (int, string) {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	for i := range segs {
		if onlyParams(segs[i:]) {
			break
		}
		suffix := strings.Join(segs[i:], "/")
		for _, cand := range []string{"/" + suffix, suffix} {
			for n, l := range lines {
				for _, q := range []string{"'", `"`, "`"} {
					if strings.Contains(l, q+cand+q) {
						return n + 1, cand
					}
				}
			}
		}
	}
	return 0, ""
}

func onlyParams(segs []string) bool {
	for _, s := range segs {
		if s != "" && !strings.HasPrefix(s, ":") && !strings.ContainsAny(s, "{}*$") {
			return false
		}
	}
	return true
}
