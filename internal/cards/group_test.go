package cards

import "testing"

// TestCurrentSnapshotGroupSkipsDisabled: a source turned off is not part of
// the current code state, so answers and cards do not quote it.
func TestCurrentSnapshotGroupSkipsDisabled(t *testing.T) {
	db := openDB(t)
	on := addSource(t, db, "git", "on")
	off := addSource(t, db, "git", "off")
	snOn := putSnapshot(t, db, on, "aaaaaaa", map[string]string{"a.ts": "export const a = 1\n"}, nil)
	putSnapshot(t, db, off, "bbbbbbb", map[string]string{"b.ts": "export const b = 1\n"}, nil)
	mustExec(t, db, `UPDATE sources SET enabled = 0 WHERE id = ?`, off)
	got, err := CurrentSnapshotGroup(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got != snOn {
		t.Errorf("group = %q, want only the enabled source's %q", got, snOn)
	}
}
