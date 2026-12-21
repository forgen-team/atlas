package impact

import (
	"database/sql"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
)

// "함께 볼 곳": files with no direct dependency on the change that are still
// often changed with it — (a) siblings: what a user of the changed file also
// uses, (b) co-dependents: what else uses a target the changed file uses,
// (c) test pairs by name: the test of a changed file, the target of a
// changed test. Lower scores than any walked edge [추정 — 첫 실측 뒤 조정].
const (
	relSibling = "sibling"
	relCoDep   = "co_dependency"
	relTest    = "test_pair"

	// relHubLimit: a file used by more files than this is a hub (shared
	// utils, types); hubs are not walked through, or every file would relate.
	relHubLimit = 50
	relMax      = 30
)

// relKinds are the file-to-file links the related rules follow.
const relKinds = `('import','submodule','call_resolved')`

var relScore = map[string]float64{relTest: 0.2, relSibling: 0.15, relCoDep: 0.15}

type relCand struct {
	file    int64
	kind    string
	via     int64 // the user (sibling), the target (co-dependency) or the pair (test)
	from    string
	support int
}

// related adds the three rules for every seed file. Known files (seeds,
// reached, uses) are left out; at most relMax, and the node cap holds.
func (w *walker) related(uses []Node) ([]Node, error) {
	known := map[int64]bool{}
	for _, n := range w.nodes {
		known[n.FileID] = true
	}
	for _, n := range uses {
		known[n.FileID] = true
	}
	cands := map[int64]*relCand{}
	add := func(file, via int64, kind, from string) {
		if known[file] {
			return
		}
		if c, ok := cands[file]; ok {
			c.support++
			return
		}
		cands[file] = &relCand{file: file, kind: kind, via: via, from: from, support: 1}
	}
	for _, id := range w.order {
		if !w.seeds[id] || w.leaf[id] {
			continue // a column target's table: its file's neighbours are other tables
		}
		if err := w.relatedOf(w.nodes[id], add); err != nil {
			return nil, err
		}
	}
	return w.relatedNodes(cands)
}

func (w *walker) relatedOf(seed *Node, add func(file, via int64, kind, from string)) error {
	users, err := w.fileUsers(seed.FileID)
	if err != nil {
		return err
	}
	if len(users) <= relHubLimit {
		for _, u := range users {
			if err := w.forEachUnhubbed(u, func(t int64) {
				if t != seed.FileID {
					add(t, u, relSibling, seed.ID)
				}
			}); err != nil {
				return err
			}
		}
	}
	if err := w.forEachUnhubbed(seed.FileID, func(t int64) {
		for _, u := range w.users[t] {
			if u != seed.FileID {
				add(u, t, relCoDep, seed.ID)
			}
		}
	}); err != nil {
		return err
	}
	pairs, err := w.testPairs(seed)
	for _, p := range pairs {
		add(p, seed.FileID, relTest, seed.ID)
	}
	return err
}

// forEachUnhubbed calls fn for each file that file uses and that is not a hub.
func (w *walker) forEachUnhubbed(file int64, fn func(target int64)) error {
	targets, err := w.fileQuery(`SELECT DISTINCT to_file FROM edges WHERE from_file = ? AND kind IN `+relKinds+` AND to_file IS NOT NULL AND to_file <> from_file ORDER BY 1`, file)
	if err != nil {
		return err
	}
	for _, t := range targets {
		users, err := w.fileUsers(t)
		if err != nil {
			return err
		}
		if len(users) <= relHubLimit {
			fn(t)
		}
	}
	return nil
}

// fileUsers lists the latest-snapshot files that link to file (cached).
func (w *walker) fileUsers(file int64) ([]int64, error) {
	if u, ok := w.users[file]; ok {
		return u, nil
	}
	u, err := w.fileQuery(`SELECT DISTINCT e.from_file FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+w.in+`) AND e.to_file = ? AND e.kind IN `+relKinds+` AND e.from_file <> e.to_file ORDER BY 1`, file)
	if err == nil {
		w.users[file] = u
	}
	return u, err
}

func (w *walker) fileQuery(q string, file int64) ([]int64, error) {
	args := []any{}
	if strings.Contains(q, "IN ("+w.in+")") {
		args = append(args, w.snaps...)
	}
	rows, err := w.db.QueryContext(w.ctx, q, append(args, file)...)
	if err != nil {
		return nil, fmt.Errorf("related files of %d: %w", file, err)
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

// testPairs pairs a file with its tests by name, and a test with its target:
// dir/foo.ts ↔ dir/foo.spec.ts, dir/foo.test.ts, dir/__tests__/foo.test.ts.
func (w *walker) testPairs(seed *Node) ([]int64, error) {
	dir, base := path.Dir(seed.Path), path.Base(seed.Path)
	var prefixes []string
	if seed.Test {
		stem := base
		for _, m := range []string{".spec.", ".test."} {
			if i := strings.Index(stem, m); i > 0 {
				stem = stem[:i]
			}
		}
		prefixes = append(prefixes, path.Join(dir, stem)+".")
		if path.Base(dir) == "__tests__" {
			prefixes = append(prefixes, path.Join(path.Dir(dir), stem)+".")
		}
	} else {
		stem := strings.TrimSuffix(base, path.Ext(base))
		prefixes = append(prefixes, path.Join(dir, stem)+".", path.Join(dir, "__tests__", stem)+".")
	}
	var out []int64
	for _, p := range prefixes {
		rows, err := w.db.QueryContext(w.ctx, `SELECT id, path FROM files WHERE snapshot_id = ? AND substr(path, 1, length(?)) = ? AND id <> ? ORDER BY path`,
			seed.SnapshotID, p, p, seed.FileID)
		if err != nil {
			return nil, fmt.Errorf("test pairs of %s: %w", seed.Path, err)
		}
		ids, err := pairRows(rows, seed.Test, p)
		if err != nil {
			return nil, err
		}
		out = append(out, ids...)
	}
	return out, nil
}

// pairRows keeps tests (for a code seed) or non-tests (for a test seed)
// whose name is exactly prefix + one extension or prefix + spec/test + extension.
func pairRows(rows *sql.Rows, seedIsTest bool, prefix string) ([]int64, error) {
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		rest := strings.TrimPrefix(p, prefix)
		if filerole.IsTest(p) == seedIsTest || strings.Contains(rest, "/") || strings.Count(rest, ".") > 1 {
			continue
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// relatedNodes ranks candidates (test pairs, then most supported) and keeps
// what fits under relMax and the node cap.
func (w *walker) relatedNodes(cands map[int64]*relCand) ([]Node, error) {
	list := make([]*relCand, 0, len(cands))
	for _, c := range cands {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if relScore[a.kind] != relScore[b.kind] {
			return relScore[a.kind] > relScore[b.kind]
		}
		if a.support != b.support {
			return a.support > b.support
		}
		return a.file < b.file
	})
	limit := min(relMax, MaxNodes-len(w.nodes))
	out := []Node{}
	for _, c := range list {
		if len(out) >= limit {
			// relMax only shortens this side list; the result is cut only
			// when the node cap left less room than that
			w.trunc = w.trunc || limit < relMax
			break
		}
		n, err := w.makeNode(c.file, 0)
		if err != nil {
			return nil, err
		}
		via, err := w.file(c.via)
		if err != nil {
			return nil, err
		}
		n.Depth, n.Score = 1, relScore[c.kind]+0.01*float64(min(c.support, 5))
		n.Via = &Via{From: c.from, Kind: c.kind, Certainty: "related", Detail: via.path, Cross: via.sourceID != n.SourceID}
		out = append(out, n)
	}
	return out, nil
}
