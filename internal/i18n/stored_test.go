package i18n

import "testing"

func TestStored(t *testing.T) {
	Register(map[string]Msg{"test.stored.gone": {En: "%s: the folder is gone (%v)", Ko: "%s: 폴더가 없어요(%v)"}})
	MarkStored("test.stored.gone")
	defer SetLang(Current())
	SetLang(English)
	if got := Stored("/x/repo: 폴더가 없어요(exit status 128)"); got != "/x/repo: the folder is gone (exit status 128)" {
		t.Errorf("ko → en: %q", got)
	}
	SetLang(Korean)
	if got := Stored("/x/repo: the folder is gone (exit status 128)"); got != "/x/repo: 폴더가 없어요(exit status 128)" {
		t.Errorf("en → ko: %q", got)
	}
	if got := Stored("something else"); got != "something else" {
		t.Errorf("other text changed: %q", got)
	}
}

// TestStoredOlder: an older, longer wording is shown with the current one,
// keeping only the values it still takes.
func TestStoredOlder(t *testing.T) {
	Register(map[string]Msg{"test.stored.short": {En: "Folder not found", Ko: "폴더가 없어요"}})
	MarkStored("test.stored.short", "%s: 폴더를 못 찾았어요(%v)")
	Register(map[string]Msg{"test.stored.list": {En: "Not found: %s", Ko: "없음: %s"}})
	MarkStored("test.stored.list", "건너뜀(옛 문구): %s")
	defer SetLang(Current())
	SetLang(English)
	if got := Stored("/x/repo: 폴더를 못 찾았어요(git log: exit status 128: fatal: cannot change to '/x/repo')"); got != "Folder not found" {
		t.Errorf("older → en: %q", got)
	}
	if got := Stored("건너뜀(옛 문구): a, b"); got != "Not found: a, b" {
		t.Errorf("older list → en: %q", got)
	}
}
