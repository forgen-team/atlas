package impactask

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/terms"
)

// A change question often names a field rather than a flow: "포인트가
// 결제수단으로 들어간다면" adds a value to 수금상세.결제수단, "환자 정보에
// 보호자 연락처를 추가하면" adds a field next to 환자.보호자번호. What the
// question adds (the field) is the target before where it goes (the create
// flow): the code naming the field is what the change breaks.

// columnRef is a column of a defined table the question names; with no
// column, the table's row shape.
type columnRef struct {
	table, column string
	source, path  string
	score         int
	// precedent: not named by the question but the existing field the
	// repository calls by its words (labelColumn) — the new field is
	// shaped like it; it does not narrow features or drop the search
	precedent bool
	columns   []string // a row shape's columns (for labelColumn)
}

func (c columnRef) target() Target {
	label := strings.TrimSuffix(c.source+":"+c.path+"#"+c.table+"."+c.column, ".")
	return Target{Key: impact.ColumnTarget(c.table, c.column), Label: label}
}

// Column matching [추정 — I1~I3 실측 뒤 조정].
const (
	maxColumns = 2
	// a column named whole in the question, or one a question word starts
	// (the table named too); a short name or word names too much.
	columnMinRunes = 3
	scoreWhole     = 4
	scorePrefix    = 2
	scoreTable     = 2
	// a table standing for a word it ends with (mainKind) has kindLead
	// times the files of the next such table, and kindMinFiles at least
	// [실측 — I4 정답 대조로 정함, 2026-12-14: 수리견적 262 files, 도장견적 62]
	kindLead     = 2
	kindMinFiles = 5
)

// questionColumns are the columns of the latest snapshots' tables the
// question names: whole ("결제수단" → 수금상세.결제수단), or by a word the
// column starts with when the question names its table too ("환자 … 보호자
// 연락처" → 환자.보호자번호). A table is named by a word it starts with
// ("수금" → 수금상세). Keys and ids (…_pk, …_id) are never the change. The
// best score wins; at most maxColumns.
func questionColumns(ctx context.Context, db *sql.DB, question string) ([]columnRef, error) {
	rows, err := db.QueryContext(ctx, `SELECT src.name, f.path, t.name, t.columns_json FROM db_tables t
		JOIN files f ON f.id = t.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) ORDER BY t.id`)
	if err != nil {
		return nil, fmt.Errorf("read tables: %w", err)
	}
	type tableRow struct {
		source, path, table string
		cols                []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}
	}
	var all []tableRow
	for rows.Next() {
		var r tableRow
		var colsJSON string
		if err := rows.Scan(&r.source, &r.path, &r.table, &colsJSON); err != nil {
			rows.Close()
			return nil, err
		}
		if json.Unmarshal([]byte(colsJSON), &r.cols) != nil {
			continue
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	concepts, err := ask.ConceptsFor(ctx, db, question)
	if err != nil {
		return nil, fmt.Errorf("concepts: %w", err)
	}
	words := questionWords(question)
	// a concept the question's word holds names a table too ("수리데이터"
	// → 수리): the words of the compound
	for _, c := range concepts {
		k := norm(c.Key)
		if utf8.RuneCountInString(k) >= 2 && !slices.Contains(words, k) && slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, k) }) {
			words = append(words, k)
		}
	}
	whole := norm(question)
	added := addedWords(question)
	spelled := pairNames(question, concepts)
	tableNames := map[string]bool{}
	tables, uses := 0, map[string]int{}
	for _, r := range all {
		tableNames[normIdent(r.table)] = true
		tables++
		for _, c := range r.cols {
			uses[c.Name]++
		}
	}
	var out, shapes []columnRef
	seen := map[string]bool{}
	// kinds: tables whose name ends with a question word (수리견적, 도장견적
	// for "견적") — kinds of the thing the question names, when no table
	// has its whole name
	var kinds []columnRef
	heads := map[string]bool{}
	for _, r := range all {
		source, path, table, cols := r.source, r.path, r.table, r.cols
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			if !bagType(c.Type) {
				// a json column holds a bag of values, its lines name
				// whatever the bag holds: never the precedent of one field
				names = append(names, c.Name)
			}
		}
		tn := norm(table)
		named := ""
		for _, w := range words {
			if strings.HasPrefix(tn, w) && len(w) > len(named) {
				named = w
			}
		}
		if named == tn && !seen[table] {
			seen[table] = true
			shapes = append(shapes, columnRef{table: table, source: source, path: path, score: utf8.RuneCountInString(tn), columns: names})
		}
		if named != tn && !heads[table] {
			for _, w := range words {
				if slices.Contains(added, w) {
					continue // the new value names no kind (보류 → 태블릿서명보류)
				}
				if utf8.RuneCountInString(w) >= columnMinRunes-1 && w != tn && strings.HasSuffix(tn, w) {
					heads[table] = true
					kinds = append(kinds, columnRef{table: table, source: source, path: path, columns: names})
					break
				}
			}
		}
		for _, c := range cols {
			cn := norm(c.Name)
			if utf8.RuneCountInString(cn) < columnMinRunes {
				continue
			}
			score := 0
			if impact.KeyColumn(c.Name) {
				// a key is never the change — unless the question names it
				// by its own word and it keys no table: a marker id
				// ("마이그레이션한 수리" → 수리.migration_id). The word names
				// all of it but the key ending, as a column named whole.
				if named == tn && markerNamed(c.Name, named, concepts, tableNames, float64(uses[c.Name]) < commonColumnShare*float64(tables)) {
					score = scoreWhole
				}
			} else if strings.Contains(whole, cn) || spelled[normIdent(c.Name)] {
				score = scoreWhole
			} else if named != "" {
				for _, w := range words {
					if w != named && utf8.RuneCountInString(w) >= columnMinRunes && strings.HasPrefix(cn, w) {
						score = scorePrefix
						break
					}
				}
			}
			if score == 0 {
				continue
			}
			if named != "" {
				score += scoreTable
			}
			if k := table + "." + c.Name; !seen[k] {
				seen[k] = true
				out = append(out, columnRef{table: table, column: c.Name, source: source, path: path, score: score})
			}
		}
	}
	if len(out) == 0 && len(shapes) == 0 && len(kinds) > 0 {
		// no table has the word's whole name: the kind of it the code uses
		// most stands for it ("견적" → 수리견적, the one most files read and
		// write), when it clearly does
		k, err := mainKind(ctx, db, kinds)
		if err != nil {
			return nil, err
		}
		if k.table != "" {
			shapes = []columnRef{k}
		}
	}
	if len(out) == 0 && len(shapes) > 0 {
		// no column named: a new field of the table the question names by
		// its whole name (the longest such name), its row shape
		sort.SliceStable(shapes, func(i, j int) bool { return shapes[i].score > shapes[j].score })
		shape := shapes[0]
		var telling []string // columns few tables have (not created_at, 메모)
		for _, c := range shape.columns {
			if float64(uses[c]) < commonColumnShare*float64(tables) {
				telling = append(telling, c)
			}
		}
		rest := make([]string, 0, len(words))
		for _, w := range words {
			if tn := norm(shape.table); !strings.HasPrefix(tn, w) && !strings.HasSuffix(tn, w) {
				rest = append(rest, w)
			}
		}
		c, err := labelColumn(ctx, db, telling, rest)
		if err != nil {
			return nil, err
		}
		if c == "" {
			return shapes[:1], nil
		}
		shape.columns = nil
		return []columnRef{{table: shape.table, column: c, source: shape.source, path: shape.path, precedent: true}, shape}, nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	for i := range out {
		if out[i].score < out[0].score || i >= maxColumns {
			return out[:i], nil
		}
	}
	return out, nil
}

