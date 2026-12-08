package ask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// The export lists an unknown's details in the screen's order (question,
// evidence looked at, missing, look next, who to ask); an answer made before
// the details keeps "question (why)".
func TestMarkdownUnknownDetails(t *testing.T) {
	a := &Answer{Mode: ModeLLM, Unknowns: []Unknown{
		{Question: "주문이 취소되면 출고 요청도 멈추나?", Why: "취소 뒤 출고 분기", Missing: "취소 뒤 출고를 멈추는 분기",
			EvidenceIDs: []string{"E1", "E3"}, LookNext: []string{"src/orders/ship.ts", "createShipment"},
			AskWho: []UnknownPerson{{Name: "dev-a", Commits: 2, Window: "90d"}, {Name: "dev-b"}}},
		{Question: "결제 재시도 횟수는?", Why: "근거 묶음에서 답을 찾지 못함"},
	}}
	md := Markdown(Thread{Title: "t", Turns: []Turn{{Question: "q", Answer: a}}})
	want := "- **주문이 취소되면 출고 요청도 멈추나?**\n" +
		"  - 본 근거: E1, E3\n" +
		"  - 빠진 것: 취소 뒤 출고를 멈추는 분기\n" +
		"  - 다음에 볼 곳: `src/orders/ship.ts`, `createShipment`\n" +
		"  - 물어볼 사람: dev-a (최근 90일 2커밋), dev-b\n" +
		"- 결제 재시도 횟수는? (근거 묶음에서 답을 찾지 못함)\n"
	if !strings.Contains(md, want) {
		t.Fatalf("markdown lacks the unknown details:\n%s", md)
	}

	before := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(before) })
	i18n.SetLang(i18n.English)
	en := Markdown(Thread{Title: "t", Turns: []Turn{{Question: "q", Answer: &Answer{Mode: ModeLLM, Unknowns: []Unknown{
		{Question: "Does a cancel stop shipping?", Why: "the branch after cancel",
			AskWho: []UnknownPerson{{Name: "dev-a", Commits: 1, Window: "90d"}}},
	}}}}})
	wantEn := "- **Does a cancel stop shipping?**\n" +
		"  - Missing: the branch after cancel\n" +
		"  - Who to ask: dev-a (last 90 days: 1 commit)\n"
	if !strings.Contains(en, wantEn) {
		t.Fatalf("English markdown:\n%s", en)
	}
}
