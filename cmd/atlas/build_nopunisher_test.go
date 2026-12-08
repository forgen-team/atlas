//go:build !punisher

package main

import (
	"strings"
	"testing"
)

// TestPublicBuildHasNoPunisher: without the punisher tag there is no
// export-cards command and no punisher in the usage.
func TestPublicBuildHasNoPunisher(t *testing.T) {
	if isCLI([]string{"export-cards"}) {
		t.Error("export-cards in a build without the punisher tag")
	}
	if u := usageText(); strings.Contains(u, "punisher") {
		t.Errorf("usage mentions punisher:\n%s", u)
	}
	if _, ok := jobFactories["export_stale"]; ok {
		t.Error("export_stale job registered without the punisher tag")
	}
}
