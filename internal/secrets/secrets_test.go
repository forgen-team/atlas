package secrets

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

func openWS(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background(), wsmig.Files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

func TestSealedRoundTripAndNoPlaintext(t *testing.T) {
	ctx := context.Background()
	db := openWS(t)
	dir := t.TempDir()
	s := &Store{DataDir: dir, Getenv: func(string) string { return "" }}
	c, err := s.Save(ctx, db, "jira", "회사 Jira", "ATATT-super-secret-1234", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Storage != FileSealed || c.Hint != "…1234" {
		t.Fatalf("credential = %+v", c)
	}
	var ref string
	if err := db.QueryRow(`SELECT ref FROM credentials WHERE id=?`, c.ID).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ref, "super-secret") {
		t.Fatal("plaintext secret in DB")
	}
	got, err := s.Resolve(ctx, db, c.ID)
	if err != nil || got != "ATATT-super-secret-1234" {
		t.Fatalf("resolve = %q, %v", got, err)
	}
	info, err := os.Stat(filepath.Join(dir, "master.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("master.key mode = %v, %v", info, err)
	}
	// A different master key cannot open it.
	other := &Store{DataDir: t.TempDir(), Getenv: func(string) string { return "" }}
	if _, err := other.Resolve(ctx, db, c.ID); err == nil {
		t.Fatal("opened with the wrong key")
	}
}

func TestEnvReference(t *testing.T) {
	ctx := context.Background()
	db := openWS(t)
	s := &Store{DataDir: t.TempDir(), Getenv: func(k string) string {
		if k == "BB_TOKEN" {
			return "token-from-env-9876"
		}
		return ""
	}}
	c, err := s.Save(ctx, db, "bitbucket", "bb", "", "BB_TOKEN")
	if err != nil || c.Storage != Env || c.Hint != "…9876" {
		t.Fatalf("save = %+v, %v", c, err)
	}
	if got, err := s.Resolve(ctx, db, c.ID); err != nil || got != "token-from-env-9876" {
		t.Fatalf("resolve = %q, %v", got, err)
	}
}

func TestMasterKeyFromEnvValidated(t *testing.T) {
	s := &Store{DataDir: t.TempDir(), Getenv: func(k string) string { return "short" }}
	if _, err := s.seal("x"); err == nil {
		t.Fatal("want invalid key error")
	}
}
