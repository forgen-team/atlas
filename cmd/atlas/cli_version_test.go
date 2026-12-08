package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
)

// `atlas version` is a command and prints what `atlas -version` prints
// (oss-r6 S12), without creating atlas.db.
func TestVersionCommand(t *testing.T) {
	old := version
	version = "v9.8.7"
	t.Cleanup(func() { version = old })
	cfg := config.Config{DataDir: t.TempDir()}
	if !isCLI([]string{"version"}) {
		t.Fatal("version is not a command")
	}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"version"}, &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), versionLine()+"\n"; got != want || want != "atlas v9.8.7\n" {
		t.Errorf("version: got %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "atlas.db")); !os.IsNotExist(err) {
		t.Errorf("version opened atlas.db: %v", err)
	}
	if err := runCLI(cfg, []string{"version", "x"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Errorf("version with an argument: %v", err)
	}
}
