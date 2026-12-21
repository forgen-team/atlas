package ask

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/impact"
)

const (
	// focusColumns: a part of a far page (around.focus) naming this many
	// telling columns of the question's subject table is where its values
	// are entered or shown (the quotation row's 일투·일수 editor), whatever
	// its file is called
	focusColumns = 3
	// subjectColumnShare: a column name in this share of the tables or more
	// (created_at, 메모) tells nothing about the subject table
	subjectColumnShare = 0.1
	// subjectColumnRunes: shorter column names (a one-letter alias) are not
	// told apart in code
	subjectColumnRunes = 2
)

// subjectColumns are the telling columns of table in the pack's snapshots:
// not a key (id, 수리_pk), not shared by many tables, named in at least
// subjectColumnRunes letters.
func (s searcher) subjectColumns(ctx context.Context, table string) ([]string, error) {
	if table == "" {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT t.name, t.columns_json FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables, uses := 0, map[string]int{}
	own := map[string]bool{}
	var order []string
	for rows.Next() {
		var name, cols string
		if err := rows.Scan(&name, &cols); err != nil {
			return nil, err
		}
		var list []struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal([]byte(cols), &list)
		tables++
		seen := map[string]bool{}
		for _, c := range list {
			if c.Name == "" || seen[c.Name] {
				continue
			}
			seen[c.Name] = true
			uses[c.Name]++
			if name == table && !own[c.Name] {
				own[c.Name] = true
				order = append(order, c.Name)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []string
	for _, c := range order {
		if !impact.KeyColumn(c) && utf8.RuneCountInString(c) >= subjectColumnRunes && float64(uses[c]) < subjectColumnShare*float64(tables) {
			out = append(out, c)
		}
	}
	return out, nil
}

// columnHits counts the columns named in lines.
func columnHits(lines []string, columns []string) int {
	if len(columns) == 0 {
		return 0
	}
	text := strings.Join(lines, "\n")
	n := 0
	for _, c := range columns {
		if mentionsName(text, c) {
			n++
		}
	}
	return n
}

// mentionsName: text names name — as a whole identifier when it is ASCII
// (status, not statusText), anywhere for a hangul name (일투여량 in 일투여량수정).
func mentionsName(text, name string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(name)
		if asciiLower(name) == "" || (!identAt(text, i-1) && !identAt(text, end)) {
			return true
		}
		from = end
	}
}

// identAt: text[i] is an identifier byte (false out of range).
func identAt(text string, i int) bool {
	return i >= 0 && i < len(text) && identByte(text[i])
}
