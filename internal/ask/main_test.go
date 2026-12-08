package ask

import (
	"os"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: they check the Korean screen
// words word for word. TestAnswerEnglish checks the English default.
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

// TestAnswerEnglish: an answer stored in Korean reads back with its fixed
// words in English, and the export is English.
func TestAnswerEnglish(t *testing.T) {
	before := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(before) })
	i18n.SetLang(i18n.English)
	a := &Answer{Mode: ModeLLM, Claims: []Claim{{Text: "a", Grade: evidence.GradeCode}},
		Removed: []Removed{{Claim: "b", Reason: "근거 묶음에 없는 id"}, {Claim: "b", Reason: "made by hand"}},
		Unknowns: []Unknown{
			{Question: "b — 맞나요?", Why: "검증 실패: 근거 묶음에 없는 id, 인용문이 근거 원문에 없음", FromClaim: "b."},
			{Question: "q?", Why: "근거 묶음에서 답을 찾지 못함"},
			{Question: "c — 맞나요?", Why: "model's own why"},
		}}
	a.localize()
	if a.Removed[0].Reason != "id not in the evidence pack" || a.Removed[1].Reason != "made by hand" {
		t.Errorf("removed %+v", a.Removed)
	}
	if u := a.Unknowns[0]; u.Question != "b — is that right?" || u.Why != "verification failed: id not in the evidence pack, the quote is not in the evidence text" {
		t.Errorf("failed claim %+v", u)
	}
	if u := a.Unknowns[1]; u.Why != "no answer found in the evidence pack" {
		t.Errorf("no answer %+v", u)
	}
	if u := a.Unknowns[2]; u.Question != "c — 맞나요?" || u.Why != "model's own why" {
		t.Errorf("model unknown changed: %+v", u)
	}
	md := Markdown(Thread{Title: "t", Turns: []Turn{{Question: "q", Prediction: "p", Answer: a}, {Question: "q2"}}})
	for _, want := range []string{"## Question 1. q", "**My guess**: p", "● confirmed by code", "Not confirmed by the evidence · Questions for the code's maintainers", "No AI answer", "**Evidence**"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if got := asQuestion("x."); got != "x — is that right?" {
		t.Errorf("asQuestion = %q", got)
	}
	// The tail follows the sentence, not the screen: a Korean claim keeps
	// " — 맞나요?" on an English screen.
	if got := asQuestion("주문은 취소 뒤 출고를 멈춰요."); got != "주문은 취소 뒤 출고를 멈춰요 — 맞나요?" {
		t.Errorf("asQuestion ko = %q", got)
	}
	ko := &Answer{Unknowns: []Unknown{{Question: "주문은 멈춰요 — is that right?", FromClaim: "주문은 멈춰요."}}}
	ko.localize()
	if q := ko.Unknowns[0].Question; q != "주문은 멈춰요 — 맞나요?" {
		t.Errorf("localized Korean claim = %q", q)
	}
}

// On a Korean screen an English claim keeps the English tail.
func TestQuestionTailFollowsSentence(t *testing.T) {
	if got := asQuestion("Orders stop shipping after cancel."); got != "Orders stop shipping after cancel — is that right?" {
		t.Errorf("asQuestion en on ko screen = %q", got)
	}
}

// A sentence that failed verification reads as a person's line in the
// answer's language, not the checker's message (the screen showed
// "verification failed: …" as what is missing).
func TestClaimMissingReadable(t *testing.T) {
	before := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(before) })
	i18n.SetLang(i18n.English)
	a := &Answer{Unknowns: []Unknown{
		{Question: "주문은 취소 뒤 출고를 멈춰요 — 맞나요?", Why: "verification failed: the claim's values or names are not in the evidence, no verified evidence left", FromClaim: "주문은 취소 뒤 출고를 멈춰요."},
		{Question: "Orders stop shipping after cancel — is that right?", Why: "검증 실패: 인용문이 근거 원문에 없음", FromClaim: "Orders stop shipping after cancel."},
		{Question: "결제는 몇 번 다시 시도하나요?", Why: "model's own why"},
	}}
	a.localize()
	if m := a.Unknowns[0].Missing; m != "근거에서 이 문장의 값이나 이름을 찾지 못했어요." {
		t.Errorf("ko claim missing = %q", m)
	}
	if m := a.Unknowns[1].Missing; m != "The quoted words are not in the evidence text." {
		t.Errorf("en claim missing = %q", m)
	}
	if m := a.Unknowns[2].Missing; m != "" {
		t.Errorf("model unknown got a missing line: %q", m)
	}
	for _, u := range a.Unknowns[:2] {
		if strings.Contains(u.Missing, "verification failed") || strings.Contains(u.Missing, "검증 실패") {
			t.Errorf("checker message in missing: %+v", u)
		}
	}
	if got := claimMissing(nil, "주문은 멈춰요."); got != "이 문장을 받쳐 줄 근거가 남지 않았어요." {
		t.Errorf("no reasons = %q", got)
	}
}
