package impactask

import (
	"strings"
	"unicode/utf8"
)

// A change question is mostly a conditional: "사용자를 지우면 그 사람이 만든
// 워크플로우랑 크리덴셜은 어떻게 돼?". The clause up to the last conditional
// verb (…면, …려면) names the change — the user delete — and the rest the
// things it may reach, which the analysis of the change finds on its own.
// Targets found from the whole question follow the words of the rest (the
// workflows, the credentials) as much as the change.

// changeClause is the question up to its last conditional verb, "" when it
// has none or what follows it only asks where the change reaches ("어디어디가
// 영향을 받아?"). An earlier conditional states a case of the change ("주고장이
// 없으면 저장을 막는 규칙을 … 넓히면"), not the change. A conditional is a word
// of three runes or more ending in 면 after an open syllable or ㄹ (지우면,
// 옮기면, 늘리려면, 만들면); a two-rune noun (화면, 장면) is not one.
func changeClause(q string) string {
	words := strings.Fields(q)
	for i := len(words) - 1; i >= 0; i-- {
		w := strings.TrimRight(words[i], ",.?!")
		if !conditional(w) {
			continue
		}
		if !namesThing(words[i+1:]) {
			return "" // the whole question: nothing to tell apart
		}
		return strings.Join(append(words[:i:i], w), " ")
	}
	return ""
}

// askWords are what a question asks with, not about: where, how, what, who.
var askWords = map[string]bool{
	"어디": true, "어디어디": true, "어느": true, "어떤": true, "무슨": true, "무엇": true, "뭐": true,
	"누구": true, "누": true, "얼마": true, "언제": true, "왜": true, "영향": true, "곳": true, "부분": true,
}

// nounEnds are the particles that end a noun phrase.
var nounEnds = []string{"이랑", "랑", "은", "는", "이", "가", "을", "를", "와", "과", "도"}

// namesThing: one of the words is a noun the question asks about (워크플로우랑,
// 사람들은), not only the ask (어디어디가 영향을 받아?).
func namesThing(words []string) bool {
	for _, w := range words {
		w = strings.TrimRight(w, ",.?!")
		for _, p := range nounEnds {
			stem, ok := strings.CutSuffix(w, p)
			if ok && stem != "" && !askWords[stem] {
				return true
			}
		}
	}
	return false
}

func conditional(w string) bool {
	if utf8.RuneCountInString(w) < 3 || !strings.HasSuffix(w, "면") {
		return false
	}
	prev, _ := utf8.DecodeLastRuneInString(strings.TrimSuffix(w, "면"))
	if prev < 0xAC00 || prev > 0xD7A3 {
		return false
	}
	// no final consonant (지우면, 하려면, 찾으면) or ㄹ (만들면, 늘면)
	jong := (prev - 0xAC00) % 28
	return jong == 0 || jong == 8
}
