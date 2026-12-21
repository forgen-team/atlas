package embed

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// DefaultK is how many nearest pieces a question gets [추정 — 실험 값: 6과 10 이 같았다].
const DefaultK = 6

// row is one embedded piece of the latest snapshots.
type row struct {
	symbolID int64
	spanHash string
	scale    float64
	vec      []byte
}

// The pieces are read once per set of latest snapshots and row count (a new
// copy or a new run of Index changes one of them), for a few databases.
var (
	cacheMu sync.Mutex
	cache   = map[string][]row{}
	order   []string
)

const cacheSize = 4

// Nearest returns the ids of the k latest-snapshot symbols nearest to the
// question, one per distinct code (copies of a shared module count once).
// Nothing when no piece is embedded; ErrUnavailable when the server does
// not answer.
func Nearest(ctx context.Context, db *sql.DB, c Config, question string, k int) ([]int64, error) {
	if !c.On() || strings.TrimSpace(question) == "" || k <= 0 {
		return nil, nil
	}
	rows, err := load(ctx, db, c.key())
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if err := c.probe(ctx); err != nil {
		return nil, err
	}
	vecs, err := c.embed(ctx, []string{c.queryPrefix() + question})
	if err != nil {
		return nil, err
	}
	q := vecs[0]
	if len(q) != len(rows[0].vec) {
		return nil, fmt.Errorf("embed: question has %d dimensions, the pieces %d", len(q), len(rows[0].vec))
	}
	type scored struct {
		i int
		s float64
	}
	all := make([]scored, len(rows))
	for i, r := range rows {
		all[i] = scored{i, dot(r.scale, r.vec, q)}
	}
	sort.Slice(all, func(a, b int) bool {
		if all[a].s != all[b].s {
			return all[a].s > all[b].s
		}
		return rows[all[a].i].symbolID < rows[all[b].i].symbolID
	})
	var out []int64
	seen := map[string]bool{}
	for _, x := range all {
		r := rows[x.i]
		if seen[r.spanHash] {
			continue
		}
		seen[r.spanHash] = true
		out = append(out, r.symbolID)
		if len(out) == k {
			break
		}
	}
	return out, nil
}

func load(ctx context.Context, db *sql.DB, model string) ([]row, error) {
	snaps, in, err := latest(ctx, db)
	if err != nil || len(snaps) == 0 {
		return nil, err
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbol_embeddings WHERE model = ?`, model).Scan(&n); err != nil {
		return nil, fmt.Errorf("embed: count: %w", err)
	}
	if n == 0 {
		return nil, nil
	}
	ids := make([]string, len(snaps))
	for i, s := range snaps {
		ids[i] = s.(string)
	}
	key := fmt.Sprintf("%s|%d|%s", model, n, strings.Join(ids, ","))
	cacheMu.Lock()
	if r, ok := cache[key]; ok {
		cacheMu.Unlock()
		return r, nil
	}
	cacheMu.Unlock()
	q := `SELECT s.id, s.span_hash, e.scale, e.vec FROM symbols s JOIN files f ON f.id = s.file_id JOIN snapshots sn ON sn.id = f.snapshot_id
		JOIN symbol_embeddings e ON e.source_id = sn.source_id AND e.symbol_path = s.symbol_path AND e.span_hash = s.span_hash AND e.model = ?
		WHERE f.snapshot_id IN (` + in + `) AND f.excluded_reason IS NULL ORDER BY s.id`
	res, err := db.QueryContext(ctx, q, append([]any{model}, snaps...)...)
	if err != nil {
		return nil, fmt.Errorf("embed: load: %w", err)
	}
	defer res.Close()
	var out []row
	for res.Next() {
		var r row
		if err := res.Scan(&r.symbolID, &r.spanHash, &r.scale, &r.vec); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := res.Err(); err != nil {
		return nil, err
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if _, ok := cache[key]; !ok {
		cache[key] = out
		order = append(order, key)
		if len(order) > cacheSize {
			delete(cache, order[0])
			order = order[1:]
		}
	}
	return out, nil
}
