package flow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// Start-point kinds of an impact run picked from a sentence ("하려는 일").
const (
	SeedAPI     = "api"     // a server route (its handler)
	SeedTable   = "table"   // a DB table definition
	SeedService = "service" // back-end code that is neither a route nor a table
	SeedLib     = "lib"     // shared library code (a library repository, lib/ utils/ common/ …)
	SeedScreen  = "screen"  // front-end code: screens and the API modules they call through
)

// SeedKinds is the pick order: the back end first, since a sentence about a
// rule is about the code that keeps it, and the screen is reached from there.
var SeedKinds = []string{SeedAPI, SeedTable, SeedService, SeedLib, SeedScreen}

// How a start point was found (Seed.Via).
const (
	ViaCard  = "card"  // the code a matched policy card points at
	ViaWord  = "word"  // a route, table or symbol name matched the sentence's words
	ViaPack  = "pack"  // a code file of the question pack (content match)
	ViaWiden = "widen" // reached from a screen start point: its API, that API's table
)

// seedMax bounds the start points of one sentence (cards and widening included).
const seedMax = 10

// SeedTerm is one concept of the sentence: the strings searched for it
// (the word and its code names) and its weight (a code name weighs double).
type SeedTerm struct {
	Key    string
	Terms  []string
	Weight int
	// Common: the concept's word is in a large share of the API paths
	// (CommonRouteWords), so a path saying it tells little.
	Common bool
	// Pinned: for a Loose concept, the APIs of the few features whose business
	// name holds its own word ("부도" → 「예약 부도 처리」); nil when it pins
	// none. Its code words in a path then say it only for these APIs: what a
	// gloss gives for it ("appointment") is any appointment API else.
	Pinned map[string]bool
	// Loose: the concept's code words come from document glosses only (no
	// dictionary, term card or code name says them).
	Loose bool
	// Asked: the question asks which one it is ("어떤 요청", terms.Concept):
	// a word for the kind of the answer, not for what the question is about.
	Asked bool
	// Read: the concept's code words are only the workspace's code names a
	// loanword reads back into (terms.FromLoan) — a guess at its spelling no
	// dictionary, term card or gloss confirms. A romanized name (단체보험 →
	// danbo) is how the code spells the word itself.
	Read bool
	// Means: the question says the word only as how the thing is done
	// ("태블릿으로 쓴"), not as the thing.
	Means bool
	// Lead: the question's thing, the first word it says that is not a means,
	// an asked kind or an action ("Git 연동에서 pull" → git).
	Lead bool
	// Object: what an impact question's condition removes or cancels
	// ("크리덴셜을 지우면"): its verb fits only an API naming it.
	Object bool
}

// For is the term as it speaks for the API key: none of its words when it
// is pinned to other APIs.
func (t SeedTerm) For(key string) bool {
	return t.Pinned == nil || t.Pinned[key]
}

// SeedFile is a file another search found (the question pack), with the
// keys of the concepts it matched.
type SeedFile struct {
	FileID  int64
	Matched []string
}

// SeedQuery is what Seeds picks from.
type SeedQuery struct {
	Terms []SeedTerm
	// PerKind is how many start points each kind gets (0 = 2).
	PerKind int
	// Cards are the policy cards the sentence matched, best first: the
	// symbols they point at (links implements) are candidates.
	Cards []string
	// Files are code files found by content, best first.
	Files []SeedFile
}

// Seed is one start point and why it was picked.
type Seed struct {
	Kind string `json:"kind"`
	// Target is the impact target: "<source>:<path>#<symbol>" or "<source>:<path>".
	Target  string   `json:"target"`
	FileID  int64    `json:"-"`
	Label   string   `json:"label"` // route "POST /v1/x", table name, symbol or file name
	Via     string   `json:"via"`
	Matched []string `json:"matched,omitempty"` // concept keys
	// From: for widened start points, the start point they were reached from.
	From string `json:"from,omitempty"`
	Card string `json:"card,omitempty"` // ViaCard: the card id
	// ActNamed: a function named for the act and the thing sends to it
	// (ActNamedSeeds): it names the thing though its path may not.
	ActNamed bool `json:"-"`
	score    int
}

