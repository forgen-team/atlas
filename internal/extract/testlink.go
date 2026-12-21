package extract

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// insertTestLinks matches the tests' requests to the app under test
// (http_calls.test) to routes and writes test_http_links. They are not http
// edges: the app's call graph, feature chains and route caller counts read
// http edges only, and a test is not a caller of the app.
func insertTestLinks(ctx context.Context, tx *sql.Tx, routes []wsRoute, calls []wsCall, out *WorkspaceLinks) error {
	if len(calls) == 0 {
		return nil
	}
	bySegs := map[int][]int{}
	for i, r := range routes {
		bySegs[len(r.segs)] = append(bySegs[len(r.segs)], i)
	}
	for _, c := range calls {
		m, prefix := matchTestCall(c, routes, bySegs)
		for _, ri := range m {
			d := map[string]any{"method": c.method, "url": c.url, "pattern": routes[ri].path, "candidates": len(m)}
			if prefix != "" {
				d["prefix"] = prefix
			}
			detail, err := json.Marshal(d)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO test_http_links (call_id, route_id, detail_json) VALUES (?, ?, ?)`,
				c.id, routes[ri].id, string(detail)); err != nil {
				return fmt.Errorf("insert test http link: %w", err)
			}
			out.TestLinks++
		}
	}
	return nil
}

// matchTestCall matches a test's request to the routes of its own
// repository — app.inject and supertest send it to the app in the same
// process, never to another service. A route read without the prefix its
// plugin is mounted under (register(routes, { prefix: '/desk' }), which the
// extractor may not see) is reached by the request with one or two leading
// literal segments more; prefix is then the part dropped ("/desk"), and of
// several such routes the ones whose file sits under a directory named like
// a dropped segment (src/desk/routes/…) are kept.
func matchTestCall(c wsCall, routes []wsRoute, bySegs map[int][]int) (m []int, prefix string) {
	segs := urlSegments(c.url)
	if isAbsURL(c.url) || !slices.ContainsFunc(segs, func(s string) bool { return s != ":" }) {
		return nil, ""
	}
	own := func(r wsRoute) bool { return r.source == c.source }
	if m := matchRoutes(segs, c.method, routes, bySegs, own); len(m) > 0 {
		return m, ""
	}
	for k := 1; k <= 2 && k < len(segs); k++ {
		if segs[k-1] == ":" || !slices.ContainsFunc(segs[k:], func(s string) bool { return s != ":" }) {
			break
		}
		m := matchRoutes(segs[k:], c.method, routes, bySegs, own)
		if len(m) == 0 {
			continue
		}
		dropped := segs[:k]
		under := slices.DeleteFunc(slices.Clone(m), func(ri int) bool {
			dirs := strings.Split(routes[ri].filePath, "/")
			return !slices.ContainsFunc(dropped, func(s string) bool { return slices.Contains(dirs[:len(dirs)-1], s) })
		})
		if len(under) > 0 {
			m = under
		}
		return m, "/" + strings.Join(dropped, "/")
	}
	return nil, ""
}
