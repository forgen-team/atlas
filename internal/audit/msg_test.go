package audit

import (
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

var hangul = regexp.MustCompile(`[\x{AC00}-\x{D7A3}]`)

// reportWords lists the words the audit itself writes in a metric (the sample
// rows hold the workspace's own data, which may be Korean in any language).
func reportWords(m Metric) []string {
	words := []string{m.Label, m.Definition, m.Condition, m.Display, m.Reason}
	for _, v := range m.Extra {
		if s, ok := v.(string); ok {
			words = append(words, s)
		}
	}
	return words
}

// TestEnglishReportHasNoHangul: in English every label, definition, condition,
// display and no-data reason is English, on an empty workspace (every no-data
// reason) and on the fixture (every measured display).
func TestEnglishReportHasNoHangul(t *testing.T) {
	before := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(before) })
	i18n.SetLang(i18n.English)

	fixtureDB, fixtureDeps := fixture(t)
	for name, run := range map[string]func() (Report, error){
		"empty": func() (Report, error) {
			return Measure(ctx, newDB(t), ws, Params{}, Deps{Git: fakeGit{}, Analyze: fakeAnalyze(nil)})
		},
		"fixture": func() (Report, error) { return Measure(ctx, fixtureDB, ws, testParams, fixtureDeps) },
	} {
		rep, err := run()
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Metrics) != len(checks) {
			t.Fatalf("%s: metrics = %d", name, len(rep.Metrics))
		}
		for _, m := range rep.Metrics {
			for _, w := range reportWords(m) {
				if hangul.MatchString(w) {
					t.Errorf("%s: %s has Hangul in English: %q", name, m.Key, w)
				}
			}
			if m.Label == "" || m.Definition == "" {
				t.Errorf("%s: %s lacks a label or definition", name, m.Key)
			}
		}
	}
	if m := noData(Metric{}, "x"); m.Display != "No data" {
		t.Errorf("noData display = %q", m.Display)
	}
	if m := failed(Metric{}, errTest("boom")); m.Display != "Error" {
		t.Errorf("failed display = %q", m.Display)
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }

// TestAuditMessagesBothLanguages: every audit key has Hangul in Korean and
// none in English, and the two texts take the same fmt verbs.
func TestAuditMessagesBothLanguages(t *testing.T) {
	n := 0
	for _, k := range i18n.Keys() {
		if !strings.HasPrefix(k, "srv.audit.") {
			continue
		}
		n++
		m, _ := i18n.Lookup(k)
		if hangul.MatchString(m.En) {
			t.Errorf("%s: English text has Hangul: %q", k, m.En)
		}
		if !hangul.MatchString(m.Ko) {
			t.Errorf("%s: Korean text has no Hangul: %q", k, m.Ko)
		}
	}
	if n == 0 {
		t.Fatal("no srv.audit keys registered")
	}
	for _, p := range i18n.Problems() {
		if strings.HasPrefix(p, "srv.audit.") {
			t.Error(p)
		}
	}
}
