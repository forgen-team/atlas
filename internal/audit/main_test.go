package audit

import (
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: they check the Korean words of
// the report word for word. TestEnglishReportHasNoHangul checks English.
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}
