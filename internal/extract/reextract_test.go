package extract

import (
	"context"
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
)

// TestReextractWorkspace re-extracts the latest done snapshot of every
// enabled source of a workspace database copy with this build (before/after
// measurements of extractor changes; never point it at the original).
//
//	ATLAS_REEXTRACT_DB=<workspace .db copy> go test -run TestReextractWorkspace -v -timeout 60m ./internal/extract
func TestReextractWorkspace(t *testing.T) {
	path := os.Getenv("ATLAS_REEXTRACT_DB")
	if path == "" {
		t.Skip("set ATLAS_REEXTRACT_DB to a workspace database copy")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	rows, err := st.DB().QueryContext(ctx, `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.enabled = 1 AND s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id
		AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1) AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
		ORDER BY s.id`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		res, err := Run(ctx, st.DB(), id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		t.Logf("%s %s files=%d calls=%+v http=%d edges=%v %dms", id, res.SourceName, res.Files, res.Calls, res.HTTPCalls, res.Edges, res.DurationMS)
	}
}
