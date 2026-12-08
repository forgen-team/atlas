package impact

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/review"
)

// Coupling thresholds [추정 — 첫 실측 뒤 조정]: the window history keeps
// for a year, at least this many shared commits and this confidence.
const (
	couplingWindow     = "365d"
	couplingMinSupport = 3
	couplingMinConf    = 0.3
	couplingMax        = 30
)

// coupled lists files that often changed together with the seed files.
func (w *walker) coupled() ([]Coupled, error) {
	reached := map[string]bool{}
	seedFiles := map[string]string{} // subject id → display path
	for _, n := range w.nodes {
		key := n.SourceID + ":" + n.Path
		reached[key] = true
		if w.seeds[n.ID] {
			seedFiles[key] = n.Path
		}
	}
	best := map[string]Coupled{}
	for _, key := range sortedKeys(seedFiles) {
		pairs, err := w.couplingsOf(key)
		if err != nil {
			return nil, err
		}
		for _, p := range pairs {
			if _, isSeed := seedFiles[p.other]; isSeed {
				continue
			}
			srcID, path, ok := strings.Cut(p.other, ":")
			if !ok {
				continue
			}
			c := Coupled{Path: path, With: seedFiles[key], Window: couplingWindow, StaticAlso: reached[p.other], Support: p.support, Confidence: p.conf}
			if c.FileID, err = w.latestFile(srcID, path); err != nil {
				return nil, err
			}
			c.Source, c.SourceID = w.sourceName(srcID), srcID
			if old, ok := best[p.other]; !ok || c.Support > old.Support {
				best[p.other] = c
			}
		}
	}
	out := make([]Coupled, 0, len(best))
	for _, c := range best {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Support != out[j].Support {
			return out[i].Support > out[j].Support
		}
		return out[i].Source+out[i].Path < out[j].Source+out[j].Path
	})
	return out, nil
}

type couplingPair struct {
	other   string
	support int
	conf    float64
}

