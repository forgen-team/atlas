package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/config"
)

// noDBArgs are invocations that need no database: help, version and usage
// errors. Each must leave the data folder exactly as it was.
func noDBArgs() [][]string {
	out := [][]string{{"-h"}, {"--help"}, {"help"}, {"version"}, {"--version"}, {"no-such-command"}, {"mcp", "--no-such-flag"}}
	names := make([]string, 0, len(cliCommands))
	for n := range cliCommands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, []string{n, "-h"}, []string{n, "--help"}, []string{n, "x", "-h"},
			[]string{n, "x", "y", "z", "--no-such-flag"})
	}
	return out
}

// TestHelpAndUsageErrorsLeaveDataFolderAlone runs the real binary: atlas -h
// used to create and migrate atlas.db in the (default) data folder.
func TestHelpAndUsageErrorsLeaveDataFolderAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "atlas")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	run := func(dataDir string, args []string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "ATLAS_DATA_DIR="+dataDir, "ATLAS_LLM_PROVIDER=none", "ATLAS_LLM_CLAUDE_BIN=/usr/bin/false", "ATLAS_OPEN_BROWSER=false")
		out, _ := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("atlas %v did not exit:\n%s", args, out)
		}
	}

	t.Run("missing folder stays missing", func(t *testing.T) {
		for _, args := range noDBArgs() {
			dir := filepath.Join(t.TempDir(), "data")
			run(dir, args)
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("atlas %v created the data folder (%v)", args, err)
			}
		}
	})

	t.Run("existing atlas.db untouched", func(t *testing.T) {
		dir := t.TempDir()
		app, err := openApp(config.Config{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		before := snapshotDir(t, dir)
		time.Sleep(20 * time.Millisecond) // a write would now show a later mtime
		for _, args := range noDBArgs() {
			run(dir, args)
			if after := snapshotDir(t, dir); !equalSnap(before, after) {
				t.Fatalf("atlas %v changed the data folder:\nbefore %v\nafter  %v", args, before, after)
			}
		}
	})
}

func snapshotDir(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	snap := map[string]time.Time{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		snap[p] = info.ModTime()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func equalSnap(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !w.Equal(v) {
			return false
		}
	}
	return true
}
