package ask

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"

	"github.com/forgen-team/atlas/internal/embed"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// SourceMeaning: the code pieces nearest to the question by meaning
// (internal/embed). The words of a question need not be the code's (연휴 is
// holiday, 감염병 infection): the other sources find a piece only through a
// word the dictionary or the code's comments give; this one does not.
const SourceMeaning = "meaning"

// meaningK is how many nearest pieces a question takes.
const meaningK = 12

// nearestSymbols finds the symbols nearest to the question (a test sets it).
var nearestSymbols = func(ctx context.Context, db *sql.DB, question string, k int) ([]int64, error) {
	return embed.Nearest(ctx, db, embed.FromEnv(os.Getenv), question, k)
}

// meaning is the code of the symbols nearest to the question, in the
// searched snapshots, best first. No embeddings, no server or an error gives
// none: the question goes on with the other sources. An impact question
// takes its hints in the impact analysis (impactask.Hints), not here.
func (s searcher) meaning(ctx context.Context) ([]Item, error) {
	if s.impact || len(s.snapshots) == 0 {
		return nil, nil
	}
	ids, err := nearestSymbols(ctx, s.db, s.question, meaningK)
	if err != nil {
		if !errors.Is(err, embed.ErrUnavailable) {
			log.Printf("ask: meaning: %v", err)
		}
		return nil, nil
	}
	in := map[string]bool{}
	for _, id := range s.snapshots {
		in[id] = true
	}
	var out []Item
	for rank, id := range ids {
		var snap, path, symbolPath string
		var start, end sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT f.snapshot_id, f.path, s.symbol_path, s.start_line, s.end_line
			FROM symbols s JOIN files f ON f.id = s.file_id WHERE s.id = ?`, id).Scan(&snap, &path, &symbolPath, &start, &end)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !in[snap] || !start.Valid {
			continue
		}
		last := int(start.Int64) + maxSpanLines - 1
		if end.Valid {
			last = min(int(end.Int64), last)
		}
		ev, ok, err := s.codeSpan(ctx, snap, path, int(start.Int64), last, symbolPath)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		keys, _ := matchConcepts(s.concepts, ev.Quote)
		out = append(out, Item{Source: SourceMeaning, Score: (meaningK - rank) * wName, Matched: keys,
			Evidence: ev})
	}
	return fileFirst(out), nil
}

// fileFirst orders the pieces so each file's nearest comes before any second
// piece of a file: the round-robin gives the source a few places, and three
// functions of one screen would take them all from the next file.
func fileFirst(list []Item) []Item {
	seen := map[string]bool{}
	var first, rest []Item
	for _, it := range list {
		k := it.Evidence.Locator.SnapshotID + ":" + it.Evidence.Locator.Path
		if seen[k] {
			rest = append(rest, it)
			continue
		}
		seen[k] = true
		first = append(first, it)
	}
	out := append(first, rest...)
	for i := range out {
		out[i].Score = (len(out) - i) * wName // nearest first: the round-robin takes them in this order
	}
	return out
}

// meaningStartsMax is how many start points the code nearest the question
// adds to those the model picks among (rerankFlow).
const meaningStartsMax = 3

// reachingSeeds finds the APIs whose chains run through code (a test sets it).
var reachingSeeds = flow.ReachingSeeds

// meaningStarts are the APIs whose chains run through the pieces nearest the
// question by meaning (flow.ReachingSeeds), traced, leaving out the ones
// already ranked: a question's words may name none of its feature's paths
// (보호자 번호로 걸어도 is the phone call's webhook), the pieces its meaning
// finds still lead to them. The model weighs them with the ranked ones; they
// do not change the order alone.
func (s searcher) meaningStarts(ctx context.Context, bySource map[string][]Item, best *traced, others []traced) ([]traced, error) {
	list := bySource[SourceMeaning]
	if len(list) == 0 || best == nil {
		return nil, nil
	}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for name, id := range snaps {
		names[id] = name
	}
	var keys []string
	for _, it := range list {
		l := it.Evidence.Locator
		name := names[l.SnapshotID]
		if it.Evidence.Kind != evidence.KindCodeSpan || name == "" {
			continue
		}
		k := name + ":" + l.Path
		if l.Symbol != "" {
			k += "#" + l.Symbol
		}
		keys = append(keys, k)
	}
	seeds, err := reachingSeeds(ctx, s.db, keys, meaningStartsMax*2)
	if err != nil || len(seeds) == 0 {
		return nil, err
	}
	have := map[string]bool{best.key: true}
	for _, o := range others {
		have[o.key] = true
	}
	mounts, err := flow.RouteMounts(ctx, s.db)
	if err != nil {
		return nil, err
	}
	var out []traced
	for _, sd := range seeds {
		key := seedKey(sd)
		if have[key] || len(out) == meaningStartsMax {
			continue
		}
		tr, err := flow.TraceFeature(ctx, s.db, "", key, flowDepth)
		if errors.Is(err, flow.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(tr.Steps) < 2 {
			continue
		}
		out = append(out, traced{seed: sd, key: key, tr: tr, stores: best.stores, bare: best.bare, path: mounted(sd.Label, mounts[key]),
			overlap: 1}) // it runs through a piece the meaning source found
	}
	return out, nil
}
