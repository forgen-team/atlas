package ask

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// IntentImpact is Pack.Intent for "if I change X, what does it reach / what
// breaks" questions. Such a question is not answered by the one flow that
// does X today: the pack gathers the data X lives in (tables) and every place
// across the repositories that defines, migrates, writes, reads, types or
// calls into it (SourceImpact), and the answer sorts those places into what
// must change and what to check.
const IntentImpact = "impact"

// SourceImpact is pack evidence taken from the impact map: a place that
// defines, migrates, writes, reads or types the data the change touches.
const SourceImpact = "impact"

const (
	impactTables    = 4  // tables the change is taken to touch
	impactPerTable  = 10 // places of one table that get evidence
	impactListed    = 20 // places of one table listed (the rest counted)
	impactMaxItems  = 18 // pack items the impact map may take
	impactFlowItems = 3  // flow items kept for an impact question (the entry, not the whole chain)
	impactScore     = flowScore - 100
)

// Place kinds of the impact map, in the order they are listed.
const (
	PlaceDefine    = "define"    // the table's definition (schema)
	PlaceMigration = "migration" // a migration or SQL file naming the table
	PlaceWrite     = "write"     // code that inserts, updates or deletes rows
	PlaceRead      = "read"      // code that reads rows
	PlaceType      = "type"      // a type, class or schema named after the table's rows
	PlaceScreen    = "screen"    // a screen or client calling an API that writes the table
)

// PackImpact is the impact map of an impact question (static analysis, not
// the model): the tables the change touches and the places using each.
type PackImpact struct {
	Tables []ImpactTable `json:"tables"`
}

// ImpactTable is one table the change touches. Why says how it was picked:
// name (its name is a word of the question), column (a column is), write /
// read (the question's flow writes / reads it), entry (the flow's entry code
// names it), subject (it holds the rows the new data belongs to:
// scoreSubject), together (written with a picked one: writtenTogether).
type ImpactTable struct {
	Name   string        `json:"name"`
	Why    []string      `json:"why"`
	Places []ImpactPlace `json:"places"`
	More   int           `json:"more,omitempty"` // places found but not listed
}

