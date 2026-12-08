//go:build witems

package collector

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestDisconnect: [연결 끊기] drops the token (the address and roots stay),
// Load answers ErrDisconnected (also ErrNoConfig), the plan owns no workspace
// any more, a second call changes nothing, and --setup's Save connects again.
func TestDisconnect(t *testing.T) {
	dir := t.TempDir()
	if err := Disconnect(dir, "2026-11-27T00:00:00.000Z"); err != nil {
		t.Fatalf("no collector.json: %v", err)
	}
	if _, err := os.Stat(Path(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disconnect made a collector.json: %v", err)
	}
	cfg := Config{Target: "https://witems.example.com/apps-api/atlas", Token: testToken, Roots: []string{"~/work"}}
	if err := Save(Path(dir), cfg); err != nil {
		t.Fatal(err)
	}
	if err := SaveManaged(dir, Managed{At: "x", Workspaces: []ManagedTarget{{WorkspaceID: "ws1", Name: "shop"}}}); err != nil {
		t.Fatal(err)
	}
	if PlanWorkspaces(dir) != 1 || ManagedFor(dir, "ws1") == "" {
		t.Fatal("plan before")
	}
	if err := Disconnect(dir, "2026-11-27T01:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(Path(dir))
	if strings.Contains(string(raw), testToken) || !strings.Contains(string(raw), "witems.example.com") || !strings.Contains(string(raw), "~/work") {
		t.Fatalf("collector.json after disconnect: %s", raw)
	}
	if st, err := os.Stat(Path(dir)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("permissions %v %v", st, err)
	}
	_, err := Load(Path(dir))
	if !errors.Is(err, ErrDisconnected) || !errors.Is(err, ErrNoConfig) || !strings.Contains(err.Error(), "--setup") {
		t.Fatalf("load after disconnect: %v", err)
	}
	if PlanWorkspaces(dir) != 0 || ManagedFor(dir, "ws1") != "" {
		t.Fatal("the plan still owns a workspace")
	}
	if err := Disconnect(dir, "2026-11-27T02:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	if raw2, _ := os.ReadFile(Path(dir)); string(raw2) != string(raw) {
		t.Fatalf("second disconnect changed the file: %s", raw2)
	}
	if err := Save(Path(dir), cfg); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(Path(dir)); err != nil || c.Token != testToken {
		t.Fatalf("connect again: %+v %v", c, err)
	}
}

// TestDismissHint: the 오늘 hint stays closed; the first time is kept.
func TestDismissHint(t *testing.T) {
	dir := t.TempDir()
	if LoadPrefs(dir).HintDismissedAt != "" {
		t.Fatal("closed before closing")
	}
	if err := DismissHint(dir, "a"); err != nil {
		t.Fatal(err)
	}
	if err := DismissHint(dir, "b"); err != nil {
		t.Fatal(err)
	}
	if got := LoadPrefs(dir).HintDismissedAt; got != "a" {
		t.Fatalf("dismissed at %q", got)
	}
	if err := os.WriteFile(PrefsPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if LoadPrefs(dir).HintDismissedAt != "" {
		t.Fatal("a broken file reads as closed")
	}
}
