package policy

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"sort"
	"strings"
)

// snap is the latest done snapshot of one enabled source.
type snap struct {
	id, sourceID, source, commit string
}

func latestSnapshots(ctx context.Context, db *sql.DB) ([]snap, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.source_id, src.name, s.commit_sha FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.enabled = 1 AND s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
		WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)
		ORDER BY src.name`)
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
	}
	defer rows.Close()
	var out []snap
	for rows.Next() {
		var s snap
		if err := rows.Scan(&s.id, &s.sourceID, &s.source, &s.commit); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// fileRow is one stored, non-excluded file of a snapshot.
type fileRow struct {
	id         int64
	path, hash string
}

var codeExts = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true, ".vue": true}

func isCode(p string) bool { return codeExts[strings.ToLower(path.Ext(p))] }

func isMarkdown(p string) bool {
	e := strings.ToLower(path.Ext(p))
	return e == ".md" || e == ".mdx" || e == ".markdown"
}

// listFiles returns the code and markdown files of a snapshot.
func listFiles(ctx context.Context, db *sql.DB, snapshotID string) (code, docs []fileRow, err error) {
	rows, err := db.QueryContext(ctx, `SELECT id, path, content_hash FROM files WHERE snapshot_id = ? AND excluded_reason IS NULL ORDER BY path`, snapshotID)
	if err != nil {
		return nil, nil, fmt.Errorf("list files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path, &f.hash); err != nil {
			return nil, nil, err
		}
		switch {
		case isCode(f.path):
			code = append(code, f)
		case isMarkdown(f.path):
			docs = append(docs, f)
		}
	}
	return code, docs, rows.Err()
}

// readContents returns content_hash → content for files.
func readContents(ctx context.Context, db *sql.DB, files []fileRow) (map[string]string, error) {
	out := map[string]string{}
	const chunk = 400
	for i := 0; i < len(files); i += chunk {
		part := files[i:min(i+chunk, len(files))]
		args := make([]any, 0, len(part))
		seen := map[string]bool{}
		for _, f := range part {
			if !seen[f.hash] {
				seen[f.hash] = true
				args = append(args, f.hash)
			}
		}
		q := `SELECT content_hash, content FROM file_blobs WHERE content_hash IN (?` + strings.Repeat(",?", len(args)-1) + `)`
		if err := scanPairs(ctx, db, q, args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func scanPairs(ctx context.Context, db *sql.DB, q string, args []any, out map[string]string) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("read contents: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return err
		}
		out[k] = v
	}
	return rows.Err()
}

// symRow is one symbol of a snapshot.
type symRow struct {
	id         int64
	path       string
	start, end int
}

// symbolIndex finds the innermost symbol covering a line of a file.
type symbolIndex map[string][]symRow // file path → symbols sorted by start

func loadSymbols(ctx context.Context, db *sql.DB, snapshotID string) (symbolIndex, error) {
	rows, err := db.QueryContext(ctx, `SELECT y.id, f.path, y.symbol_path, COALESCE(y.start_line,0), COALESCE(y.end_line,0)
		FROM symbols y JOIN files f ON f.id = y.file_id WHERE f.snapshot_id = ? AND y.kind != 'component'`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("load symbols: %w", err)
	}
	defer rows.Close()
	idx := symbolIndex{}
	for rows.Next() {
		var s symRow
		var file string
		if err := rows.Scan(&s.id, &file, &s.path, &s.start, &s.end); err != nil {
			return nil, err
		}
		idx[file] = append(idx[file], s)
	}
	for _, list := range idx {
		sort.Slice(list, func(a, b int) bool { return list[a].start < list[b].start })
	}
	return idx, rows.Err()
}

// at returns the innermost symbol of file covering line.
func (x symbolIndex) at(file string, line int) (symRow, bool) {
	var best symRow
	found := false
	for _, s := range x[file] {
		if s.start > line {
			break
		}
		if s.end >= line && (!found || s.end-s.start < best.end-best.start) {
			best, found = s, true
		}
	}
	return best, found
}

// loadChurn returns "sourceID:path" → commits that changed the file in 365 days.
func loadChurn(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT subject_id, value FROM metrics WHERE name = 'churn' AND subject_kind = 'file' AND window = '365d'`)
	if err != nil {
		return nil, fmt.Errorf("load churn: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var v float64
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = int(v)
	}
	return out, rows.Err()
}
