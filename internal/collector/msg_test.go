package collector

import (
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestEnglishTexts: the collector's texts (both builds register their own)
// have English wording, and errors follow the server language.
func TestEnglishTexts(t *testing.T) {
	n := 0
	for _, key := range i18n.Keys() {
		if !strings.HasPrefix(key, "srv.collector.") {
			continue
		}
		n++
		if m, _ := i18n.Lookup(key); strings.IndexFunc(m.En, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0 {
			t.Errorf("%s: %q", key, m.En)
		}
	}
	if n == 0 {
		t.Fatal("no srv.collector.* texts registered")
	}
	defer i18n.SetLang(i18n.Current())
	i18n.SetLang(i18n.English)
	if _, err := ExpandRoots([]string{"relative/dir"}, "/home/x"); err == nil || !strings.HasPrefix(err.Error(), "a root folder must be") {
		t.Fatalf("en: %v", err)
	}
	i18n.SetLang(i18n.Korean)
	if _, err := ExpandRoots([]string{"relative/dir"}, "/home/x"); err == nil || !strings.HasPrefix(err.Error(), "루트 폴더는") {
		t.Fatalf("ko: %v", err)
	}
}
