package flow

import (
	"strings"
	"testing"
)

// TestEventSources: the desk's cti-ring.ts is run on 'cti-ring', which
// Ring.process publishes; the callback handed a Ring calls it by name
// (ring.process()), so the way in is reached above the publisher. A test
// publishing the same type is no source; a file no event runs has none.
func TestEventSources(t *testing.T) {
	db := eventFixture(t)
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (78, 'SNAP_SRC_BE', 'src/cti/callback.ts', 'ts', 5, 'h78')`)
	run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES ('h78', ?)`, "import type { Ring } from './ring'\nexport async function onCallback(ring: Ring) {\n  await ring.process()\n}\n")
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (781, 78, 'function', 'onCallback', 'src/cti/callback.ts#onCallback', 2, 4, 1, 'x')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', NULL, 78, NULL, 71, 'import', 'static', 1, '{}')`)
	got, err := EventSources(ctx, db, "shop-backend:src/desk/cti-ring.ts", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	var places []string
	for _, p := range got {
		places = append(places, p.Path+"#"+p.Label+"<"+p.Via)
	}
	want := []string{"src/cti/ring.ts#Ring.process<cti-ring", "src/cti/callback.ts#onCallback<cti-ring"}
	if strings.Join(places, ",") != strings.Join(want, ",") {
		t.Errorf("sources %q, want %q", places, want)
	}
	if got, _ := EventSources(ctx, db, "shop-backend:src/import/sync.ts", 10, nil); len(got) != 0 {
		t.Errorf("no event runs sync.ts: %+v", got)
	}
}
