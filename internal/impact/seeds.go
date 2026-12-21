package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/i18n"
)

// seedSymbols adds the targets, symbol ids and file ids of a symbols input.
func (w *walker) seedSymbols(in Input) (notes []string, err error) {
	for _, t := range in.Targets {
		found, err := w.seedTarget(strings.TrimSpace(t))
		if err != nil {
			return nil, err
		}
		if !found {
			notes = append(notes, i18n.T("srv.impact.note.not_found", t))
		}
	}
	for _, id := range in.SymbolIDs {
		if err := w.seedIfLatest(`SELECT s.file_id, s.id FROM symbols s JOIN files f ON f.id = s.file_id WHERE s.id = ?`, id); err != nil {
			return nil, err
		}
	}
	for _, id := range in.FileIDs {
		if err := w.seedIfLatest(`SELECT f.id, 0 FROM files f WHERE f.id = ?`, id); err != nil {
			return nil, err
		}
	}
	return notes, nil
}

func (w *walker) seedIfLatest(q string, id int64) error {
	var fileID, symID int64
	err := w.db.QueryRowContext(w.ctx, q+` AND f.snapshot_id IN (`+w.in+`)`, append([]any{id}, w.snaps...)...).Scan(&fileID, &symID)
	if errors.Is(err, sql.ErrNoRows) {
		return badInput("srv.impact.bad.not_latest", id)
	}
	if err != nil {
		return err
	}
	return w.addSeed(fileID, symID)
}

// seedTarget resolves "[source:]path#name" or "[source:]path".
func (w *walker) seedTarget(t string) (bool, error) {
	if t == "" {
		return false, nil
	}
	if spec, ok := strings.CutPrefix(t, ColumnPrefix); ok {
		return w.seedColumn(spec)
	}
	source := ""
	if i := strings.IndexByte(t, ':'); i > 0 && !strings.ContainsAny(t[:i], "/#") {
		source, t = t[:i], t[i+1:]
	}
	file, name, _ := strings.Cut(t, "#")
	q := `SELECT f.id, COALESCE(s.id, 0) FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		LEFT JOIN symbols s ON s.file_id = f.id AND s.symbol_path = ? AND ? <> ''
		WHERE f.path = ? AND f.snapshot_id IN (` + w.in + `) AND (? = '' OR src.name = ? OR src.id = ?) ORDER BY f.id`
	args := append([]any{t, name, file}, w.snaps...)
	rows, err := w.db.QueryContext(w.ctx, q, append(args, source, source, source)...)
	if err != nil {
		return false, fmt.Errorf("resolve target %q: %w", t, err)
	}
	type hit struct{ file, sym int64 }
	var hits []hit
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.file, &h.sym); err != nil {
			rows.Close()
			return false, err
		}
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	found := false
	for _, h := range hits {
		if name != "" && h.sym == 0 {
			continue // the file exists but has no such symbol
		}
		found = true
		if err := w.addSeed(h.file, h.sym); err != nil {
			return false, err
		}
	}
	return found, nil
}

// seedDiff adds the symbols whose lines a diff touches; a changed file with
// no touched symbol (imports, top-level code, a deleted file) is a file seed.
func (w *walker) seedDiff(src git.Source, d *DiffInfo) (notes []string, err error) {
	subs, err := submodulePaths(w.ctx, w.db, src.ID)
	if err != nil {
		return nil, err
	}
	for i := range d.Files {
		f := &d.Files[i]
		if subs[f.Path] {
			notes = append(notes, i18n.T("srv.impact.note.submodule", f.Path))
			continue
		}
		fileID, err := w.latestFile(src.ID, f.Path)
		if err != nil {
			return nil, err
		}
		if fileID == 0 {
			continue // not indexed (excluded, binary, new since the snapshot)
		}
		f.InIndex = true
		if err := w.seedRanges(fileID, f); err != nil {
			return nil, err
		}
	}
	return notes, nil
}

