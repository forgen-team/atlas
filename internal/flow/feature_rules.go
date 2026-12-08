package flow

import (
	"regexp"
	"strings"
)

// 규칙 제목을 업무 말로: 추출기가 만든 "<코드 낱말> <동사> 거절 — <안내 문구>"·
// "<코드 낱말> <동사>: 「<안내 문구>」 안내" 꼴에서 코드 낱말(orders, order items)을
// 그 자원의 기능 이름(주문)으로 바꿔 "주문 수정: <안내 문구>" 로 쓴다. 기능에 없는 낱말이면
// 주어를 빼고 "<동사>: <안내 문구>".

var (
	ruleRefused = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_ ]*?) +([가-힣]+(?: [가-힣]+)?) 거절 — (.+)$`)
	ruleNotice  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_ ]*?) +([가-힣]+(?: [가-힣]+)?): 「(.+)」 안내$`)
)

// RuleTitle rewrites a rule's code-worded title with the names of features
// (list). ok is false when the title is not of the extractor's form.
func RuleTitle(text string, list []Feature) (string, bool) {
	m := ruleRefused.FindStringSubmatch(text)
	if m == nil {
		m = ruleNotice.FindStringSubmatch(text)
	}
	if m == nil {
		return text, false
	}
	subject, verb, msg := m[1], m[2], strings.TrimSpace(m[3])
	if name := featureNameOf(subject, list); name != "" {
		return name + " " + verb + ": " + msg, true
	}
	return verb + ": " + msg, true
}

// featureNameOf is the feature a code subject ("appointed prescriptions",
// "patient medical statement") is about: the whole words as one resource,
// then each word from the last.
func featureNameOf(subject string, list []Feature) string {
	words := strings.Fields(strings.ToLower(subject))
	if len(words) == 0 {
		return ""
	}
	byID := make(map[string]string, len(list))
	for _, f := range list {
		if f.Named {
			byID[f.ID] = f.Name
		}
	}
	last := len(words) - 1
	joined := strings.Join(append(append([]string{}, words[:last]...), singular(words[last])), "-")
	if n := byID[joined]; n != "" {
		return n
	}
	for i := last; i >= 0; i-- {
		if n := byID[singular(words[i])]; n != "" {
			return n
		}
	}
	return ""
}

// 주의할 점을 '이럴 때 막혀요' 꼴로: 오류 문구 "차단된 주문입니다." → "차단된 주문이면
// 출고가 막혀요". 앞에 붙은 "<기능> <동사>: " 는 떼고, 꼴이 다른 문장은 그대로 둔다.

var blockedEnd = regexp.MustCompile(`^(.+?)\s*(입니다|이에요|예요|없습니다|없어요|아닙니다|아니에요|않습니다|않아요)$`)

// Blocked is a rule message as "<condition>이면 <feature>이(가) 막혀요". ok
// false: the message is not a "this is X" error (then it is kept as it is).
func Blocked(text, feature string) (string, bool) {
	msg := strings.TrimSpace(text)
	if _, after, ok := strings.Cut(msg, ": "); ok {
		msg = strings.TrimSpace(after)
	}
	msg = strings.TrimRight(msg, ". ")
	m := blockedEnd.FindStringSubmatch(msg)
	if m == nil || strings.ContainsAny(m[1], ".,") {
		return msg, false
	}
	cond := m[1]
	switch m[2] {
	case "없습니다", "없어요":
		cond += " 없으면"
	case "아닙니다", "아니에요":
		cond += " 아니면"
	case "않습니다", "않아요":
		cond += " 않으면"
	default:
		if hasBatchim(cond) {
			cond += "이면"
		} else {
			cond += "면"
		}
	}
	if feature == "" {
		return cond + " 막혀요", true
	}
	return cond + " " + feature + subjectMark(feature) + " 막혀요", true
}

// hasBatchim reports whether the last syllable of s ends with a consonant.
func hasBatchim(s string) bool {
	r := []rune(strings.TrimSpace(s))
	if len(r) == 0 {
		return false
	}
	c := r[len(r)-1]
	if c < '가' || c > '힣' {
		return false
	}
	return (c-'가')%28 != 0
}

func subjectMark(s string) string {
	if hasBatchim(s) {
		return "이"
	}
	return "가"
}
