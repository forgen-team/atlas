package terms

import (
	"reflect"
	"slices"
	"testing"
)

func TestSplitIdent(t *testing.T) {
	for in, want := range map[string][]string{
		"refundOrder":     {"refund", "order"},
		"RefundOrder":     {"refund", "order"},
		"refund_order":    {"refund", "order"},
		"refund-order.ts": {"refund", "order", "ts"},
		"getHTTPResponse": {"get", "http", "response"},
		"userID":          {"user", "id"},
		"OAuth2Token":     {"o", "auth2", "token"},
		"고객Id":            {"고객", "id"},
		"DISCOUNT_RATE":   {"discount", "rate"},
		"refund":          {"refund"},
	} {
		if got := SplitIdent(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%s → %v want %v", in, got, want)
		}
	}
	if v := Variants("refundOrder"); !reflect.DeepEqual(v, []string{"refundorder", "refund_order", "refund-order"}) {
		t.Errorf("variants %v", v)
	}
	if v := Variants("refund"); v != nil {
		t.Errorf("one word has no variants: %v", v)
	}
}

func keys(cs []Concept) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

func TestConceptsBridgeKoreanAndCode(t *testing.T) {
	x := New(map[string][]string{"본부금": {"headquarterFee"}}, map[string][]string{"관세청": {"kcs"}})
	cs := x.Concepts("환불금액은 어디서 계산하나? `cancelSubscription` 과 본부금, 관세청 로그인")
	if want := []string{"cancelSubscription", "환불", "금액", "계산", "본부금", "관세청", "로그인"}; !reflect.DeepEqual(keys(cs), want) {
		t.Fatalf("keys %v want %v", keys(cs), want)
	}
	byKey := map[string]Concept{}
	for _, c := range cs {
		byKey[c.Key] = c
	}
	for key, want := range map[string][]string{
		"cancelSubscription": {"cancelsubscription", "cancel_subscription", "cancel-subscription"},
		"환불":                 {"refund"},
		"금액":                 {"amount"},
		"본부금":                {"headquarterFee", "headquarter_fee"},
		"관세청":                {"kcs"},
		"로그인":                {"login", "signin", "sign_in", "sign-in"},
	} {
		for _, w := range want {
			if !slices.Contains(byKey[key].Terms, w) {
				t.Errorf("%s lacks %q: %v", key, w, byKey[key].Terms)
			}
		}
	}
	if f := byKey["본부금"].From; !slices.Contains(f, FromCard) {
		t.Errorf("card source: %v", f)
	}
	if f := byKey["관세청"].From; !slices.Contains(f, FromGloss) {
		t.Errorf("gloss source: %v", f)
	}
	if !byKey["cancelSubscription"].Ident || byKey["환불"].Ident {
		t.Errorf("ident flags")
	}
	if c := (*Expander)(nil).Concepts("`refund` 는?"); len(c) != 1 || !slices.Contains(c[0].Terms, "환불") {
		t.Errorf("code word gets its Korean word: %+v", c)
	}
	if got := x.Concepts("어디서 하나 처리"); len(got) != 0 {
		t.Errorf("stopwords only: %v", got)
	}
	if got := keys(x.Concepts("인증 토큰은 어디서 만들어지나? 평가")); !reflect.DeepEqual(got, []string{"인증", "토큰", "만들", "평가"}) {
		t.Errorf("prefix and unknown words: %v", got)
	}
}

func TestGlosses(t *testing.T) {
	g := newGlossCount()
	for _, text := range []string{
		"환불(refund) 정책을 바꾼다. 관세청(KCS) 고시",
		"## 환불 처리\n`refund`(환불) 는 하루 뒤. fix(청구) 수정",
		"부분 환불(refund) 도 같다. fix(결제)",
		"관세청(KCS) 청구",
		"한 번만: 정산(settle)",
		"공통(shared) 모듈", "공통(shared) 타입",
		"청구(claim) 와 결제(claim)", "청구(claim)",
	} {
		g.add(text)
	}
	got := g.pairs()
	if !reflect.DeepEqual(got["환불"], []string{"refund"}) || !reflect.DeepEqual(got["관세청"], []string{"KCS"}) {
		t.Errorf("pairs %v", got)
	}
	for _, word := range []string{"청구", "결제", "정산", "공통"} {
		if _, ok := got[word]; ok && word != "청구" {
			t.Errorf("%s should not be glossed: %v", word, got[word])
		}
	}
	if !reflect.DeepEqual(got["청구"], []string{"claim"}) {
		t.Errorf("청구 keeps claim (2 of 3 glosses), not fix: %v", got["청구"])
	}
}

