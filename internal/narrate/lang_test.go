package narrate

import (
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

var rePlaceholder = regexp.MustCompile(`\{[a-z_]+\}`)

// setEnvLang makes ATLAS_OUTPUT_LANG read v for the test.
func setEnvLang(t *testing.T, v string) {
	t.Helper()
	old := outlang.Getenv
	outlang.Getenv = func(k string) string {
		if k == outlang.EnvVar {
			return v
		}
		return ""
	}
	t.Cleanup(func() { outlang.Getenv = old })
}

// Every point's system prompt carries the output-language directive, has
// no unfilled slot, and keeps Korean style rules (존댓말, 해요체) to ko.
func TestSystemPromptsFillLanguage(t *testing.T) {
	prompts := map[string]func(outlang.Lang) string{"L9": journeySystemFor}
	for p, sp := range specs {
		prompts[string(p)] = sp.system
	}
	for name, system := range prompts {
		for _, l := range []outlang.Lang{outlang.EN, outlang.KO} {
			s := system(l)
			if !strings.Contains(s, "Write the output in "+l.Name()+".") {
				t.Errorf("%s %s: no language directive:\n%s", name, l, s)
			}
			if m := rePlaceholder.FindString(s); m != "" {
				t.Errorf("%s %s: unfilled %s", name, l, m)
			}
			korean := strings.Contains(s, "해요체") || strings.Contains(s, "존댓말") || strings.Contains(s, "자 이내")
			if l == outlang.EN && korean {
				t.Errorf("%s en carries a Korean-only rule:\n%s", name, s)
			}
		}
	}
	if !strings.Contains(journeySystemFor(outlang.KO), "해요체") || !strings.Contains(specs[llm.L8].system(outlang.KO), "존댓말") {
		t.Error("ko lost its style rules")
	}
}

// The language a run writes in comes from the workspace setting (none =
// ko) and ATLAS_OUTPUT_LANG; it is part of the input hash, so switching it
// sends the same target again and keeping it does not.
func TestNarrateOutputLanguageAndCache(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	f := newFake(t, func(int, string, string) string { return items(l2Fake) })
	c := client(t, db, f, nil)

	runPoints(t, db, c, llm.L2)
	if f.count() != 1 || !strings.Contains(f.lastSystem(), "Write the output in Korean (한국어).") || !strings.Contains(f.lastSystem(), "40자 이내") {
		t.Fatalf("no setting = ko: %d calls\n%s", f.count(), f.lastSystem())
	}
	if res := runPoints(t, db, c, llm.L2); f.count() != 1 || res.Points[0].Skipped != 1 {
		t.Fatalf("same language sent again: %d calls %+v", f.count(), res.Points[0])
	}

	if err := outlang.Save(ctx, db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	runPoints(t, db, c, llm.L2)
	sys := f.lastSystem()
	if f.count() != 2 || !strings.Contains(sys, "Write the output in English.") || !strings.Contains(sys, "at most 80 characters") || strings.Contains(sys, "한국어") {
		t.Fatalf("en: %d calls\n%s", f.count(), sys)
	}
	runPoints(t, db, c, llm.L2)
	if f.count() != 2 {
		t.Fatalf("en twice sent again: %d", f.count())
	}

	setEnvLang(t, "ko") // the environment beats the stored en
	runPoints(t, db, c, llm.L2)
	if f.count() != 3 || !strings.Contains(f.lastSystem(), "Korean") {
		t.Fatalf("env ko: %d calls\n%s", f.count(), f.lastSystem())
	}
}

// A journey's prompt, its system-added steps and its cache key follow the
// output language; 해요체 is asked for only in Korean.
func TestJourneyOutputLanguage(t *testing.T) {
	db, f, c := journeyDB(t)
	narrateJourney(t, db, c, payID)
	if sys := f.lastSystem(); !strings.Contains(sys, "Korean") || !strings.Contains(sys, "해요체") {
		t.Fatalf("ko journey system:\n%s", sys)
	}
	if err := outlang.Save(ctx, db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	d := narrateJourney(t, db, c, payID)
	sys := f.lastSystem()
	if f.count() != 2 || !strings.Contains(sys, "Write the output in English.") || strings.Contains(sys, "해요체") || !strings.Contains(sys, "Pay for an order") {
		t.Fatalf("en journey: %d calls\n%s", f.count(), sys)
	}
	for _, s := range d.Narration.Steps {
		if s.Unknown && !strings.Contains(s.Text, "no matching API was found") {
			t.Errorf("system step not in English: %q", s.Text)
		}
	}
	narrateJourney(t, db, c, payID)
	if f.count() != 2 {
		t.Fatalf("same language sent again: %d", f.count())
	}
	if got := cutSteps(flow.Trace{Steps: []flow.Step{{ID: "n1", Label: "load", Cut: true}}}, outlang.EN); !strings.HasPrefix(got[0].Text, "Followed only as far as `load`") {
		t.Fatalf("cut step %q", got[0].Text)
	}
}
