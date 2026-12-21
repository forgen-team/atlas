package flow

import (
	"database/sql"
	"testing"
)

// Forget lets go of every index built from one database (both noise
// variants, full and light) and keeps the others.
func TestForgetDropsOnlyThatDatabase(t *testing.T) {
	old, other := new(sql.DB), new(sql.DB)
	cache.Lock()
	for _, db := range []*sql.DB{old, other} {
		for _, noise := range []bool{true, false} {
			cache.byDB[slot{db, noise}] = &index{key: "k"}
			cache.light[slot{db, noise}] = &index{key: "k"}
		}
	}
	cache.Unlock()
	t.Cleanup(func() { Forget(other) })
	Forget(old)
	cache.Lock()
	defer cache.Unlock()
	for _, noise := range []bool{true, false} {
		if cache.byDB[slot{old, noise}] != nil || cache.light[slot{old, noise}] != nil {
			t.Fatalf("an index of the closed database is still kept (noise=%v)", noise)
		}
		if cache.byDB[slot{other, noise}] == nil || cache.light[slot{other, noise}] == nil {
			t.Fatalf("another database's index was dropped (noise=%v)", noise)
		}
	}
}
