package embed

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
)

// Result is what Index did.
type Result struct {
	Embedded  int           `json:"embedded"`
	Removed   int           `json:"removed"`   // rows of pieces no longer in the latest snapshots (or of another model)
	Remaining int           `json:"remaining"` // pieces left for the next run (the time budget ran out)
	Took      time.Duration `json:"took"`
}

// piece is one code piece to embed.
type piece struct {
	sourceID, source, path, symbolPath, spanHash, contentHash string
	start, end                                                int
}

// Index embeds the pieces of the latest snapshots that have no embedding
// for this model yet and removes the rows no piece has any more. It stops
// at budget (0 = no limit) after a whole batch; each batch is committed, so
// a later run goes on where this one stopped. ErrUnavailable when the
// server does not answer.
func Index(ctx context.Context, db *sql.DB, c Config, budget time.Duration) (Result, error) {
	start := time.Now()
	var res Result
	if err := c.probe(ctx); err != nil {
		return res, err
	}
	snaps, in, err := latest(ctx, db)
	if err != nil || len(snaps) == 0 {
		return res, err
	}
	n, err := removeStale(ctx, db, c.key(), snaps, in)
	if err != nil {
		return res, err
	}
	res.Removed = n
	todo, err := missing(ctx, db, c.key(), snaps, in)
	if err != nil {
		return res, err
	}
	var file string
	var lines []string
	for i := 0; i < len(todo); i += batchSize {
		if budget > 0 && i > 0 && time.Since(start) > budget { // at least one batch a run
			res.Remaining = len(todo) - i
			break
		}
		batch := todo[i:min(i+batchSize, len(todo))]
		texts := make([]string, len(batch))
		for j, p := range batch {
			if p.contentHash != file {
				var content string
				if err := db.QueryRowContext(ctx, `SELECT content FROM file_blobs WHERE content_hash = ?`, p.contentHash).Scan(&content); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return res, fmt.Errorf("embed: file %s: %w", p.path, err)
				}
				file, lines = p.contentHash, strings.Split(content, "\n")
			}
			texts[j] = pieceText(p, lines)
		}
		vecs, err := c.embed(ctx, texts)
		if err != nil {
			return res, err
		}
		if err := store(ctx, db, c.key(), batch, vecs); err != nil {
			return res, err
		}
		res.Embedded += len(batch)
	}
	res.Took = time.Since(start)
	return res, nil
}

// pieceText is what is embedded: where the piece is, its name, its first lines.
func pieceText(p piece, lines []string) string {
	s := max(p.start-1, 0)
	e := min(max(p.end, s+1), s+bodyLines, len(lines))
	body := ""
	if s < e {
		body = strings.Join(lines[s:e], "\n")
	}
	t := p.source + "/" + p.path + "\n" + p.symbolPath + "\n" + body
	n := 0
	for i := range t { // cut at maxChars characters, not bytes
		if n == maxChars {
			return t[:i]
		}
		n++
	}
	return t
}

// latest lists the latest extracted snapshot of each enabled source, as
// query arguments and their placeholders.
func latest(ctx context.Context, db *sql.DB) ([]any, string, error) {
	rows, err := db.QueryContext(ctx, extract.LatestCodeSnapshots)
	if err != nil {
		return nil, "", fmt.Errorf("embed: latest snapshots: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, "", err
		}
		out = append(out, id)
	}
	return out, strings.TrimSuffix(strings.Repeat("?,", len(out)), ","), rows.Err()
}

// pieceRows selects the pieces of the latest snapshots (snapshot ids, then the kinds).
func pieceRows(in string) string {
	return `FROM symbols s JOIN files f ON f.id = s.file_id JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE f.snapshot_id IN (` + in + `) AND f.excluded_reason IS NULL
		AND s.kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
}

func pieceArgs(snaps []any) []any {
	args := append([]any{}, snaps...)
	for _, k := range kinds {
		args = append(args, k)
	}
	return args
}

func missing(ctx context.Context, db *sql.DB, model string, snaps []any, in string) ([]piece, error) {
	q := `SELECT sn.source_id, src.name, f.path, s.symbol_path, s.span_hash, f.content_hash, COALESCE(s.start_line, 0), COALESCE(s.end_line, 0) ` +
		strings.Replace(pieceRows(in), "WHERE", "JOIN sources src ON src.id = sn.source_id WHERE", 1) +
		` AND NOT EXISTS (SELECT 1 FROM symbol_embeddings e WHERE e.source_id = sn.source_id AND e.symbol_path = s.symbol_path
			AND e.span_hash = s.span_hash AND e.model = ?)
		ORDER BY src.name, f.path, s.start_line, s.symbol_path`
	rows, err := db.QueryContext(ctx, q, append(pieceArgs(snaps), model)...)
	if err != nil {
		return nil, fmt.Errorf("embed: pieces: %w", err)
	}
	defer rows.Close()
	var out []piece
	seen := map[string]bool{}
	for rows.Next() {
		var p piece
		if err := rows.Scan(&p.sourceID, &p.source, &p.path, &p.symbolPath, &p.spanHash, &p.contentHash, &p.start, &p.end); err != nil {
			return nil, err
		}
		k := p.sourceID + "\x00" + p.symbolPath + "\x00" + p.spanHash
		if filerole.IsTest(p.path) || seen[k] {
			continue // tests answer "what tests this", not "what does this"; one row per key
		}
		seen[k] = true
		out = append(out, p)
	}
	return out, rows.Err()
}

// removeStale deletes the rows of another model and of pieces no latest
// snapshot has.
func removeStale(ctx context.Context, db *sql.DB, model string, snaps []any, in string) (int, error) {
	q := `DELETE FROM symbol_embeddings WHERE model <> ? OR NOT EXISTS (SELECT 1 ` + pieceRows(in) +
		` AND sn.source_id = symbol_embeddings.source_id AND s.symbol_path = symbol_embeddings.symbol_path AND s.span_hash = symbol_embeddings.span_hash)`
	r, err := db.ExecContext(ctx, q, append([]any{model}, pieceArgs(snaps)...)...)
	if err != nil {
		return 0, fmt.Errorf("embed: remove stale: %w", err)
	}
	n, err := r.RowsAffected()
	return int(n), err
}

func store(ctx context.Context, db *sql.DB, model string, batch []piece, vecs [][]float32) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // after Commit it is a no-op
	st, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO symbol_embeddings (source_id, symbol_path, span_hash, model, dim, scale, vec) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, p := range batch {
		scale, q := quantize(vecs[i])
		if _, err := st.ExecContext(ctx, p.sourceID, p.symbolPath, p.spanHash, model, len(q), scale, q); err != nil {
			return fmt.Errorf("embed: store: %w", err)
		}
	}
	return tx.Commit()
}