// ImpactPlace is one place using the table. Ref is the pack item holding its
// code ("" when the pack had no room for it: listed, not evidence).
type ImpactPlace struct {
	Kind   string `json:"kind"`
	Op     string `json:"op,omitempty"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Symbol string `json:"symbol,omitempty"`
	Line   int    `json:"line,omitempty"`
	Via    string `json:"via,omitempty"` // the API a screen calls
	Ref    string `json:"ref,omitempty"`

	snapshot string
	file     int64 // files.id (users: the file whose imports give the types)
	start    int
	end      int
}

var (
	// impactWordsKo say "what does it reach / what breaks" (Korean).
	impactWordsKo = []string{"여파", "영향", "파급", "부작용", "어디까지", "깨지", "깨질", "깨져", "깨진", "깨짐", "닿을", "닿나", "닿는", "닿아",
		"문제가 생", "문제 생", "문제생", "문제가 될", "문제 될", "문제될", "같이 고쳐", "함께 고쳐", "같이 바꿔", "함께 바꿔", "같이 바뀌", "함께 바뀌"}
	// reImpactEn says the same in English.
	reImpactEn = regexp.MustCompile(`\b(impact\w*|affect\w*|break|breaks|breaking|broke|broken|side[- ]effects?|ripple\w*|blast radius|fallout)\b`)
	// reChangeEn: "if I/we add/change … " — the asker changing the code.
	reChangeEn = regexp.MustCompile(`\b(if|when|once) (i|we) (add|change|remove|rename|drop|modify|update|delete|edit)\b|\b(adding|changing|removing|renaming|dropping) (a |an |the )?(new )?(column|field|property|attribute)s?\b`)
	// changeStemsKo: changing code (the asker's verb, not the app's action).
	changeStemsKo = []string{"추가", "바꾸", "바꿔", "바꾼", "고치", "고쳐", "고친", "수정", "변경", "없애", "지우", "삭제", "빼", "넣"}
	// changerKo: the asker or a code part as the subject / object of the change.
	changerKo = []string{"내가", "제가", "우리가", "컬럼", "칼럼", "필드", "항목", "스키마", "타입"}

	// fieldTails are the generic last parts of a field name ("여권번호" →
	// 번호, "visit date" → date): nearly every table has a number, a code or
	// a date, so alone they name no data — not a concept, not a column match.
	fieldTails = map[string]bool{"번호": true, "코드": true, "일자": true, "날짜": true, "일시": true, "시각": true, "아이디": true,
		"이름": true, "명칭": true, "여부": true, "구분": true, "유형": true,
		"id": true, "ids": true, "no": true, "num": true, "number": true, "numbers": true, "code": true, "codes": true,
		"date": true, "dates": true, "time": true, "name": true, "names": true, "type": true, "flag": true}
	// reNewField: the question adds or changes a field — a word ending in a
	// field tail ("여권번호", "passport number") or a field word.
	reNewField = regexp.MustCompile(`\p{Hangul}(번호|코드|일자|날짜|일시|아이디)|[a-z][ _]?(id|no|number|code|date)\b|필드|컬럼|칼럼|항목|\b(column|field|property|attribute)s?\b`)
	// personAttrs are data that belong to a person: whose passport, whose
	// address. A question adding one is about the person table.
	personAttrs = []string{"여권", "passport", "주민", "외국인", "foreigner", "국적", "nationality", "신분증", "생년월일", "birth",
		"성별", "gender", "연락처", "휴대폰", "전화", "phone", "주소", "address", "이메일", "email"}
	// personTables name the rows of people (one row: "patients" → patient).
	personTables = map[string]bool{"환자": true, "patient": true, "고객": true, "customer": true, "회원": true, "member": true,
		"user": true, "사용자": true, "person": true, "people": true, "직원": true, "employee": true, "staff": true,
		"client": true, "손님": true}
)

// impactQuestion: the question asks what a change would reach or break —
// an impact word ("여파", "영향", "깨지", "affect", "break"), or the asker
// changing code ("내가 … 추가하면", "if I add …", "필드를 바꾸면").
func impactQuestion(question string) bool {
	q := strings.ToLower(question)
	for _, w := range impactWordsKo {
		if strings.Contains(q, w) {
			return true
		}
	}
	if reImpactEn.MatchString(q) || reChangeEn.MatchString(q) {
		return true
	}
	changes, changer := false, false
	for _, w := range changeStemsKo {
		changes = changes || strings.Contains(q, w)
	}
	for _, w := range changerKo {
		changer = changer || strings.Contains(q, w)
	}
	return changes && changer
}

// impactConcept: a concept of an impact question that is its impact word or
// change verb ("여파", "닿을까", "추가", "affect") — what the question asks,
// not what it is about.
func impactConcept(key string) bool {
	k := strings.ToLower(key)
	for _, w := range impactWordsKo {
		if strings.HasPrefix(k, strings.Fields(w)[0]) {
			return true
		}
	}
	for _, st := range changeStemsKo {
		if utf8.RuneCountInString(st) > 1 && strings.HasPrefix(k, st) {
			return true
		}
	}
	switch k {
	case "add", "change", "remove", "rename", "drop", "modify", "update", "delete", "edit", "adding", "changing", "removing", "renaming":
		return true
	}
	return reImpactEn.MatchString(k)
}

// subjectConcepts leaves out the impact words, change verbs and field tails
// ("번호" of "여권번호") — keeps all when nothing else is left.
func subjectConcepts(concepts []Concept) []Concept {
	var out []Concept
	for _, c := range concepts {
		if !impactConcept(c.Key) && !fieldTails[strings.ToLower(c.Key)] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return concepts
	}
	return out
}

// tableCand is a table the change may touch, with its score.
type tableCand struct {
	name  string
	score int
	why   []string
}

// impactTargets picks the tables the change touches: named by the question
// (table or column name), written or read by the question's flow, or named in
// the flow's entry code.
func (s searcher) impactTargets(ctx context.Context, chain []flow.Step, flowItems []Item) ([]tableCand, error) {
	if len(s.snapshots) == 0 {
		return nil, nil
	}
	byName, order, err := s.namedTables(ctx)
	if err != nil {
		return nil, err
	}
	scoreFlow(byName, order, chain, flowItems)
	s.scoreSubject(byName, order)
	// the tables written together with a picked one (the same function
	// inserts the reception and its patient): the data the entry takes in
	var picked []string
	for _, low := range order {
		if byName[low].score >= 5 {
			picked = append(picked, byName[low].name)
		}
	}
	together, err := s.writtenTogether(ctx, picked)
	if err != nil {
		return nil, err
	}
	for _, name := range together {
		if c := byName[strings.ToLower(name)]; c != nil {
			c.add(5, "together")
		}
	}
	var out []tableCand
	for _, low := range order {
		if c := byName[low]; c.score >= 3 {
			out = append(out, *c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out[:min(len(out), impactTables)], nil
}

// namedTables are the tables of the pack's snapshots by lower-case name, in
// first-seen order, scored by the question's words in their name or columns.
func (s searcher) namedTables(ctx context.Context) (map[string]*tableCand, []string, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT t.name, t.columns_json FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL ORDER BY t.id`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byName := map[string]*tableCand{}
	var order []string
	for rows.Next() {
		var name, cols string
		if err := rows.Scan(&name, &cols); err != nil {
			return nil, nil, err
		}
		low := strings.ToLower(name)
		if byName[low] != nil {
			continue
		}
		c := &tableCand{name: name}
		byName[low] = c
		order = append(order, low)
		switch {
		case s.termIs(low):
			c.add(10, "name")
		case s.termIn(low):
			c.add(5, "name")
		}
		if s.termIn(strings.ToLower(columnNames(cols))) {
			c.add(6, "column")
		}
	}
	return byName, order, rows.Err()
}

