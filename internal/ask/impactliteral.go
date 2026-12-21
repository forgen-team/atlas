package ask

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// A change of a number ("비밀번호 최소 길이를 지금 8자에서 12자로 올리면")
// reaches every place holding that number for that thing: the validation
// schemas, the input forms' limits, the generated API contracts, the tests.
// No import or call joins them: the number beside the thing's words does.

const (
	literalMax    = 12 // places of the current number, one per file
	literalWindow = 3  // lines around the number its thing's words may be on
	literalFiles  = 400
)

// ValueLiteral: code holding the number the question changes (ValueReach.Kinds).
const ValueLiteral = "literal"

// changedNum: a number, a unit of a few letters (자, 일, 회, %), then 에서 or
// an arrow and another number: "8자에서 12자로", "30일 → 60일".
var changedNum = regexp.MustCompile(`(\d+)\s*[^\s\d]{0,3}?\s*(?:에서|→|->)\s*(\d+)`)

// changedNumber is the number the question says the thing is now and
// changes from ("8" of "8자에서 12자로"); "" when it says none.
func changedNumber(q string) string {
	m := changedNum.FindStringSubmatch(q)
	if m == nil || m[1] == m[2] {
		return ""
	}
	return m[1]
}

// numberToken matches n as a whole number (8 in min(8) or '8', not in 18,
// 0.8 or v8).
func numberToken(n string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w.])` + regexp.QuoteMeta(n) + `([^\w.]|$)`)
}

// literalWords are the code words of the question's concepts (3 letters or
// more, ASCII), by concept, action and broad words left out: the first is the
// thing the number is of (password of "비밀번호 최소 길이").
func literalWords(concepts []Concept) [][]string {
	var out [][]string
	for _, t := range flowTerms(concepts) {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		var words []string
		for _, s := range t.Terms {
			s = strings.ToLower(s)
			if utf8.RuneCountInString(s) >= 3 && s == asciiLower(s) {
				words = append(words, s)
			}
		}
		if len(words) > 0 {
			out = append(out, words)
		}
	}
	return out
}

// literalLine is the first line (1-based) holding n with the thing's words
// around it: the first concept's, and one other's when the question has
// more (password and min of min(8), not a slug's min(8)); 0 when none. hits
// is how many concepts are around it.
func literalLine(content string, n *regexp.Regexp, words [][]string) (line, hits int) {
	lines := strings.Split(content, "\n")
	need := min(len(words), 2)
	for i, l := range lines {
		if !n.MatchString(l) {
			continue
		}
		around := strings.ToLower(strings.Join(lines[max(i-literalWindow, 0):min(i+literalWindow+1, len(lines))], "\n"))
		got := 0
		for j, ws := range words {
			said := false
			for _, w := range ws {
				said = said || strings.Contains(around, w)
			}
			if !said && j == 0 {
				break // not the thing the number is of
			}
			if said {
				got++
			}
		}
		if got >= need && got > 0 {
			return i + 1, got
		}
	}
	return 0, 0
}

// literalCode is the code holding the question's current number beside its
// thing's words (changedNumber, literalLine), literalMax files at most, those
// naming more of the question's words first. Tests and generated files are
// kept: they hold the number too and change (or are made again) with it.
func (s searcher) literalCode(ctx context.Context, question string) ([]evidence.Evidence, error) {
	num := changedNumber(question)
	words := literalWords(s.concepts)
	if num == "" || len(words) == 0 || len(s.snapshots) == 0 {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT ?`,
		append(append([]any{ftsQuery(words[0])}, args...), literalFiles)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type place struct {
		snapshot, path string
		line, hits     int
	}
	var found []place
	tok := numberToken(num)
	for rows.Next() {
		var p place
		var lang, content string
		if err := rows.Scan(&p.snapshot, &p.path, &lang, &content); err != nil {
			return nil, err
		}
		if !codeLangs[lang] {
			continue
		}
		if p.line, p.hits = literalLine(content, tok, words); p.line > 0 {
			found = append(found, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].hits > found[j].hits })
	var out []evidence.Evidence
	for _, p := range found {
		if len(out) >= literalMax {
			break
		}
		ev, ok, err := s.codeSpan(ctx, p.snapshot, p.path, max(p.line-2, 1), p.line+2, "")
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, ev)
		}
	}
	return out, nil
}
