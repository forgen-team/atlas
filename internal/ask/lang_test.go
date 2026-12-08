package ask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/outlang"
)

// The L6 prompt asks for the workspace's output language (none stored =
// ko); the citation check keeps an English sentence whose identifiers and
// numbers are in the evidence, apostrophes included.
func TestAskOutputLanguage(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		return output(claim("The token's lifetime is set by `createAuthToken`.", asktest.Ref(user, "token.ts")))
	}, true)
	if _, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if sys := f.LastSystem(); !strings.Contains(sys, "Write the output in Korean (한국어).") || strings.Contains(sys, "{language}") {
		t.Fatalf("ko system:\n%s", sys)
	}
	if err := outlang.Save(ctx, d, outlang.EN); err != nil {
		t.Fatal(err)
	}
	turn, err := e.Ask(ctx, Input{Question: "Where is the auth token made?"}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if sys := f.LastSystem(); !strings.Contains(sys, "Write the output in English.") || strings.Contains(sys, "한국어") {
		t.Fatalf("en system:\n%s", sys)
	}
	if a := turn.Answer; a.Mode != ModeLLM || len(a.Claims) != 1 {
		t.Fatalf("English claim dropped: %+v", a)
	}
}

// A question asked in Korean is answered in Korean even when the workspace
// writes AI output in English (the screen showed Korean questions with
// English answers).
func TestAskKoreanQuestionInEnglishWorkspace(t *testing.T) {
	d := openDB(t)
	if err := outlang.Save(ctx, d, outlang.EN); err != nil {
		t.Fatal(err)
	}
	e, f := engine(t, d, func(user string) string {
		return output(claim("토큰은 `createAuthToken` 에서 만들어요.", asktest.Ref(user, "token.ts")))
	}, true)
	if _, err := e.Ask(ctx, Input{Question: "인증 토큰은 어디서 만들어요?"}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if sys := f.LastSystem(); !strings.Contains(sys, "Write the output in Korean (한국어).") {
		t.Fatalf("Korean question, en workspace:\n%s", sys)
	}
}
