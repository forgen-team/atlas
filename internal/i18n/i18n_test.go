package i18n

import (
	"errors"
	"slices"
	"testing"
)

func TestResolve(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, c := range []struct {
		flag string
		env  map[string]string
		want Lang
	}{
		{"", nil, English},
		{"", map[string]string{"LANG": "ko_KR.UTF-8"}, Korean},
		{"", map[string]string{"LC_MESSAGES": "ko_KR.UTF-8", "LANG": "en_US.UTF-8"}, Korean},
		{"", map[string]string{"LC_ALL": "C", "LANG": "ko_KR.UTF-8"}, English}, // LC_ALL wins
		{"", map[string]string{"LC_ALL": "ko_KR.UTF-8", "LC_MESSAGES": "en_US.UTF-8"}, Korean},
		{"", map[string]string{"LANG": "fr_FR.UTF-8"}, English},
		{"", map[string]string{EnvVar: "en", "LANG": "ko_KR.UTF-8"}, English}, // ATLAS_LANG over the locale
		{"", map[string]string{EnvVar: "ko"}, Korean},
		{"", map[string]string{EnvVar: "ko_KR.UTF-8"}, Korean},
		{"en", map[string]string{EnvVar: "ko"}, English}, // the flag wins
		{"ko", nil, Korean},
		{"", map[string]string{EnvVar: "fr"}, English}, // unknown → default
	} {
		if got := Resolve(c.flag, env(c.env)); got != c.want {
			t.Errorf("Resolve(%q, %v) = %s, want %s", c.flag, c.env, got, c.want)
		}
	}
}

func TestTAndErrorf(t *testing.T) {
	Register(map[string]Msg{"test.hello": {En: "hello %s (%d)", Ko: "%[1]s 안녕 (%[2]d)"}, "test.wrap": {En: "failed: %w", Ko: "실패: %w"}})
	defer SetLang(English)
	SetLang(English)
	if got := T("test.hello", "a", 2); got != "hello a (2)" {
		t.Fatalf("en: %q", got)
	}
	SetLang(Korean)
	if got := T("test.hello", "a", 2); got != "a 안녕 (2)" {
		t.Fatalf("ko: %q", got)
	}
	if got := T("not a key %d", 3); got != "not a key 3" {
		t.Fatalf("unknown key: %q", got)
	}
	base := errors.New("disk full")
	if err := Errorf("test.wrap", base); !errors.Is(err, base) {
		t.Fatal("Errorf does not wrap")
	}
}

func TestVerbs(t *testing.T) {
	if got := Verbs("%[2]s · %d개 %.1f초 %%"); !slices.Equal(got, []string{"%%", "%.1f", "%d", "%s"}) {
		t.Fatalf("Verbs = %v", got)
	}
}

func TestRegisterRefusesHalfEntries(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for an entry without Korean")
		}
	}()
	Register(map[string]Msg{"test.half": {En: "only English"}})
}

func TestResolveFallback(t *testing.T) {
	defer func(old Lang) { Fallback = old }(Fallback)
	Fallback = Korean
	none := func(string) string { return "" }
	if got := Resolve("", none); got != Korean {
		t.Fatalf("nothing set: %s, want the fallback ko", got)
	}
	if got := Resolve("", func(k string) string { return map[string]string{"LANG": "C.UTF-8"}[k] }); got != English {
		t.Fatalf("LANG=C: %s, want en (a set locale wins over the fallback)", got)
	}
	if got := Resolve("en", none); got != English {
		t.Fatalf("--lang en: %s", got)
	}
}