// Seeds picks the start points of an impact run from a sentence's concepts,
// deterministically: route, table and symbol names matched by the words,
// the code of the matched policy cards and the files found by content, each
// kind (SeedKinds) getting up to PerKind. When only front-end code matched,
// the APIs those screens call and the tables those APIs use are added
// (ViaWiden), so the walk starts where the rule is kept.
func Seeds(ctx context.Context, db *sql.DB, q SeedQuery) ([]Seed, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	per := cmp.Or(q.PerKind, 2)
	m := newMatcher(q.Terms)
	pool := map[string][]Seed{}
	add := func(s Seed) { pool[s.Kind] = append(pool[s.Kind], s) }
	ix.routeSeeds(m, add)
	ix.tableSeeds(m, add)
	ix.symbolSeeds(m, add)
	for _, f := range q.Files {
		if fl := ix.files[f.FileID]; fl != nil && !m.actionOnly(f.Matched) {
			add(Seed{Kind: ix.fileKind(f.FileID), Target: ix.fileKey(fl), FileID: f.FileID, Label: fileName(fl.path), Via: ViaPack,
				Matched: f.Matched, score: m.weightOf(f.Matched)})
		}
	}
	var out []Seed
	taken := map[string]bool{}
	inFile, wholeFile := map[int64]bool{}, map[int64]bool{}
	take := func(s Seed) bool {
		whole := !strings.Contains(s.Target, "#")
		switch {
		case taken[s.Target] || len(out) >= seedMax || wholeFile[s.FileID]:
			return false
		case inFile[s.FileID] && (whole || s.Kind != SeedAPI && s.Kind != SeedTable):
			// A whole file already covers its symbols, and one symbol per file
			// is enough outside routes and tables (two routes of a file are two APIs).
			return false
		}
		taken[s.Target], inFile[s.FileID], wholeFile[s.FileID] = true, true, whole
		out = append(out, s)
		return true
	}
	cardSeeds, err := ix.cardSeeds(ctx, db, q.Cards)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, s := range cardSeeds {
		if n < per && take(s) {
			n++
		}
	}
	for _, kind := range SeedKinds {
		list := pool[kind]
		slices.SortStableFunc(list, func(a, b Seed) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(viaOrder[a.Via], viaOrder[b.Via]), cmp.Compare(a.Target, b.Target))
		})
		n := 0
		for _, s := range list {
			if n >= per {
				break
			}
			if take(s) {
				n++
			}
		}
	}
	if frontOnly(out) {
		out = append(out, ix.widen(out, per, taken)...)
	}
	return out, nil
}

var viaOrder = map[string]int{ViaCard: 0, ViaWord: 1, ViaPack: 2, ViaWiden: 3}

// frontOnly: start points exist and none is on the back end.
func frontOnly(seeds []Seed) bool {
	for _, s := range seeds {
		if s.Kind != SeedScreen {
			return false
		}
	}
	return len(seeds) > 0
}

// routeSeeds: server routes whose method, path or handler name match.
func (ix *index) routeSeeds(m *matcher, add func(Seed)) {
	for _, id := range sortedIDs(ix.routes) {
		r := ix.routes[id]
		f := ix.files[r.fileID]
		if !r.server || f == nil {
			continue
		}
		text := ix.mount(id) + r.path // the path callers use: /chunggu/before/generate
		target := ix.fileKey(f)
		if h := ix.symbols[r.handler]; h != nil {
			text += " " + symLabel(h)
			if h.fileID == r.fileID {
				target = ix.sourceName(f.sourceID) + ":" + h.path
			}
		}
		if keys, w := m.match(text); w > 0 {
			add(Seed{Kind: SeedAPI, Target: target, FileID: r.fileID, Label: routeLabel(r), Via: ViaWord, Matched: keys, score: w})
		}
	}
}

