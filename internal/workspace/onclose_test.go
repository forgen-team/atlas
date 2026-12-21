package workspace

import (
	"context"
	"database/sql"
	"sync"
	"testing"
)

// A closed workspace database is handed to the close hooks (caches keyed by
// it let go): on delete and on the manager closing.
func TestOnCloseGetsTheClosedDatabase(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var closed []*sql.DB
	OnClose(func(db *sql.DB) {
		mu.Lock()
		defer mu.Unlock()
		closed = append(closed, db)
	})
	m, _ := newManager(t)
	for _, name := range []string{"acme", "beta"} {
		if _, err := m.Create(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	a, err := m.Open(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Open(ctx, "beta")
	if err != nil {
		t.Fatal(err)
	}
	adb, bdb := a.DB(), b.DB()
	if err := m.Delete(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(closed) != 1 || closed[0] != adb {
		t.Fatalf("after delete: %d closed, want acme's database", len(closed))
	}
	mu.Unlock()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(closed) != 2 || closed[1] != bdb {
		t.Fatalf("after close: %d closed, want beta's database too", len(closed))
	}
}
