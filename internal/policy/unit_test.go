package policy

import (
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

func sig(kind, path, symbol, name string, refs ...string) Signal {
	return Signal{Kind: kind, Source: "app", Path: path, Symbol: symbol, Name: name, Text: name, Refs: refs, Start: 1, End: 1, Hash: name}
}

func TestGrouping(t *testing.T) {
	sigs := []Signal{
		sig(SigConstant, "src/a.ts", "src/a.ts#LIMIT", "LIMIT"),
		sig(SigCondition, "src/a.ts", "src/a.ts#check", "x > LIMIT", "LIMIT"),
		sig(SigMessage, "src/a.ts", "src/a.ts#check", "msg"),
		// SHARED is read by four symbols: shared vocabulary, no merge.
		sig(SigConstant, "src/s.ts", "src/s.ts#SHARED", "SHARED"),
		sig(SigCondition, "src/b.ts", "src/b.ts#f1", "a", "SHARED"),
		sig(SigCondition, "src/b.ts", "src/b.ts#f2", "b", "SHARED"),
		sig(SigCondition, "src/b.ts", "src/b.ts#f3", "c", "SHARED"),
		sig(SigCondition, "src/b.ts", "src/b.ts#f4", "d", "SHARED"),
		sig(SigTest, "src/a.spec.ts", "", "rejects over limit", "check"),
		sig(SigTest, "src/z.spec.ts", "", "unrelated", "nothing"),
	}
	got := map[string]int{}
	for _, c := range groupSignals(sigs, outlang.KO) {
		got[c.Symbol] = len(c.Signals)
	}
	if got["src/a.ts#check"] != 4 { // constant + condition + message + attached test
		t.Errorf("check group: %v", got)
	}
	if got["src/s.ts#SHARED"] != 1 || got["src/b.ts#f1"] != 1 {
		t.Errorf("a constant read by > %d symbols must not merge: %v", maxUsers, got)
	}
	if len(got) != 6 { // check, SHARED, f1..f4 — a test no rule takes is no candidate
		t.Errorf("groups: %v", got)
	}
}

func TestScoreOrder(t *testing.T) {
	rule := &Candidate{Path: "src/billing/service/discount.ts", Signals: []Signal{{Kind: SigCondition, Message: "상한 50000원을 넘을 수 없습니다"}}}
	plain := &Candidate{Path: "src/billing/service/discount.ts", Signals: []Signal{{Kind: SigCondition}}}
	screen := &Candidate{Path: "src/components/Panel.vue", Signals: []Signal{{Kind: SigConstant}}}
	score(rule, true, 8)
	score(plain, false, 0)
	score(screen, false, 0)
	if !(rule.Score > plain.Score && plain.Score > screen.Score) {
		t.Fatalf("scores: rule %v plain %v screen %v", rule.Breakdown, plain.Breakdown, screen.Breakdown)
	}
	if rule.Breakdown["message"] != 2 || rule.Breakdown["test"] != 1.5 || rule.Breakdown["churn"] == 0 || screen.Breakdown["ui"] != -1 {
		t.Errorf("breakdown: %v / %v", rule.Breakdown, screen.Breakdown)
	}
}

func TestNoiseRules(t *testing.T) {
	cases := []struct {
		s    Signal
		want string
	}{
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "MODAL_Z_INDEX", Literals: []string{"100"}}, "ui_name"},
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "PRIMARY", Literals: []string{"#1a2b3c"}}, "css_value"},
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "ANIMATION_DURATION", Literals: []string{"300"}}, "ui_name"},
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "PAGE_SIZE", Literals: []string{"20"}}, "pagination"},
		{Signal{Kind: SigConstant, Path: "src/__fixtures__/a.ts", Name: "MAX", Literals: []string{"3"}}, "fixture_path"},
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "API_BASE", Literals: []string{"https://x"}}, "url_value"},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "res.status === 404", Literals: []string{"404"}}, "http_status"},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "process.env.NODE_ENV === 'production'", Literals: []string{"'production'"}}, "env_check"},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "저장되었습니다", Effect: "notice"}, "ui_feedback"},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "고객 정보를 찾을 수 없습니다", Effect: "throw"}, "missing_data"},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "토큰이 만료되었습니다", Effect: "throw"}, "technical_msg"},
		{Signal{Kind: SigTest, Path: "src/a.spec.ts", Name: "renders correctly"}, "generic_test"},
		{Signal{Kind: SigConstant, Path: "src/billing/a.ts", Name: "MAX_DISCOUNT", Literals: []string{"50000"}}, ""},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "주문 30분 전까지만 취소할 수 있습니다", Effect: "throw"}, ""},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "user.role !== 'SELLER'", Literals: []string{"'SELLER'"}}, ""},
		// a delete confirm dialog's "cannot be undone" line is a notice; thrown, it is a rule
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "삭제한 내용은 복구되지 않습니다.", Effect: "notice"}, "ui_notice"},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "종료된 패키지의 사용내역은 복구할 수 없습니다", Effect: "throw"}, ""},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "시나리오를 복사했지만 이름은 바꾸지 못했습니다.", Effect: "notice"}, "missing_data"},
		{Signal{Kind: SigMessage, Path: "src/a.ts", Message: "팝업이 차단되어 상담 기록을 열 수 없어요", Effect: "notice"}, "technical_msg"},
	}
	for _, c := range cases {
		if got := noiseOf(&c.s); got != c.want {
			t.Errorf("%+v: got %q want %q", c.s, got, c.want)
		}
	}
}

