package httpapi

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// R7 N17: choosing a provider for the first time over the API (no point list)
// leaves the Opus tasks off, like the settings screen — except L7 (영향 설명),
// which answers the 변경 영향 question (2026-12-09); the consent preview names
// every Opus task that is on.
func TestLLMSettingsOpusOffOnFirstProvider(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	defer m.Close()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	llmSecrets = func(*sql.DB) (*secrets.Store, error) {
		return &secrets.Store{DataDir: dir, Getenv: func(string) string { return "" }}, nil
	}
	t.Cleanup(func() { llmSecrets = secretStore })
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ATLAS_LLM_CLAUDE_BIN", filepath.Join(dir, "no-claude"))
	h := NewRouter(RouterDependencies{Store: app, Workspaces: m})
	base := "/v1/workspaces/" + info.ID

	enabled := func() map[string]bool {
		var v llmSettingsView
		if code := send(t, h, "GET", base+"/settings/llm", "", &v); code != 200 {
			t.Fatalf("get: %d", code)
		}
		out := map[string]bool{}
		for _, p := range v.Points {
			out[string(p.Point)] = p.Enabled
		}
		return out
	}
	put := func(body string) {
		t.Helper()
		if code := send(t, h, "PUT", base+"/settings/llm", body, nil); code != 200 {
			t.Fatalf("put %s: %d", body, code)
		}
	}
	costly := func() []string {
		var pv struct {
			CostlyPoints []struct{ Point, Model string } `json:"costlyPoints"`
		}
		if code := send(t, h, "POST", base+"/egress/preview", `{"point":"L8"}`, &pv); code != 200 {
			t.Fatalf("preview: %d", code)
		}
		names := []string{}
		for _, c := range pv.CostlyPoints {
			names = append(names, c.Point)
		}
		return names
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	// before any provider is chosen nothing sends, so no Opus task is listed
	if got := costly(); !same(got) {
		t.Fatalf("provider none lists %v", got)
	}

	// first choice, no point list: L6 (Opus) off, L7 (Opus, 영향 설명) and the rest on
	put(`{"provider":"claudecli"}`)
	on := enabled()
	for _, p := range []string{"L1", "L2", "L3", "L4", "L5", "L8", "L9", "L10"} {
		if !on[p] {
			t.Errorf("%s should stay on: %v", p, on)
		}
	}
	if on["L6"] || !on["L7"] {
		t.Fatalf("after the first choice want L6 off, L7 on: %v", on)
	}
	if got := costly(); !same(got, "L7") {
		t.Fatalf("preview lists %v, want [L7]", got)
	}

	// a client that turns L6 on itself keeps it; L7 stays as saved (not the first choice any more)
	put(`{"provider":"claudecli","points":[{"point":"L6","enabled":true}]}`)
	on = enabled()
	if !on["L6"] || !on["L7"] {
		t.Fatalf("L6 set by the client, L7 untouched: %v", on)
	}
	if got := costly(); !same(got, "L6", "L7") {
		t.Fatalf("preview lists %v, want [L6 L7]", got)
	}

	// back to none, then a first choice again: L7 on, L6 off
	put(`{"provider":"none"}`)
	put(`{"provider":"anthropic","points":[{"point":"L7","enabled":true}]}`)
	on = enabled()
	if on["L6"] || !on["L7"] {
		t.Fatalf("second first-choice: %v", on)
	}
	if got := costly(); !same(got, "L7") {
		t.Fatalf("preview lists %v, want [L7]", got)
	}

	// an environment off-switch removes it from the list
	t.Setenv("ATLAS_LLM_PROVIDER_L7", "none")
	if got := costly(); !same(got) {
		t.Fatalf("L7 off by the environment but listed: %v", got)
	}
}
