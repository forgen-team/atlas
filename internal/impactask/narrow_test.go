package impactask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

func TestNarrow(t *testing.T) {
	targets := []Target{
		{Key: "be:src/pay/refund.ts#refund", Label: "be:src/pay/refund.ts#refund", Feature: "결제"},
		{Key: "web:src/shared/i18n/dict/common.ts", Label: "web:src/shared/i18n/dict/common.ts"},
		{Key: "web:src/shared/i18n/dict/members.ts", Label: "web:src/shared/i18n/dict/members.ts"},
		{Key: "be:src/order/cancel.ts#cancelOrder", Label: "be:src/order/cancel.ts#cancelOrder", Feature: "주문 취소"},
	}
	keys := func(list []Target) string {
		var out []string
		for _, x := range list {
			out = append(out, x.Key[strings.LastIndex(x.Key, "/")+1:])
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		q       string
		want    string
		changed bool
	}{
		{"문구 사전 파일은 빼고, 문제 포인트를 알려 줘", "refund.ts#refund,cancel.ts#cancelOrder", true},
		{"결제 쪽은 빼고", "common.ts,members.ts,cancel.ts#cancelOrder", true},
		{"결제는 제외하고 다시", "common.ts,members.ts,cancel.ts#cancelOrder", true},
		{"주문 취소만 더 자세히", "cancel.ts#cancelOrder", true},
		{"leave out the translations and payments", "refund.ts#refund,cancel.ts#cancelOrder", true}, // "payments" names no target
		{"only cancelOrder", "cancel.ts#cancelOrder", true},
		{"이 부분 더 자세히", "refund.ts#refund,common.ts,members.ts,cancel.ts#cancelOrder", false},
		{"날씨는 빼고", "refund.ts#refund,common.ts,members.ts,cancel.ts#cancelOrder", false}, // names nothing
	} {
		got, changed := narrow(c.q, targets)
		if keys(got) != c.want || changed != c.changed {
			t.Errorf("narrow(%q) = %s %v, want %s %v", c.q, keys(got), changed, c.want, c.changed)
		}
	}
	// never all of them
	if got, changed := narrow("결제랑 주문 취소랑 사전 다 빼고", targets[:2]); changed && len(got) == 0 {
		t.Errorf("everything left out: %v", got)
	}
}

func TestLeftOutOfFind(t *testing.T) {
	for _, c := range []struct {
		path, q string
		out     bool
	}{
		{"web/src/shared/i18n/dict/settings.ts", "새 계정 8주 다시 읽는 backfill", true},
		{"web/src/shared/i18n/dict/settings.ts", "settings.ts 문구를 바꾸면?", false},
		{"web/src/shared/i18n/dict/members.ts", "members 사전에 키를 더하면?", false},
		{"be/src/pay/refund.test.ts", "환불 기간", true},
		{"be/src/gen/api.generated.ts", "api", true},
		{"be/src/pay/refund.ts", "환불 기간", false},
	} {
		if got := leftOutOfFind(c.path, c.q); got != c.out {
			t.Errorf("leftOutOfFind(%q, %q) = %v", c.path, c.q, got)
		}
	}
}

// TestToAnswer: the same code cited through two ids (a node and its "no test"
// line) is one evidence number; an internal node id in the text became its name.
func TestToAnswer(t *testing.T) {
	a := toAnswer(impact.Summary{Status: impact.SummaryOK, Items: []impact.SummaryItem{
		{Section: impact.SectionRisk, Text: "a", Nodes: []string{"s1", "U1"}},
		{Section: impact.SectionTest, Text: "b", Nodes: []string{"U1", "s2"}},
	}, Labels: map[string]string{"s1": "be/backfill.go#run", "U1": "be/backfill.go#run", "s2": "be/hint.go#accountHint"}})
	if len(a.Evidence) != 2 || len(a.Items[0].Refs) != 1 || a.Items[1].Refs[0] != 1 || a.Items[1].Refs[1] != 2 {
		t.Errorf("evidence %+v items %+v", a.Evidence, a.Items)
	}
}
