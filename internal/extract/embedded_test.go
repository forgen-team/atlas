package extract_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	. "github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestEmbeddedSubmoduleResolvesInPlace: when no source holds libs/shared,
// the snapshot embeds its files and the app's imports and calls into it
// resolve inside the same snapshot (ERP: desk routes import their request
// schemas from the internal-erp-utilities submodule).
func TestEmbeddedSubmoduleResolvesInPlace(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	shared, app := filepath.Join(root, "shared"), filepath.Join(root, "app")
	newRepo(t, shared, sharedFiles)
	gitRun(t, shared, "commit", "-q", "-m", "init")
	files := map[string]string{}
	for k, v := range appFiles {
		if k != ".gitmodules" {
			files[k] = v
		}
	}
	newRepo(t, app, files)
	gitRun(t, app, "-c", "protocol.file.allow=always", "submodule", "add", "-q", shared, "libs/shared")
	gitRun(t, app, "commit", "-q", "-m", "init")

	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	src, _, err := git.Register(ctx, db, "ws", app)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Submodules) != 1 || !snap.Submodules[0].Embedded {
		t.Fatalf("submodules = %+v, want libs/shared embedded", snap.Submodules)
	}
	res, err := Run(ctx, db, snap.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imports.Unresolved != 0 || res.Imports.Submodule != 0 {
		t.Errorf("imports: %+v, want all resolved in place", res.Imports)
	}
	edges := `SELECT e.kind, e.certainty, ff.path, COALESCE(fs.symbol_path,'-'), tf.path, COALESCE(ts.symbol_path,'-')
		FROM edges e JOIN files ff ON ff.id = e.from_file LEFT JOIN files tf ON tf.id = e.to_file
		LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol`
	contains(t, "edges", query(t, db, edges),
		"import | static | packages/web/src/pages/UserPage.vue | - | libs/shared/src/format.ts | -",
		"call_resolved | static | packages/web/src/pages/UserPage.vue | - | libs/shared/src/format.ts | libs/shared/src/format.ts#format",
	)
}
