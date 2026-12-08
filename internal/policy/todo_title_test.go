package policy

import "testing"

// QA B3: a TODO comment whose text starts with "TODO:" made the question
// card read "Comment TODO: TODO: …"; earlier cards are repaired.
func TestCommentTitleSaysTheTagOnce(t *testing.T) {
	for _, c := range []struct{ tag, text, want string }{
		{"TODO", "TODO: 결제 재시도 정리", "결제 재시도 정리"},
		{"TODO", "todo - remove after launch", "remove after launch"},
		{"FIXME", "FIXME(kim): race on save", "(kim): race on save"},
		{"TODO", "TODO:", "TODO:"},                           // nothing else to say: keep it
		{"HACK", "TODO: not this tag", "TODO: not this tag"}, // another tag stays
		{"WARN", "절대 수정 금지", "절대 수정 금지"},
		{"WARN", "WARN: 임의 수정 금지", "임의 수정 금지"},
	} {
		if got := withoutTag(c.tag, c.text); got != c.want {
			t.Errorf("withoutTag(%q, %q) = %q, want %q", c.tag, c.text, got, c.want)
		}
	}
	for _, c := range []struct {
		title, want string
		doubled     bool
	}{
		{"Is this to-do still open? — Comment TODO: TODO: retry payments", "Is this to-do still open? — Comment TODO: retry payments", true},
		{"이 할 일은 아직 남아 있나? — 주석 TODO: todo: 정리", "이 할 일은 아직 남아 있나? — 주석 TODO: 정리", true},
		{"Is this to-do still open? — Comment TODO: retry payments", "Is this to-do still open? — Comment TODO: retry payments", false},
		{"Has this problem been fixed? — Comment FIXME: TODO: later", "Has this problem been fixed? — Comment FIXME: TODO: later", false},
		{"Why must this code not be changed? — Comment WARN: WARN: keep", "Why must this code not be changed? — Comment WARN: keep", true},
	} {
		if got, ok := undoubled(c.title); got != c.want || ok != c.doubled {
			t.Errorf("undoubled(%q) = %q %v, want %q %v", c.title, got, ok, c.want, c.doubled)
		}
	}
}
