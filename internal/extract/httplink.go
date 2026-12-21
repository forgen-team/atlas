package extract

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// WorkspaceLinks reports a LinkWorkspace run.
type WorkspaceLinks struct {
	Snapshots int `json:"snapshots"`
	Routes    int `json:"routes"`
	Calls     int `json:"calls"`
	Matched   int `json:"matched"`
	Edges     int `json:"edges"`
	// TestCalls are the tests' requests to the app under test; TestLinks
	// their route matches (test_http_links, never http edges).
	TestCalls int `json:"testCalls"`
	TestLinks int `json:"testLinks"`
}

// latestExtracted selects the newest done snapshot of each source that has
// been extracted at this Version.
const latestExtracted = `SELECT s.id FROM snapshots s JOIN extract_runs r ON r.snapshot_id = s.id
	WHERE s.status = 'done' AND r.version = '` + Version + `' AND s.id = (SELECT s2.id FROM snapshots s2
	WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

type wsRoute struct {
	id, file int64
	source   string
	// prefixUnknown: its repository sets a global route prefix the
	// extractor cannot read (setGlobalPrefix(config value)).
	prefixUnknown bool
	sourceName    string
	handler       sql.NullInt64
	method        string
	path          string
	segs          []string
	filePath      string // the file that declares it
}

type wsCall struct {
	id, file int64
	sym      sql.NullInt64
	line     sql.NullInt64
	snapshot string
	method   string
	url      string
	client   string
	source   string // source id of the calling file
	path     string // calling file
	symPath  string // calling symbol ("" at file level)
	test     bool   // a test's request to the app under test (http_calls.test)
}

// LinkWorkspace rebuilds the workspace-wide links over the latest extracted
// snapshot of every source: http edges (each HTTP call URL matched to server
// route patterns: same segment count, :param / ${…} match any segment,
// literal segments must be equal, methods must agree, and only the
// best-scoring candidates are kept, see segmentScore; when they lie in
// several sources, the source the call's client instance matches most
// often unambiguously wins, see preferClientSource), unseen
// http_unmatched for calls no route matched, and cross-snapshot call
// targets whose symbol was not known when the edge was written.
func LinkWorkspace(ctx context.Context, db *sql.DB) (WorkspaceLinks, error) {
	var out WorkspaceLinks
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+latestExtracted+`)`).Scan(&out.Snapshots); err != nil {
		return out, fmt.Errorf("count snapshots: %w", err)
	}
	routes, err := loadRoutes(ctx, tx)
	if err != nil {
		return out, err
	}
	if err := markUnknownPrefixes(ctx, tx, routes); err != nil {
		return out, err
	}
	all, err := loadCalls(ctx, tx)
	if err != nil {
		return out, err
	}
	var calls, testCalls []wsCall
	for _, c := range all {
		if c.test {
			testCalls = append(testCalls, c)
		} else {
			calls = append(calls, c)
		}
	}
	out.Routes, out.Calls, out.TestCalls = len(routes), len(calls), len(testCalls)
	for _, q := range []string{`DELETE FROM edges WHERE kind = 'http'`, `DELETE FROM unseen WHERE kind = '` + UnseenHTTPUnmatched + `'`, `DELETE FROM test_http_links`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return out, fmt.Errorf("clear http links: %w", err)
		}
	}
	if err := insertHTTPLinks(ctx, tx, routes, calls, &out); err != nil {
		return out, err
	}
	if err := insertTestLinks(ctx, tx, routes, testCalls, &out); err != nil {
		return out, err
	}
	if err := fixCallTargets(ctx, tx); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func loadRoutes(ctx context.Context, tx *sql.Tx) ([]wsRoute, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.file_id, sn.source_id, src.name, r.handler_symbol, COALESCE(r.method,''), r.path_pattern, f.path
		FROM routes r JOIN files f ON f.id = r.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND COALESCE(r.framework,'') NOT IN `+rulepack.ScreenFrameworksSQL())
	if err != nil {
		return nil, fmt.Errorf("load routes: %w", err)
	}
	defer rows.Close()
	var out []wsRoute
	for rows.Next() {
		var r wsRoute
		if err := rows.Scan(&r.id, &r.file, &r.source, &r.sourceName, &r.handler, &r.method, &r.path, &r.filePath); err != nil {
			return nil, err
		}
		if isDynamicPath(r.path) {
			continue // its real path is configured at run time
		}
		r.segs = urlSegments(r.path)
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadCalls(ctx context.Context, tx *sql.Tx) ([]wsCall, error) {
	rows, err := tx.QueryContext(ctx, `SELECT h.id, h.file_id, h.symbol, h.line, f.snapshot_id, COALESCE(h.method,''), h.url_pattern, COALESCE(h.client,''),
		sn.source_id, f.path, COALESCE(y.symbol_path, ''), h.test
		FROM http_calls h JOIN files f ON f.id = h.file_id JOIN snapshots sn ON sn.id = f.snapshot_id LEFT JOIN symbols y ON y.id = h.symbol
		WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY h.id`)
	if err != nil {
		return nil, fmt.Errorf("load http calls: %w", err)
	}
	defer rows.Close()
	var out []wsCall
	for rows.Next() {
		var c wsCall
		if err := rows.Scan(&c.id, &c.file, &c.sym, &c.line, &c.snapshot, &c.method, &c.url, &c.client, &c.source, &c.path, &c.symPath, &c.test); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func insertHTTPLinks(ctx context.Context, tx *sql.Tx, routes []wsRoute, calls []wsCall, out *WorkspaceLinks) error {
	names := serviceTokens(routes)
	matches, gateway, apiPrefix := planHTTPLinks(routes, calls, names)
	for i, c := range calls {
		if len(matches[i]) == 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO unseen (snapshot_id, file_id, line, kind, note) VALUES (?, ?, ?, ?, ?)`,
				c.snapshot, c.file, c.line, UnseenHTTPUnmatched, c.method+" "+c.url); err != nil {
				return fmt.Errorf("insert unmatched: %w", err)
			}
			continue
		}
		out.Matched++
		for _, ri := range matches[i] {
			unnamed := routes[ri].source != c.source && !namesService(c, routes[ri].source, names)
			if err := insertHTTPEdge(ctx, tx, c, routes[ri], len(matches[i]), gateway[i], apiPrefix[i], unnamed); err != nil {
				return err
			}
			out.Edges++
		}
	}
	return nil
}

// planHTTPLinks matches every call to its routes (matchCall, then
// matchAPIPrefix, then matchUnknownPrefix), keeps the client instance's
// backend (preferClientSource) and drops weak cross-repository matches
// (httpweak.go). A call whose only matches were dropped as a minor target
// is tried once more behind an unknown global prefix in the targets its
// repository keeps.
func planHTTPLinks(routes []wsRoute, calls []wsCall, names map[string][]string) (matches [][]int, gateway, apiPrefix []bool) {
	bySegs := map[int][]int{}
	for i, r := range routes {
		bySegs[len(r.segs)] = append(bySegs[len(r.segs)], i)
	}
	matches = make([][]int, len(calls))
	gateway = make([]bool, len(calls))
	apiPrefix = make([]bool, len(calls))
	for i, c := range calls {
		matches[i], gateway[i] = matchCall(c, routes, bySegs, names)
		matches[i] = keepLiteralCross(c, routes, matches[i])
		if len(matches[i]) == 0 {
			gateway[i] = false
			matches[i] = matchAPIPrefix(c, routes, bySegs)
			apiPrefix[i] = len(matches[i]) > 0
		}
		if len(matches[i]) == 0 {
			matches[i] = keepLiteralCross(c, routes, matchUnknownPrefix(c, routes, bySegs, names))
			gateway[i] = len(matches[i]) > 0
		}
	}
	matchLearnedMounts(calls, routes, bySegs, matches, gateway, names)
	preferClientSource(calls, routes, matches)
	kept, emptied := dropMinorTargets(calls, routes, matches, names)
	for _, i := range emptied {
		c := calls[i]
		m := keepLiteralCross(c, routes, matchUnknownPrefix(c, routes, bySegs, names))
		m = slices.DeleteFunc(m, func(ri int) bool { return !kept[c.source][routes[ri].source] })
		matches[i], gateway[i], apiPrefix[i] = m, len(m) > 0, false
	}
	return matches, gateway, apiPrefix
}

// matchLearnedMounts: a router file is mounted once, so its routes share
// the prefix callers put before them. The prefixes the file's routes were
// reached behind (a gateway or unknown-prefix match to that file alone) are
// its mounts; a call still unmatched — typically to an all-parameter route
// like DELETE /:rid, which shares no literal with /record/:param — is tried
// behind them against that file's routes only. A call from a repository
// that serves routes or to an outside host is not tried (see matchCall).
func matchLearnedMounts(calls []wsCall, routes []wsRoute, bySegs map[int][]int, matches [][]int, gateway []bool, tokens map[string][]string) {
	files := map[string]map[int64]bool{} // mount → route files mounted there
	for i, c := range calls {
		if !gateway[i] || len(matches[i]) != 1 {
			continue
		}
		r := routes[matches[i][0]]
		segs := urlSegments(c.url)
		k := len(segs) - len(r.segs)
		if k < 1 || slices.Contains(segs[:k], ":") {
			continue
		}
		m := strings.Join(segs[:k], "/")
		if files[m] == nil {
			files[m] = map[int64]bool{}
		}
		files[m][r.file] = true
	}
	for i, c := range calls {
		if _, served := tokens[c.source]; served || len(matches[i]) > 0 || externalHost(c.url) {
			continue
		}
		segs := urlSegments(c.url)
		for k := 1; k <= 2 && k < len(segs); k++ {
			if slices.Contains(segs[:k], ":") {
				break
			}
			in := files[strings.Join(segs[:k], "/")]
			if len(in) == 0 {
				continue
			}
			m := matchRoutes(segs[k:], c.method, routes, bySegs, func(r wsRoute) bool { return in[r.file] && r.source != c.source })
			if len(m) > 0 {
				matches[i], gateway[i] = m, true
				break
			}
		}
	}
}

// namesService: the call itself points at the service — its env/config
// address, file or function name, or a gateway prefix of its path names it.
func namesService(c wsCall, svc string, tokens map[string][]string) bool {
	return callService(c, tokens) == svc || gatewayService(urlSegments(c.url), tokens) == svc
}

// insertHTTPEdge writes one http edge. unnamed: it crosses repositories on
// the path alone (no address, file, function or prefix names the target),
// shown as a string match only (문자열 대조).
func insertHTTPEdge(ctx context.Context, tx *sql.Tx, c wsCall, r wsRoute, candidates int, gateway, apiPrefix, unnamed bool) error {
	d := map[string]any{"httpCall": c.id, "route": r.id, "method": c.method, "url": c.url, "pattern": r.path, "candidates": candidates}
	if gateway {
		d["gatewayPrefix"] = true
	}
	if unnamed {
		d["unnamed"] = true
	}
	if apiPrefix {
		d["apiPrefix"] = true
	}
	if hint, ok := strings.CutPrefix(c.client, basePrefix); ok && hint != "" {
		d["base"] = hint
	}
	detail, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json)
		VALUES (?, ?, ?, ?, ?, 'http', 'string_match', ?, ?)`, c.snapshot, c.sym, c.file, r.handler, r.file, c.line, string(detail)); err != nil {
		return fmt.Errorf("insert http edge: %w", err)
	}
	return nil
}

// matchAPIPrefix: a full-stack app's client helper often puts /api before
// the path it is given (umami's useApi().get('/websites') reaches
// app/api/websites/route.ts). A call with no match is tried as /api + its
// path against the routes of its own repository only. A call whose address
// is read from env/config goes to another host and is not tried.
func matchAPIPrefix(c wsCall, routes []wsRoute, bySegs map[int][]int) []int {
	segs := urlSegments(c.url)
	if len(segs) == 0 || segs[0] == "api" || segs[0] == ":" || strings.HasPrefix(c.client, basePrefix) || isAbsURL(c.url) {
		return nil
	}
	return matchRoutes(append([]string{"api"}, segs...), c.method, routes, bySegs, func(r wsRoute) bool { return r.source == c.source })
}

// matchUnknownPrefix: routes of a repository whose global prefix is unknown
// (setGlobalPrefix(config value)) are reached by a call that carries one or
// two leading literal segments more (/api/account/menus → /account/menus).
// The edge is marked gatewayPrefix like a gateway match. A call from a
// repository that serves routes follows matchCall's rule: it reaches another
// repository only over an env/config address that names that service.
func matchUnknownPrefix(c wsCall, routes []wsRoute, bySegs map[int][]int, tokens map[string][]string) []int {
	if externalHost(c.url) {
		return nil // an outside host: see matchCall
	}
	allow := func(r wsRoute) bool { return r.prefixUnknown && r.source != c.source }
	if _, served := tokens[c.source]; served {
		svc := ""
		if strings.HasPrefix(c.client, basePrefix) {
			svc = callService(c, tokens)
		}
		if svc == "" || svc == c.source {
			return nil
		}
		allow = func(r wsRoute) bool { return r.prefixUnknown && r.source == svc }
	}
	segs := urlSegments(c.url)
	for k := 1; k <= 2 && k < len(segs); k++ {
		if segs[k-1] == ":" {
			break
		}
		if !slices.ContainsFunc(segs[k:], func(s string) bool { return s != ":" }) {
			break // the rest has no literal segment to match on
		}
		if m := matchRoutes(segs[k:], c.method, routes, bySegs, allow); len(m) > 0 {
			return m
		}
	}
	return nil
}

// markUnknownPrefixes sets prefixUnknown on the routes of repositories with
// an unseen route_prefix_unknown in their latest extracted snapshot.
func markUnknownPrefixes(ctx context.Context, tx *sql.Tx, routes []wsRoute) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT sn.source_id FROM unseen u JOIN snapshots sn ON sn.id = u.snapshot_id
		WHERE u.kind = ? AND u.snapshot_id IN (`+latestExtracted+`)`, UnseenRoutePrefix)
	if err != nil {
		return fmt.Errorf("load route prefixes: %w", err)
	}
	defer rows.Close()
	unknown := map[string]bool{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return err
		}
		unknown[s] = true
	}
	for i := range routes {
		routes[i].prefixUnknown = unknown[routes[i].source]
	}
	return rows.Err()
}

// preferClientSource: a client instance (axios.create …) talks to one
// backend, whose address is usually an env variable the extractor cannot
// read. The source its single-source matches point to most often is taken
// as its backend; a call of that instance whose candidates span several
// sources keeps only that backend's candidates (when it has any).
func preferClientSource(calls []wsCall, routes []wsRoute, matches [][]int) {
	votes := map[string]map[string]int{}
	for i, c := range calls {
		if src, ok := singleSource(routes, matches[i]); ok && c.client != "" {
			if votes[c.client] == nil {
				votes[c.client] = map[string]int{}
			}
			votes[c.client][src]++
		}
	}
	for i, c := range calls {
		if _, ok := singleSource(routes, matches[i]); ok || len(matches[i]) == 0 {
			continue
		}
		best := topVote(votes[c.client])
		var kept []int
		for _, ri := range matches[i] {
			if routes[ri].source == best {
				kept = append(kept, ri)
			}
		}
		if len(kept) > 0 {
			matches[i] = kept
		}
	}
}

func singleSource(routes []wsRoute, m []int) (string, bool) {
	if len(m) == 0 {
		return "", false
	}
	src := routes[m[0]].source
	for _, ri := range m[1:] {
		if routes[ri].source != src {
			return "", false
		}
	}
	return src, true
}

// topVote returns the source with the most votes ("" when none; ties go to the smaller id).
func topVote(v map[string]int) string {
	best, n := "", 0
	for src, c := range v {
		if c > n || c == n && src < best {
			best, n = src, c
		}
	}
	return best
}

// matchRoutes returns the best-scoring routes for a call among those allow keeps.
func matchRoutes(segs []string, method string, routes []wsRoute, bySegs map[int][]int, allow func(wsRoute) bool) []int {
	best, bestScore := []int(nil), -1
	for _, ri := range bySegs[len(segs)] {
		r := routes[ri]
		if method != "" && r.method != "ALL" && r.method != "" && !strings.EqualFold(method, r.method) {
			continue
		}
		if !allow(r) {
			continue
		}
		score, ok := segmentScore(segs, r.segs)
		if !ok {
			continue
		}
		switch {
		case score > bestScore:
			best, bestScore = []int{ri}, score
		case score == bestScore:
			best = append(best, ri)
		}
	}
	return best
}

// segmentScore: equal literals 2, parameter against parameter 1, a
// parameter against a literal 0 (it matches, but a route that declares a
// parameter there is the better match); different literals do not match.
func segmentScore(a, b []string) (int, bool) {
	score := 0
	for k := range a {
		switch {
		case a[k] == ":" && b[k] == ":":
			score++
		case a[k] == b[k]:
			score += 2
		case a[k] == ":" || b[k] == ":":
		default:
			return 0, false
		}
	}
	return score, true
}

// urlSegments normalizes a URL or route pattern: host, query and fragment
// dropped, empty segments removed, parameter segments (:id, {id}, *, and
// any segment holding a ${…} placeholder) become ":".
func urlSegments(u string) []string {
	u = urlPath(u)
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	var out []string
	for s := range strings.SplitSeq(u, "/") {
		switch {
		case s == "":
			continue
		case strings.HasPrefix(s, ":") || strings.HasPrefix(s, "{") || s == "*" || strings.Contains(s, ":param"):
			out = append(out, ":")
		default:
			out = append(out, s)
		}
	}
	return out
}

// fixCallTargets clears call targets whose symbol was replaced by a later
// extraction and fills cross-snapshot targets by exported name.
func fixCallTargets(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`UPDATE edges SET to_symbol = NULL WHERE to_symbol IS NOT NULL AND kind IN ('call_resolved','route')
			AND NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = edges.to_symbol)`,
		`UPDATE edges SET to_symbol = (SELECT s.id FROM symbols s WHERE s.file_id = edges.to_file AND s.exported = 1
			AND s.kind != 'method' AND s.name = json_extract(edges.detail_json, '$.export') ORDER BY s.id LIMIT 1)
			WHERE kind = 'call_resolved' AND to_symbol IS NULL AND to_file IS NOT NULL AND json_extract(detail_json, '$.export') IS NOT NULL`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("fix call targets: %w", err)
		}
	}
	return nil
}
