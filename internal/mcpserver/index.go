package mcpserver

import (
	"context"
	"fmt"

	"github.com/forgen-team/atlas/internal/extract"
)

// indexedSource says which commit of one code source the answer is read
// from, so a caller can tell whether the index is behind its own checkout.
type indexedSource struct {
	Source string `json:"source"`
	Commit string `json:"commit"`
	// CommittedAt is the commit time of that commit (git committer date).
	CommittedAt string `json:"committedAt,omitempty"`
	// SnapshotAt is when atlas pinned the commit (the snapshot).
	SnapshotAt string `json:"snapshotAt,omitempty"`
	// IndexedAt is when the code index (extract) of that snapshot finished,
	// with this atlas's extract version. Empty: the snapshot has no current
	// index yet, so code, API and table results leave this source out.
	IndexedAt string `json:"indexedAt,omitempty"`
}

// indexedSources lists, per source, its latest done snapshot (the one the
// code results are read from), by source name. Read on every answer: the
// atlas app may collect again while the server runs.
func (h *wsHandle) indexedSources(ctx context.Context) ([]indexedSource, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT src.name, s.commit_sha, COALESCE(s.committed_at, ''), s.taken_at, COALESCE(r.finished_at, '')
		FROM snapshots s JOIN sources src ON src.id = s.source_id
		LEFT JOIN extract_runs r ON r.snapshot_id = s.id AND r.version = ?
		WHERE s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
			WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)
		ORDER BY src.name, src.id`, extract.Version)
	if err != nil {
		return nil, fmt.Errorf("read index status: %w", err)
	}
	defer rows.Close()
	var out []indexedSource
	for rows.Next() {
		var x indexedSource
		if err := rows.Scan(&x.Source, &x.Commit, &x.CommittedAt, &x.SnapshotAt, &x.IndexedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
