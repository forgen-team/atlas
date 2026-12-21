package impactask

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/terms"
)

// maxContainer caps the container targets.
const maxContainer = 2

// containerKinds are the symbol kinds that hold a set of values or fields:
// what "A에 B 추가" adds B to.
var containerKinds = map[string]int{"type": 0, "enum": 0, "interface": 1, "class": 2, "const": 3}

// maxRegistry caps the lists "A에 새 B 추가" targets for B.
const maxRegistry = 3

// containerTargets: in "상담방 응대상태에 보류 하나 추가하면", A (상담방
// 응대상태) is the thing changed — a type, enum or list the code names with
// every word of A (CounselReplyStatus) — and B the value it gains. A
// repository's own file before a submodule's copy, types and enums first,
// then the shorter name; maxContainer at most. A needs two
// words the code spells: one word names too many things.
//
// When B is a kind of thing the code already lists ("template 에 새 자동
// 변수"), the change is to those lists: the ones naming B's word in plural
// with a word of A (TEMPLATE_VARIABLES) or another of B
// (AUTO_SUBSTITUTION_VARIABLES), more words first; maxRegistry at most,
// after A's. A value B (보류) has no such list.
func containerTargets(ctx context.Context, db *sql.DB, question string) ([]Target, error) {
	container, added := addParts(question)
	if len(added) == 0 {
		return newKindTargets(ctx, db, question)
	}
	want, err := conceptTerms(ctx, db, container)
	if err != nil {
		return nil, err
	}
	gain, err := conceptTerms(ctx, db, strings.Join(added, " "))
	if err != nil {
		return nil, err
	}
	var out []Target
	if len(want) >= 2 {
		cands, err := kindSymbols(ctx, db, want[0])
		if err != nil {
			return nil, err
		}
		cands = slices.DeleteFunc(cands, func(c containerCand) bool { return spelled(c.own, want) < len(want) })
		cands = byExtra(sortCands(cands, nil), want)
		for _, c := range cands {
			if len(out) >= maxContainer {
				break
			}
			out = append(out, Target{Key: c.key, Label: c.key})
		}
	}
	if len(gain) == 0 {
		return out, nil
	}
	var terms []string
	for _, ts := range gain {
		terms = append(terms, ts...)
	}
	cands, err := kindSymbols(ctx, db, terms)
	if err != nil {
		return nil, err
	}
	score := map[string]int{}
	cands = slices.DeleteFunc(cands, func(c containerCand) bool {
		g, w := spelled(c.own, gain), spelled(c.own, want)
		score[c.key] = g + w
		return !spellsPlural(c.own, gain) || g+w < 2
	})
	cands = sortCands(cands, score)
	n := 0
	for _, c := range cands {
		if n >= maxRegistry {
			break
		}
		if slices.ContainsFunc(out, func(t Target) bool { return t.Key == c.key }) {
			continue
		}
		out = append(out, Target{Key: c.key, Label: c.key})
		n++
	}
	return out, nil
}

// newKindTargets: in "새 권한 코드를 추가하려면", B (권한 코드) names the
// kind of the new value, and the type, enum or list the code names with
// every word of B (PermissionCode) holds the kind's values — the name with
// the fewest letters B does not spell first (PermissionCode before
// PermissionCodeType and AccountRoleCode), then a type, then the shorter
// name; maxContainer at most. B needs two words the code
// spells, as A does.
func newKindTargets(ctx context.Context, db *sql.DB, question string) ([]Target, error) {
	words := newKindWords(question)
	if len(words) == 0 {
		return nil, nil
	}
	kind, err := conceptTerms(ctx, db, strings.Join(words, " "))
	if err != nil || len(kind) < 2 {
		return nil, err
	}
	cands, err := kindSymbols(ctx, db, kind[0])
	if err != nil {
		return nil, err
	}
	cands = slices.DeleteFunc(cands, func(c containerCand) bool { return spelled(c.own, kind) < len(kind) })
	var out []Target
	for _, c := range byExtra(sortCands(cands, nil), kind) {
		if len(out) >= maxContainer {
			break
		}
		out = append(out, Target{Key: c.key, Label: c.key})
	}
	return out, nil
}

// mergeConcepts makes one concept of two when one names the other among its
// terms (role → 권한 and 권한 → role): a word and its gloss are one word of
// the question, not two.
func mergeConcepts(concepts []terms.Concept) []terms.Concept {
	var out []terms.Concept
	for _, c := range concepts {
		i := slices.IndexFunc(out, func(o terms.Concept) bool {
			return slices.Contains(o.Terms, c.Key) || slices.Contains(c.Terms, o.Key)
		})
		if i < 0 {
			out = append(out, terms.Concept{Key: c.Key, Terms: slices.Clone(c.Terms)})
			continue
		}
		for _, t := range c.Terms {
			if !slices.Contains(out[i].Terms, t) {
				out[i].Terms = append(out[i].Terms, t)
			}
		}
	}
	return out
}

