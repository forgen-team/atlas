package cards

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// file is one file of the new snapshot, lexed once.
type file struct {
	content string
	lines   int
	byLine  [][]evidence.Token // byLine[i] = tokens starting on line i+1
}

type fileCache struct {
	tx         *sql.Tx
	snapshotID string
	files      map[string]*file
}

// get returns the file, or nil when the new snapshot has no stored content for path.
func (c *fileCache) get(ctx context.Context, path string) (*file, error) {
	if f, ok := c.files[path]; ok {
		return f, nil
	}
	content, err := evidence.FileContent(ctx, c.tx, c.snapshotID, path)
	if errors.Is(err, evidence.ErrNotFound) {
		c.files[path] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f := &file{content: content, lines: strings.Count(strings.TrimSuffix(content, "\n"), "\n") + 1}
	f.byLine = make([][]evidence.Token, f.lines)
	for _, t := range evidence.Tokenize(content) {
		if t.Line >= 1 && t.Line <= f.lines {
			f.byLine[t.Line-1] = append(f.byLine[t.Line-1], t)
		}
	}
	c.files[path] = f
	return f, nil
}

func (f *file) tokens(start, end int) []evidence.Token {
	var out []evidence.Token
	for l := start; l <= end; l++ {
		out = append(out, f.byLine[l-1]...)
	}
	return out
}

// locateCode finds ev in the new snapshot (design §4.5 step 1):
//   - its symbol exists → same offset inside the symbol; equal span hash →
//     live/moved, else changed;
//   - no symbol (or none recorded) → in the same file, the window of the
//     same line count with an equal hash (nearest the old place), else the
//     most similar window with similarity ≥ MinSimilarity: moved when only
//     names/punctuation differ (a rename), changed when a number or string
//     differs; nothing → orphaned.
func locateCode(ctx context.Context, tx *sql.Tx, snap evidence.Snapshot, ev evidence.Evidence, files *fileCache) (outcome, error) {
	if ev.Anchor.SymbolPath != "" {
		sym, err := evidence.FindSymbol(ctx, tx, snap.ID, ev.Anchor.SymbolPath)
		if err == nil {
			return inSymbol(ctx, snap, ev, sym, files)
		}
		if !errors.Is(err, evidence.ErrNotFound) {
			return outcome{}, err
		}
	}
	f, err := files.get(ctx, ev.Locator.Path)
	if err != nil {
		return outcome{}, err
	}
	n := ev.Locator.EndLine - ev.Locator.StartLine + 1
	if f == nil || n < 1 || n > f.lines {
		return orphan(ev), nil
	}
	old := evidence.Tokenize(ev.Quote)
	start, exact, ok := bestWindow(f, old, ev.Anchor.SpanHash, n, ev.Locator.StartLine)
	if !ok {
		return orphan(ev), nil
	}
	next := moveTo(snap, ev, f, ev.Locator.Path, start, start+n-1)
	kind := evidence.StateChanged
	if exact || evidence.SameLiterals(old, f.tokens(start, start+n-1)) {
		kind = stateFor(ev, next)
	}
	next.State = kind
	if ev.Anchor.SymbolPath != "" {
		if err := renameSymbol(ctx, tx, snap.ID, &next); err != nil {
			return outcome{}, err
		}
	}
	return outcome{kind: kind, next: next}, nil
}

func inSymbol(ctx context.Context, snap evidence.Snapshot, ev evidence.Evidence, sym evidence.Symbol, files *fileCache) (outcome, error) {
	f, err := files.get(ctx, sym.Path)
	if err != nil {
		return outcome{}, err
	}
	if f == nil {
		return orphan(ev), nil
	}
	off := 0
	if ev.Locator.SymbolStart > 0 {
		off = ev.Locator.StartLine - ev.Locator.SymbolStart
	}
	start := sym.StartLine + off
	end := start + ev.Locator.EndLine - ev.Locator.StartLine
	if start < 1 || end > f.lines || sym.EndLine > 0 && end > sym.EndLine {
		start, end = sym.StartLine, min(max(sym.EndLine, sym.StartLine), f.lines)
	}
	next := moveTo(snap, ev, f, sym.Path, start, end)
	next.Locator.SymbolStart = sym.StartLine
	next.State = evidence.StateChanged
	if next.Anchor.SpanHash == ev.Anchor.SpanHash {
		next.State = stateFor(ev, next)
	}
	return outcome{kind: next.State, next: next}, nil
}

// moveTo is ev re-pinned to lines start..end of path in the new snapshot.
func moveTo(snap evidence.Snapshot, ev evidence.Evidence, f *file, path string, start, end int) evidence.Evidence {
	next := ev
	quote, _ := evidence.Lines(f.content, start, end)
	next.Locator.Repo, next.Locator.Path, next.Locator.StartLine, next.Locator.EndLine = snap.SourceName, path, start, end
	next.Locator.Commit, next.Locator.SnapshotID = snap.Commit, snap.ID
	next.Quote = quote
	next.Anchor.SpanHash = evidence.HashTokens(f.tokens(start, end))
	next.Anchor.ContentVersion = snap.Commit
	return next
}

// stateFor: live when the place is the same, moved otherwise.
func stateFor(before, after evidence.Evidence) string {
	if before.Locator.Path == after.Locator.Path && before.Locator.StartLine == after.Locator.StartLine && before.Locator.EndLine == after.Locator.EndLine {
		return evidence.StateLive
	}
	return evidence.StateMoved
}

func orphan(ev evidence.Evidence) outcome {
	ev.State = evidence.StateOrphaned
	return outcome{kind: evidence.StateOrphaned, next: ev}
}

// renameSymbol points the evidence at the symbol now covering its first
// line, or clears the symbol when none does.
func renameSymbol(ctx context.Context, tx *sql.Tx, snapshotID string, ev *evidence.Evidence) error {
	sym, err := evidence.SymbolAt(ctx, tx, snapshotID, ev.Locator.Path, ev.Locator.StartLine)
	if errors.Is(err, evidence.ErrNotFound) {
		ev.Locator.Symbol, ev.Locator.SymbolStart, ev.Anchor.SymbolPath = "", 0, ""
		return nil
	}
	if err != nil {
		return err
	}
	ev.Locator.Symbol, ev.Locator.SymbolStart, ev.Anchor.SymbolPath = sym.SymbolPath, sym.StartLine, sym.SymbolPath
	return nil
}

// bestWindow scans windows of n lines: an exact hash match nearest near
// wins; otherwise the most similar window (≥ MinSimilarity, ties nearest near).
func bestWindow(f *file, old []evidence.Token, oldHash string, n, near int) (start int, exact, ok bool) {
	bestExact, bestSim, bestScore := 0, 0, 0.0
	for s := 1; s+n-1 <= f.lines; s++ {
		toks := f.tokens(s, s+n-1)
		if evidence.HashTokens(toks) == oldHash {
			if bestExact == 0 || dist(s, near) < dist(bestExact, near) {
				bestExact = s
			}
			continue
		}
		if bestExact != 0 {
			continue
		}
		score := evidence.Similarity(old, toks)
		if score >= MinSimilarity && (score > bestScore || score == bestScore && dist(s, near) < dist(bestSim, near)) {
			bestSim, bestScore = s, score
		}
	}
	switch {
	case bestExact != 0:
		return bestExact, true, true
	case bestSim != 0:
		return bestSim, false, true
	}
	return 0, false, false
}

func dist(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// LineDiff is a line diff of before → after: "  " kept, "- " removed, "+ " added.
func LineDiff(before, after string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out, i, j = append(out, "  "+a[i]), i+1, j+1
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			out, i = append(out, "- "+a[i]), i+1
		default:
			out, j = append(out, "+ "+b[j]), j+1
		}
	}
	return strings.Join(out, "\n")
}
