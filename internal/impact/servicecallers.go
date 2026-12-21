package impact

import (
	"fmt"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/filerole"
)

// Service callers [실측 — I6 정답 대조로 정함, 2026-12-14]: a route the walk
// reaches at its last depth is not walked on, so a back end that calls it
// from another repository (a private API invoked server to server) is left
// out, though it depends on the route's contract and error text in code no
// page reaches (jobs, triggers). Those callers are added one hop past the
// depth — only back ends (sources that serve routes): a front end's API
// client is a page's business and comes in through the page. With each
// caller come the shared helpers (used by at least helperUsersMin files)
// its calling function hands the call to — the response's error map, its
// parser — which change with the contract too.
const helperUsersMin = 2

// ViaHelper is the edge kind of a shared helper a reached service caller
// calls (Node is called by From).
const ViaHelper = "helper"

func (w *walker) serviceCallers(depth int) error {
	backends, err := w.routeSources()
	if err != nil {
		return err
	}
	var last []*Node
	for _, id := range w.order {
		if n := w.nodes[id]; n.Depth == depth && !n.Test && !w.leaf[id] && !w.seeds[id] {
			last = append(last, n)
		}
	}
	var callers []*Node
	for _, n := range last {
		edges, err := w.incoming(n)
		if err != nil {
			return err
		}
		for _, e := range edges {
			if e.kind != "http" {
				continue
			}
			m, err := w.makeNode(e.fromFile, e.fromSym.Int64)
			if err != nil {
				return err
			}
			if m.Test || m.SourceID == n.SourceID || !backends[m.SourceID] {
				continue
			}
			via := Via{Kind: e.kind, Certainty: e.certainty, Line: int(e.line.Int64), Detail: edgeDetail(e.kind, e.detail)}
			if r := w.reach(m, n, via); r != nil && r.SymbolID != 0 {
				callers = append(callers, r)
			}
		}
	}
	for _, c := range callers {
		out, err := w.outgoing(c)
		if err != nil {
			return err
		}
		for _, e := range out {
			if e.kind != "call_resolved" || e.toFile == c.FileID {
				continue
			}
			m, err := w.makeNode(e.toFile, e.toSym.Int64)
			if err != nil {
				return err
			}
			if m.Test || m.SourceID != c.SourceID {
				continue
			}
			users, err := w.userFiles(e.toFile)
			if err != nil {
				return err
			}
			if users < helperUsersMin {
				continue
			}
			w.reach(m, c, Via{Kind: ViaHelper, Certainty: e.certainty, Line: int(e.line.Int64), Detail: edgeDetail(e.kind, e.detail)})
		}
	}
	return nil
}

// routeSources are the sources that serve routes (back ends).
func (w *walker) routeSources() (map[string]bool, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT sn.source_id FROM routes r JOIN files f ON f.id = r.file_id JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE f.snapshot_id IN (`+w.in+`) AND COALESCE(r.framework, '') NOT IN `+rulepack.ScreenFrameworksSQL(), w.snaps...)
	if err != nil {
		return nil, fmt.Errorf("route sources: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out[s] = true
	}
	return out, rows.Err()
}

// userFiles counts the other code files (not tests) that import or call into file f.
func (w *walker) userFiles(f int64) (int, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT u.path FROM edges e JOIN files u ON u.id = e.from_file
		WHERE e.to_file = ? AND e.from_file != ? AND e.kind IN ('import', 'call_resolved')`, f, f)
	if err != nil {
		return 0, fmt.Errorf("users of file %d: %w", f, err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return 0, err
		}
		if !filerole.IsTest(p) {
			n++
		}
	}
	return n, rows.Err()
}
