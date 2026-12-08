//go:build witems

package main

import "github.com/forgen-team/atlas/internal/i18n"

// The Witems container sets no locale; its screens, CLI and AI output stay
// Korean unless ATLAS_LANG or a locale says otherwise.
func init() { i18n.Fallback = i18n.Korean }
