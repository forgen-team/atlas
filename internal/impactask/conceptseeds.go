package impactask

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/terms"
)

// Concept seeds [실측 — I6 정답 대조로 정함, 2026-12-14]: a question names
// several things ("보낼 때 수신거부한 환자는 빼도록"); the targets found stand
// for some of them (the send route), and the code of the others is often
// what the target calls on its way (the refusal check under the send). The
// symbols the target code reaches through calls, named by a question concept
// the target does not stand for, join the analysis as targets of their own:
// the walk back from them reaches their other callers (validators, other
// senders, the screens of the same concept) — the same-concept modules.
const (
	conceptDepth    = 4    // calls followed forward from a target
	conceptVisit    = 3000 // symbols visited at most, all targets together
	maxConceptSeeds = 6    // concept symbols added at most
	codeTermMin     = 4    // a code term shorter names too much ("sms", "id")
)

// codeTerms are the concept's terms the code spells (their ASCII letters and
// digits); empty when the concept has none (a Korean verb ending).
func codeTerms(c terms.Concept) []string {
	var out []string
	for _, t := range c.Terms {
		n := normIdent(t)
		if len(n) < codeTermMin {
			continue
		}
		out = append(out, n)
	}
	return out
}

func keepASCII(r rune) rune {
	if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
		return r
	}
	return -1
}

// normIdent is an identifier or path lower-cased with only letters and
// digits kept ("erp-consent-refusal.ts" → "emrconsentrefusalts").
func normIdent(s string) string {
	return strings.ToLower(strings.Map(keepASCII, s))
}

// spells: the normalized text holds one of the terms.
func spells(text string, ts []string) bool {
	for _, t := range ts {
		if strings.Contains(text, t) {
			return true
		}
	}
	return false
}

// uncovered are the code terms of the concepts no column target stands for
// (a column named by the question is analyzed through its users already),
// by concept key.
func uncovered(concepts []terms.Concept, targets []Target) map[string][]string {
	out := map[string][]string{}
	for _, c := range concepts {
		ts := codeTerms(c)
		if len(ts) == 0 {
			continue
		}
		held := false
		for _, t := range targets {
			if col, ok := strings.CutPrefix(t.Key, impact.ColumnPrefix); ok && (strings.Contains(col, c.Key) || spells(normIdent(col), ts)) {
				held = true
				break
			}
		}
		if !held {
			out[c.Key] = ts
		}
	}
	return out
}

// conceptStart is a target symbol and the concepts it does not spell.
type conceptStart struct {
	id   int64
	want map[string][]string
}

// reach walks calls forward from the starts, conceptDepth deep and visit
// symbols at most, and returns the symbols reached whose own name spells a
// concept its start does not, in the order reached. The file name is not
// read, nor a method's class: a file or class of the concept holds helpers
// about other things too (erp-consent-refusal.ts#consentPatientIdColumn is
// about the patient id, RefusalsService.checkRefusedNumbers is the phone
// check every contact lookup calls).
func reach(starts []conceptStart, callees func(int64) ([]int64, error), named func(int64) (string, error), visit int) ([]int64, error) {
	seen := map[int64]bool{}
	for _, s := range starts {
		seen[s.id] = true
	}
	var out []int64
	for _, s := range starts {
		if len(s.want) == 0 {
			continue
		}
		level := []int64{s.id}
		for d := 0; d < conceptDepth && len(level) > 0; d++ {
			var next []int64
			for _, from := range level {
				to, err := callees(from)
				if err != nil {
					return nil, err
				}
				for _, t := range to {
					if seen[t] || len(seen) >= visit {
						continue
					}
					seen[t] = true
					next = append(next, t)
					name, err := named(t)
					if err != nil {
						return nil, err
					}
					n := normIdent(name)
					for _, ts := range s.want {
						if spells(n, ts) {
							out = append(out, t)
							break
						}
					}
				}
			}
			level = next
		}
	}
	return out, nil
}

// ownName is a symbol's own name: after the file, a method without its
// class ("a.ts#RefusalsService.checkRefusedNumbers" → checkRefusedNumbers).
func ownName(symbolPath string) string {
	_, name, _ := strings.Cut(symbolPath, "#")
	return name[strings.LastIndex(name, ".")+1:]
}

// conceptSeeds are the targets the found targets' calls reach under the
// question's other concepts (maxConceptSeeds at most, keys not taken yet).
func conceptSeeds(ctx context.Context, db *sql.DB, question string, targets []Target, features []flow.Feature) ([]Target, error) {
	concepts, err := ask.ConceptsFor(ctx, db, question)
	if err != nil {
		return nil, fmt.Errorf("concepts: %w", err)
	}
	open := uncovered(concepts, targets)
	if len(open) == 0 {
		return nil, nil
	}
	var starts []conceptStart
	taken := map[string]bool{}
	for _, t := range targets {
		taken[t.Key] = true
		src, rest, ok := strings.Cut(t.Key, ":")
		path, name, sym := strings.Cut(rest, "#")
		if !ok || !sym || name == "" {
			continue
		}
		var id int64
		err := db.QueryRowContext(ctx, `SELECT y.id FROM symbols y JOIN files f ON f.id = y.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources s ON s.id = sn.source_id
			WHERE s.name = ? AND f.path = ? AND y.symbol_path = ? AND f.snapshot_id IN (`+extract.LatestCodeSnapshots+`) ORDER BY y.id LIMIT 1`, src, path, rest).Scan(&id)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("target symbol: %w", err)
		}
		own := normIdent(t.Key)
		want := map[string][]string{}
		for k, ts := range open {
			if !spells(own, ts) {
				want[k] = ts
			}
		}
		starts = append(starts, conceptStart{id: id, want: want})
	}
	type place struct{ source, path, symbol string }
	places := map[int64]place{}
	named := func(id int64) (string, error) {
		var p place
		if err := db.QueryRowContext(ctx, `SELECT s.name, f.path, y.symbol_path FROM symbols y JOIN files f ON f.id = y.file_id JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources s ON s.id = sn.source_id WHERE y.id = ?`, id).Scan(&p.source, &p.path, &p.symbol); err != nil {
			return "", fmt.Errorf("symbol %d: %w", id, err)
		}
		places[id] = p
		return ownName(p.symbol), nil
	}
	callees := func(id int64) ([]int64, error) {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT to_symbol FROM edges WHERE from_symbol = ? AND kind = 'call_resolved' AND to_symbol IS NOT NULL ORDER BY to_symbol`, id)
		if err != nil {
			return nil, fmt.Errorf("callees: %w", err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var t int64
			if err := rows.Scan(&t); err != nil {
				return nil, err
			}
			out = append(out, t)
		}
		return out, rows.Err()
	}
	hits, err := reach(starts, callees, named, conceptVisit)
	if err != nil {
		return nil, err
	}
	byFile := featureOfFile(features)
	var out []Target
	for _, id := range hits {
		if len(out) >= maxConceptSeeds {
			break
		}
		p := places[id]
		key := p.source + ":" + p.symbol
		if taken[key] {
			continue
		}
		taken[key] = true
		t := Target{Key: key, Label: key}
		if f, ok := byFile[p.source+":"+p.path]; ok {
			t.Feature, t.FeatureID = f.Name, f.ID
		}
		out = append(out, t)
	}
	return out, nil
}
