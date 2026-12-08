package httpapi

import (
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: they check the Korean 오늘
// words word for word. TestTodayEnglish checks the English default.
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

func withLang(t *testing.T, l i18n.Lang) {
	t.Helper()
	before := i18n.Current()
	i18n.SetLang(l)
	t.Cleanup(func() { i18n.SetLang(before) })
}
