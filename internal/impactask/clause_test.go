package impactask

import "testing"

// TestChangeClause: the change a question asks about is the clause ending
// in its last conditional verb ("…를 지우면"); the rest asks what follows.
// A noun ending in 면 (화면) is not a conditional; a question without one has
// no clause.
func TestChangeClause(t *testing.T) {
	cases := map[string]string{
		"직원이 퇴사해서 사용자를 지우면 그 사람이 만든 워크플로우랑 크리덴셜은 어떻게 돼?": "직원이 퇴사해서 사용자를 지우면",
		"워크플로우를 다른 프로젝트로 옮기면 공유해 둔 사람들은 어떻게 돼?":          "워크플로우를 다른 프로젝트로 옮기면",
		"크리덴셜을 지우면, 쓰던 워크플로우는?":                          "크리덴셜을 지우면",
		"이벤트 이름 길이 제한을 늘리려면 어디를 건드려야 해?":                 "",
		"설정 화면 에서 저장 버튼을 누르면 어디로 가?":                     "",
		"설정 화면 에서 저장 버튼을 누르면 그 값은 어디로 가?":                "설정 화면 에서 저장 버튼을 누르면",
		"화면 에 무엇이 보여?":    "",
		"공유 링크를 만들면":      "",
		"새 보드를 만들면 누가 봐?": "",
		"보낼 때 수신 거부한 환자는 빼도록 바꾸면 어디어디가 영향을 받아?": "",
		"주고장이 없으면 저장을 막는 규칙을 넓히면 그 화면들은 어떻게 돼?": "주고장이 없으면 저장을 막는 규칙을 넓히면",
	}
	for q, want := range cases {
		if got := changeClause(q); got != want {
			t.Errorf("changeClause(%q) = %q, want %q", q, got, want)
		}
	}
}
