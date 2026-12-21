package impact

import (
	"fmt"
	"slices"
	"strings"
)

// ViaSameTarget is the edge kind of another path (다른 경로): code in another
// repository that sends to the same outside target (external_targets key —
// a function invoke's deployment name, an HTTP address) as the changed code
// or what it calls. The change may be needed there too, or bypassed by it:
// a message the changed service screens can also leave through the other
// repository's own sender.
const ViaSameTarget = "same_target"

// altPaths adds, at depth 0 next to the seeds, the symbols of other
// repositories that hold an outside target key the seeds or their direct
// callees hold. The walk then reaches their callers as it does a seed's.
// An HTTP call's address counts only when no route of the workspace took
// the call (a call to a service of the workspace is an http edge already).
func (w *walker) altPaths() error {
	holder := map[int64]string{} // file → seed node id
	for _, id := range w.order {
		if !w.seeds[id] {
			continue
		}
		n := w.nodes[id]
		if _, ok := holder[n.FileID]; !ok {
			holder[n.FileID] = id
		}
		out, err := w.outgoing(n)
		if err != nil {
			return err
		}
		for _, e := range out {
			if _, ok := holder[e.toFile]; !ok && strings.HasPrefix(e.kind, "call") {
				holder[e.toFile] = id
			}
		}
	}
	if len(holder) == 0 {
		return nil
	}
	ids := make([]any, 0, len(holder))
	for f := range holder {
		ids = append(ids, f)
	}
	slices.SortFunc(ids, func(a, b any) int { return int(a.(int64) - b.(int64)) })
	rows, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT t.key, t.file_id FROM external_targets t WHERE t.file_id IN (`+marks(len(ids))+`)
		AND (t.via != 'http' OR NOT EXISTS (SELECT 1 FROM edges e WHERE e.kind = 'http' AND e.from_file = t.file_id AND e.site_line = t.line))
		ORDER BY t.key, t.file_id`, ids...)
	if err != nil {
		return fmt.Errorf("outside targets: %w", err)
	}
	type held struct {
		key  string
		file int64
	}
	var hs []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.key, &h.file); err != nil {
			rows.Close()
			return err
		}
		hs = append(hs, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(hs) == 0 {
		return err
	}
	from := map[string]string{}             // key → seed node id
	sources := map[string]map[string]bool{} // key → sources holding it under the seeds
	var keys []any
	for _, h := range hs {
		if _, ok := from[h.key]; !ok {
			from[h.key] = holder[h.file]
			sources[h.key] = map[string]bool{}
			keys = append(keys, h.key)
		}
		fi, err := w.file(h.file)
		if err != nil {
			return err
		}
		sources[h.key][fi.sourceID] = true
	}
	others, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT t.key, t.file_id, COALESCE(t.symbol, 0) FROM external_targets t JOIN files f ON f.id = t.file_id
		WHERE f.snapshot_id IN (`+w.in+`) AND t.key IN (`+marks(len(keys))+`) ORDER BY t.key, t.file_id, t.symbol`, append(append([]any{}, w.snaps...), keys...)...)
	if err != nil {
		return fmt.Errorf("other paths: %w", err)
	}
	type alt struct {
		key       string
		file, sym int64
	}
	var list []alt
	for others.Next() {
		var a alt
		if err := others.Scan(&a.key, &a.file, &a.sym); err != nil {
			others.Close()
			return err
		}
		list = append(list, a)
	}
	others.Close()
	if err := others.Err(); err != nil {
		return err
	}
	for _, a := range list {
		n, err := w.makeNode(a.file, a.sym)
		if err != nil {
			return err
		}
		if _, known := w.nodes[n.ID]; known || n.Test || sources[a.key][n.SourceID] {
			continue
		}
		parent := w.nodes[from[a.key]]
		n.Score = certaintyWeight["string_match"]
		n.Via = &Via{From: parent.ID, Kind: ViaSameTarget, Certainty: "string_match", Detail: a.key, Cross: true}
		w.nodes[n.ID] = &n
		w.order = append(w.order, n.ID)
	}
	return nil
}

// onOtherPath: node n was reached from another path (its chain of edges
// starts at a same_target node).
func (w *walker) onOtherPath(n *Node) bool {
	for hops := 0; n != nil && n.Via != nil && hops <= MaxDepth+1; hops++ {
		if n.Via.Kind == ViaSameTarget {
			return true
		}
		n = w.nodes[n.Via.From]
	}
	return false
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
