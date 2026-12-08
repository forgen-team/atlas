package review

import "testing"

func TestQuestionTitle(t *testing.T) {
	long := "이 할 일은 아직 남아 있나? — 주석 TODO: " + "가나다라마바사아자차카타파하 가나다라마바사아자차카타파하 가나다라마바사아자차카타파하 가나다라마바사아자차카타파하 가나다라"
	cases := []struct{ in, want string }{
		{"이 문제는 고쳐졌나? — 주석 FIXME: FIXME: 추후 정리", "이 문제는 고쳐졌나? — 주석 FIXME: 추후 정리"},
		{"Has this problem been fixed? — Comment FIXME: fixme - later", "Has this problem been fixed? — Comment FIXME: later"},
		{"Why must this code not be changed? — Comment WARN: WARN: keep", "Why must this code not be changed? — Comment WARN: keep"},
		{"이 할 일은 아직 남아 있나? — 주석 TODO: TODO: TODO: 로직 추가", "이 할 일은 아직 남아 있나? — 주석 TODO: 로직 추가"},
		{"이 할 일은 아직 남아 있나? — 주석 TODO: 로직 추가", "이 할 일은 아직 남아 있나? — 주석 TODO: 로직 추가"},
		{"이 문제는 고쳐졌나? — 주석 FIXME: TODO: 다른 표지", "이 문제는 고쳐졌나? — 주석 FIXME: TODO: 다른 표지"},
		{"이 문제는 고쳐졌나? — 주석 FIXME: FIXME", "이 문제는 고쳐졌나? — 주석 FIXME: FIXME"},
		{"사람이 쓴 질문", "사람이 쓴 질문"},
	}
	for _, c := range cases {
		if got := QuestionTitle(c.in); got != c.want {
			t.Errorf("QuestionTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := []rune(QuestionTitle(long)); len(got) != questionTitleMax || got[len(got)-1] != '…' {
		t.Errorf("long question not clipped to %d: %q", questionTitleMax, string(got))
	}
}

func TestCodeName(t *testing.T) {
	cases := []struct{ in, name, repo string }{
		{"demo-shop/apps/mobile/src/shared", "mobile › shared", "demo-shop"},
		{"demo-shop:src/patients/services/index.ts", "patients › services", "demo-shop"},
		{"demo-shop:src/orders/cart.ts", "orders › cart.ts", "demo-shop"},
		{"demo-api/src (own files)", "demo-api (own files)", "demo-api"},
		{"demo-api/(root)", "demo-api", "demo-api"},
		{"demo-api/auth", "auth", "demo-api"},
		{"demo-web/app/features/dataTable", "dataTable", "demo-web"},
		{"demo-shop/apps/mobile/src/features/treatmentRoom", "mobile › treatmentRoom", "demo-shop"},
		{"Order total", "Order total", ""},
		{"a sentence with/slash inside", "a sentence with/slash inside", ""},
	}
	for _, c := range cases {
		if name, repo := CodeName(c.in); name != c.name || repo != c.repo {
			t.Errorf("CodeName(%q) = %q %q, want %q %q", c.in, name, repo, c.name, c.repo)
		}
	}
}

func TestPlainTitleSystemAndQuestion(t *testing.T) {
	if got := PlainTitle("system", "demo-shop/apps/mobile/src/shared"); got != "mobile › shared" {
		t.Errorf("system title = %q", got)
	}
	if got := PlainTitle("question", "이 문제는 고쳐졌나? — 주석 FIXME: FIXME: 추후"); got != "이 문제는 고쳐졌나? — 주석 FIXME: 추후" {
		t.Errorf("question title = %q", got)
	}
}
