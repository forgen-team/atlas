package impact

import (
	"fmt"
	"math"
	"strings"
)

// TrimRules decide which reached nodes the result shows first. Nothing is
// dropped: a folded node goes to Graph.More ("더 보기") with its edge and
// score, and the walk from it continues there.
type TrimRules struct {
	// MaxTableUsers: a table read or written by more files than this is
	// shared vocabulary (users, tenants …); its other users are folded.
	// 0 = the cap follows the workspace size (TableUsersShare).
	MaxTableUsers int `json:"maxTableUsers"`
	// TableUsersShare sets the cap when MaxTableUsers is 0:
	// max(TableUsersFloor, round(share × indexed code files)); 0 = no cap.
	TableUsersShare float64 `json:"tableUsersShare"`
	TableUsersFloor int     `json:"tableUsersFloor"`
	// FoldReadOnly folds a table user when neither it nor the changed code
	// writes the table (two readers do not break each other).
	FoldReadOnly bool `json:"foldReadOnly"`
	// ExpandShared walks on from shared-table users in the main result
	// (off: their callers are folded).
	ExpandShared bool `json:"expandShared"`
	// MinScore folds reached nodes scored below it.
	MinScore float64 `json:"minScore"`
}

// Trim are the rules in use: only the common-table cap is on. Chosen on the
// tuning half of the PR sample and confirmed on the check half [실측 — DESIGN §12.1]
// (75 of 12,321 code files → share 0.0061); FoldReadOnly, ExpandShared=false
// and MinScore cost more recall than allowed and stay options.
var Trim = TrimRules{ExpandShared: true, TableUsersShare: 0.0061, TableUsersFloor: 20}

// CodeLangs are the files.lang values of program code (not lock files,
// generated JSON, markdown or assets).
var CodeLangs = map[string]bool{"typescript": true, "tsx": true, "javascript": true, "jsx": true, "vue": true, "svelte": true, "go": true,
	"python": true, "java": true, "kotlin": true, "swift": true, "ruby": true, "php": true, "rust": true, "csharp": true, "c": true, "cpp": true, "scala": true}

// tableCap is the common-table cap for a workspace with codeFiles indexed
// code files (0 = no cap).
func (r TrimRules) tableCap(codeFiles int) int {
	if r.MaxTableUsers > 0 || r.TableUsersShare <= 0 {
		return r.MaxTableUsers
	}
	return max(r.TableUsersFloor, int(math.Round(r.TableUsersShare*float64(codeFiles))))
}

// tableUserCap counts the indexed code files of the latest snapshots once
// per run and returns the common-table cap.
func (w *walker) tableUserCap() (int, error) {
	if w.tableCap >= 0 {
		return w.tableCap, nil
	}
	n := 0
	if Trim.MaxTableUsers == 0 && Trim.TableUsersShare > 0 {
		langs := make([]any, 0, len(CodeLangs))
		for l := range CodeLangs {
			langs = append(langs, l)
		}
		q := `SELECT COUNT(*) FROM files WHERE snapshot_id IN (` + w.in + `) AND excluded_reason IS NULL
			AND lang IN (` + strings.TrimSuffix(strings.Repeat("?,", len(langs)), ",") + `)`
		if err := w.db.QueryRowContext(w.ctx, q, append(append([]any{}, w.snaps...), langs...)...).Scan(&n); err != nil {
			return 0, fmt.Errorf("code files: %w", err)
		}
	}
	w.tableCap = Trim.tableCap(n)
	return w.tableCap, nil
}

type pendingReach struct {
	node   Node
	parent *Node
	via    Via
}

// fold runs the folded phase after the main walk: it records the main node
// set, then adds the held-back shared-table users and walks on from them and
// from the shared-table nodes the main phase did not expand.
func (w *walker) fold(depth int) error {
	w.main = make(map[string]bool, len(w.nodes))
	for id := range w.nodes {
		w.main[id] = true
	}
	frontier := append([]string{}, w.held...)
	for _, p := range w.pending {
		if r := w.reach(p.node, p.parent, p.via); r != nil {
			frontier = append(frontier, r.ID)
		}
	}
	w.pending, w.held = nil, nil
	return w.walkFrom(frontier, depth, false)
}