// scoreFlow scores the tables the question's flow writes or reads, and those
// its entry code (route and handler) names.
func scoreFlow(byName map[string]*tableCand, order []string, chain []flow.Step, flowItems []Item) {
	for _, st := range chain {
		c := byName[strings.ToLower(st.Label)]
		if st.Kind != "table" || c == nil {
			continue
		}
		if flow.OpKind(st.Op) == flow.OpWrite {
			c.add(6, "write")
		} else {
			c.add(2, "read")
		}
	}
	for i, it := range flowItems {
		if it.Source != SourceFlow {
			continue
		}
		for _, low := range order {
			if utf8.RuneCountInString(low) < 2 || !mentions(it.Evidence.Quote, byName[low].name) {
				continue
			}
			if i < 2 {
				byName[low].add(4, "entry") // the route and handler: what the entry takes in
			} else {
				byName[low].add(2, "entry")
			}
		}
	}
}

// scoreSubject puts first the table whose data the question adds, by these
// rules (in order):
//  1. the question adds a person's attribute (personAttrs: passport, resident
//     or foreigner number, nationality, address, phone …): the person tables
//     (personTables) that the question or its flow already touches get +12
//     "subject" — or, when none does and the workspace has one person table,
//     that one;
//  2. otherwise, the question adds a field of an unknown owner (reNewField:
//     "X번호 추가", "add a column"): the person tables the flow touches get
//     +4 "subject", ahead of the flow's other tables of the same signals.
func (s searcher) scoreSubject(byName map[string]*tableCand, order []string) {
	var persons, touched []*tableCand
	for _, low := range order {
		if !personTable(low) {
			continue
		}
		persons = append(persons, byName[low])
		if byName[low].score > 0 {
			touched = append(touched, byName[low])
		}
	}
	q := strings.ToLower(s.question)
	switch {
	case personAttr(q):
		if len(touched) == 0 && len(persons) == 1 {
			touched = persons
		}
		for _, c := range touched {
			c.add(12, "subject")
		}
	case reNewField.MatchString(q):
		for _, c := range touched {
			c.add(4, "subject")
		}
	}
}

// personAttr: the question names a person's attribute.
func personAttr(q string) bool {
	for _, w := range personAttrs {
		if strings.Contains(q, w) {
			return true
		}
	}
	return false
}

// personTable: the (lower-case) table name names people's rows.
func personTable(low string) bool {
	return personTables[low] || personTables[rowName(low)]
}

