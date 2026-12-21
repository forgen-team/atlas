package ask

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Scores: a concept found in a name or title counts most, then a path, then a body.
const (
	wName  = 10
	wPath  = 3
	wBody  = 4
	wSpan  = 3
	cardsN = 6
)

// cards offers the evidence of cards whose title or claims match.
func (s searcher) cards(ctx context.Context) ([]Item, error) {
	var conds []string
	var args []any
	for _, t := range s.allTerms() {
		if ftsable(t) {
			conds, args = append(conds, "c.rowid IN (SELECT rowid FROM cards_fts WHERE cards_fts MATCH ?)"), append(args, ftsQuery([]string{t}))
		} else {
			conds, args = append(conds, `c.title LIKE ? ESCAPE '\'`), append(args, likeArg(t))
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.title, COALESCE((SELECT group_concat(text, char(10)) FROM claims WHERE card_id = c.id), '')
		FROM cards c WHERE c.workspace_id = ? AND c.archived_at IS NULL AND c.kind <> 'question' AND (`+strings.Join(conds, " OR ")+`)
		ORDER BY c.id LIMIT ?`, append(append([]any{s.ws}, args...), likeRows)...)
	if err != nil {
		return nil, err
	}
	var hits []Item
	for rows.Next() {
		var id, title, claims string
		if err := rows.Scan(&id, &title, &claims); err != nil {
			rows.Close()
			return nil, err
		}
		_, tw := matchConcepts(s.concepts, title)
		_, cw := matchConcepts(s.concepts, claims)
		if tw+cw > 0 {
			hits = append(hits, Item{CardID: id, Score: tw*wName + cw*wBody})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Item
	for _, h := range top(hits, cardsN) {
		items, err := s.cardEvidence(ctx, h.CardID, h.Score)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return top(out, offerPerSource), nil
}

func (s searcher) cardEvidence(ctx context.Context, cardID string, score int) ([]Item, error) {
	c, err := cards.Get(ctx, s.db, cardID)
	if err != nil {
		return nil, err
	}
	titleKeys, _ := matchConcepts(s.concepts, c.Title)
	need := (meaningful(s.concepts) + 1) / 2
	var out []Item
	for _, cl := range c.Claims {
		// a card is about what its title and claim say: words found only in
		// the quoted code ("existingUser.length" for a password-length
		// question) do not make it relevant
		if own, _ := matchConcepts(s.concepts, c.Title+"\n"+cl.Text); len(own) < need {
			continue
		}
		for _, ce := range cl.Evidence {
			if ce.Evidence.State == evidence.StateOrphaned {
				continue
			}
			keys, w := matchConcepts(s.concepts, cl.Text+"\n"+ce.Evidence.Quote)
			out = append(out, Item{Source: SourceCard, Score: score + w*2, Matched: union(titleKeys, keys), CardID: c.ID, CardTitle: c.Title, CardStatus: c.Status, Claim: cl.Text, Evidence: ce.Evidence})
		}
	}
	return top(out, 3), nil
}

// structure offers symbols, DB tables and route handlers whose names match.
func (s searcher) structure(ctx context.Context) ([]Item, error) {
	if len(s.snapshots) == 0 {
		return nil, nil
	}
	var out []Item
	for _, q := range []func(context.Context) ([]Item, error){s.symbols, s.tables, s.routes} {
		list, err := q(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return top(out, offerPerSource), nil
}

type spanRow struct {
	name, symbolPath, path, snapshot string
	start, end, bonus                int
}

// spanItems scores rows by their name and path and builds the code evidence of the best.
func (s searcher) spanItems(ctx context.Context, rows []spanRow) ([]Item, error) {
	var scored []Item
	for _, r := range rows {
		keys, nw := matchConcepts(s.concepts, r.name)
		pkeys, pw := matchConcepts(s.concepts, r.path)
		if nw == 0 {
			continue
		}
		// a file named by the question's words only (patient-merge.ts for
		// "patient merge") is about the subject: its name counts like the
		// symbol's own, not as a folder it happens to sit in
		if pw > nw && fileNamedBy(s.concepts, r.path) {
			nw, pw = pw, 0
		}
		loc := evidence.Locator{SnapshotID: r.snapshot, Path: r.path, StartLine: r.start, EndLine: min(r.end, r.start+maxSpanLines-1), Symbol: r.symbolPath}
		scored = append(scored, Item{Source: SourceSymbol, Score: nw*wName + pw*wPath + r.bonus, Matched: union(keys, pkeys),
			Evidence: evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: loc}})
	}
	// The best candidates by name are re-scored with their body: a function
	// named after one concept (signUp) holds the others (invitation, team,
	// role) in its code. A long one is quoted at its densest window.
	var out []Item
	for _, it := range top(scored, offerPerSource*3) {
		l := it.Evidence.Locator
		start, end := l.StartLine, l.EndLine
		if body, err := evidence.FileContent(ctx, s.db, l.SnapshotID, l.Path); err == nil {
			symEnd := symbolEnd(rows, l)
			if symEnd-start >= maxSpanLines {
				start = densestWindow(s.concepts, body, start, symEnd, maxSpanLines)
				end = start + maxSpanLines - 1
			}
		} else if !errors.Is(err, evidence.ErrNotFound) {
			return nil, err
		}
		ev, ok, err := s.codeSpan(ctx, l.SnapshotID, l.Path, start, end, l.Symbol)
		if err != nil {
			return nil, err
		}
		if ok {
			keys, w := matchConcepts(s.concepts, ev.Quote)
			it.Matched = union(it.Matched, keys)
			it.Score += w
			it.Evidence = ev
			out = append(out, it)
		}
	}
	return top(out, offerPerSource), nil
}

// symbolEnd is the last line of the symbol row the locator was built from.
func symbolEnd(rows []spanRow, l evidence.Locator) int {
	for _, r := range rows {
		if r.snapshot == l.SnapshotID && r.path == l.Path && r.start == l.StartLine && r.symbolPath == l.Symbol {
			return r.end
		}
	}
	return l.EndLine
}

// densestWindow is the first line of the size-line window inside [from, to]
// holding the most concept hits.
func densestWindow(concepts []Concept, content string, from, to, size int) int {
	return densestWindowExcept(concepts, content, from, to, size, 0, -1)
}

// densestWindowExcept is densestWindow with the lines [skipFrom, skipTo] counting nothing.
func densestWindowExcept(concepts []Concept, content string, from, to, size, skipFrom, skipTo int) int {
	lines := strings.Split(content, "\n")
	to = min(to, len(lines))
	weights := make([]int, max(to+1, 1))
	for i := from; i <= to; i++ {
		if i >= skipFrom && i <= skipTo {
			continue
		}
		_, weights[i] = matchConcepts(concepts, lines[i-1])
	}
	best, bestW, cur := from, -1, 0
	for i := from; i <= to; i++ {
		cur += weights[i]
		if i-size >= from {
			cur -= weights[i-size]
		}
		if start := max(i-size+1, from); i-from+1 >= min(size, to-from+1) && cur > bestW {
			best, bestW = start, cur
		}
	}
	return best
}

// conceptRank is the SQL of the score spanItems gives a row by its name and
// path (matchConcepts weights): a search reading at most likeRows rows reads
// the best named ones, not the first inserted.
func (s searcher) conceptRank(nameCol, pathCol string) (string, []any) {
	var parts []string
	var args []any
	for _, c := range s.concepts {
		if len(c.Terms) == 0 {
			continue
		}
		for _, col := range []struct {
			name   string
			weight int
		}{{nameCol, wName}, {pathCol, wPath}} {
			like, largs := likeAny([]string{col.name}, c.Terms)
			parts = append(parts, fmt.Sprintf("(CASE WHEN %s THEN %d ELSE 0 END)", like, col.weight*conceptWeight(c)))
			args = append(args, largs...)
		}
	}
	if len(parts) == 0 {
		return "(SELECT 0)", nil // a bare 0 would name the first column
	}
	return "(" + strings.Join(parts, " + ") + ")", args
}

func (s searcher) symbols(ctx context.Context) ([]Item, error) {
	snap, sargs := s.inSnapshots()
	like, largs := likeAny([]string{"y.name"}, s.allTerms())
	rank, rargs := s.conceptRank("y.name", "f.path")
	rows, err := s.db.QueryContext(ctx, `SELECT y.name, y.symbol_path, f.path, f.snapshot_id, COALESCE(y.start_line,0), COALESCE(y.end_line,0), y.exported
		FROM symbols y JOIN files f ON f.id = y.file_id WHERE `+snap+` AND f.excluded_reason IS NULL AND `+like+` ORDER BY `+rank+` DESC, y.id LIMIT ?`,
		append(append(append(sargs, largs...), rargs...), likeRows)...)
	if err != nil {
		return nil, err
	}
	var list []spanRow
	for rows.Next() {
		var r spanRow
		var exported int
		if err := rows.Scan(&r.name, &r.symbolPath, &r.path, &r.snapshot, &r.start, &r.end, &exported); err != nil {
			rows.Close()
			return nil, err
		}
		r.bonus = exported
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.spanItems(ctx, list)
}

// tables: DB table definitions (drizzle pgTable …) — the answer to "where is the X table".
func (s searcher) tables(ctx context.Context) ([]Item, error) {
	snap, sargs := s.inSnapshots()
	like, largs := likeAny([]string{"t.name"}, s.allTerms())
	rows, err := s.db.QueryContext(ctx, `SELECT t.name, f.path, f.snapshot_id, COALESCE(t.line,0) FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND `+like+` ORDER BY t.id LIMIT ?`, append(append(sargs, largs...), likeRows)...)
	if err != nil {
		return nil, err
	}
	var list []spanRow
	for rows.Next() {
		var r spanRow
		if err := rows.Scan(&r.name, &r.path, &r.snapshot, &r.start); err != nil {
			rows.Close()
			return nil, err
		}
		// A table definition is a table: name it so, so the "표/table" concept matches it too.
		r.end, r.bonus = r.start+19, s.tableBonus()+s.exactBonus(r.name)
		r.name += " table"
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.spanItems(ctx, list)
}

// tableBonus favours tables when the question asks about a table.
func (s searcher) tableBonus() int {
	for _, c := range s.concepts {
		for _, t := range c.Terms {
			if t == "table" || t == "schema" {
				return wName
			}
		}
	}
	return 0
}

// exactBonus favours a name that is exactly a term, or a term plus a plural s ("customers").
func (s searcher) exactBonus(name string) int {
	n := strings.ToLower(name)
	for _, t := range s.allTerms() {
		if t = strings.ToLower(t); n == t || n == t+"s" {
			return wName / 2
		}
	}
	return 0
}

// routes: HTTP routes whose path matches, quoted at their handler.
func (s searcher) routes(ctx context.Context) ([]Item, error) {
	snap, sargs := s.inSnapshots()
	like, largs := likeAny([]string{"r.path_pattern"}, asciiTerms(s.allTerms()))
	if len(largs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(r.method,'') || ' ' || r.path_pattern, y.symbol_path, f.path, f.snapshot_id, COALESCE(y.start_line,0), COALESCE(y.end_line,0)
		FROM routes r JOIN files f ON f.id = r.file_id JOIN symbols y ON y.id = r.handler_symbol
		WHERE `+snap+` AND `+like+` ORDER BY r.id LIMIT ?`, append(append(sargs, largs...), likeRows)...)
	if err != nil {
		return nil, err
	}
	var list []spanRow
	for rows.Next() {
		var r spanRow
		if err := rows.Scan(&r.name, &r.symbolPath, &r.path, &r.snapshot, &r.start, &r.end); err != nil {
			rows.Close()
			return nil, err
		}
		r.name += " route api" // a route is a route: the "라우트/API" concepts match it
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.spanItems(ctx, list)
}

func asciiTerms(terms []string) []string {
	var out []string
	for _, t := range terms {
		if isASCIIWord(t) && len(t) >= 3 {
			out = append(out, t)
		}
	}
	return out
}

func union(a, b []string) []string {
	out := append([]string{}, a...)
	for _, x := range b {
		found := false
		for _, y := range out {
			found = found || x == y
		}
		if !found {
			out = append(out, x)
		}
	}
	return out
}

// itemKind maps a raw_items kind to an evidence kind.
func itemKind(kind string) string {
	switch kind {
	case "pr", "pr_comment", "issue", "issue_comment", "commit":
		return kind
	case "slack_msg", "slack_thread":
		return evidence.KindSlackThread
	}
	return evidence.KindDocSection
}

// items offers documents, tickets, PRs and Slack messages that match, quoted around the first hit.
func (s searcher) items(ctx context.Context) ([]Item, error) {
	var conds []string
	var args []any
	for _, t := range s.allTerms() {
		if ftsable(t) {
			conds, args = append(conds, "r.rowid IN (SELECT rowid FROM raw_items_fts WHERE raw_items_fts MATCH ?)"), append(args, ftsQuery([]string{t}))
		} else {
			conds, args = append(conds, `(r.title LIKE ? ESCAPE '\' OR r.body LIKE ? ESCAPE '\')`), append(args, likeArg(t), likeArg(t))
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.kind, COALESCE(r.title,''), r.body FROM raw_items r JOIN sources src ON src.id = r.source_id
		WHERE src.workspace_id = ? AND (`+strings.Join(conds, " OR ")+`) ORDER BY r.id LIMIT ?`, append(append([]any{s.ws}, args...), likeRows)...)
	if err != nil {
		return nil, err
	}
	type row struct{ id, kind, title, body string }
	var scored []Item
	bodies := map[string]row{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.kind, &r.title, &r.body); err != nil {
			rows.Close()
			return nil, err
		}
		tk, tw := matchConcepts(s.concepts, r.title)
		bk, bw := matchConcepts(s.concepts, r.body)
		if tw+bw > 0 {
			bodies[r.id] = r
			scored = append(scored, Item{Source: SourceItem, Score: tw*wName + bw*wBody, Matched: union(tk, bk),
				Evidence: evidence.Evidence{Kind: itemKind(r.kind), Locator: evidence.Locator{ItemID: r.id}}})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range top(scored, offerPerSource) {
		r := bodies[it.Evidence.Locator.ItemID]
		quote := snippet(r.title, r.body, s.concepts)
		if quote == "" {
			continue
		}
		ev, err := evidence.ItemQuote(ctx, s.db, s.ws, r.id, it.Evidence.Kind, quote)
		if err != nil {
			return nil, fmt.Errorf("item %s: %w", r.id, err)
		}
		it.Evidence = ev
		out = append(out, it)
	}
	return out, nil
}

// fileNamedBy: every word of the file's base name (two or more, split at
// - _ . and case changes; a plural s dropped) is one of the concepts' terms.
func fileNamedBy(concepts []Concept, path string) bool {
	base := filepath.Base(path)
	if i := strings.IndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	prevLower := false
	for _, r := range base {
		switch {
		case r == '-' || r == '_' || r == ' ':
			flush()
			prevLower = false
			continue
		case unicode.IsUpper(r) && prevLower:
			flush()
		}
		cur = append(cur, r)
		prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
	}
	flush()
	if len(words) < 2 {
		return false
	}
	for _, w := range words {
		if !termOf(concepts, w) && !(len(w) > 3 && strings.HasSuffix(w, "s") && termOf(concepts, w[:len(w)-1])) {
			return false
		}
	}
	return true
}

func termOf(concepts []Concept, word string) bool {
	for _, c := range concepts {
		for _, t := range c.Terms {
			if strings.EqualFold(t, word) {
				return true
			}
		}
	}
	return false
}
