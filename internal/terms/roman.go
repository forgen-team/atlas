package terms

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Romanized code names: a team may name code after the Korean word itself,
// spelled in Latin letters (a 청구 module in src/chunggu, useSaveChungguAfter)
// — no dictionary or gloss bridges those. The workspace teaches them: a path
// segment or identifier word that could be a romanization of the question's
// word is taken as its alias when the files carrying that name write the
// Korean word far more often than the workspace's files do. The name may
// spell the word, its leading part (청구 for 청구서) or the usual short form
// of a four-syllable compound (단보 for 단체보험): the files decide.
const (
	romanMinRunes  = 2   // one syllable romanizes to too many English words (핀 → pin)
	romanMinLetter = 4   // tokens this short are abbreviations of anything
	romanMinFiles  = 3   // a name on fewer files proves nothing
	romanSample    = 40  // files of a name read to count the word
	romanBase      = 200 // files read for the workspace's own rate of the word
	romanShare     = 0.5 // share of the name's files writing the word …
	romanLift      = 3.0 // … and that many times the workspace's rate
	romanPerWord   = 3
)

// Latin spellings of each jamo in the spellings code uses: the Revised
// Romanization and the older or casual ones (청구 → cheonggu, chunggu, chungu).
var (
	romanInitial = [][]string{{"g", "k"}, {"kk", "gg", "k", "g"}, {"n"}, {"d", "t"}, {"tt", "dd"}, {"r", "l"}, {"m"}, {"b", "p"}, {"pp", "bb"},
		{"s"}, {"ss", "s"}, {""}, {"j", "ch", "z"}, {"jj", "tch"}, {"ch", "c"}, {"k"}, {"t"}, {"p", "f"}, {"h"}}
	romanMedial = [][]string{{"a"}, {"ae", "e"}, {"ya"}, {"yae", "ye"}, {"eo", "u", "o"}, {"e"}, {"yeo", "yu", "yo"}, {"ye"}, {"o"}, {"wa"},
		{"wae", "we"}, {"oe", "we"}, {"yo"}, {"u", "oo"}, {"wo", "weo"}, {"we"}, {"wi"}, {"yu"}, {"eu", "u"}, {"ui", "eui"}, {"i", "ee"}}
	romanFinal = [][]string{{""}, {"k", "g"}, {"k", "kk"}, {"k"}, {"n"}, {"n"}, {"n"}, {"t", "d"}, {"l", "r"}, {"k", "l"}, {"m"}, {"l"}, {"l"},
		{"l"}, {"p"}, {"l"}, {"m"}, {"p", "b"}, {"p"}, {"t", "s"}, {"t", "ss"}, {"ng"}, {"t", "j"}, {"t"}, {"k"}, {"t"}, {"p"}, {"t", "h"}}
)

