package golden

import (
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

var hangul = regexp.MustCompile(`[\x{AC00}-\x{D7A3}]`)

// TestEnglishQueueHasNoHangul: in English the kind names, empty reasons and
// the card words are English. The workspace's own text (a rule's code text, a
// question, an answer sentence) is data and may be Korean in any language, so
// only the labels and the impact cards' texts are checked.
func TestEnglishQueueHasNoHangul(t *testing.T) {
	before := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(before) })
	i18n.SetLang(i18n.English)

	check := func(what, s string) {
		if hangul.MatchString(s) {
			t.Errorf("%s has Hangul in English: %q", what, s)
		}
	}
	empty, err := Draw(ctx, newDB(t), ws, Params{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range empty.Progress {
		check("empty "+p.Kind+" label", p.Label)
		check("empty "+p.Kind+" reason", p.Empty)
		if p.Label == "" || p.Empty == "" {
			t.Errorf("%s: label %q reason %q", p.Kind, p.Label, p.Empty)
		}
	}

	q, err := Draw(ctx, fixture(t), ws, Params{Policy: 3, Impact: 3, Answer: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Items) == 0 {
		t.Fatal("no items drawn")
	}
	for _, p := range q.Progress {
		check(p.Kind+" label", p.Label)
	}
	for _, c := range []Count{q.Summary.All} {
		check("summary label", c.Label)
	}
	for _, c := range q.Summary.Kinds {
		check("summary "+c.Kind+" label", c.Label)
	}
	for _, it := range q.Items {
		for _, l := range it.Lines {
			if it.Kind == KindAnswer && strings.HasPrefix(l.Label, "Answer ") {
				continue
			}
			check(it.Kind+" line label", l.Label)
			if it.Kind == KindImpact {
				check(it.Kind+" line text", l.Text)
			}
		}
	}
	if got := KindLabel(KindPolicy); got != "Policy candidate" {
		t.Errorf("KindLabel = %q", got)
	}
	if KindLabel("nope") != "" {
		t.Error("an unknown kind has a label")
	}
}

// TestGoldenMessagesBothLanguages: every srv.golden key has Hangul in Korean
// and none in English, and both texts take the same fmt verbs.
func TestGoldenMessagesBothLanguages(t *testing.T) {
	n := 0
	for _, k := range i18n.Keys() {
		if !strings.HasPrefix(k, "srv.golden.") {
			continue
		}
		n++
		m, _ := i18n.Lookup(k)
		check := hangul.MatchString
		if check(m.En) || !check(m.Ko) {
			t.Errorf("%s: en %q ko %q", k, m.En, m.Ko)
		}
	}
	if n == 0 {
		t.Fatal("no srv.golden keys registered")
	}
	for _, p := range i18n.Problems() {
		if strings.HasPrefix(p, "srv.golden.") {
			t.Error(p)
		}
	}
	for kind, key := range KindLabels {
		if _, ok := i18n.Lookup(key); !ok {
			t.Errorf("kind %s: key %s not registered", kind, key)
		}
	}
}
