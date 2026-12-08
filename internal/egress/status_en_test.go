package egress

import (
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
)

// TestStatusEnglish: GET /v1/llm/status on an English server — labels, notes,
// reasons and destinations in English (oss-r4 U1, S25).
func TestStatusEnglish(t *testing.T) {
	i18n.SetLang(i18n.English)
	hangul := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0
	}
	r := status(llm.Config{}, llm.CLIStatus{Error: i18n.T("srv.llm.cli_missing"), ErrorCode: llm.CLIErrNotFound})
	for _, p := range r.Providers {
		if hangul(p.Label) || hangul(p.Note) || hangul(p.Reason) || hangul(p.Destination) {
			t.Errorf("%s: %q / %q / %q / %q", p.Name, p.Label, p.Note, p.Reason, p.Destination)
		}
	}
	if hangul(r.ClaudeCLI.Error) {
		t.Errorf("cli error %q", r.ClaudeCLI.Error)
	}
	for _, p := range []llm.Point{llm.L1, llm.L6, llm.L9, llm.L10} {
		if l := PointLabel(p); hangul(l) || l == string(p) {
			t.Errorf("point %s label %q", p, l)
		}
	}
}
