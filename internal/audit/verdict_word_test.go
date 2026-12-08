package audit

import (
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestVerdictWordEn: audit texts show on the evaluation screen, so they call a
// person's decision a "verdict" like internal/eval does — no form of judge (#139 qa).
func TestVerdictWordEn(t *testing.T) {
	banned := regexp.MustCompile(`(?i)\bjudg`)
	n := 0
	for _, key := range i18n.Keys() {
		if !strings.HasPrefix(key, "srv.audit.") {
			continue
		}
		n++
		if m, _ := i18n.Lookup(key); banned.MatchString(m.En) {
			t.Errorf("%s: %q", key, m.En)
		}
	}
	if n == 0 {
		t.Fatal("no srv.audit.* texts registered")
	}
}