// A sentence about a limit reaches code names in either language, filler
// words drop out, and an abbreviation that starts with a digit stays whole.
func TestTaskSentences(t *testing.T) {
	var x *Expander
	ko := x.Concepts("무료 플랜의 웹사이트 개수 제한을 바꾸고 싶다")
	if got := keys(ko); !reflect.DeepEqual(got, []string{"무료", "플랜", "웹사이트", "개수", "제한", "바꾸고"}) {
		t.Errorf("ko keys %v", got)
	}
	all := Terms(ko)
	for _, w := range []string{"free", "plan", "website", "count", "limit"} {
		if !slices.Contains(all, w) {
			t.Errorf("ko: %s not searched (%v)", w, all)
		}
	}
	en := x.Concepts("I want to change the 2FA lockout duration")
	if got := keys(en); !reflect.DeepEqual(got, []string{"change", "2FA", "lockout", "duration"}) {
		t.Errorf("en keys %v", got)
	}
	if fa := en[1].Terms; !slices.Contains(fa, "two-factor") || !slices.Contains(fa, "twofactor") {
		t.Errorf("2FA spellings %v", fa)
	}
}

// Two words written apart join when a known word runs two runes or more
// into the second ("수신 거부한" → 수신거부), not when the known word is
// the first word alone ("문자 보낼") or runs one rune into the second.
func TestConceptsJoinSpacedWords(t *testing.T) {
	x := New(map[string][]string{"수신거부": {"refusal"}, "문자": {"message"}, "환자정": {"x"}}, nil)
	cs := x.Concepts("문자 보낼 때 수신 거부한 환자 정보")
	if want := []string{"문자", "보낼", "수신거부", "환자", "정보"}; !reflect.DeepEqual(keys(cs), want) {
		t.Fatalf("keys %v want %v", keys(cs), want)
	}
	for _, c := range cs {
		if c.Key == "수신거부" && !slices.Contains(c.Terms, "refusal") {
			t.Fatalf("joined terms %v", c.Terms)
		}
	}
}

// TestAskedConcepts: the noun right after an interrogative determiner is
// what the question asks for, unless the question also says it plainly.
func TestAskedConcepts(t *testing.T) {
	got := map[string]bool{}
	for _, c := range New(nil, nil).Concepts("워크플로우에 태그를 새로 만들어서 붙이면 어떤 요청이 가고, 어디 테이블에 저장돼? 태그 목록은?") {
		got[c.Key] = c.Asked
	}
	for key, want := range map[string]bool{"요청": true, "테이블": true, "태그": false, "목록": false} {
		if got[key] != want {
			t.Errorf("%s asked = %v, want %v (%v)", key, got[key], want, got)
		}
	}
	for _, c := range New(nil, nil).Concepts("어떤 요청이 가고 요청 본문은 뭐야") {
		if c.Key == "요청" && c.Asked {
			t.Error("요청 said plainly too: not asked")
		}
	}
}

// A word written with its number is the known word with the number
// ("2단계 인증" is two-factor, not a step).
func TestConceptsNumberedWord(t *testing.T) {
	cs := (&Expander{}).Concepts("인스턴스 전체에 2단계 인증 강제 설정을 켜면")
	if two := (&Expander{}).Concepts("2단계 승인은"); len(two) == 0 || two[0].Key != "2단계" {
		t.Errorf("numbered word alone: %v", two)
	}
	var keys []string
	for _, c := range cs {
		keys = append(keys, c.Key)
		if c.Key == "2단계인증" && !slices.Contains(c.Terms, "mfa") {
			t.Errorf("2단계인증 terms %v", c.Terms)
		}
	}
	if !slices.Contains(keys, "2단계인증") || slices.Contains(keys, "단계") || slices.Contains(keys, "인증") {
		t.Errorf("keys %v", keys)
	}
}
