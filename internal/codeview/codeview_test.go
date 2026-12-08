package codeview_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/codeview"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/migrations/workspace"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(context.Background(), workspace.Files); err != nil {
		t.Fatal(err)
	}
	return s.DB()
}

func TestRecordUpdatesSameTarget(t *testing.T) {
	ctx, db := context.Background(), openDB(t)
	t0 := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	must(t, codeview.Record(ctx, db, "component", "c1", "orbit-api/payment", t0))
	must(t, codeview.Record(ctx, db, "file", "orbit-api:src/a.ts", "a.ts", t0.Add(time.Minute)))
	must(t, codeview.Record(ctx, db, "component", "c1", "orbit-api/payment2", t0.Add(2*time.Minute)))
	list, err := codeview.List(ctx, db, 10)
	must(t, err)
	if len(list) != 2 || list[0].ID != "c1" || list[0].Name != "orbit-api/payment2" || list[1].Kind != "file" {
		t.Fatalf("list = %+v", list)
	}
}

func TestRecordKeepsMax(t *testing.T) {
	ctx, db := context.Background(), openDB(t)
	t0 := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	for i := range codeview.Max + 5 {
		must(t, codeview.Record(ctx, db, "file", fmt.Sprintf("s:f%d.ts", i), "f", t0.Add(time.Duration(i)*time.Second)))
	}
	var n int
	must(t, db.QueryRow(`SELECT COUNT(*) FROM code_views`).Scan(&n))
	if n != codeview.Max {
		t.Fatalf("rows = %d, want %d", n, codeview.Max)
	}
	list, err := codeview.List(ctx, db, 3)
	must(t, err)
	if len(list) != 3 || list[0].ID != fmt.Sprintf("s:f%d.ts", codeview.Max+4) {
		t.Fatalf("newest = %+v", list)
	}
	var oldest int
	must(t, db.QueryRow(`SELECT COUNT(*) FROM code_views WHERE target_id IN ('s:f0.ts','s:f4.ts')`).Scan(&oldest))
	if oldest != 0 {
		t.Fatalf("oldest rows kept: %d", oldest)
	}
}

func TestRecordRejectsBadInput(t *testing.T) {
	ctx, db := context.Background(), openDB(t)
	for _, c := range [][3]string{{"change", "r1", "x"}, {"file", "", "x"}, {"file", "s:a.ts", "  "}} {
		if err := codeview.Record(ctx, db, c[0], c[1], c[2], time.Now()); !errors.Is(err, codeview.ErrInvalid) {
			t.Errorf("%v: err = %v", c, err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