// tableSeeds: tables whose name matches (columns add to the score but do not
// make a match on their own: "amount" is a column of half the schema).
func (ix *index) tableSeeds(m *matcher, add func(Seed)) {
	for _, key := range sortedKeys(ix.tables) {
		fileID := ix.tables[key]
		f := ix.files[fileID]
		if f == nil {
			continue
		}
		_, name, _ := strings.Cut(key, "\x00")
		keys, w := m.match(name)
		if w == 0 {
			continue
		}
		def := ix.tableDefs[key]
		if more, mw := m.matchAll(strings.Join(def.columns, " "), false); mw > 0 {
			for _, k := range more {
				if !slices.Contains(keys, k) {
					keys, w = append(keys, k), w+m.weight[k]
				}
			}
		}
		target := ix.fileKey(f)
		for _, sid := range ix.fileSyms[fileID] {
			if s := ix.symbols[sid]; s.line == def.line || strings.EqualFold(s.name, name) {
				target = ix.sourceName(f.sourceID) + ":" + s.path
				break
			}
		}
		add(Seed{Kind: SeedTable, Target: target, FileID: fileID, Label: name, Via: ViaWord, Matched: keys, score: w})
	}
}

// symbolKinds are the symbols that hold logic (a const is usually a table, a type or config).
var symbolKinds = map[string]bool{"function": true, "method": true, "class": true}

// ruleConst: a const named in SCREAMING_SNAKE_CASE (FREE_WEBSITE_LIMIT) is
// a rule's value, which a sentence about changing a limit is about.
func ruleConst(s *symbol) bool {
	if s.kind != "const" || !strings.Contains(s.name, "_") {
		return false
	}
	return strings.ToUpper(s.name) == s.name && strings.ContainsFunc(s.name, func(r rune) bool { return r >= 'A' && r <= 'Z' })
}

// symbolSeeds: functions, methods and classes whose name matches, outside
// route and table files (those are found as routes and tables).
func (ix *index) symbolSeeds(m *matcher, add func(Seed)) {
	for _, id := range sortedIDs(ix.symbols) {
		s := ix.symbols[id]
		f := ix.files[s.fileID]
		if !symbolKinds[s.kind] && !ruleConst(s) || f == nil || ix.declaresTable(s.fileID) || ix.serverRouteFile(s.fileID) {
			continue
		}
		label := symLabel(s)
		if keys, w := m.match(label); w > 0 {
			add(Seed{Kind: ix.fileKind(s.fileID), Target: ix.sourceName(f.sourceID) + ":" + s.path, FileID: s.fileID, Label: label,
				Via: ViaWord, Matched: keys, score: w})
		}
	}
}

