package ask

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
)

// code offers windows of files found by the code full-text index (latest
// snapshot of each source). Files containing all concepts come first; each
// concept also brings its own best files so a rare term is not lost.
func (s searcher) code(ctx context.Context) ([]Item, error) {
	ids, err := s.codeFileIDs(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (`+placeholders(len(ids))+`) AND f.excluded_reason IS NULL ORDER BY f.id`, args...)
	if err != nil {
		return nil, err
	}
	type file struct{ snapshot, path, content string }
	var files []file
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.snapshot, &f.path, &f.content); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var scored []Item
	contents := map[string]string{}
	for _, f := range files {
		contents[f.snapshot+"\x00"+f.path] = f.content
		if it, ok := s.scoreFile(f.snapshot, f.path, f.content); ok {
			scored = append(scored, it)
		}
	}
	var out []Item
	for i, it := range top(scored, offerPerSource) {
		l := it.Evidence.Locator
		body := contents[l.SnapshotID+"\x00"+l.Path]
		ev, ok, err := s.spanAround(ctx, l.SnapshotID, l.Path, body, l.StartLine)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		it.Evidence = ev
		out = append(out, it)
		if i >= secondWindowFiles {
			continue
		}
		// a second, separate block of the same file: signUp next to
		// inviteTeamMember both handle invitations, teams and roles
		n := lineCount(body)
		skipFrom, skipTo := ev.Locator.StartLine, ev.Locator.EndLine
		if sym, err := evidence.SymbolAt(ctx, s.db, l.SnapshotID, l.Path, skipFrom); err == nil {
			skipFrom, skipTo = min(skipFrom, sym.StartLine), max(skipTo, sym.EndLine)
		}
		center := min(densestWindowExcept(s.concepts, body, 1, n, 15, skipFrom, skipTo)+7, n)
		ev2, ok, err := s.spanAround(ctx, l.SnapshotID, l.Path, body, center)
		if err != nil {
			return nil, err
		}
		if ev2.Locator.StartLine <= skipTo && skipFrom <= ev2.Locator.EndLine {
			continue
		}
		keys, _ := matchConcepts(s.concepts, ev2.Quote)
		if ok && len(keys) >= (meaningful(s.concepts)+1)/2 {
			out = append(out, Item{Source: SourceCode, Score: it.Score - 2, Matched: keys, Evidence: ev2})
		}
	}
	return out, nil
}

// secondWindowFiles: the best files that may offer a second window.
const secondWindowFiles = 3

// spanAround is the code evidence around line: the enclosing function when
// it is short, its densest window when it is long, else 15 lines.
func (s searcher) spanAround(ctx context.Context, snapshot, path, body string, line int) (evidence.Evidence, bool, error) {
	sym, err := evidence.SymbolAt(ctx, s.db, snapshot, path, line)
	start, end, symbol := line-4, line+10, ""
	switch {
	case err == nil && sym.EndLine-sym.StartLine < maxSpanLines:
		start, end, symbol = sym.StartLine, sym.EndLine, sym.SymbolPath
	case err == nil && body != "":
		start = densestWindow(s.concepts, body, sym.StartLine, sym.EndLine, maxSpanLines)
		end, symbol = start+maxSpanLines-1, sym.SymbolPath
	case err != nil && !errors.Is(err, evidence.ErrNotFound):
		return evidence.Evidence{}, false, err
	}
	return s.codeSpan(ctx, snapshot, path, max(start, 1), end, symbol)
}

// codeFileIDs: files matching every concept, then each concept's best files.
func (s searcher) codeFileIDs(ctx context.Context) ([]int64, error) {
	var groups []string
	for _, c := range s.concepts {
		if q := ftsQuery(c.Terms); q != "" {
			groups = append(groups, "("+q+")")
		}
	}
	if len(groups) == 0 {
		return nil, nil
	}
	queries := groups
	if len(groups) > 1 {
		queries = append([]string{strings.Join(groups, " AND ")}, groups...)
	}
	seen := map[int64]bool{}
	var out []int64
	for _, q := range queries {
		rows, err := s.db.QueryContext(ctx, `SELECT rowid FROM code_fts WHERE code_fts MATCH ? ORDER BY rank, rowid LIMIT ?`, q, ftsRowsPerQuery)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// scoreFile scores a file by the concepts in its content and path and marks
// its best line (the first line with the most concepts) as the span start.
func (s searcher) scoreFile(snapshot, path, content string) (Item, bool) {
	keys, cw := matchConcepts(s.concepts, content)
	if cw == 0 {
		return Item{}, false
	}
	_, pw := matchConcepts(s.concepts, path)
	// the middle of the densest 15 lines (a lone line naming every concept
	// loses to the block that handles them)
	n := lineCount(content)
	best := min(densestWindow(s.concepts, content, 1, n, 15)+7, n)
	_, bestW := matchConcepts(s.concepts, strings.Join(strings.Split(content, "\n")[best-1:min(best+7, n)], "\n"))
	return Item{Source: SourceCode, Score: cw*wBody + pw*wPath + bestW*wSpan, Matched: keys,
		Evidence: evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: evidence.Locator{SnapshotID: snapshot, Path: path, StartLine: best}}}, true
}

// Item quotes are at most this many characters, starting a little before the first hit.
const (
	snippetRunes  = 600
	snippetBefore = 150
)

// snippet returns the part of an item to quote: around the first concept
// hit in the body, or the title when only the title matches.
func snippet(title, body string, concepts []Concept) string {
	runes := []rune(body)
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	text := string(lower)
	at := -1
	for _, c := range concepts {
		for _, t := range c.Terms {
			if i := strings.Index(text, strings.ToLower(t)); i >= 0 && (at < 0 || i < at) {
				at = i
			}
		}
	}
	if at < 0 {
		if strings.TrimSpace(title) != "" {
			return strings.TrimSpace(title)
		}
		at = 0
	}
	start := max(utf8.RuneCountInString(text[:at])-snippetBefore, 0)
	end := min(start+snippetRunes, len(runes))
	return strings.TrimSpace(string(runes[start:end]))
}
