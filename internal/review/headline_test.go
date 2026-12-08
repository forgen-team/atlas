package review

import (
	"encoding/json"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
)

// 설계 결정 3: 틀 문장(summary) → 틀이 안 맞으면 AI 제목(L2) → 사용자 문구 → 코드 제목.
func TestHeadlineOrder(t *testing.T) {
	quote := []cards.Claim{{Form: cards.FormQuote, Text: "오류 문구: 이미 있는 이름입니다"}}
	narrated, _ := json.Marshal(map[string]any{"narrated": map[string]any{"title": "같은 이름의 채널은 만들 수 없다"}})
	cases := []struct {
		name string
		card cards.Card
		want string
		from string
	}{
		{"틀 문장", cards.Card{Kind: "policy", Title: "createRoom", Summary: "room 생성 거절 — 이미 있는 이름입니다", Claims: quote}, "room 생성 거절 — 이미 있는 이름입니다", titleFromSummary},
		{"AI 제목", cards.Card{Kind: "policy", Title: "같은 이름의 채널은 만들 수 없다", Body: narrated, Claims: quote}, "같은 이름의 채널은 만들 수 없다", titleFromTitle},
		{"사용자 문구", cards.Card{Kind: "policy", Title: "createRoom", Claims: quote}, "이미 있는 이름입니다", titleFromMessage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, from := Headline(tc.card)
			if got != tc.want || from != tc.from {
				t.Fatalf("Headline = %q (%s), want %q (%s)", got, from, tc.want, tc.from)
			}
		})
	}
}

// 영어 문장의 소문자 낱말은 코드가 아니다 — 영어 규칙 문장이 모두 '코드로만 적힌 규칙'으로 접히던 문제(oss-r6 S11).
func TestHasCodeWord(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"Delete user: refused for the root user", false},
		{"Create order: refused if an order with the same number already exists", false},
		{"Cancel payment: refused — e.g. after shipping", false},
		{"delete: userIds.includes(rootUserId) → error", true},
		{"refused when redirect_uri is empty", true},
		{"refused when order.status is shipped", true},
		{"room 생성 거절 — 이미 있는 이름입니다", true},
		{"주문 취소 거절 — ID 가 없습니다", false},
		{"상태가 'shipped'이면 오류", false},
		{"상태가 shipped이면 오류", true},
	}
	for _, tc := range cases {
		if got := HasCodeWord(tc.text); got != tc.want {
			t.Errorf("HasCodeWord(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

// oss-r7 N13: 한국어 데이터는 틀 문장(summary)이 없는 규칙이 많다. 코드 제목을 말로 바꾼
// 문장(PlainTitle)에 코드가 남지 않으면 읽을 수 있는 문장이다 — 기능 페이지 '주의할 규칙'
// 목록이 비던 문제. 코드 낱말이 남거나 말로 못 바꾼 제목은 그대로 접힌다.
func TestSentenceReadsTheTitleInWords(t *testing.T) {
	cases := []struct {
		title, want string
		ok          bool
	}{
		{"CreateOrderDto: amount 검증 Min(1)", "금액은 1 이상", true},
		{"createOrder: !isEmpty(exists) → 오류", "기존 항목이 있으면 오류", true},
		{"cancelOrder: status === 'shipped' → 오류", "상태가 'shipped'이면 오류", true},
		{"createPayment: pgTxnKey → 오류", "pgTxnKey가 있으면 오류", false},
		{"createOrder: !isEmpty(orderRefNo) → 오류", "orderRefNo가 있으면 오류", false},
		{"a: cell.getAttribute('col-id') !== X → 반환", "a: cell.getAttribute('col-id') !== X → 반환", false},
	}
	for _, tc := range cases {
		got, ok := Sentence(cards.Card{Kind: "policy", Title: tc.title})
		if ok != tc.ok || tc.ok && got != tc.want {
			t.Errorf("Sentence(%q) = %q, %v; want %q, %v", tc.title, got, ok, tc.want, tc.ok)
		}
	}
}
