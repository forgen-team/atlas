package impact

import (
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: they check the Korean screen
// lines word for word. TestEnglishRun checks the English default.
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

func hasHangul(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0
}

// TestEnglishRun: in English the stored run reads back with English fixed
// lines (what is never seen, the disabled summary) and an English export,
// even when it was stored in Korean.
func TestEnglishRun(t *testing.T) {
	db := fixture(t, "")
	r, err := Create(ctx, db, wsID, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount", "nope.ts"}, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Execute(ctx, db, nil, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE impact_runs SET summary_json = ? WHERE id = ?`, `{"status":"disabled","message":"AI 공급자가 꺼져 있어 결정적 결과만 보여 줘요.","items":[],"removed":[]}`, r.ID); err != nil {
		t.Fatal(err)
	}
	withLang(t, i18n.English)
	done, err := Get(ctx, db, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(done.Graph.Unseen.Always, "|"); hasHangul(got) || !strings.Contains(got, "DB triggers") {
		t.Errorf("always = %q", got)
	}
	if done.Summary == nil || done.Summary.Message != "The AI provider is off, so only the deterministic result is shown." {
		t.Errorf("summary = %+v", done.Summary)
	}
	md := Markdown(done)
	for _, s := range []string{"# Change impact", "## Depth 1", "HTTP call", "## Not seen", "(cannot be detected)"} {
		if !strings.Contains(md, s) {
			t.Errorf("markdown lacks %q:\n%s", s, md)
		}
	}
	if _, err := Create(ctx, db, wsID, Input{Kind: KindSymbols}); err == nil || err.Error() != ErrBadInput.Error()+": Pick at least one file or symbol." {
		t.Errorf("bad input = %v", err)
	}
	if got := (Input{Kind: KindSymbols, FileIDs: []int64{1, 2}}).Label(); got != "2 selected" {
		t.Errorf("label = %q", got)
	}
}
