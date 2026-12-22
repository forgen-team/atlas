package story

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/evidence"
)

// How much code an item shows the model.
const (
	contextLines = 3   // each side of the lines the change log points at
	spanLines    = 24  // of one code evidence
	codeColumns  = 180 // of one line
)

// snaps finds the snapshots a week's code is read from and reads their
// files, each once.
type snaps struct {
	db      *sql.DB
	rows    map[string]rowSnap  // change id → its snapshots
	newest  map[string]string   // repository → its newest done snapshot
	before  map[string]string   // repository + "\x00" + snapshot → its newest done snapshot taken by then
	commits map[string]string   // snapshot → commit
	files   map[string][]string // snapshot + "\x00" + path → lines (nil: not there)
	// why things changed: the checkouts of the repositories (only on the Mac
	// that collects) and the week's commit range of each
	dirs   map[string]string
	ranges map[string][2]string
}

// rowSnap is a change row's snapshot and the snapshot before it.
type rowSnap struct {
	now, prev, repo string
}

func newSnaps(db *sql.DB) *snaps {
	return &snaps{db: db, rows: map[string]rowSnap{}, newest: map[string]string{}, before: map[string]string{},
		commits: map[string]string{}, files: map[string][]string{}, ranges: map[string][2]string{}}
}

func (s *snaps) row(ctx context.Context, changeID string) (rowSnap, error) {
	if r, ok := s.rows[changeID]; ok {
		return r, nil
	}
	var r rowSnap
	var source, prevCommit string
	err := s.db.QueryRowContext(ctx, `SELECT snapshot_id, source_id, repo, COALESCE(prev_commit, '') FROM base_changes WHERE id = ?`, changeID).
		Scan(&r.now, &source, &r.repo, &prevCommit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("change %s: %w", changeID, err)
	}
	if prevCommit != "" {
		err = s.db.QueryRowContext(ctx, `SELECT id FROM snapshots WHERE source_id = ? AND commit_sha = ? AND status = 'done'
			ORDER BY taken_at DESC, id DESC LIMIT 1`, source, prevCommit).Scan(&r.prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return r, fmt.Errorf("snapshot before %s: %w", changeID, err)
		}
	}
	s.rows[changeID] = r
	return r, nil
}

// newestOf is the repository's newest done snapshot ("" when none).
func (s *snaps) newestOf(ctx context.Context, repo string) (string, error) {
	if id, ok := s.newest[repo]; ok {
		return id, nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.name = ? AND s.status = 'done' ORDER BY s.taken_at DESC, s.id DESC LIMIT 1`, repo).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("newest snapshot of %s: %w", repo, err)
	}
	s.newest[repo] = id
	return id, nil
}

// beforeOf is the repository's newest done snapshot taken by the time of
// snapshot at ("" when none).
func (s *snaps) beforeOf(ctx context.Context, repo, at string) (string, error) {
	k := repo + "\x00" + at
	if id, ok := s.before[k]; ok {
		return id, nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.name = ? AND s.status = 'done' AND s.taken_at <= (SELECT taken_at FROM snapshots WHERE id = ?)
		ORDER BY s.taken_at DESC, s.id DESC LIMIT 1`, repo, at).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("snapshot of %s before: %w", repo, err)
	}
	s.before[k] = id
	return id, nil
}

func (s *snaps) commit(ctx context.Context, snap string) string {
	if c, ok := s.commits[snap]; ok {
		return c
	}
	var c string
	_ = s.db.QueryRowContext(ctx, `SELECT commit_sha FROM snapshots WHERE id = ?`, snap).Scan(&c)
	s.commits[snap] = c
	return c
}

// lines of a snapshot's file as the citation check reads it (an excluded
// file is not there).
func (s *snaps) lines(ctx context.Context, snap, path string) ([]string, error) {
	k := snap + "\x00" + path
	if l, ok := s.files[k]; ok {
		return l, nil
	}
	content, err := evidence.FileContent(ctx, s.db, snap, path)
	if errors.Is(err, evidence.ErrNotFound) {
		s.files[k] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	s.files[k] = l
	return l, nil
}

// span is code evidence of lines from–to of a snapshot's file, with
// contextLines around them, numbered; ok is false when the file is not in
// the snapshot or (expect given) line at does not read expect.
func (s *snaps) span(ctx context.Context, snap, repo, path string, from, to, at int, expect string) (piece, bool, error) {
	if snap == "" || path == "" || from < 1 {
		return piece{}, false, nil
	}
	l, err := s.lines(ctx, snap, path)
	if err != nil || l == nil {
		return piece{}, false, err
	}
	if expect = strings.TrimSpace(expect); expect != "" && (at < 1 || at > len(l) || strings.TrimSpace(l[at-1]) != expect) {
		return piece{}, false, nil
	}
	to = max(to, from)
	first, last := max(1, from-contextLines), min(len(l), to+contextLines)
	if last-first+1 > spanLines {
		last = first + spanLines - 1
	}
	if first > last {
		return piece{}, false, nil
	}
	quote := numbered(l, first, last)
	if quote == "" {
		return piece{}, false, nil
	}
	ev := evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: quote, DerivedFrom: "static", State: evidence.StateLive,
		Locator: evidence.Locator{Repo: repo, Path: path, StartLine: first, EndLine: last, SnapshotID: snap, Commit: s.commit(ctx, snap)}}
	return piece{ev: ev, ref: changes.StoryRef{File: repo + ":" + path, Line: from, EndLine: endOf(from, to)}}, true, nil
}

// numbered is lines first–last as "N\ttext", blank lines left out.
func numbered(lines []string, first, last int) string {
	var b strings.Builder
	for i := max(first, 1); i <= min(last, len(lines)); i++ {
		l := strings.TrimRight(lines[i-1], " \t")
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > codeColumns {
			l = string(r[:codeColumns]) + "…"
		}
		fmt.Fprintf(&b, "%d\t%s\n", i, l)
	}
	return strings.TrimRight(b.String(), "\n")
}

func endOf(from, to int) int {
	if to > from {
		return to
	}
	return 0
}

// splitFile cuts "<repo>:<path>".
func splitFile(file string) (string, string) {
	repo, path, ok := strings.Cut(file, ":")
	if !ok {
		return "", file
	}
	return repo, path
}

// diffText renders changed lines as "-12\told" / "+13\tnew" / " 14\tsame".
func diffText(lines []changes.Line) string {
	var b strings.Builder
	for _, l := range lines {
		if l.Gap {
			b.WriteString("…\n")
		}
		n := l.New
		if l.Op == "-" {
			n = l.Old
		}
		op := l.Op
		if op == "" || op == "=" {
			op = " "
		}
		text := strings.TrimRight(l.Text, " \t")
		if r := []rune(text); len(r) > codeColumns {
			text = string(r[:codeColumns]) + "…"
		}
		fmt.Fprintf(&b, "%s%d\t%s\n", op, n, text)
	}
	return strings.TrimRight(b.String(), "\n")
}