func (w *walker) latestFile(sourceID, p string) (int64, error) {
	var id int64
	err := w.db.QueryRowContext(w.ctx, `SELECT f.id FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE sn.source_id = ? AND f.path = ? AND f.snapshot_id IN (`+w.in+`)`, append([]any{sourceID, p}, w.snaps...)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (w *walker) seedRanges(fileID int64, f *DiffFile) error {
	if f.Status == "D" || len(f.Ranges) == 0 {
		return w.addSeed(fileID, 0)
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT id, start_line, end_line FROM symbols WHERE file_id = ? ORDER BY start_line, id`, fileID)
	if err != nil {
		return fmt.Errorf("symbols of %s: %w", f.Path, err)
	}
	var hits []int64
	for rows.Next() {
		var id int64
		var start, end sql.NullInt64
		if err := rows.Scan(&id, &start, &end); err != nil {
			rows.Close()
			return err
		}
		if overlaps(f.Ranges, int(start.Int64), int(end.Int64)) {
			hits = append(hits, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(hits) == 0 {
		return w.addSeed(fileID, 0)
	}
	for _, id := range hits {
		if err := w.addSeed(fileID, id); err != nil {
			return err
		}
	}
	return nil
}

func overlaps(ranges [][2]int, start, end int) bool {
	for _, r := range ranges {
		if r[0] <= end && start <= r[1] {
			return true
		}
	}
	return false
}

// submodulePaths are the submodule paths of the source's latest snapshot.
func submodulePaths(ctx context.Context, db *sql.DB, sourceID string) (map[string]bool, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT submodules_json FROM snapshots WHERE source_id = ? AND status = 'done'
		ORDER BY taken_at DESC, id DESC LIMIT 1`, sourceID).Scan(&raw)
	out := map[string]bool{}
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var subs []struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(raw), &subs); err != nil {
		return nil, fmt.Errorf("submodules of %s: %w", sourceID, err)
	}
	for _, s := range subs {
		out[s.Path] = true
	}
	return out, nil
}

// resolvePR turns a pr input into a diff: the merge commit against its first
// parent when the clone has it, else destination...source branch.
func resolvePR(ctx context.Context, db *sql.DB, in Input) (git.Source, *PRInfo, string, string, error) {
	var src git.Source
	repos := []string{}
	if in.Source != "" {
		s, err := findSource(ctx, db, in.Source)
		if err != nil {
			return git.Source{}, nil, "", "", err
		}
		src, repos = s, []string{repoSlug(s), s.Name}
	}
	pr, err := findPR(ctx, db, repos, in.PR)
	if err != nil {
		return git.Source{}, nil, "", "", err
	}
	if src.ID == "" {
		if src, err = sourceForRepo(ctx, db, pr.Repo); err != nil {
			return git.Source{}, nil, "", "", err
		}
	}
	if pr.MergeCommit != "" && checkRev(pr.MergeCommit) == nil {
		if _, err := gitRun(ctx, src.Path, "rev-parse", "--verify", "--quiet", pr.MergeCommit+"^{commit}"); err == nil {
			return src, pr, pr.MergeCommit + "^1", pr.MergeCommit, nil
		}
	}
	base, err1 := branchRef(ctx, src.Path, pr.DestRef)
	head, err2 := branchRef(ctx, src.Path, pr.SourceRef)
	if err := errors.Join(err1, err2); err != nil {
		return git.Source{}, nil, "", "", badInput("srv.impact.bad.pr_branch", pr.Number, src.Name, err)
	}
	return src, pr, base, head, nil
}

// branchRef finds a branch locally or as origin/<name>.
func branchRef(ctx context.Context, dir, name string) (string, error) {
	if err := checkRev(name); err != nil {
		return "", err
	}
	for _, ref := range []string{"refs/heads/" + name, "refs/remotes/origin/" + name} {
		if _, err := gitRun(ctx, dir, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return ref, nil
		}
	}
	return "", fmt.Errorf("branch %s not found", name)
}

// findPR finds a collected PR by number, in one of repos when given.
func findPR(ctx context.Context, db *sql.DB, repos []string, number int) (*PRInfo, error) {
	if number <= 0 {
		return nil, badInput("srv.impact.bad.pr_number")
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(title,''), COALESCE(url,''), meta_json FROM raw_items
		WHERE kind = 'pr' AND json_extract(meta_json, '$.id') = ? ORDER BY updated_at DESC`, number)
	if err != nil {
		return nil, fmt.Errorf("find PR: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var title, url, meta string
		if err := rows.Scan(&title, &url, &meta); err != nil {
			return nil, err
		}
		var m struct {
			Repo  string `json:"repo"`
			State string `json:"state"`
			Src   string `json:"source_branch"`
			Dst   string `json:"destination_branch"`
			Merge string `json:"merge_commit"`
		}
		if err := json.Unmarshal([]byte(meta), &m); err != nil {
			return nil, fmt.Errorf("PR meta: %w", err)
		}
		if len(repos) > 0 && !anyRepo(m.Repo, repos) {
			continue
		}
		return &PRInfo{Repo: m.Repo, Number: number, Title: title, State: m.State, SourceRef: m.Src, DestRef: m.Dst,
			MergeCommit: strings.ToLower(m.Merge), URL: url}, nil
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, badInput("srv.impact.bad.pr_missing", number)
}

// sourceForRepo picks the git source of a Bitbucket repo slug (origin URL's
// last element, else the folder name).
func sourceForRepo(ctx context.Context, db *sql.DB, repo string) (git.Source, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return git.Source{}, err
	}
	for _, s := range list {
		if sameRepo(repo, repoSlug(s)) || sameRepo(repo, s.Name) {
			return s, nil
		}
	}
	return git.Source{}, badInput("srv.impact.bad.pr_repository", repo)
}

func anyRepo(repo string, repos []string) bool {
	for _, r := range repos {
		if sameRepo(repo, r) {
			return true
		}
	}
	return false
}

func repoSlug(s git.Source) string {
	if s.Origin != "" {
		u := strings.TrimSuffix(strings.TrimRight(s.Origin, "/"), ".git")
		if i := strings.LastIndexAny(u, "/:"); i >= 0 {
			return u[i+1:]
		}
	}
	return filepath.Base(s.Path)
}

func sameRepo(a, b string) bool { return a != "" && strings.EqualFold(a, b) }