// romanPattern matches the lower-case Latin spellings of a Korean word
// (whole Hangul syllables, two or more); nil for anything else.
func romanPattern(word string) *regexp.Regexp {
	if utf8.RuneCountInString(word) < romanMinRunes {
		return nil
	}
	alt := func(list []string) string {
		l := append([]string{}, list...)
		sort.SliceStable(l, func(i, j int) bool { return len(l[i]) > len(l[j]) })
		return "(?:" + strings.Join(l, "|") + ")"
	}
	var b strings.Builder
	b.WriteString("^")
	for _, r := range word {
		o := int(r) - 0xAC00
		if o < 0 || o >= 11172 {
			return nil
		}
		b.WriteString(alt(romanInitial[o/588]) + alt(romanMedial[o%588/28]) + alt(romanFinal[o%28]))
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// codeIndex: the Latin words of the latest snapshots' paths and symbol
// names, each with the files that carry it, and what was learned from it.
type codeIndex struct {
	db     *sql.DB
	tokens map[string][]int64 // lower-case word → file ids, ascending
	base   []int64            // an even spread of all files (the workspace's rate)

	mu      sync.Mutex
	learned map[string][]string // Korean word → romanized aliases
	loans   map[string][]string // Hangul loanword → the code words it spells (loan.go)
}

// latestFiles are the files of the latest done snapshot of each source.
const latestFiles = `f.excluded_reason IS NULL AND f.snapshot_id IN (SELECT s.id FROM snapshots s WHERE s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
	WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1))`

func readCodeIndex(ctx context.Context, db *sql.DB) (*codeIndex, error) {
	ix := &codeIndex{db: db, tokens: map[string][]int64{}, learned: map[string][]string{}, loans: map[string][]string{}}
	seen := map[string]map[int64]bool{}
	var all []int64
	addName := func(id int64, name string) {
		for _, w := range SplitIdent(name) {
			if len(w) < romanMinLetter || !isLatinWord(w) {
				continue
			}
			if seen[w] == nil {
				seen[w] = map[int64]bool{}
			}
			if !seen[w][id] {
				seen[w][id] = true
				ix.tokens[w] = append(ix.tokens[w], id)
			}
		}
	}
	for i, q := range []string{
		`SELECT f.id, f.path FROM files f WHERE ` + latestFiles + ` ORDER BY f.id`,
		`SELECT f.id, s.name FROM symbols s JOIN files f ON f.id = s.file_id WHERE ` + latestFiles + ` ORDER BY f.id, s.id`,
	} {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("terms: code names: %w", err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return nil, err
			}
			if i == 0 {
				all = append(all, id)
			}
			addName(id, name)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for _, ids := range ix.tokens {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	ix.base = spread(all, romanBase)
	return ix, nil
}

// romanized are the workspace's code names for a Korean word (cached).
func (ix *codeIndex) romanized(ctx context.Context, word string) []string {
	if ix == nil {
		return nil
	}
	ix.mu.Lock()
	got, ok := ix.learned[word]
	ix.mu.Unlock()
	if ok {
		return got
	}
	got = ix.learn(ctx, word)
	ix.mu.Lock()
	ix.learned[word] = got
	ix.mu.Unlock()
	return got
}

// romanForms are the Korean spellings a code name may romanize for word:
// the word, its leading parts of two syllables or more, and the short form
// of a four-syllable compound (its first and third syllables).
func romanForms(word string) []string {
	rs := []rune(word)
	var out []string
	for n := len(rs); n >= romanMinRunes; n-- {
		out = append(out, string(rs[:n]))
	}
	if len(rs) == 4 {
		out = append(out, string([]rune{rs[0], rs[2]}))
	}
	return out
}

func (ix *codeIndex) learn(ctx context.Context, word string) []string {
	var res []*regexp.Regexp
	for _, f := range romanForms(word) {
		if re := romanPattern(f); re != nil {
			res = append(res, re)
		}
	}
	var cands []string
	for tok, ids := range ix.tokens {
		if len(ids) < romanMinFiles {
			continue
		}
		for _, re := range res {
			if re.MatchString(tok) {
				cands = append(cands, tok)
				break
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	base, err := ix.share(ctx, ix.base, word)
	if err != nil {
		return nil // the expansion only widens a search: without it the search still runs
	}
	type hit struct {
		tok   string
		share float64
	}
	var hits []hit
	for _, tok := range cands {
		s, err := ix.share(ctx, spread(ix.tokens[tok], romanSample), word)
		if err != nil {
			return nil
		}
		if s >= romanShare && s >= romanLift*base {
			hits = append(hits, hit{tok, s})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].share != hits[j].share {
			return hits[i].share > hits[j].share
		}
		return hits[i].tok < hits[j].tok
	})
	var out []string
	for _, h := range hits[:min(len(hits), romanPerWord)] {
		out = append(out, h.tok)
	}
	return out
}

// share is the part of the files whose content writes word.
func (ix *codeIndex) share(ctx context.Context, ids []int64, word string) (float64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := ix.db.QueryContext(ctx, `SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n, has := 0, 0
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return 0, err
		}
		n++
		if strings.Contains(content, word) {
			has++
		}
	}
	if err := rows.Err(); err != nil || n == 0 {
		return 0, err
	}
	return float64(has) / float64(n), nil
}

// spread picks at most n ids evenly over the list (all of them when shorter).
func spread(ids []int64, n int) []int64 {
	if len(ids) <= n {
		return ids
	}
	out := make([]int64, 0, n)
	for i := range n {
		out = append(out, ids[i*len(ids)/n])
	}
	return out
}

func isLatinWord(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return false
		}
	}
	return w != ""
}
