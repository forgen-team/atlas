//go:build !witems

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
)

// TestPublicBuildHasNoWitems: without the witems tag there are no Witems
// commands, no Witems app mode and no word of Witems in the usage.
func TestPublicBuildHasNoWitems(t *testing.T) {
	for _, name := range []string{"collector", "publish"} {
		if isCLI([]string{name}) {
			t.Errorf("command %q in a build without the witems tag", name)
		}
	}
	if u := usageText(); strings.Contains(strings.ToLower(u), "witems") || strings.Contains(u, "collector") {
		t.Errorf("usage mentions Witems:\n%s", u)
	}
	if witemsApp != nil || standaloneLink != nil {
		t.Fatal("Witems hooks set in a build without the witems tag")
	}
	cfg := config.Config{Witems: config.Witems{Enabled: true}}
	if err := run(cfg); !errors.Is(err, errNoAppMode) {
		t.Fatalf("ATLAS_MODE=witems: %v, want errNoAppMode", err)
	}
}
