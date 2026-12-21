package impact

import "testing"

func TestAreaLabel(t *testing.T) {
	for in, want := range map[string]string{
		" 주문 화면 ":             "주문 화면",
		"sales report":        "sales report",
		"src/order/cancel.ts": "",
		"`cancelOrder`":       "",
		"":                    "",
		"아주 긴 문장처럼 쓴 영역 이름은 지도 상자에 들어가지 않는다": "",
	} {
		if got := areaLabel(in); got != want {
			t.Errorf("areaLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHeadlineLabel(t *testing.T) {
	for in, want := range map[string]string{
		" 결제수단 목록에   포인트 추가 ": "결제수단 목록에 포인트 추가",
		"포인트도 잔액을 따로 둘까?":     "포인트도 잔액을 따로 둘까?",
		"`receiptsV2` 저장 경로":  "receiptsV2 저장 경로",
		"":                    "",
		"카드 한 줄에 들어갈 짧은 요약이 아니라 원문을 거의 그대로 옮긴 아주 긴 문장은 요약 칸으로 받지 않고 화면이 원문을 자른다": "",
	} {
		if got := headlineLabel(in); got != want {
			t.Errorf("headlineLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