// cardSeeds: the symbols the policy cards point at, in card order.
func (ix *index) cardSeeds(ctx context.Context, db *sql.DB, cards []string) ([]Seed, error) {
	if len(cards) == 0 {
		return nil, nil
	}
	bySym := map[string][]int64{}
	for _, id := range sortedIDs(ix.symbols) {
		s := ix.symbols[id]
		bySym[s.path] = append(bySym[s.path], id)
	}
	var out []Seed
	for _, card := range cards {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT l.to_id FROM links l WHERE l.from_kind = 'card' AND l.from_id = ?
			AND l.rel = 'implements' AND l.to_kind = 'symbol' ORDER BY l.to_id`, card)
		if err != nil {
			return nil, fmt.Errorf("flow card code: %w", err)
		}
		var syms []string
		for rows.Next() {
			var to string
			if err := rows.Scan(&to); err != nil {
				rows.Close()
				return nil, err
			}
			syms = append(syms, to)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, to := range syms {
			for _, sid := range bySym[to] {
				s := ix.symbols[sid]
				f := ix.files[s.fileID]
				out = append(out, Seed{Kind: ix.fileKind(s.fileID), Target: ix.sourceName(f.sourceID) + ":" + s.path, FileID: s.fileID,
					Label: symLabel(s), Via: ViaCard, Card: card})
			}
		}
	}
	return out, nil
}

// widen adds, for the screen start points, the server routes they call
// (directly or through the functions they call) and the tables those
// routes' handlers use — up to per of each.
func (ix *index) widen(seeds []Seed, per int, taken map[string]bool) []Seed {
	var apis, tables []Seed
	for _, sd := range seeds {
		for _, h := range ix.httpReach(sd.FileID, screenHops) {
			r := ix.routes[h.route]
			if r == nil || !r.server || len(apis) >= per {
				continue
			}
			f := ix.files[r.fileID]
			target := ix.fileKey(f)
			hd := ix.symbols[r.handler]
			if hd != nil && hd.fileID == r.fileID {
				target = ix.sourceName(f.sourceID) + ":" + hd.path
			}
			if taken[target] {
				continue
			}
			taken[target] = true
			apis = append(apis, Seed{Kind: SeedAPI, Target: target, FileID: r.fileID, Label: routeLabel(r), Via: ViaWiden, From: sd.Target})
			if hd == nil {
				continue
			}
			for _, d := range ix.dbReach(hd.id, tableHops) {
				tf := ix.files[d.tableFile]
				if tf == nil || len(tables) >= per {
					continue
				}
				t := ix.tableTarget(d.tableFile, d.table)
				if taken[t] {
					continue
				}
				taken[t] = true
				tables = append(tables, Seed{Kind: SeedTable, Target: t, FileID: d.tableFile, Label: d.table, Via: ViaWiden, From: routeLabel(r)})
			}
		}
	}
	return append(apis, tables...)
}

// tableTarget is the symbol that declares a table, else its file.
func (ix *index) tableTarget(fileID int64, name string) string {
	f := ix.files[fileID]
	def := ix.tableDefs[tableKey(f.sourceID, name)]
	for _, sid := range ix.fileSyms[fileID] {
		if s := ix.symbols[sid]; s.line == def.line || strings.EqualFold(s.name, name) {
			return ix.sourceName(f.sourceID) + ":" + s.path
		}
	}
	return ix.fileKey(f)
}

// serverRouteFile: the file registers a server route.
func (ix *index) serverRouteFile(fileID int64) bool {
	for _, r := range ix.fileRoutes[fileID] {
		if ix.routes[r].server {
			return true
		}
	}
	return false
}

// screenDirs are path segments of front-end code outside a front-end repository's role.
var screenDirs = map[string]bool{"components": true, "views": true, "pages": true, "composables": true, "hooks": true, "stores": true}

// libDirs are path segments of shared code.
var libDirs = map[string]bool{"lib": true, "libs": true, "util": true, "utils": true, "common": true, "shared": true, "helper": true, "helpers": true}

// fileKind sorts a file into a start-point kind: the front end (screens and
// front-end repositories) is SeedScreen, route files SeedAPI, table files
// (and .sql / .prisma schema files) SeedTable, a library repository or lib/ utils/ … path SeedLib, the rest SeedService.
func (ix *index) fileKind(fileID int64) string {
	f := ix.files[fileID]
	switch {
	case f == nil:
		return SeedService
	case ix.serverRouteFile(fileID):
		return SeedAPI
	case ix.declaresTable(fileID), strings.EqualFold(path.Ext(f.path), ".sql"), strings.EqualFold(path.Ext(f.path), ".prisma"):
		return SeedTable
	case ix.isScreen(fileID) || ix.role(f.sourceID) == "fe":
		return SeedScreen
	case ix.role(f.sourceID) == "lib":
		return SeedLib
	}
	segs := strings.Split(path.Dir(f.path), "/")
	for _, seg := range segs {
		if screenDirs[strings.ToLower(seg)] {
			return SeedScreen
		}
	}
	for _, seg := range segs {
		if libDirs[strings.ToLower(seg)] {
			return SeedLib
		}
	}
	return SeedService
}

func (ix *index) declaresTable(fileID int64) bool {
	ix.tableFilesOnce.Do(func() {
		ix.tableFiles = map[int64]bool{}
		for _, id := range ix.tables {
			ix.tableFiles[id] = true
		}
	})
	return ix.tableFiles[fileID]
}

// FileKinds sorts files into start-point kinds (fileKind), for reports.
func FileKinds(ctx context.Context, db *sql.DB, fileIDs []int64) (map[int64]string, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(fileIDs))
	for _, id := range fileIDs {
		out[id] = ix.fileKind(id)
	}
	return out, nil
}

// actionStems start the words that say what to do or what kind of thing
// ("바꾸기", "수정", "규칙", "조건", "처리") rather than what it is about. They
// add to a match but never make one alone: "수정" matches every update*
// function, "규칙" every *Rule table.
var actionStems = []string{"바꾸", "바꿔", "바뀌", "고치", "고쳐", "수정", "변경", "추가", "삭제", "등록", "조회", "저장", "적용", "처리", "확인", "지정", "선택",
	"검사", "검증", "개선", "만들", "만드", "관리", "규칙", "조건", "정책", "로직", "기능", "화면", "계산", "방식", "기준", "내용", "부분", "경우", "하기", "하는", "할때"}

// actionWords are the English words of the same role (a concept named in code),
// and generic nouns that name a kind of value, not what it is about
// ("duration", "time": every date helper has them).
var actionWords = map[string]bool{"update": true, "change": true, "modify": true, "fix": true, "add": true, "check": true, "rule": true, "rules": true,
	"logic": true, "handle": true, "process": true, "condition": true, "policy": true, "calc": true, "calculate": true,
	"set": true, "make": true, "adjust": true, "increase": true, "decrease": true, "raise": true, "lower": true, "extend": true, "shorten": true,
	"edit": true, "improve": true, "implement": true, "support": true, "allow": true,
	"duration": true, "time": true, "period": true, "value": true, "values": true, "number": true, "data": true, "info": true, "thing": true, "way": true}

// IsActionWord reports whether a concept key is an action or kind word (actionStems).
func IsActionWord(key string) bool {
	if actionWords[strings.ToLower(key)] {
		return true
	}
	for _, st := range actionStems {
		if strings.HasPrefix(key, st) {
			return true
		}
	}
	return false
}

// matcher finds a sentence's concepts in names.
type matcher struct {
	terms  []SeedTerm
	weight map[string]int
	action map[string]bool // keys of action words (IsActionWord)
}

func newMatcher(terms []SeedTerm) *matcher {
	m := &matcher{weight: map[string]int{}, action: map[string]bool{}}
	for _, t := range terms {
		var keep []string
		for _, s := range t.Terms {
			s = strings.ToLower(strings.TrimSpace(s))
			if nameTerm(s) {
				keep = append(keep, s)
			}
		}
		if len(keep) > 0 {
			// An action word adds no weight either: "change" is in every
			// onChange handler and would rank them above the subject.
			w := max(t.Weight, 1)
			if IsActionWord(t.Key) {
				w = 0
			}
			m.terms = append(m.terms, SeedTerm{Key: t.Key, Terms: keep, Weight: w})
			m.weight[t.Key] = w
			m.action[t.Key] = IsActionWord(t.Key)
		}
	}
	return m
}

// nameTerm: a term long enough to mean something inside a name ("id", "to" are everywhere).
func nameTerm(s string) bool {
	n := utf8.RuneCountInString(s)
	if n == len(s) {
		return n >= 3
	}
	return n >= 2
}

// match returns the keys of the concepts found in text and their weight;
// none when only action words match.
func (m *matcher) match(text string) (keys []string, weight int) {
	keys, weight = m.matchAll(text, true)
	for _, k := range keys {
		if !m.action[k] {
			return keys, weight
		}
	}
	return nil, 0
}

// matchAll returns every concept found in text (action words too when withAction).
func (m *matcher) matchAll(text string, withAction bool) (keys []string, weight int) {
	lower := strings.ToLower(text)
	for _, t := range m.terms {
		if !withAction && m.action[t.Key] {
			continue
		}
		for _, s := range t.Terms {
			if strings.Contains(lower, s) {
				keys, weight = append(keys, t.Key), weight+t.Weight
				break
			}
		}
	}
	return keys, weight
}

// actionOnly: no key, or only action words.
func (m *matcher) actionOnly(keys []string) bool {
	for _, k := range keys {
		if !m.action[k] {
			return false
		}
	}
	return true
}

func (m *matcher) weightOf(keys []string) int {
	w := 0
	for _, k := range keys {
		w += m.weight[k]
	}
	return w
}

// RouteSeeds are the routes whose names match the terms, best first, up to
// limit (no cap shared with other kinds: a question's call chain is picked
// among many APIs).
func RouteSeeds(ctx context.Context, db *sql.DB, terms []SeedTerm, limit int) ([]Seed, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	m := newMatcher(terms)
	var list []Seed
	ix.routeSeeds(m, func(s Seed) {
		if s.Kind == SeedAPI {
			list = append(list, s)
		}
	})
	slices.SortStableFunc(list, func(a, b Seed) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.Target, b.Target))
	})
	return list[:min(len(list), limit)], nil
}
