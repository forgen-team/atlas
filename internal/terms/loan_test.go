package terms

import "testing"

func TestLoanPattern(t *testing.T) {
	for word, cases := range map[string]map[string]bool{
		"워크플로우": {"workflow": true, "workflows": true, "work": false, "flow": false},
		"워크플로":  {"workflow": true},
		"크리덴셜":  {"credential": true, "credentials": true, "credit": false},
		"스크립트":  {"script": true, "scripts": true, "strip": false},
		"웹훅":    {"webhook": true, "web": false},
		"노드":    {"node": true, "nodes": true, "note": false},
		"트리거":   {"trigger": true, "tiger": false},
		"대시보드":  {"dashboard": true},
		"세션":    {"session": true},
		"익스포트":  {"export": true},
		"이벤트":   {"event": true, "events": true},
		"필터":    {"filter": true},
		"프로젝트":  {"project": true, "protect": false},
		"실행":    {"execute": false, "execution": false},
		"태블릿":   {"tablet": true, "tablets": true, "tables": false},
		"로봇":    {"robot": true, "robs": false},
		"서버":    {"server": true, "servers": true, "covers": false, "cover": false},
		"센터":    {"center": true, "centre": false},
		"서비스":   {"service": true},
	} {
		re := loanPattern(word)
		if re == nil {
			t.Fatalf("%s: no pattern", word)
		}
		for tok, want := range cases {
			if got := re.MatchString(tok); got != want {
				t.Errorf("%s ~ %s = %v, want %v", word, tok, got, want)
			}
		}
	}
	for _, word := range []string{"핀", "pin", "노드A", ""} {
		if loanPattern(word) != nil {
			t.Errorf("%q: one syllable or non-Hangul has no pattern", word)
		}
	}
}

func TestLoanMarked(t *testing.T) {
	for word, want := range map[string]bool{"워크플로우": true, "세션": true, "노드": true, "사레": false, "공유": false, "다시": false} {
		if got := loanMarked(word); got != want {
			t.Errorf("loanMarked(%s) = %v, want %v", word, got, want)
		}
	}
}