// markerNamed: the key column is named by a concept of the question other
// than the one naming its table — its code word starts the column — few
// tables have it (telling), and what it names is no table: an id marking a
// row (migration_id), not a reference to another table (patient_id).
func markerNamed(column, table string, concepts []terms.Concept, tableNames map[string]bool, telling bool) bool {
	if !telling {
		return false
	}
	cn := normIdent(column)
	for _, c := range concepts {
		if norm(c.Key) == table {
			continue
		}
		for _, t := range codeTerms(c) {
			if !strings.HasPrefix(cn, t) {
				continue
			}
			if tableNames[t] || tableNames[t+"s"] || tableNames[t+"es"] {
				return false
			}
			return true
		}
	}
	return false
}

// bagType: a column type holding a bag of values (json, jsonb).
func bagType(t string) bool {
	t = strings.ToLower(t)
	return strings.HasPrefix(t, "json")
}

// mainKind is the table of kinds the code uses most — the files reading or
// writing it (db edges of the latest snapshots) — when it has at least
// kindLead times the files of the next one; else none.
func mainKind(ctx context.Context, db *sql.DB, kinds []columnRef) (columnRef, error) {
	rows, err := db.QueryContext(ctx, `SELECT json_extract(e.detail_json, '$.table'), COUNT(DISTINCT e.from_file) FROM edges e
		JOIN files f ON f.id = e.from_file WHERE e.kind = 'db' AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`)
		GROUP BY 1`)
	if err != nil {
		return columnRef{}, fmt.Errorf("table uses: %w", err)
	}
	defer rows.Close()
	files := map[string]int{}
	for rows.Next() {
		var table sql.NullString
		var n int
		if err := rows.Scan(&table, &n); err != nil {
			return columnRef{}, err
		}
		files[table.String] = n
	}
	if err := rows.Err(); err != nil {
		return columnRef{}, err
	}
	sort.SliceStable(kinds, func(i, j int) bool { return files[kinds[i].table] > files[kinds[j].table] })
	top := files[kinds[0].table]
	if top < kindMinFiles || len(kinds) > 1 && top < kindLead*files[kinds[1].table] {
		return columnRef{}, nil
	}
	k := kinds[0]
	k.score = utf8.RuneCountInString(norm(k.table))
	return k, nil
}

// questionWords are the question's words, lower case, Korean particles cut
// ("결제수단으로" → "결제수단"), at least two runes.
func questionWords(q string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}) {
		w = norm(w)
		for _, p := range particles {
			if s, ok := strings.CutSuffix(w, p); ok && utf8.RuneCountInString(s) >= 2 {
				w = s
				break
			}
		}
		if utf8.RuneCountInString(w) >= 2 {
			out = append(out, w)
		}
	}
	return out
}

// norm lowers s and drops spaces and underscores ("guardian_phone" and
// "guardian phone" are one name).
func norm(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '_' {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// mentionsColumn: the latest copy of source:path names one of the columns.
func mentionsColumn(ctx context.Context, db *sql.DB, source, path string, cols []columnRef) (bool, error) {
	var content string
	err := db.QueryRowContext(ctx, `SELECT x.content FROM code_fts x JOIN files f ON f.id = x.rowid
		JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.path = ? AND src.name = ? AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) LIMIT 1`, path, source).Scan(&content)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, c := range cols {
		if impact.CodeMentions(content, c.column) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// pairNames are the names two adjacent words of the question spell in the
// code's words ("이벤트 이름" → eventname, "결제 금액" → paymentamount):
// a schema written in English names the column so.
func pairNames(question string, concepts []terms.Concept) map[string]bool {
	type placed struct {
		at    int
		terms []string
	}
	var list []placed
	for _, c := range concepts {
		at := strings.Index(question, c.Key)
		ts := codeTerms(c)
		if at < 0 || len(ts) == 0 || asciiOnly(c.Key) {
			continue
		}
		list = append(list, placed{at, ts})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].at < list[j].at })
	out := map[string]bool{}
	for i := 0; i+1 < len(list); i++ {
		for _, a := range list[i].terms {
			for _, b := range list[i+1].terms {
				out[a+b] = true
			}
		}
	}
	return out
}

func asciiOnly(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// addVerbs start the verb of adding something (추가하면, 넣으면, 더하려면,
// 만들면).
var addVerbs = []string{"추가", "넣", "더하", "더해", "만들"}

// addedWords are the words of what "A에 B 추가하면" adds: B, between the
// word ending in 에 (A, what it is added to) and the add verb — a new value
// or field, not yet in the code, so it names no table. nil without the shape.
func addedWords(q string) []string {
	_, added := addParts(q)
	return added
}

// exampleParens are parenthesized asides — "(예: 담당 선생님 이름)" — an
// example of B, not B.
var exampleParens = regexp.MustCompile(`\([^()]*\)|（[^（）]*）`)

// newKindWords are the words of B in "새 B 추가하면" (새 권한 코드를 추가하려면):
// B names the kind the new value is one of. nil without the shape.
func newKindWords(q string) []string {
	fields := strings.Fields(exampleParens.ReplaceAllString(q, " "))
	for i, f := range fields {
		if f != "새" && f != "새로운" {
			continue
		}
		for j := i + 1; j < len(fields); j++ {
			if slices.ContainsFunc(addVerbs, func(v string) bool { return strings.HasPrefix(fields[j], v) }) {
				return questionWords(strings.Join(fields[i+1:j], " "))
			}
		}
		return nil
	}
	return nil
}

// addParts splits "A에 B 추가하면" into A (the text up to the word ending in
// 에, what is added to) and the words of B; "", nil without the shape.
func addParts(q string) (string, []string) {
	fields := strings.Fields(exampleParens.ReplaceAllString(q, " "))
	for i, f := range fields {
		f = strings.TrimRight(f, "?.!,")
		if !strings.HasSuffix(f, "에") || strings.HasSuffix(f, "에서") {
			continue
		}
		for j := i + 1; j < len(fields); j++ {
			if !slices.ContainsFunc(addVerbs, func(v string) bool { return strings.HasPrefix(fields[j], v) }) {
				continue
			}
			if j == i+1 {
				return "", nil
			}
			return strings.Join(fields[:i+1], " "), questionWords(strings.Join(fields[i+1:j], " "))
		}
		return "", nil
	}
	return "", nil
}
