package impactask

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/impact"
)

// A question about a new field often calls it by words the code never
// uses: "예약에 담당 정비사를 지정하는 필드" — there is no 정비사 in the
// code, but the code about 예약 calls its 수리의_pk "담당" (담당 의사, 담당의
// 지정): that column is the precedent the new field is shaped like, and the
// code naming it is what the new field will touch. Which words the code uses
// for which column is learned from the repository: the words of the lines
// (comments, labels, strings) naming the column in the code about the table.

// Label learning [실측 — I2 정답 대조로 정함, 2026-12-11].
const (
	// commonColumnShare: a column name in this share of the tables or more
	// (created_at, 메모) is not the table's own (impact.commonColumnShare).
	commonColumnShare = 0.1
	// labelAbout: a file naming this many of the table's columns is about it.
	labelAbout = 3
	// labelRows bounds the files read (code_fts rows).
	labelRows = 4000
	// labelMinFiles: a word is a column's label when that many files about
	// the table use it on the column's lines…
	labelMinFiles = 5
	// …and labelShare of its uses on any column's lines are on that one
	// ("추가", "필드", "지정" are on every column's lines; "담당" on 수리의_pk's).
	labelShare = 0.75
	// …or labelLead times the files of the next column ("횟수" is on the
	// lines of 일투여량 in 28 files, of 투약일수 in 12: 1일투여량,투여횟수)
	// [실측 — I4 정답 대조로 정함, 2026-12-14]
	labelLead = 2
)

// labelColumn is the column of a table (its telling columns) that the
// question's words name the way the repository labels it, else "".
func labelColumn(ctx context.Context, db *sql.DB, columns, words []string) (string, error) {
	if len(words) == 0 {
		return "", nil
	}
	stems := map[string]string{} // column → the name code uses for it
	var terms []string
	for _, c := range columns {
		s := impact.KeyStem(c)
		if utf8.RuneCountInString(s) < columnMinRunes {
			continue
		}
		stems[c] = s
		terms = append(terms, `"`+strings.ReplaceAll(s, `"`, `""`)+`"`)
	}
	if len(stems) < labelAbout {
		return "", nil
	}
	want := map[string]bool{}
	for _, w := range words {
		want[w] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT x.content FROM code_fts x JOIN files f ON f.id = x.rowid
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) AND f.excluded_reason IS NULL LIMIT ?`,
		strings.Join(terms, " OR "), labelRows)
	if err != nil {
		return "", fmt.Errorf("column labels: %w", err)
	}
	defer rows.Close()
	files := map[string]map[string]int{} // word → column → files
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return "", err
		}
		about := 0
		for _, s := range stems {
			if strings.Contains(content, s) {
				about++
			}
		}
		if about < labelAbout {
			continue
		}
		got := map[[2]string]bool{}
		for _, line := range strings.Split(content, "\n") {
			for c, s := range stems {
				if !strings.Contains(line, s) {
					continue
				}
				for _, w := range hangulWords(strings.ReplaceAll(line, s, " ")) {
					for _, q := range wantOf(w, want) {
						got[[2]string{q, c}] = true
					}
				}
			}
		}
		for k := range got {
			if files[k[0]] == nil {
				files[k[0]] = map[string]int{}
			}
			files[k[0]][k[1]]++
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	best, bestN := "", 0
	for _, w := range words {
		total, top, topN, next := 0, "", 0, 0
		for c, n := range files[w] {
			total += n
			if n > topN || n == topN && c < top {
				top, topN, next = c, n, max(next, topN)
			} else {
				next = max(next, n)
			}
		}
		clear := float64(topN) >= labelShare*float64(total) || topN >= labelLead*next
		if topN >= labelMinFiles && clear && topN > bestN {
			best, bestN = top, topN
		}
	}
	return best, nil
}

// hangulWords are the Hangul runs of s (two runes or more), Korean
// particle cut ("담당의를" → "담당의", "수리를" → "수리").
func hangulWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.Is(unicode.Hangul, r) }) {
		for _, p := range particles {
			if t, ok := strings.CutSuffix(w, p); ok && utf8.RuneCountInString(t) >= 2 {
				w = t
				break
			}
		}
		if utf8.RuneCountInString(w) >= 2 {
			out = append(out, w)
		}
	}
	return out
}

// wantOf are the question words a code word stands for: itself, or a word
// it ends with — a Korean compound names a kind of its last part
// ("투여횟수" is a 횟수, "1일투여량,투여횟수" labels a count per day).
func wantOf(w string, want map[string]bool) []string {
	var out []string
	for q := range want {
		if w == q || utf8.RuneCountInString(q) >= 2 && strings.HasSuffix(w, q) {
			out = append(out, q)
		}
	}
	return out
}
