package impactask

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impact"
)

// A question adding a field often calls it by the name the code already
// gives the same value somewhere else: "복용 횟수" is 일사용횟수 of another
// order's dosage — the place a second copy of the value would have to agree
// with. Two adjacent words of the question written together are such a name
// when code (not tests, not prose) uses it inside its identifiers in a few
// files; a name in many files is a common word, not one value.

// Name holders [실측 — I4 정답 대조로 정함, 2026-12-14].
const (
	// nameMinRunes: each of the two words, and the name is longer than either.
	nameMinRunes = 2
	// nameMinFiles..nameMaxFiles: code files using the name.
	nameMinFiles = 2
	nameMaxFiles = 12
	// nameRows bounds the files read per name (code_fts rows).
	nameRows = 200
	// compoundMinRunes: one question word this long written in Hangul is a
	// compound (현금영수증) the code may use as a name by itself, in up to
	// compoundMaxFiles files — the thing the question is about, used where
	// it is.
	compoundMinRunes = 4
	compoundMaxFiles = 3 * nameMaxFiles
)

// heldName is a name of the question the code uses and the files using it,
// those naming it most first (one copy of a shared module).
type heldName struct {
	name  string
	files []string // "source:path"
}

// questionNames are the names made of two adjacent question words that code
// uses in nameMinFiles..nameMaxFiles files, and the compound words of the
// question it uses as names (compoundMinRunes), longest first. Words that are
// a column of a table (handled as a field) are left out by the caller.
func questionNames(ctx context.Context, db *sql.DB, question string) ([]heldName, error) {
	words := questionWords(question)
	var out []heldName
	seen := map[string]bool{}
	for _, w := range words {
		if utf8.RuneCountInString(w) < compoundMinRunes || !hangulOnly(w) || inflected(w) || seen[w] {
			continue
		}
		seen[w] = true
		files, err := nameFiles(ctx, db, w)
		if err != nil {
			return nil, err
		}
		if len(files) >= nameMinFiles && len(files) <= compoundMaxFiles {
			out = append(out, heldName{name: w, files: files})
		}
	}
	for i := 0; i+1 < len(words); i++ {
		a, b := words[i], words[i+1]
		if utf8.RuneCountInString(a) < nameMinRunes || utf8.RuneCountInString(b) < nameMinRunes || !hangulOnly(a+b) {
			continue
		}
		name := a + b
		if seen[name] {
			continue
		}
		seen[name] = true
		files, err := nameFiles(ctx, db, name)
		if err != nil {
			return nil, err
		}
		if len(files) >= nameMinFiles && len(files) <= nameMaxFiles {
			out = append(out, heldName{name: name, files: files})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return utf8.RuneCountInString(out[i].name) > utf8.RuneCountInString(out[j].name)
	})
	return out, nil
}

// verbEndings are the last syllables of Korean verb and adverb forms
// (삭제하면, 시작하지, 지금처럼, 매기도록, 바꾸고): a word ending so is no
// thing's name, a noun compound (현금영수증) does not.
var verbEndings = "면지럼록고게요니까데며려야던"

// inflected: the word ends as a verb or adverb form does.
func inflected(w string) bool {
	r, _ := utf8.DecodeLastRuneInString(w)
	return strings.ContainsRune(verbEndings, r)
}

// hangulOnly: s has Hangul letters only (an English pair "user id" is a
// column or a word, not a name written together).
func hangulOnly(s string) bool {
	for _, r := range s {
		if r < 0xAC00 || r > 0xD7A3 {
			return false
		}
	}
	return s != ""
}

// nameFiles lists the code files of the latest snapshots naming name in
// their code (comments left out), not tests or generated files, one copy of
// a shared module, those naming it most first.
func nameFiles(ctx context.Context, db *sql.DB, name string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.id, src.name, f.path, COALESCE(f.lang, ''), x.content FROM code_fts x
		JOIN files f ON f.id = x.rowid JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) AND f.excluded_reason IS NULL LIMIT ?`,
		`"`+strings.ReplaceAll(name, `"`, `""`)+`"`, nameRows)
	if err != nil {
		return nil, fmt.Errorf("files naming %s: %w", name, err)
	}
	defer rows.Close()
	type hit struct {
		file        int64
		key, shared string
		lines       []int
		n           int
	}
	var hits []hit
	for rows.Next() {
		var file int64
		var source, path, lang, content string
		if err := rows.Scan(&file, &source, &path, &lang, &content); err != nil {
			return nil, err
		}
		if !impact.CodeLangs[lang] || filerole.Noise(filerole.Of(path)) {
			continue
		}
		if lines := impact.CodeMentionLines(content, name); len(lines) > 0 {
			hits = append(hits, hit{file: file, key: source + ":" + path, shared: impact.SharedKey(source, path), lines: lines, n: len(lines)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].n != hits[j].n {
			return hits[i].n > hits[j].n
		}
		return hits[i].key < hits[j].key
	})
	var out []string
	taken := map[string]bool{}
	for _, h := range hits {
		if taken[h.shared] {
			continue
		}
		taken[h.shared] = true
		key := h.key
		// the symbol holding the name, not the whole file: a file target
		// walks on to every importer of every export of the file
		sym, err := holderSymbol(ctx, db, h.file, h.lines)
		if err != nil {
			return nil, err
		}
		if sym != "" {
			source, _, _ := strings.Cut(h.key, ":")
			key = source + ":" + sym
		}
		out = append(out, key)
	}
	return out, nil
}

// holderSymbol is the symbol_path of the innermost symbol of file holding
// most of lines ("" when none holds any).
func holderSymbol(ctx context.Context, db *sql.DB, file int64, lines []int) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT symbol_path, start_line, COALESCE(end_line, start_line) FROM symbols
		WHERE file_id = ? AND start_line IS NOT NULL`, file)
	if err != nil {
		return "", fmt.Errorf("symbols of file %d: %w", file, err)
	}
	defer rows.Close()
	type span struct {
		path       string
		start, end int
	}
	var spans []span
	for rows.Next() {
		var sp span
		if err := rows.Scan(&sp.path, &sp.start, &sp.end); err != nil {
			return "", err
		}
		spans = append(spans, sp)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	hits := map[string]int{}
	best := ""
	for _, l := range lines {
		in := -1
		for i, sp := range spans {
			if sp.start <= l && l <= sp.end && (in < 0 || sp.end-sp.start < spans[in].end-spans[in].start) {
				in = i
			}
		}
		if in < 0 {
			continue
		}
		p := spans[in].path
		hits[p]++
		if hits[p] > hits[best] || hits[p] == hits[best] && p < best {
			best = p
		}
	}
	return best, nil
}
