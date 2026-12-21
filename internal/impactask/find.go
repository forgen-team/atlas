package impactask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/terms"
)

// Target is one thing the analysis starts from: a business feature's main
// code or a piece of code the question names. Key is an impact symbols
// target ("source:path#name" or "source:path").
type Target struct {
	Key       string `json:"key"`
	Label     string `json:"label"`               // the code name ("auth:src/auth/token.ts#createAuthToken")
	Feature   string `json:"feature,omitempty"`   // the business feature it belongs to ("주문")
	FeatureID string `json:"featureId,omitempty"` // its id (/features/:id)
}

// name is how a person reads the target: its feature, else its code name.
func (t Target) name() string {
	if t.Feature != "" {
		return t.Feature
	}
	return t.Label
}

// Find limits [추정 — 첫 실측 뒤 조정]: features named by the question, code
// pieces of its search, and the targets they give one analysis (the concept
// seeds, conceptseeds.go, come on top: maxConceptSeeds).
const (
	maxFeatures   = 3
	maxCode       = 5
	maxCodeBeside = 3 // code pieces next to named features
	MaxTargets    = 6
)

// Find picks what a question is about: the table columns it names (a field
// change: columns.go), business features whose names the question uses
// (their main API's handler), then the code its search finds
// (internal/ask: the same search and pack as 묻기, impact intent included),
// each labelled with its feature when the code belongs to one; then the
// symbols those targets call that are named by the question's other
// concepts (conceptSeeds).
func Find(ctx context.Context, db *sql.DB, workspaceID, question string) ([]Target, error) {
	clause := changeClause(question)
	if clause == "" {
		return findTargets(ctx, db, workspaceID, question)
	}
	// the change's own targets first, then those of the whole question
	// (clause.go)
	first, err := findTargets(ctx, db, workspaceID, clause)
	if err != nil {
		return nil, err
	}
	rest, err := findTargets(ctx, db, workspaceID, question)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Target
	for _, t := range append(first, rest...) {
		if !seen[t.Key] && len(out) < MaxTargets+maxConceptSeeds {
			seen[t.Key] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func findTargets(ctx context.Context, db *sql.DB, workspaceID, question string) ([]Target, error) {
	features, _, err := narrate.Features(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("features: %w", err)
	}
	// values the question lists (대기·정비·수금): the declarations holding
	// them, and the rest of the question for the columns (수금 is a value
	// there, not the table)
	values, rest := valueList(question)
	listed, err := valueListTargets(ctx, db, values)
	if err != nil {
		return nil, err
	}
	cols, err := questionColumns(ctx, db, rest)
	if err != nil {
		return nil, err
	}
	list := &targetList{seen: map[string]bool{}, files: map[string]bool{}}
	add := list.add
	for _, t := range listed {
		list.addSymbol(t)
	}
	// "A에 B 추가": the type or list A is the change, before the features B's
	// words name (보류 → 자재 주문 보류), which then do not count
	held0, err := containerTargets(ctx, db, question)
	if err != nil {
		return nil, err
	}
	if len(held0) > 0 && len(addedWords(question)) == 0 {
		// "새 B 추가" with B's list found: a column one word of B names in a
		// table no word of B names is another thing's field (새 권한 role
		// 코드 → not participants.role)
		words := newKindWords(question)
		sets, err := conceptTerms(ctx, db, strings.Join(words, " "))
		if err != nil {
			return nil, err
		}
		cols = slices.DeleteFunc(cols, func(c columnRef) bool { return otherKindColumn(c, words, sets) })
	}
	featureQuestion := question
	for _, t := range held0 {
		list.addSymbol(t)
	}
	if len(held0) > 0 {
		for _, w := range addedWords(question) {
			featureQuestion = strings.ReplaceAll(featureQuestion, w, " ")
		}
	}
	var fields []columnRef // named columns (not a row shape)
	examples := exampleSpans(question)
	var shown []columnRef // columns the question gives as examples
	for _, c := range cols {
		if c.column != "" && exampleColumn(c.column, examples) {
			c.precedent = true // the shape of the new field, not the field changed
			shown = append(shown, c)
		}
		add(c.target())
		if c.column != "" && !c.precedent {
			fields = append(fields, c)
		}
	}
	lists, err := registryTargets(ctx, db, question, shown)
	if err != nil {
		return nil, err
	}
	for _, t := range lists {
		add(t)
	}
	var held []columnRef // names the code gives the value elsewhere
	if len(fields) == 0 {
		// the name the code gives the value elsewhere: where it is held
		// now, and what narrows the features as a named column does
		names, err := questionNames(ctx, db, question)
		if err != nil {
			return nil, err
		}
		for _, h := range names {
			held = append(held, columnRef{column: h.name})
			for _, f := range h.files {
				add(Target{Key: f, Label: f})
			}
		}
	}
	named := namedFeatures(features, featureQuestion)
	// with no field named, the search runs for the code targets anyway: the
	// API its flow starts at is what the question's verb picked
	var p *ask.Pack
	start := ""
	if len(fields) == 0 {
		pk, err := ask.BuildPack(ctx, db, workspaceID, question)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}
		p = &pk
		if pk.Flow != nil {
			start = pk.Flow.Start
		}
	}
	grouped := start != "" && groupedRoute(features, start)
	// the feature the flow starts in is the thing changed: before the others named
	slices.SortStableFunc(named, func(a, b flow.Feature) int {
		return cmpBool(hasRoute(b, start), hasRoute(a, start))
	})
	addFeatures := func(narrow []columnRef) (int, error) {
		n := 0
		for _, f := range named {
			key := featureTarget(f, start, grouped)
			if key == "" {
				continue
			}
			// with a column named, a feature is a target only when its main code
			// names the column: the flow the value passes, not every flow of the word
			if len(narrow) > 0 {
				src, rest, _ := strings.Cut(key, ":")
				path, _, _ := strings.Cut(rest, "#")
				if ok, err := mentionsColumn(ctx, db, src, path, narrow); err != nil || !ok {
					if err != nil {
						return n, err
					}
					continue
				}
			}
			if add(Target{Key: key, Label: key, Feature: f.Name, FeatureID: f.ID}) {
				n++
			}
		}
		return n, nil
	}
	passed, err := addFeatures(append(append([]columnRef{}, fields...), held...))
	if err != nil {
		return nil, err
	}
	if p != nil && p.Flow != nil && ask.ConditionActs(question) && !slices.ContainsFunc(named, func(f flow.Feature) bool { return hasRoute(f, start) }) {
		// the act's API is the change's start though no feature the
		// question names holds it (계정 삭제: DELETE /users/:id)
		if t := startTarget(p.Flow.Steps); t != "" {
			add(Target{Key: t, Label: t})
		}
	}
	if len(fields) == 0 && len(held) > 0 {
		if passed > 0 || len(named) == 0 {
			fields = held // a feature passing the value: the name is the field
		} else if _, err := addFeatures(nil); err != nil {
			// no feature the question names passes the name ("문자 보낼 때"
			// written together is a template's word, not the value): the
			// question's features and search as without it
			return nil, err
		}
	}
	if len(fields) > 0 {
		// the code naming the column comes with the column (impact: field
		// users); the search's code pieces match the question's other words
		// ("포인트" → another product's point payments) — unless the question
		// also names a business the workspace names its code after (청구 →
		// src/chunggu): the pieces about that business and the field are
		// where the field is changed for it (moduleTargets)
		if err := moduleTargets(ctx, db, workspaceID, question, fields, features, add); err != nil {
			return nil, err
		}
		return list.out, nil
	}
	limit := maxCode
	if len(list.out) > len(cols) {
		limit = maxCodeBeside
	}
	if err := codeTargets(ctx, db, *p, question, features, limit, add, nil); err != nil {
		return nil, err
	}
	more, err := conceptSeeds(ctx, db, question, list.out, features)
	if err != nil {
		return nil, err
	}
	return append(list.out, more...), nil
}

// targetList collects the targets, MaxTargets at most, each key once.
type targetList struct {
	out   []Target
	seen  map[string]bool
	files map[string]bool // "source:path" of the targets
}

// addSymbol takes a target even beside another of its file: a list or type
// the question changes (ROLES beside TEAM_ROLE_RANK) reaches its own users.
func (l *targetList) addSymbol(t Target) bool {
	if l.seen[t.Key] || len(l.out) >= MaxTargets {
		return false
	}
	l.seen[t.Key] = true
	file, _, _ := strings.Cut(t.Key, "#")
	l.files[file] = true
	l.out = append(l.out, t)
	return true
}

// add takes a target; true when it is taken or its file is a target
// already (send.ts beside send.ts#route: the analysis starts from there,
// the piece adds nothing but counts as found).
func (l *targetList) add(t Target) bool {
	if l.seen[t.Key] || len(l.out) >= MaxTargets {
		return false
	}
	l.seen[t.Key] = true
	file, _, _ := strings.Cut(t.Key, "#")
	if l.files[file] {
		return true
	}
	l.files[file] = true
	l.out = append(l.out, t)
	return true
}

// codeTargets adds up to limit code pieces of the pack (those keep accepts,
// all when nil), each labelled with its feature.
func codeTargets(ctx context.Context, db *sql.DB, p ask.Pack, question string, features []flow.Feature, limit int, add func(Target) bool, keep func(ask.Item) bool) error {
	names, err := snapshotSources(ctx, db)
	if err != nil {
		return err
	}
	byFile := featureOfFile(features)
	n := 0
	for _, it := range p.Items {
		if n >= limit {
			break
		}
		loc := it.Evidence.Locator
		src, ok := names[loc.SnapshotID]
		if it.Evidence.Kind != evidence.KindCodeSpan || loc.Path == "" || !ok {
			continue
		}
		if leftOutOfFind(loc.Path, question) || keep != nil && !keep(it) {
			continue
		}
		key := src + ":" + loc.Path
		if loc.Symbol != "" {
			key = src + ":" + loc.Symbol
		}
		t := Target{Key: key, Label: key}
		// a table's definition in a schema file: the table is the change, not
		// the file every table of the schema shares
		if table, err := tableAt(ctx, db, loc); err != nil {
			return err
		} else if table != "" {
			t = Target{Key: impact.ColumnTarget(table, ""), Label: src + ":" + loc.Path + "#" + table}
		}
		if f, ok := byFile[src+":"+loc.Path]; ok {
			t.Feature, t.FeatureID = f.Name, f.ID
		}
		if add(t) {
			n++
		}
	}
	return nil
}

// tableAt is the table a code span defines (its first table definition line
// in the span), "" when none.
func tableAt(ctx context.Context, db *sql.DB, loc evidence.Locator) (string, error) {
	if loc.StartLine == 0 {
		return "", nil
	}
	var name string
	err := db.QueryRowContext(ctx, `SELECT t.name FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE f.snapshot_id = ? AND f.path = ? AND t.line BETWEEN ? AND ? ORDER BY t.line LIMIT 1`,
		loc.SnapshotID, loc.Path, loc.StartLine, max(loc.EndLine, loc.StartLine)).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// moduleTargets: with a field named, the search's code pieces join only when
// the question also names a business by a word the workspace's own code
// names spell (a romanized module, terms.FromCode) — and then only the
// pieces matching both that word and the word that named the field.
func moduleTargets(ctx context.Context, db *sql.DB, workspaceID, question string, fields []columnRef, features []flow.Feature, add func(Target) bool) error {
	concepts, err := ask.ConceptsFor(ctx, db, question)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	var module, field []string
	for _, c := range concepts {
		if slices.Contains(c.From, terms.FromCode) {
			module = append(module, c.Key)
		}
		for _, f := range fields {
			if utf8.RuneCountInString(c.Key) >= 2 && strings.Contains(norm(f.column), norm(c.Key)) && !slices.Contains(field, c.Key) {
				field = append(field, c.Key)
			}
		}
	}
	if len(module) == 0 || len(field) == 0 {
		return nil
	}
	p, err := ask.BuildPack(ctx, db, workspaceID, question)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	files := map[string]bool{} // one copy of a shared submodule file
	keep := func(it ask.Item) bool {
		if !slices.ContainsFunc(module, func(k string) bool { return slices.Contains(it.Matched, k) }) ||
			!slices.ContainsFunc(field, func(k string) bool { return slices.Contains(it.Matched, k) }) {
			return false
		}
		f := submodulePath(it.Evidence.Locator.Path)
		if files[f] {
			return false
		}
		files[f] = true
		return true
	}
	return codeTargets(ctx, db, p, question, features, maxCodeBeside, add, keep)
}

// submodulePath is a path inside a vendored submodule, from the submodule's
// root ("src/submodules/utils/a.ts" and "app/submodules/utils/a.ts" are the
// same file); other paths as they are.
func submodulePath(p string) string {
	if i := strings.LastIndex(p, "submodules/"); i >= 0 {
		return p[i:]
	}
	return p
}

// leftOutOfFind: UI text dictionaries, generated files and tests match many
// words but are rarely what a question is about — they become targets only
// when the question names the file (its name, or its name without extension).
func leftOutOfFind(path, question string) bool {
	if !filerole.IsDictionary(path) && !filerole.Noise(filerole.Of(path)) {
		return false
	}
	q := strings.ToLower(question)
	base := strings.ToLower(path[strings.LastIndex(path, "/")+1:])
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return !strings.Contains(q, base) && (utf8.RuneCountInString(stem) < 4 || !strings.Contains(q, stem))
}

// namedFeatures are the features whose name (or id, API word, screen word)
// is in the question, most specific first: a name beats an alias or a word,
// a longer match beats a shorter one.
func namedFeatures(list []flow.Feature, question string) []flow.Feature {
	q := strings.ToLower(question)
	type hit struct {
		f     flow.Feature
		score int
		word  string // the name, alias or word matched
	}
	var hits []hit
	type match struct {
		word  string
		score int
	}
	byWord := map[match]int{} // features best matched by a word, as strongly
	for _, f := range list {
		best, bestWord := 0, ""
		try := func(word string, weight int) {
			w := strings.ToLower(strings.TrimSpace(word))
			if utf8.RuneCountInString(w) < 2 || !wordIn(q, w) || onlyMeans(q, w) || ask.EffectOnly(q, w) {
				return
			}
			if s := weight*100 + utf8.RuneCountInString(w); s > best {
				best, bestWord = s, w
			}
		}
		try(f.Name, 3)
		if utf8.RuneCountInString(f.ID) >= 3 {
			try(f.ID, 2)
		}
		for _, a := range f.Aliases {
			try(a, 2)
		}
		for _, w := range f.Words {
			try(w, 1)
		}
		if best > 0 {
			hits = append(hits, hit{f, best, bestWord})
			byWord[match{bestWord, best}]++
		}
	}
	// a word several features are best matched by, as strongly (all by
	// name, or all by a word of theirs), names none of them: 환자 is the name
	// of the patients' chart and of their contact schedules
	hits = slices.DeleteFunc(hits, func(h hit) bool { return byWord[match{h.word, h.score}] > 1 })
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := []flow.Feature{}
	for i, h := range hits {
		if i >= maxFeatures {
			break
		}
		out = append(out, h.f)
	}
	return out
}

// wordIn reports whether the question says w: a Korean w followed by digits
// or Latin letters is part of another name (특약 in 특약24) and does not count
// there; a particle after it (특약에) does.
func wordIn(q, w string) bool {
	last, _ := utf8.DecodeLastRuneInString(w)
	if !unicode.Is(unicode.Hangul, last) {
		return strings.Contains(q, w)
	}
	for rest := q; ; {
		i := strings.Index(rest, w)
		if i < 0 {
			return false
		}
		rest = rest[i+len(w):]
		next, _ := utf8.DecodeRuneInString(rest)
		if next == utf8.RuneError || next > unicode.MaxASCII || !(unicode.IsLetter(next) || unicode.IsDigit(next)) {
			return true
		}
	}
}

// onlyMeans: the question says w only with (으)로 before the next word
// ("다른 프로젝트로 옮기면", "태블릿으로 쓴") — where or how the thing goes,
// not the thing changed (ask's markMeans).
func onlyMeans(q, w string) bool {
	n := strings.Count(q, w)
	return n > 0 && strings.Count(q, w+"로 ")+strings.Count(q, w+"으로 ") == n
}

// featureTarget is the handler of the API the question's search starts its
// flow at (start, a route key) when it is one of the feature's: the
// question's verb picked it ("옮기면" → the transfer API), not the feature's
// main create. A flow starting at an API no feature groups leaves the
// feature out ("": its main create is not what the verb asks; the flow's
// code pieces are the targets). A flow of another feature, or none, leaves
// it its main API's (mainTarget): the question still names the feature.
func featureTarget(f flow.Feature, start string, grouped bool) string {
	for _, r := range f.Routes {
		if start != "" && r.Key == start && r.Target != "" {
			return r.Target
		}
	}
	if start != "" && !grouped {
		return ""
	}
	return mainTarget(f)
}

func hasRoute(f flow.Feature, key string) bool {
	for _, r := range f.Routes {
		if key != "" && r.Key == key {
			return true
		}
	}
	return false
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// groupedRoute: some feature groups the route.
func groupedRoute(features []flow.Feature, key string) bool {
	for _, f := range features {
		for _, r := range f.Routes {
			if r.Key == key {
				return true
			}
		}
	}
	return false
}

// mainTarget is the handler of the feature's main API (else its first API).
func mainTarget(f flow.Feature) string {
	for _, r := range f.Routes {
		if r.Key == f.Main && r.Target != "" {
			return r.Target
		}
	}
	for _, r := range f.Routes {
		if r.Target != "" {
			return r.Target
		}
	}
	return ""
}

// featureOfFile maps "source:path" to the feature whose code it is (the first, most used).
func featureOfFile(list []flow.Feature) map[string]flow.Feature {
	out := map[string]flow.Feature{}
	for _, f := range list {
		for _, file := range f.Files {
			if _, ok := out[file]; !ok {
				out[file] = f
			}
		}
	}
	return out
}

// snapshotSources maps snapshot ids to their source's name.
func snapshotSources(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT sn.id, s.name FROM snapshots sn JOIN sources s ON s.id = sn.source_id`)
	if err != nil {
		return nil, fmt.Errorf("read snapshots: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// startTarget is the flow's first route as a target: its handler (the
// step after it, in its file) when the flow names one, so the analysis
// starts from the function and what it calls; else the file.
func startTarget(steps []ask.FlowStep) string {
	for i, st := range steps {
		if st.Kind != "route" || st.Target == "" {
			continue
		}
		if i+1 < len(steps) && steps[i+1].Kind == "handler" && steps[i+1].Target == st.Target && steps[i+1].Label != "" {
			return st.Target + "#" + steps[i+1].Label
		}
		return st.Target
	}
	return ""
}

// otherKindColumn: a column of c is named by a word of the new value's kind
// (sets, the code terms of words) while its table is named by none — the
// field of another thing that shares the word.
func otherKindColumn(c columnRef, words []string, sets [][]string) bool {
	if c.column == "" || c.precedent || spelled(normIdent(c.column), sets) == 0 && !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(c.column, w) }) {
		return false
	}
	return spelled(normIdent(c.table), sets) == 0 && !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(c.table, w) })
}
