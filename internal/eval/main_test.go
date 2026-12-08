package eval

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/ask"

	"github.com/forgen-team/atlas/internal/i18n"
)

// The tests check the Korean texts unless they switch (withLang).
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

func withLang(t *testing.T, l i18n.Lang) {
	t.Helper()
	prev := i18n.Current()
	i18n.SetLang(l)
	t.Cleanup(func() { i18n.SetLang(prev) })
}

// In English the metrics, the run report and the item checks print no Korean.
func TestEnglishTexts(t *testing.T) {
	withLang(t, i18n.English)
	rows := append(handRows(), Row{Item: Item{Type: TypeOwner, Answerable: true}, Error: "x"})
	for _, r := range [][]Row{rows, nil, {{Item: Item{Type: TypeFlow, Answerable: true}, Facts: Facts{Mode: ask.ModeError}}}} {
		m := Compute(r)
		report := Markdown(Run{ID: "R1", Config: Config{Options: Options{Pilot: true, Repeat: 2}}}, m, r)
		if i := strings.IndexFunc(report, isHangul); i >= 0 {
			t.Errorf("Korean in the English report at %q:\n%s", report[max(0, i-40):min(len(report), i+40)], report)
		}
	}
	for _, d := range Distribute(nil) {
		if d.Label == "" || strings.IndexFunc(d.Label, isHangul) >= 0 {
			t.Errorf("type label %q", d.Label)
		}
	}
	for _, err := range []error{ErrNeedsLLM, (&Item{Type: "nope"}).Normalize(), (&Item{Type: TypeFlow}).Normalize()} {
		if err == nil || strings.IndexFunc(err.Error(), isHangul) >= 0 {
			t.Errorf("error %v", err)
		}
	}
}

func isHangul(r rune) bool { return unicode.Is(unicode.Hangul, r) }

// TestVerdictWordEn: the English evaluation texts call a person's decision a
// "verdict" everywhere (ko 판정) — no form of judge (#139 qa).
func TestVerdictWordEn(t *testing.T) {
	banned := regexp.MustCompile(`(?i)\bjudg`) // every form: judge, judging, judgment, judged
	for _, key := range i18n.Keys() {
		if !strings.HasPrefix(key, "srv.eval.") { // srv.audit.* is checked in internal/audit
			continue
		}
		if m, _ := i18n.Lookup(key); banned.MatchString(m.En) {
			t.Errorf("%s: %q", key, m.En)
		}
	}
}
