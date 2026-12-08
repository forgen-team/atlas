//go:build witems

package main

import (
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

func TestWitemsFallbackKorean(t *testing.T) {
	if i18n.Fallback != i18n.Korean {
		t.Fatalf("the Witems build must default to Korean when no language is set, got %s", i18n.Fallback)
	}
}