// conceptTerms: the code terms of each concept of text that has any, a
// word and its gloss as one (mergeConcepts). The text names a thing, so a
// word searches leave out as filler (코드) counts with its dictionary words.
func conceptTerms(ctx context.Context, db *sql.DB, text string) ([][]string, error) {
	concepts, err := ask.ConceptsFor(ctx, db, text)
	if err != nil {
		return nil, fmt.Errorf("concepts: %w", err)
	}
	for _, w := range questionWords(text) {
		if ts := terms.Builtin(w); len(ts) > 0 && !slices.ContainsFunc(concepts, func(c terms.Concept) bool { return c.Key == w }) {
			concepts = append(concepts, terms.Concept{Key: w, Terms: ts})
		}
	}
	var out [][]string
	for _, c := range mergeConcepts(concepts) {
		if ts := codeTerms(c); len(ts) > 0 {
			out = append(out, ts)
		}
	}
	return out, nil
}

// spellsPlural: the normalized name holds a term of one of sets in plural
// (variables, entries) — a list of that kind of thing.
func spellsPlural(own string, sets [][]string) bool {
	for _, ts := range sets {
		for _, t := range ts {
			forms := []string{t + "s", t + "es"}
			if b, ok := strings.CutSuffix(t, "y"); ok {
				forms = append(forms, b+"ies")
			}
			if spells(own, forms) {
				return true
			}
		}
	}
	return false
}

// spelled counts the term sets the normalized name spells.
func spelled(own string, sets [][]string) int {
	n := 0
	for _, ts := range sets {
		if spells(own, ts) {
			n++
		}
	}
	return n
}

type containerCand struct {
	key, name, own string
	same           string // the file and name, the same in every submodule copy
	kind           int
	copy           bool // a submodule's copy of another repository's file
}

// kindSymbols: the type, enum, interface, class and const symbols whose name
// holds one of terms, outside noise files.
func kindSymbols(ctx context.Context, db *sql.DB, terms []string) ([]containerCand, error) {
	likes := make([]string, len(terms))
	args := make([]any, len(terms))
	for i, t := range terms {
		likes[i] = "lower(y.name) LIKE ?"
		args[i] = "%" + t + "%"
	}
	rows, err := db.QueryContext(ctx, `SELECT src.name, f.path, y.symbol_path, y.name, y.kind FROM symbols y JOIN files f ON f.id = y.file_id
		JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) AND f.excluded_reason IS NULL AND (`+strings.Join(likes, " OR ")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("container symbols: %w", err)
	}
	defer rows.Close()
	var cands []containerCand
	for rows.Next() {
		var src, path, symPath, name, kind string
		if err := rows.Scan(&src, &path, &symPath, &name, &kind); err != nil {
			return nil, err
		}
		k, ok := containerKinds[kind]
		if !ok || filerole.Noise(filerole.Of(path)) {
			continue
		}
		same := src + ":" + symPath
		if i := strings.LastIndex(symPath, "submodules/"); i >= 0 {
			same = symPath[i:]
		}
		cands = append(cands, containerCand{key: src + ":" + symPath, name: name, own: normIdent(name), same: same, kind: k, copy: strings.Contains(path, "submodules/")})
	}
	return cands, rows.Err()
}

// sortCands: higher score first (when given), a repository's own file before
// a submodule's copy, then kind — a list's values (const) first when score
// is given, a type first otherwise — then the shorter name. One of a
// file's submodule copies stays.
func sortCands(cands []containerCand, score map[string]int) []containerCand {
	sort.SliceStable(cands, func(i, j int) bool {
		if score != nil && score[cands[i].key] != score[cands[j].key] {
			return score[cands[i].key] > score[cands[j].key]
		}
		if cands[i].copy != cands[j].copy {
			return !cands[i].copy
		}
		if cands[i].kind != cands[j].kind {
			return cands[i].kind < cands[j].kind != (score != nil)
		}
		return len(cands[i].name) < len(cands[j].name)
	})
	seen := map[string]bool{}
	return slices.DeleteFunc(cands, func(c containerCand) bool {
		if seen[c.same] {
			return true
		}
		seen[c.same] = true
		return false
	})
}

// extra: the letters of the normalized name no term of sets spells (the
// longest term of each set the name holds taken out): "type" of
// permissioncodetype for {permission}, {code}.
func extra(own string, sets [][]string) int {
	for _, ts := range sets {
		best := ""
		for _, t := range ts {
			if len(t) > len(best) && strings.Contains(own, t) {
				best = t
			}
		}
		if best != "" {
			own = strings.Replace(own, best, "", 1)
		}
	}
	return len(own)
}

// byExtra orders cands, sorted by sortCands, by the letters the words do not
// spell (extra), fewest first: a repository's own file still before a
// submodule's copy, and the order of sortCands among equals.
func byExtra(cands []containerCand, sets [][]string) []containerCand {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].copy != cands[j].copy {
			return !cands[i].copy
		}
		return extra(cands[i].own, sets) < extra(cands[j].own, sets)
	})
	return cands
}