// couplingsOf reads the coupling rows of one file (subject "<source>:<path>").
func (w *walker) couplingsOf(key string) ([]couplingPair, error) {
	if w.lookup != nil {
		return lookupCouplings(w.lookup, key)
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT CASE WHEN a_path = ? THEN b_path ELSE a_path END, support, confidence FROM couplings
		WHERE window = ? AND (a_path = ? OR b_path = ?) AND support >= ? AND confidence >= ? ORDER BY support DESC, confidence DESC LIMIT ?`,
		key, couplingWindow, key, key, couplingMinSupport, couplingMinConf, couplingMax)
	if err != nil {
		return nil, fmt.Errorf("couplings of %s: %w", key, err)
	}
	defer rows.Close()
	var out []couplingPair
	for rows.Next() {
		var p couplingPair
		if err := rows.Scan(&p.other, &p.support, &p.conf); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// lookupCouplings applies the table query's filter and order to a lookup.
func lookupCouplings(lookup CouplingLookup, key string) ([]couplingPair, error) {
	rows, err := lookup(key)
	if err != nil {
		return nil, fmt.Errorf("couplings of %s: %w", key, err)
	}
	var out []couplingPair
	for _, r := range rows {
		if r.Other != key && r.Support >= couplingMinSupport && r.Confidence >= couplingMinConf {
			out = append(out, couplingPair{other: r.Other, support: r.Support, conf: r.Confidence})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.support != b.support {
			return a.support > b.support
		}
		if a.conf != b.conf {
			return a.conf > b.conf
		}
		return a.other < b.other
	})
	if len(out) > couplingMax {
		out = out[:couplingMax]
	}
	return out, nil
}

func (w *walker) sourceName(id string) string {
	for _, f := range w.files {
		if f.sourceID == id {
			return f.source
		}
	}
	var name string
	if err := w.db.QueryRowContext(w.ctx, `SELECT name FROM sources WHERE id = ?`, id).Scan(&name); err != nil {
		return id
	}
	return name
}

// policies finds policy cards linked to a changed or reached symbol or file
// (then, for the changed ones, the cards of the same file — sameFilePolicies):
// links (rel implements, to a symbol path or file path) and card claims whose
// evidence anchors at the symbol.
func (w *walker) policies() ([]Policy, error) {
	out := []Policy{}
	seen := map[string]bool{}
	for _, id := range w.order {
		n := w.nodes[id]
		targets := []any{n.Path}
		if n.Symbol != "" {
			targets = []any{n.Symbol}
		}
		rows, err := w.db.QueryContext(w.ctx, `SELECT c.id, c.title, c.status, c.grade, l.method FROM links l JOIN cards c ON c.id = l.from_id
			WHERE l.rel = 'implements' AND l.from_kind = 'card' AND l.to_kind IN ('symbol','file') AND l.to_id = ? AND c.kind = 'policy' AND c.archived_at IS NULL
			UNION SELECT c.id, c.title, c.status, c.grade, 'evidence' FROM evidence e JOIN claim_evidence ce ON ce.evidence_id = e.id
			JOIN claims cl ON cl.id = ce.claim_id JOIN cards c ON c.id = cl.card_id
			WHERE e.symbol_path = ? AND (e.source_id IS NULL OR e.source_id = ?) AND c.kind = 'policy' AND c.archived_at IS NULL ORDER BY 1`,
			targets[0], targets[0], n.SourceID)
		if err != nil {
			return nil, fmt.Errorf("policies of %s: %w", n.ID, err)
		}
		if err := collectPolicies(rows, n.ID, seen, &out); err != nil {
			return nil, err
		}
	}
	for _, id := range w.order { // after the direct links, so those keep their method
		if !w.seeds[id] {
			continue
		}
		if err := w.sameFilePolicies(w.nodes[id], seen, &out); err != nil {
			return nil, err
		}
	}
	for _, id := range w.order { // a changed function's request types hold its input rules (oss-r7 N16)
		if n := w.nodes[id]; w.seeds[id] && n.Symbol != "" {
			if err := w.requestTypePolicies(n, seen, &out); err != nil {
				return nil, err
			}
		}
	}
	return out, w.headlines(out)
}

// MethodRequestType marks a policy card of a type the changed function
// takes (its request type: `register(@Body() dto: RegisterDto)`).
const MethodRequestType = "request_type"

// requestTypePolicies adds the policy cards linked to the request types of
// a changed function (flow.RequestTypes) or with evidence at them.
func (w *walker) requestTypePolicies(n *Node, seen map[string]bool, out *[]Policy) error {
	types, err := flow.RequestTypes(w.ctx, w.db, n.SourceID, n.Symbol)
	if err != nil {
		return fmt.Errorf("request types of %s: %w", n.ID, err)
	}
	for _, t := range types {
		rows, err := w.db.QueryContext(w.ctx, `SELECT c.id, c.title, c.status, c.grade, ? FROM links l JOIN cards c ON c.id = l.from_id
			WHERE l.rel = 'implements' AND l.from_kind = 'card' AND l.to_kind = 'symbol' AND l.to_id = ? AND c.kind = 'policy' AND c.archived_at IS NULL
			UNION SELECT c.id, c.title, c.status, c.grade, ? FROM evidence e JOIN claim_evidence ce ON ce.evidence_id = e.id
			JOIN claims cl ON cl.id = ce.claim_id JOIN cards c ON c.id = cl.card_id
			WHERE e.symbol_path = ? AND e.source_id = ? AND c.kind = 'policy' AND c.archived_at IS NULL ORDER BY 1`,
			MethodRequestType, t, MethodRequestType, t, n.SourceID)
		if err != nil {
			return fmt.Errorf("request type policies of %s: %w", n.ID, err)
		}
		if err := collectPolicies(rows, n.ID, seen, out); err != nil {
			return err
		}
	}
	return nil
}

// headlines titles each policy card as the card list and card head do
// (review.Headline: summary, else its message, else the title in words),
// not with cards.title, which is the code-shaped statement (R4-S3).
func (w *walker) headlines(list []Policy) error {
	for i := range list {
		c, err := cards.Get(w.ctx, w.db, list[i].CardID)
		if err != nil {
			return fmt.Errorf("policy card %s: %w", list[i].CardID, err)
		}
		if h, _ := review.Headline(c); h != "" {
			list[i].Title = h
		}
	}
	return nil
}

// MethodSameFile marks a policy card linked to the changed file or another
// symbol of it, not to the changed symbol itself.
const MethodSameFile = "same_file"

// sameFilePolicies adds the policy cards of a changed node's file: linked to
// the file or to any of its symbols ("path#…"), or with evidence in it.
func (w *walker) sameFilePolicies(n *Node, seen map[string]bool, out *[]Policy) error {
	lo, hi := n.Path+"#", n.Path+"$" // '$' sorts right after '#': every "path#…"
	rows, err := w.db.QueryContext(w.ctx, `SELECT c.id, c.title, c.status, c.grade, ? FROM links l JOIN cards c ON c.id = l.from_id
		WHERE l.rel = 'implements' AND l.from_kind = 'card' AND c.kind = 'policy' AND c.archived_at IS NULL
		AND (l.to_kind = 'file' AND l.to_id = ? OR l.to_kind = 'symbol' AND l.to_id >= ? AND l.to_id < ?)
		UNION SELECT c.id, c.title, c.status, c.grade, ? FROM evidence e JOIN claim_evidence ce ON ce.evidence_id = e.id
		JOIN claims cl ON cl.id = ce.claim_id JOIN cards c ON c.id = cl.card_id
		WHERE e.source_id = ? AND c.kind = 'policy' AND c.archived_at IS NULL
		AND (json_extract(e.locator_json, '$.path') = ? OR e.symbol_path >= ? AND e.symbol_path < ?) ORDER BY 1`,
		MethodSameFile, n.Path, lo, hi, MethodSameFile, n.SourceID, n.Path, lo, hi)
	if err != nil {
		return fmt.Errorf("same-file policies of %s: %w", n.ID, err)
	}
	return collectPolicies(rows, n.ID, seen, out)
}

func collectPolicies(rows *sql.Rows, node string, seen map[string]bool, out *[]Policy) error {
	defer rows.Close()
	for rows.Next() {
		var p Policy
		if err := rows.Scan(&p.CardID, &p.Title, &p.Status, &p.Grade, &p.Method); err != nil {
			return err
		}
		if seen[p.CardID] {
			continue
		}
		seen[p.CardID] = true
		p.Node = node
		*out = append(*out, p)
	}
	return rows.Err()
}

// tests splits the reached test files out and lists the seeds no test reaches.
func tests(seeds, nodes []Node) Tests {
	t := Tests{Files: []Node{}, Untested: []string{}}
	covered := map[string]bool{}
	byID := map[string]Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, n := range nodes {
		if !n.Test {
			continue
		}
		t.Files = append(t.Files, n)
		if !filerole.IsTestCode(n.Path) { // a story or a mock does not cover its seed
			continue
		}
		for cur := n; cur.Via != nil; { // mark the chain back to its seed
			covered[cur.Via.From] = true
			next, ok := byID[cur.Via.From]
			if !ok {
				break
			}
			cur = next
		}
	}
	for _, s := range seeds {
		if !covered[s.ID] && !s.Test {
			t.Untested = append(t.Untested, s.ID)
		}
	}
	return t
}

// unseenOnPath lists the unseen rows in the seed and reached files.
func (w *walker) unseenOnPath(limit int) (Unseen, error) {
	u := Unseen{Counts: map[string]int{}, Items: []UnseenItem{}, Always: unseenAlwaysText()}
	byFile := map[int64]string{}
	for _, id := range w.order {
		n := w.nodes[id]
		if _, ok := byFile[n.FileID]; !ok {
			byFile[n.FileID] = n.ID
		}
	}
	for _, fid := range sortedFileIDs(byFile) {
		rows, err := w.db.QueryContext(w.ctx, `SELECT kind, COALESCE(line,0), COALESCE(note,'') FROM unseen WHERE file_id = ? ORDER BY line, id`, fid)
		if err != nil {
			return u, fmt.Errorf("unseen of file %d: %w", fid, err)
		}
		f := w.files[fid]
		if err := collectUnseen(rows, &u, f, byFile[fid], limit); err != nil {
			return u, err
		}
	}
	return u, nil
}

func collectUnseen(rows *sql.Rows, u *Unseen, f fileInfo, node string, limit int) error {
	defer rows.Close()
	for rows.Next() {
		it := UnseenItem{Source: f.source, Path: f.path, Node: node}
		if err := rows.Scan(&it.Kind, &it.Line, &it.Note); err != nil {
			return err
		}
		u.Counts[it.Kind]++
		if len(u.Items) < limit {
			u.Items = append(u.Items, it)
		}
	}
	return rows.Err()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedFileIDs(m map[int64]string) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// churnOf reads, for every file the ranking sees, how many commits changed
// it in the coupling window (history metrics; files without history are left out).
func (w *walker) churnOf(g Graph) (map[string]int, error) {
	keys := map[string]bool{}
	for _, list := range [][]Node{g.Nodes, g.Uses, g.Related, g.Tests.Files} {
		for _, n := range list {
			keys[n.SourceID+":"+n.Path] = true
		}
	}
	for _, c := range g.Coupled {
		keys[c.SourceID+":"+c.Path] = true
	}
	out := map[string]int{}
	ids := make([]any, 0, len(keys))
	for k := range keys {
		ids = append(ids, k)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].(string) < ids[j].(string) })
	const batch = 500
	for start := 0; start < len(ids); start += batch {
		part := ids[start:min(start+batch, len(ids))]
		rows, err := w.db.QueryContext(w.ctx, `SELECT subject_id, value FROM metrics WHERE subject_kind = 'file' AND name = 'churn' AND window = ?
			AND subject_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")+`)`, append([]any{couplingWindow}, part...)...)
		if err != nil {
			return nil, fmt.Errorf("churn: %w", err)
		}
		for rows.Next() {
			var k string
			var v float64
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return nil, err
			}
			out[k] = int(v)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
