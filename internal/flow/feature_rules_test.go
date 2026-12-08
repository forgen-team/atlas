package flow

import "testing"

func TestRuleTitleUsesFeatureNames(t *testing.T) {
	list := []Feature{
		{ID: "order", Name: "주문", Named: true},
		{ID: "gift-card", Name: "상품권", Named: true},
		{ID: "customer", Name: "고객 정보", Named: true},
		{ID: "cart", Name: "cart", Named: false},
	}
	cases := []struct{ in, want string }{
		{"orders 수정 거절 — 이미 배송된 주문은 고칠 수 없습니다", "주문 수정: 이미 배송된 주문은 고칠 수 없습니다"},
		{"orders 삭제: 「결제된 주문은 삭제할 수 없습니다」 안내", "주문 삭제: 결제된 주문은 삭제할 수 없습니다"},
		{"gift cards 등록 거절 — 만료된 상품권입니다", "상품권 등록: 만료된 상품권입니다"},
		{"customer address book 조회 거절 — 주소가 없습니다", "고객 정보 조회: 주소가 없습니다"},
		{"cart 저장 거절 — 담을 수 없는 상품입니다", "저장: 담을 수 없는 상품입니다"},
		{"pending 상태 확인 거절 — 대기 중에만 고칠 수 있습니다", "상태 확인: 대기 중에만 고칠 수 있습니다"},
	}
	for _, c := range cases {
		got, ok := RuleTitle(c.in, list)
		if !ok || got != c.want {
			t.Errorf("RuleTitle(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	if got, ok := RuleTitle("허용되지 않은 주소입니다.", list); ok || got != "허용되지 않은 주소입니다." {
		t.Errorf("a plain sentence changed: %q %v", got, ok)
	}
}
