package review

import (
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: the existing tests check the
// Korean screen text word for word (they guard the Korean edition); the
// English text is checked by the *En tests, which switch with withLang.
// No test of this package is parallel (the language is process-wide).
func TestMain(m *testing.M) {
	before := i18n.Current()
	i18n.SetLang(i18n.Korean)
	code := m.Run()
	i18n.SetLang(before)
	os.Exit(code)
}

// withLang switches the screen language for one (non-parallel) test.
func withLang(t *testing.T, l i18n.Lang) {
	t.Helper()
	before := i18n.Current()
	i18n.SetLang(l)
	t.Cleanup(func() { i18n.SetLang(before) })
}