func TestClaimVariantsVerify(t *testing.T) {
	s := Signal{Kind: SigCondition, Text: "age < 6", Effect: "assign", Name: "rate", Value: "0.7"}
	text, ok := pickClaim(s, "  if (age < 6) rate = 0.7", outlang.KO)
	if !ok || text != "`age < 6` 이면 `rate` 를 0.7 로 정한다" {
		t.Fatalf("claim %q %v", text, ok)
	}
	// The message is not in the quote: fall back to the sentence without it.
	s = Signal{Kind: SigCondition, Text: "n > MAX", Effect: "throw", Message: "넘을 수 없습니다"}
	if text, ok := pickClaim(s, "if (n > MAX) {", outlang.KO); !ok || text != "`n > MAX` 이면 오류를 낸다" {
		t.Fatalf("fallback claim %q %v", text, ok)
	}
}

// A test whose describe names a symbol defined in two folders attaches to
// the one in its own folder, the same way every run (map order must not matter).
func TestTestAttachIsDeterministic(t *testing.T) {
	for range 20 {
		sigs := []Signal{
			sig(SigCondition, "src/a/x.ts", "src/a/x.ts#check", "p"),
			sig(SigCondition, "src/b/x.ts", "src/b/x.ts#check", "q"),
			sig(SigTest, "src/b/x.spec.ts", "", "rejects", "check"),
		}
		for _, c := range groupSignals(sigs, outlang.KO) {
			if c.Symbol == "src/b/x.ts#check" && len(c.Signals) != 2 {
				t.Fatalf("test should attach to src/b: %+v", c.Signals)
			}
		}
	}
}

// A condition whose branch shows a notice or a missing-data error gets no
// message weight; the second candidate stating a lead message ranks lower.
func TestMessageWeightAndRepeats(t *testing.T) {
	notice := &Candidate{Path: "src/crm/a.ts", Signals: []Signal{{Kind: SigCondition, Message: "알림톡 필수값이 없습니다.", Effect: "throw"}}}
	rule := &Candidate{Path: "src/crm/a.ts", Signals: []Signal{{Kind: SigCondition, Message: "발송 시각이 지나 자동 발송을 변경할 수 없습니다.", Effect: "throw"}}}
	score(notice, false, 0)
	score(rule, false, 0)
	if notice.Breakdown["message"] != 0 || rule.Breakdown["message"] != 2 {
		t.Fatalf("message weight: notice %v rule %v", notice.Breakdown, rule.Breakdown)
	}
	a := &Candidate{Key: "a", Score: 9, Breakdown: map[string]float64{}, Signals: []Signal{{Kind: SigCondition, Message: "차단된  쇼핑몰입니다."}}}
	b := &Candidate{Key: "b", Score: 8, Breakdown: map[string]float64{}, Signals: []Signal{{Kind: SigCondition, Message: "차단된 쇼핑몰입니다."}}}
	c := &Candidate{Key: "c", Score: 7, Breakdown: map[string]float64{}, Signals: []Signal{{Kind: SigCondition, Message: "다른 문구입니다."}}}
	scoreRepeats([]*Candidate{a, b, c})
	if a.Score != 9 || b.Score != 8+repeatWeight || b.Breakdown["repeat"] != repeatWeight || c.Score != 7 {
		t.Errorf("repeats: a %v b %v c %v", a.Score, b.Score, c.Score)
	}
}
