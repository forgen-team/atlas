package impact

import (
	"fmt"
	"math"
	"path"
	"strings"
)

// Same-name modules [실측 — I6 정답 대조로 정함, 2026-12-14]: code of one
// concept is split over files that share a name stem across layers and
// repositories (crm src/refusals/services/refusals.ts, erp
// src/desk/triggers/crm/refusals.ts, front apis/crm/refusals.ts and its
// views/crm/refusal/ShopRefusalView.vue). The walk reaches some of them only
// folded (a shared table) or not at all (the page sits past the depth, two
// imports above the API client); the name ties them to the changed code.
const (
	pageHops = 2 // imports climbed from an API client to its page
	stemMin  = 4 // a shorter stem names too much
)

// fileStem is a file name before its first dot, lower-cased with only
// letters and digits ("ShopRefusalView.vue" → "shoprefusalview"); "" for a
// name that says nothing about the subject (index, use …).
func fileStem(p string) string {
	base, _, _ := strings.Cut(path.Base(p), ".")
	s := strings.ToLower(nonWord.ReplaceAllString(strings.ToLower(base), ""))
	if len(s) < stemMin || nameStop[s] {
		return ""
	}
	return s
}

// singular drops an English plural s ("refusals" → "refusal"): a page is
// named for one of what the client lists.
func singular(s string) string {
	if strings.HasSuffix(s, "s") && !strings.HasSuffix(s, "ss") && len(s) > stemMin {
		return s[:len(s)-1]
	}
	return s
}

// stemKin moves the folded nodes whose file has the stem of a changed
// file's (the same concept's module in another layer) to the shown nodes.
func stemKin(seeds, nodes, more []Node) ([]Node, []Node) {
	stems := map[string]bool{}
	for _, s := range seeds {
		if st := fileStem(s.Path); st != "" {
			stems[st] = true
		}
	}
	if len(stems) == 0 {
		return nodes, more
	}
	rest := more[:0:0]
	moved := false
	for _, n := range more {
		if !n.Test && !n.Hint && stems[fileStem(n.Path)] { // a hint stays folded
			nodes, moved = append(nodes, n), true
			continue
		}
		rest = append(rest, n)
	}
	if moved {
		sortNodes(nodes)
	}
	return nodes, rest
}

// clientPages are the pages (files a client route renders) at most pageHops
// imports above a reached API client (a node reached over http) whose name
// holds the client's stem: the screen of the same concept the client serves
// (apis/crm/refusals.ts → views/crm/refusal/ShopRefusalView.vue through
// ShopRefusalViewList.vue). Another page importing the client, named for
// something else, is not one.
func (w *walker) clientPages(nodes []Node) ([]Node, error) {
	out := []Node{}
	done := map[int64]bool{}
	for _, c := range nodes {
		if c.Via == nil || c.Via.Kind != "http" || done[c.FileID] {
			continue
		}
		done[c.FileID] = true
		stem := singular(fileStem(c.Path))
		if stem == "" {
			continue
		}
		level, seen := []int64{c.FileID}, map[int64]bool{c.FileID: true}
		for hop := 1; hop <= pageHops && len(level) > 0; hop++ {
			var next []int64
			for _, f := range level {
				users, err := w.importers(f)
				if err != nil {
					return nil, err
				}
				for _, u := range users {
					if seen[u] {
						continue
					}
					seen[u] = true
					next = append(next, u)
					m, err := w.makeNode(u, 0)
					if err != nil {
						return nil, err
					}
					if _, known := w.nodes[m.ID]; known || m.Test || done[u] || !strings.Contains(fileStem(m.Path), stem) {
						continue
					}
					page, err := w.isPage(u)
					if err != nil {
						return nil, err
					}
					if !page {
						continue
					}
					done[u] = true
					m.Depth, m.Score = c.Depth+hop, math.Round(c.Score*math.Pow(depthDecay, float64(hop))*1000)/1000
					m.Via = &Via{From: c.ID, Kind: "import", Certainty: "static", Cross: m.SourceID != c.SourceID}
					out = append(out, m)
				}
			}
			level = next
		}
	}
	return out, nil
}

// importers are the files importing file (latest snapshots).
func (w *walker) importers(file int64) ([]int64, error) {
	rows, err := w.db.QueryContext(w.ctx, `SELECT DISTINCT e.from_file FROM edges e JOIN files f ON f.id = e.from_file
		WHERE e.to_file = ? AND e.kind = 'import' AND f.snapshot_id IN (`+w.in+`) ORDER BY e.from_file`, append([]any{file}, w.snaps...)...)
	if err != nil {
		return nil, fmt.Errorf("importers of %d: %w", file, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// isPage: a client route ("/…") renders a symbol of file.
func (w *walker) isPage(file int64) (bool, error) {
	var n int
	err := w.db.QueryRowContext(w.ctx, `SELECT COUNT(*) FROM routes r JOIN symbols h ON h.id = r.handler_symbol
		WHERE h.file_id = ? AND r.path_pattern LIKE '/%'`, file).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("page %d: %w", file, err)
	}
	return n > 0, nil
}