// writtenTogether are the other tables that at least half of the functions
// writing one of tables also write: the data a write takes in with it (the
// reception and its patient), not a table that one of many writers happens
// to touch as well.
func (s searcher) writtenTogether(ctx context.Context, tables []string) ([]string, error) {
	if len(tables) == 0 {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	names := make([]any, len(tables))
	for i, t := range tables {
		names[i] = strings.ToLower(t)
	}
	rows, err := s.db.QueryContext(ctx, `WITH w AS (
			SELECT DISTINCT e.from_symbol AS sym, lower(json_extract(e.detail_json, '$.table')) AS low, json_extract(e.detail_json, '$.table') AS name
			FROM edges e JOIN files f ON f.id = e.from_file
			WHERE e.kind = 'db' AND e.from_symbol IS NOT NULL AND json_extract(e.detail_json, '$.op') IN ('insert', 'update', 'merge') AND `+snap+`),
		n AS (SELECT low, count(DISTINCT sym) AS writers FROM w WHERE low IN (`+placeholders(len(names))+`) GROUP BY low)
		SELECT DISTINCT o.name FROM w p JOIN n ON n.low = p.low JOIN w o ON o.sym = p.sym AND o.low <> p.low
		GROUP BY p.low, o.low HAVING count(DISTINCT p.sym) * 2 >= max(n.writers)
		ORDER BY 1`, append(args, names...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if !contains(tables, name) && !contains(out, name) {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func (c *tableCand) add(score int, why string) {
	c.score += score
	if !contains(c.why, why) {
		c.why = append(c.why, why)
	}
}

// termIs: a subject term is the name, or its plural.
func (s searcher) termIs(name string) bool {
	for _, t := range s.subjectTerms() {
		if name == t || name == t+"s" || name == t+"es" || rowName(name) == t {
			return true
		}
	}
	return false
}

// termIn: a subject term of 4+ letters (2+ in Korean) is in text.
func (s searcher) termIn(text string) bool {
	for _, t := range s.subjectTerms() {
		if strings.Contains(text, t) {
			return true
		}
	}
	return false
}

// subjectTerms are the lower-case terms that can name data: not action words,
// 4+ letters in English, 2+ in Korean.
func (s searcher) subjectTerms() []string {
	var out []string
	for _, c := range s.concepts {
		if flow.IsActionWord(c.Key) {
			continue
		}
		for _, t := range c.Terms {
			t = strings.ToLower(t)
			n := utf8.RuneCountInString(t)
			if fieldTails[t] {
				continue
			}
			if (isASCIIWord(t) && n >= 4 && !flow.IsActionWord(t)) || (!isASCIIWord(t) && n >= 2) {
				out = append(out, t)
			}
		}
	}
	return uniqueSorted(out)
}

// rowName is one row of a table name ("patients" → patient; Korean names as they are).
func rowName(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "ses"), strings.HasSuffix(name, "xes"):
		return strings.TrimSuffix(name, "es")
	case strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss"):
		return strings.TrimSuffix(name, "s")
	}
	return name
}

// columnNames joins the column names of a db_tables columns_json.
func columnNames(cols string) string {
	var b strings.Builder
	for _, m := range reColName.FindAllStringSubmatch(cols, -1) {
		b.WriteString(m[1] + " ")
	}
	return b.String()
}

var reColName = regexp.MustCompile(`"(?:name|dbName)"\s*:\s*"([^"]*)"`)

// mentions: text names the table as a word (not inside a longer identifier).
func mentions(text, name string) bool {
	for at := 0; ; {
		i := strings.Index(text[at:], name)
		if i < 0 {
			return false
		}
		i += at
		before, after := rune(' '), rune(' ')
		if i > 0 {
			before, _ = utf8.DecodeLastRuneInString(text[:i])
		}
		if j := i + len(name); j < len(text) {
			after, _ = utf8.DecodeRuneInString(text[j:])
		}
		if !identRune(before) && !identRune(after) {
			return true
		}
		at = i + len(name)
	}
}

// identRune: a rune that continues an identifier (any non-ASCII letter too:
// "환자메모" is not "환자").
func identRune(r rune) bool {
	return r == '_' || r == '$' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 0x7f
}

// impactItems builds the impact map of the target tables and the evidence of
// its places, up to maxItems, writes and definitions first. Places the
// noise filter rejects (tests, generated files) are left out and counted.
func (s searcher) impactItems(ctx context.Context, targets []tableCand, taken []Item, nf *filerole.Filter, maxItems int) ([]Item, *PackImpact, int, error) {
	if len(targets) == 0 {
		return nil, nil, 0, nil
	}
	names, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	sourceOf := map[string]string{}
	for name, id := range names {
		sourceOf[id] = name
	}
	pi, hidden := &PackImpact{}, 0
	listed := map[string]bool{} // a place using two of the tables is listed once, under the first
	for _, t := range targets {
		all, err := s.tablePlaces(ctx, t.name, sourceOf)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("impact %s: %w", t.name, err)
		}
		var places []ImpactPlace
		for _, p := range all {
			if listed[p.key()] {
				continue
			}
			listed[p.key()] = true
			if nf != nil && nf.Evidence(nf.SnapshotSource(p.snapshot), p.Path) != "" {
				hidden++
				continue
			}
			places = append(places, p)
		}
		it := ImpactTable{Name: t.name, Why: t.why, Places: places}
		if len(it.Places) > impactListed {
			it.More, it.Places = len(it.Places)-impactListed, it.Places[:impactListed]
		}
		pi.Tables = append(pi.Tables, it)
	}
	var items []Item
	// round-robin over the tables so the first table cannot take every item
	for round := 0; round < impactPerTable && len(items) < maxItems; round++ {
		for ti := range pi.Tables {
			places := pi.Tables[ti].Places
			if round >= len(places) || len(items) >= maxItems {
				continue
			}
			p := &places[round]
			ev, ok, err := s.codeSpan(ctx, p.snapshot, p.Path, max(p.start, 1), p.end, p.Symbol)
			if err != nil {
				return nil, nil, 0, err
			}
			if !ok {
				continue
			}
			item := Item{Source: SourceImpact, Score: impactScore - len(items), Matched: []string{pi.Tables[ti].Name}, Evidence: ev}
			p.Ref = "#" + item.key() // resolved to E<n> after refs are assigned (linkImpact)
			if overlapsAny(item, taken) || overlapsAny(item, items) || containsKey(taken, item) || containsKey(items, item) {
				continue // already evidence (the flow's code): linkImpact points at it
			}
			items = append(items, item)
		}
	}
	return items, pi, hidden, nil
}

func containsKey(list []Item, it Item) bool {
	k := it.key()
	for _, x := range list {
		if x.key() == k {
			return true
		}
	}
	return false
}

// key tells places apart: the same function (or span) of the same file; a
// screen is its file (one client file calling two of the APIs is one place).
func (p ImpactPlace) key() string {
	if p.Kind == PlaceScreen {
		return p.snapshot + ":" + p.Path + ":" + PlaceScreen
	}
	return p.snapshot + ":" + p.Path + ":" + p.Symbol + ":" + fmt.Sprint(p.start)
}

// tablePlaces lists the places using table name in the pack's snapshots, in
// the order they get evidence: definition, writes, migrations, types,
// screens (the other entry points of the same data), reads — one per file
// first, so other services come before a second function of the same file.
func (s searcher) tablePlaces(ctx context.Context, name string, sourceOf map[string]string) ([]ImpactPlace, error) {
	defs, err := s.tableDefs(ctx, name, sourceOf)
	if err != nil {
		return nil, err
	}
	writes, reads, err := s.tableUsers(ctx, name, sourceOf)
	if err != nil {
		return nil, err
	}
	migrations, err := s.tableMigrations(ctx, name, sourceOf, defs)
	if err != nil {
		return nil, err
	}
	types, err := s.tableTypes(ctx, name, writes, reads, sourceOf)
	if err != nil {
		return nil, err
	}
	screens, err := s.tableScreens(ctx, writes, sourceOf)
	if err != nil {
		return nil, err
	}
	// inserts first: a new field is taken in where the rows are created
	sort.SliceStable(writes, func(i, j int) bool { return writes[i].Op == "insert" && writes[j].Op != "insert" })
	// the app's code before one-off scripts and data migrations
	sort.SliceStable(writes, func(i, j int) bool { return !oneOff(writes[i].Path) && oneOff(writes[j].Path) })
	sort.SliceStable(reads, func(i, j int) bool { return !oneOff(reads[i].Path) && oneOff(reads[j].Path) })
	var out []ImpactPlace
	seen := map[string]bool{}
	for _, list := range [][]ImpactPlace{defs, spread(writes), migrations, types, screens, spread(reads)} {
		for _, p := range list {
			if k := p.key(); !seen[k] {
				seen[k] = true
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// oneOff: a script, fixture or data migration run once (scripts/,
// *migration*, *fixture*, *rehearsal*), not a path the app serves.
func oneOff(path string) bool {
	low := strings.ToLower(path)
	if strings.HasPrefix(low, "scripts/") || strings.Contains(low, "/scripts/") {
		return true
	}
	base := filepath.Base(low)
	for _, w := range []string{"migration", "migrate", "fixture", "rehearsal", "seed"} {
		if strings.Contains(base, w) {
			return true
		}
	}
	return false
}

// spread orders places one per file first (then the second of each file …).
func spread(list []ImpactPlace) []ImpactPlace {
	byFile := map[string]int{}
	type ranked struct {
		p   ImpactPlace
		nth int
	}
	rs := make([]ranked, len(list))
	for i, p := range list {
		k := p.snapshot + ":" + p.Path
		rs[i] = ranked{p, byFile[k]}
		byFile[k]++
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].nth < rs[j].nth })
	out := make([]ImpactPlace, len(rs))
	for i, r := range rs {
		out[i] = r.p
	}
	return out
}

// tableDefs are the table's definitions (one per repository: a shared schema
// and its copy in a submodule both count).
func (s searcher) tableDefs(ctx context.Context, name string, sourceOf map[string]string) ([]ImpactPlace, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(t.line, 1) FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE `+snap+` AND f.excluded_reason IS NULL AND lower(t.name) = lower(?) ORDER BY t.id`, append(args, name)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImpactPlace
	for rows.Next() {
		var p ImpactPlace
		if err := rows.Scan(&p.snapshot, &p.Path, &p.Line); err != nil {
			return nil, err
		}
		p.Kind, p.Source, p.start, p.end = PlaceDefine, sourceOf[p.snapshot], max(p.Line, 1), max(p.Line, 1)+maxSpanLines/2-1
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // one connection: read the symbols after the rows
	for i := range out {
		p := &out[i]
		sym, err := evidence.SymbolAt(ctx, s.db, p.snapshot, p.Path, p.start)
		switch {
		case err == nil && sym.EndLine-sym.StartLine < maxSpanLines:
			p.start, p.end, p.Symbol = sym.StartLine, sym.EndLine, sym.SymbolPath
		case err != nil && !errors.Is(err, evidence.ErrNotFound):
			return nil, err
		}
	}
	return out, nil
}

// tableUsers are the functions (or files) reading and writing the table, by
// the DB edges of every repository in the pack's snapshots.
func (s searcher) tableUsers(ctx context.Context, name string, sourceOf map[string]string) (writes, reads []ImpactPlace, err error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.id, f.path, COALESCE(y.symbol_path, ''), COALESCE(y.start_line, 0), COALESCE(y.end_line, 0),
		COALESCE(e.site_line, 0), COALESCE(json_extract(e.detail_json, '$.op'), ''), COALESCE(e.from_symbol, 0)
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols y ON y.id = e.from_symbol
		WHERE e.kind = 'db' AND `+snap+` AND f.excluded_reason IS NULL AND lower(json_extract(e.detail_json, '$.table')) = lower(?)
		ORDER BY f.path, e.site_line, e.id`, append(args, name)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var all []ImpactPlace
	at := map[string]int{} // one place per function: a write wins over a read
	for rows.Next() {
		var p ImpactPlace
		var symStart, symEnd, site int
		var symID int64
		if err := rows.Scan(&p.snapshot, &p.file, &p.Path, &p.Symbol, &symStart, &symEnd, &site, &p.Op, &symID); err != nil {
			return nil, nil, err
		}
		p.Source, p.Line, p.Kind = sourceOf[p.snapshot], site, PlaceRead
		if flow.OpKind(p.Op) == flow.OpWrite {
			p.Kind = PlaceWrite
		}
		switch {
		case symID != 0 && symEnd-symStart < maxSpanLines:
			p.start, p.end = symStart, symEnd
		case site > 0:
			p.start, p.end = max(site-4, symStart, 1), site+10
		default:
			p.start, p.end = max(symStart, 1), max(symStart, 1)+14
		}
		k := p.snapshot + ":" + p.Path + ":" + p.Symbol
		if p.Symbol == "" {
			k += ":" + fmt.Sprint(p.start)
		}
		if i, ok := at[k]; ok {
			if p.Kind == PlaceWrite && all[i].Kind != PlaceWrite {
				all[i] = p
			}
			continue
		}
		at[k] = len(all)
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, p := range all {
		if p.Kind == PlaceWrite {
			writes = append(writes, p)
		} else {
			reads = append(reads, p)
		}
	}
	return writes, reads, nil
}

// tableMigrations are migration or SQL files naming the table (not its definitions).
func (s searcher) tableMigrations(ctx context.Context, name string, sourceOf map[string]string, defs []ImpactPlace) ([]ImpactPlace, error) {
	if !ftsable(name) {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path DESC LIMIT 200`,
		append([]any{ftsQuery([]string{name})}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImpactPlace
	for rows.Next() && len(out) < 2 {
		var p ImpactPlace
		var content string
		if err := rows.Scan(&p.snapshot, &p.Path, &content); err != nil {
			return nil, err
		}
		low := strings.ToLower(p.Path)
		if !(strings.Contains(low, "migration") || strings.Contains(low, "migrate") || filepath.Ext(low) == ".sql") || isDef(defs, p) {
			continue
		}
		line := firstMention(content, name)
		if line == 0 {
			continue
		}
		p.Kind, p.Source, p.Line, p.start, p.end = PlaceMigration, sourceOf[p.snapshot], line, max(line-2, 1), line+12
		out = append(out, p)
	}
	return out, rows.Err()
}

func isDef(defs []ImpactPlace, p ImpactPlace) bool {
	for _, d := range defs {
		if d.snapshot == p.snapshot && d.Path == p.Path {
			return true
		}
	}
	return false
}

// firstMention is the first line naming the table as a word, or 0.
func firstMention(content, name string) int {
	for i, line := range strings.Split(content, "\n") {
		if mentions(strings.ToLower(line), strings.ToLower(name)) {
			return i + 1
		}
	}
	return 0
}

// tableTypes are the types the table's writers import (its readers' when
// nothing writes it) and that are named after one row of the table
// ("patients" → PatientBody, "환자" → 환자Body): the request and response
// shapes carrying its data. Both are needed — a type only named alike
// (another service's type of the same word) or only imported (the db
// client's type, a service class) is not one. Those imported by more of the
// files come first.
func (s searcher) tableTypes(ctx context.Context, name string, writes, reads []ImpactPlace, sourceOf map[string]string) ([]ImpactPlace, error) {
	row := rowName(strings.ToLower(name))
	if utf8.RuneCountInString(row) < 2 || isASCIIWord(row) && len(row) < 4 {
		return nil, nil
	}
	users := writes
	if len(users) == 0 {
		users = reads
	}
	var files []any
	seen := map[int64]bool{}
	for _, p := range users {
		if p.file != 0 && !seen[p.file] {
			seen[p.file] = true
			files = append(files, p.file)
		}
	}
	if len(files) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT tf.snapshot_id, tf.path, y.symbol_path, y.name, COALESCE(y.start_line, 0), COALESCE(y.end_line, 0)
		FROM edges e, json_each(e.detail_json, '$.symbols') j
		JOIN symbols y ON y.file_id = e.to_file AND y.symbol_path = j.value
		JOIN files tf ON tf.id = y.file_id
		WHERE e.kind = 'import' AND e.from_file IN (`+placeholders(len(files))+`) AND tf.excluded_reason IS NULL
		AND y.kind IN ('interface', 'type', 'class', 'enum') AND lower(y.name) LIKE ? ESCAPE '\'
		GROUP BY y.id ORDER BY count(DISTINCT e.from_file) DESC, tf.path, y.start_line LIMIT 20`, append(files, likeArg(row))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImpactPlace
	for rows.Next() {
		var p ImpactPlace
		var typeName string
		if err := rows.Scan(&p.snapshot, &p.Path, &p.Symbol, &typeName, &p.start, &p.end); err != nil {
			return nil, err
		}
		if reCodeUnit.MatchString(typeName) || len(out) == 3 {
			continue
		}
		p.Kind, p.Source, p.Line = PlaceType, sourceOf[p.snapshot], p.start
		p.start, p.end = max(p.start, 1), min(max(p.end, p.start), max(p.start, 1)+maxSpanLines-1)
		out = append(out, p)
	}
	return out, rows.Err()
}

// reCodeUnit: a class name that is code, not data (PatientsService).
var reCodeUnit = regexp.MustCompile(`(Service|Controller|Repository|Repo|Module|Dao|DAO|Handler|Client|Manager|Provider|Resolver|Gateway)$`)

// tableScreens are client files (screens, API modules) that request a route
// whose handler is, or directly calls, a function writing the table: the
// other entry points of the same data.
func (s searcher) tableScreens(ctx context.Context, writes []ImpactPlace, sourceOf map[string]string) ([]ImpactPlace, error) {
	if len(writes) == 0 {
		return nil, nil
	}
	var syms []string
	var sargs []any
	for _, w := range writes {
		if w.Symbol != "" {
			syms = append(syms, "?")
			sargs = append(sargs, w.Symbol)
		}
	}
	if len(syms) == 0 {
		return nil, nil
	}
	snap, args := s.inSnapshots()
	q := `WITH writer AS (SELECT y.id FROM symbols y JOIN files f ON f.id = y.file_id WHERE ` + snap + ` AND y.symbol_path IN (` + strings.Join(syms, ",") + `)),
		rt AS (SELECT r.id, COALESCE(r.method, '') || ' ' || r.path_pattern AS label FROM routes r
			WHERE r.handler_symbol IN (SELECT id FROM writer)
			   OR r.handler_symbol IN (SELECT e.from_symbol FROM edges e WHERE e.kind IN ('call_resolved', 'call_name_only') AND e.to_symbol IN (SELECT id FROM writer)))
		SELECT f.snapshot_id, f.path, COALESCE(e.site_line, 0), rt.label FROM edges e JOIN rt ON rt.id = json_extract(e.detail_json, '$.route')
		JOIN files f ON f.id = e.from_file
		WHERE e.kind = 'http' AND ` + snap + ` AND f.excluded_reason IS NULL ORDER BY f.path, e.site_line LIMIT 20`
	rows, err := s.db.QueryContext(ctx, q, append(append(append([]any{}, args...), sargs...), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImpactPlace
	seen := map[string]bool{}
	for rows.Next() && len(out) < 3 {
		var p ImpactPlace
		if err := rows.Scan(&p.snapshot, &p.Path, &p.Line, &p.Via); err != nil {
			return nil, err
		}
		if seen[p.snapshot+":"+p.Path] {
			continue
		}
		seen[p.snapshot+":"+p.Path] = true
		p.Kind, p.Source, p.start, p.end = PlaceScreen, sourceOf[p.snapshot], max(p.Line-4, 1), max(p.Line, 1)+10
		out = append(out, p)
	}
	return out, rows.Err()
}

// linkImpact turns the places' "#<item key>" refs into pack refs (E<n>): the
// item itself, or the pack item whose span holds it (the flow's code).
func linkImpact(pi *PackImpact, items []Item) *PackImpact {
	if pi == nil {
		return nil
	}
	refOf := map[string]string{}
	for _, it := range items {
		refOf[it.key()] = it.Ref
	}
	for ti := range pi.Tables {
		for pj := range pi.Tables[ti].Places {
			p := &pi.Tables[ti].Places[pj]
			if !strings.HasPrefix(p.Ref, "#") {
				continue
			}
			ref := refOf[strings.TrimPrefix(p.Ref, "#")]
			if ref == "" {
				ref = holder(items, p)
			}
			p.Ref = ref
		}
	}
	return pi
}

// holder is the ref of the code item whose span holds the place, or "".
func holder(items []Item, p *ImpactPlace) string {
	for _, it := range items {
		l := it.Evidence.Locator
		if it.Evidence.Kind == evidence.KindCodeSpan && l.SnapshotID == p.snapshot && l.Path == p.Path && l.StartLine <= p.start && p.start <= l.EndLine {
			return it.Ref
		}
	}
	return ""
}

// impactPrompt is the impact map as the model reads it, after the evidence.
func impactPrompt(pi *PackImpact) string {
	if pi == nil || len(pi.Tables) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nImpact map found by static analysis (the data this change touches and every place found using it; places without an evidence id were found but their code is not in the evidence):\n")
	for _, t := range pi.Tables {
		fmt.Fprintf(&b, "- table %s (picked because: %s)\n", t.Name, strings.Join(t.Why, ", "))
		for _, p := range t.Places {
			b.WriteString("  - " + p.Kind)
			if p.Op != "" {
				b.WriteString(" (" + p.Op + ")")
			}
			b.WriteString(": " + p.Source + " " + p.Path)
			if p.Symbol != "" {
				b.WriteString(" " + symbolName(p.Symbol))
			}
			if p.Via != "" {
				b.WriteString(" → " + p.Via)
			}
			if p.Ref != "" {
				b.WriteString(" [" + p.Ref + "]")
			}
			b.WriteString("\n")
		}
		if t.More > 0 {
			fmt.Fprintf(&b, "  - … %d more places not listed\n", t.More)
		}
	}
	return b.String()
}

// symbolName is the name part of a symbol path ("src/a.ts#Foo.bar" → Foo.bar).
func symbolName(symbolPath string) string {
	if _, name, ok := strings.Cut(symbolPath, "#"); ok {
		return name
	}
	return symbolPath
}
