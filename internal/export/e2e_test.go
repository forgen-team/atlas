//go:build punisher

package export

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// TestE2ERealPunisher runs against a real punisher (standalone) when
// ATLAS_E2E_PUNISHER_URL is set, keeping the atlas data in ATLAS_E2E_DATA_DIR
// (workspace "e2e") so the CLI can be run on it afterwards:
// export → the card is in punisher's GET /v1/cards → the code changes,
// the card goes needs_recheck → the workspace job runner PATCHes → stale.
func TestE2ERealPunisher(t *testing.T) {
	base, dataDir := os.Getenv("ATLAS_E2E_PUNISHER_URL"), os.Getenv("ATLAS_E2E_DATA_DIR")
	if base == "" || dataDir == "" {
		t.Skip("ATLAS_E2E_PUNISHER_URL and ATLAS_E2E_DATA_DIR not set")
	}
	app, err := store.Open(filepath.Join(dataDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dataDir, app, map[string]jobs.Handler{StaleJobKind: StaleJob, cards.ReanchorJobKind: cards.ReanchorJob}, 1)
	defer m.Close()
	info, err := m.Create(ctx, "e2e")
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureOn(t, w.DB(), w.ID)
	if err := SetSetting(ctx, w.DB(), SettingPunisherURL, base); err != nil {
		t.Fatal(err)
	}
	tg, err := ResolveTarget(ctx, w.DB())
	if err != nil {
		t.Fatal(err)
	}
	ext := ExternalID(f.card.ID)
	for i, want := range []Result{{Sent: 1}, {Unchanged: 1}} {
		res, err := ExportAll(ctx, w.DB(), tg)
		if err != nil || res.Sent != want.Sent || res.Unchanged != want.Unchanged || len(res.Failed) != 0 {
			t.Fatalf("export %d = %+v (%v)", i+1, res, err)
		}
	}
	got := punisherCards(t, base, ext)
	if len(got) != 1 || got[0].Stale || got[0].SourceKind != "external" {
		t.Fatalf("punisher cards after export = %+v", got)
	}
	t.Logf("punisher card %s: %q / %q (%s)", got[0].ID, got[0].Question, got[0].Answer, got[0].SourceURL)

	f.changeCode(t)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if got = punisherCards(t, base, ext); len(got) == 1 && got[0].Stale {
			t.Logf("punisher card %s stale=%v after needs_recheck", got[0].ID, got[0].Stale)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("punisher card did not become stale: %+v", got)
}

type punisherCard struct {
	ID, SourceKind, ExternalID, SourceURL, Question, Answer string
	Stale                                                   bool
}

func punisherCards(t *testing.T, base, externalID string) []punisherCard {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+"/v1/cards", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Cards []punisherCard }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	var out []punisherCard
	for _, c := range body.Cards {
		if c.ExternalID == externalID {
			out = append(out, c)
		}
	}
	return out
}
