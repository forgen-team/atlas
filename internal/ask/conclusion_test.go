package ask

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/outlang"
)

// conclusionCase builds a model output of three numbered sentences whose
// second failed verification (kept: sentences 1 and 3 → claims 1 and 2).
func conclusionCase(t *testing.T, c any) (modelOutput, []int, []Claim) {
	t.Helper()
	out := modelOutput{Answer: []sentence{{N: 1.0}, {N: 2.0}, {N: 3.0}}}
	if c != nil {
		out.Conclusion = rawJSON(t, c)
	}
	claims := []Claim{
		{Text: "수금 화면에서 수금 완료를 누르면 수금 등록 요청을 보낸다."},
		{Text: "서버는 `createReceipts` 로 수금과 수금상세를 저장하고 미수금을 다시 계산한다. 결제는 3 단계로 나뉜다."},
	}
	return out, []int{0, 2}, claims
}

// A conclusion on kept sentences stays; its numbers map to claim numbers and
// backticks and extra spaces go.
func TestConclusionKept(t *testing.T) {
	out, kept, claims := conclusionCase(t, map[string]any{
		"text":   "  결국 수금 완료를 누르면 수금 등록 요청이 가고,  서버가 수금·수금상세를 `저장`한 뒤 미수금을 다시 계산한다.",
		"claims": []any{1, "3", 3.0},
	})
	got := conclusionOf(out, kept, claims)
	want := &Conclusion{Text: "수금 완료를 누르면 수금 등록 요청이 가고, 서버가 수금·수금상세를 저장한 뒤 미수금을 다시 계산한다.", Claims: []int{1, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// What the verification did not back is not concluded: citing a dropped
// sentence, citing none, a number or code name the claims do not state.
func TestConclusionDropped(t *testing.T) {
	cases := map[string]any{
		"cites a dropped sentence": map[string]any{"text": "결국 수금을 저장한다.", "claims": []any{1, 2}},
		"cites nothing":            map[string]any{"text": "결국 수금을 저장한다.", "claims": []any{}},
		"cites no such sentence":   map[string]any{"text": "결국 수금을 저장한다.", "claims": []any{9}},
		"adds a number":            map[string]any{"text": "결국 수금을 5 단계로 저장한다.", "claims": []any{3}},
		"adds a code name":         map[string]any{"text": "결국 saveReceiptRows 가 수금을 저장한다.", "claims": []any{3}},
		"adds a path":              map[string]any{"text": "결국 /v2/receipts 로 보낸다.", "claims": []any{1}},
		"empty":                    map[string]any{"text": "  ", "claims": []any{1}},
		"too long":                 map[string]any{"text": strings.Repeat("수금", conclusionMax), "claims": []any{1}},
		"one past the bound":       map[string]any{"text": strings.Repeat("수", conclusionMax+1), "claims": []any{1}},
		"malformed":                "결국 수금을 저장한다.",
	}
	for name, c := range cases {
		out, kept, claims := conclusionCase(t, c)
		if got := conclusionOf(out, kept, claims); got != nil {
			t.Errorf("%s: kept %+v", name, got)
		}
	}
	out, kept, claims := conclusionCase(t, nil)
	if got := conclusionOf(out, kept, claims); got != nil {
		t.Errorf("none given: %+v", got)
	}
	out.Conclusion = json.RawMessage("null")
	if got := conclusionOf(out, kept, claims); got != nil {
		t.Errorf("null: %+v", got)
	}
}

// A long gist under the bound stays whole (the page wraps it, never cuts it).
func TestConclusionLongKept(t *testing.T) {
	text := strings.Repeat("수금을 저장하고 ", 22) + "끝냅니다."
	if n := len([]rune(text)); n <= 160 || n > conclusionMax {
		t.Fatalf("case length %d", n)
	}
	out, kept, claims := conclusionCase(t, map[string]any{"text": text, "claims": []any{1}})
	if got := conclusionOf(out, kept, claims); got == nil || got.Text != text {
		t.Errorf("got %+v", got)
	}
}

// Numbers and code names the cited claims state may be repeated.
func TestConclusionRepeatsCited(t *testing.T) {
	out, kept, claims := conclusionCase(t, map[string]any{"text": "결국 createReceipts 가 3 단계로 저장한다.", "claims": []any{3}})
	if got := conclusionOf(out, kept, claims); got == nil || !reflect.DeepEqual(got.Claims, []int{2}) {
		t.Errorf("got %+v", got)
	}
}

// Without "n" a sentence's position is its number.
func TestConclusionByPosition(t *testing.T) {
	out := modelOutput{Answer: []sentence{{}, {}}, Conclusion: rawJSON(t, map[string]any{"text": "결국 수금을 저장한다.", "claims": []any{2}})}
	got := conclusionOf(out, []int{0, 1}, []Claim{{Text: "a"}, {Text: "b"}})
	if got == nil || !reflect.DeepEqual(got.Claims, []int{2}) {
		t.Errorf("got %+v", got)
	}
}

// The feature contract asks for the conclusion inside one schema; the impact one does not.
func TestContractConclusion(t *testing.T) {
	c := contractFor(outlang.KO, false)
	if !strings.Contains(c, `"conclusion":{"text"`) || !strings.Contains(c, `In "conclusion"`) {
		t.Errorf("contract lacks the conclusion")
	}
	schema := c[strings.LastIndex(c, "Output:")+len("Output: only the JSON schema below."):]
	var v map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(strings.TrimSpace(schema), "…", "")), &v); err != nil {
		t.Errorf("schema is not JSON: %v\n%s", err, schema)
	}
	if strings.Contains(contractFor(outlang.KO, true), `"conclusion"`) {
		t.Errorf("impact contract has no conclusion")
	}
}

// End to end: the conclusion reaches the stored answer; one resting on a
// sentence that failed is not stored, and the answer still stands.
func TestAskConclusionEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		name   string
		claims []int
		want   bool
	}{{"kept", []int{1}, true}, {"rests on a removed sentence", []int{1, 2}, false}} {
		d := openDB(t)
		e, _ := engine(t, d, func(user string) string {
			code := asktest.Ref(user, "token.ts")
			b, _ := json.Marshal(map[string]any{
				"answer": []any{
					map[string]any{"n": 1, "role": "answer", "text": "로그인하면 토큰을 발급한다.", "evidenceIds": []string{code}},
					map[string]any{"n": 2, "role": "behavior", "text": "토큰 유효 시간은 60 분이다.", "evidenceIds": []string{code}},
				},
				"conclusion": map[string]any{"text": "결국 로그인하면 토큰을 발급한다.", "claims": tc.claims},
				"unknowns":   []any{}, "unseen": []string{},
			})
			return string(b)
		}, true)
		turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
		if err != nil {
			t.Fatal(err)
		}
		if got := turn.Answer.Conclusion != nil; got != tc.want {
			t.Errorf("%s: conclusion %+v", tc.name, turn.Answer.Conclusion)
		}
		saved, err := GetThread(ctx, d, ws, turn.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if got := saved.Turns[0].Answer.Conclusion; (got != nil) != tc.want || (got != nil && got.Text != "로그인하면 토큰을 발급한다.") {
			t.Errorf("%s: stored %+v", tc.name, got)
		}
	}
}

// The markdown export leads the answer with the conclusion; an old answer has none.
func TestMarkdownConclusion(t *testing.T) {
	turn := Turn{Question: "q", Answer: &Answer{Mode: ModeLLM, Claims: []Claim{{Text: "a"}}, Conclusion: &Conclusion{Text: "결국 a 한다.", Claims: []int{1}}}}
	if md := Markdown(Thread{Title: "t", Turns: []Turn{turn}}); !strings.Contains(md, "> 결국 a 한다.\n") {
		t.Errorf("no conclusion:\n%s", md)
	}
	turn.Answer.Conclusion = nil
	if md := Markdown(Thread{Title: "t", Turns: []Turn{turn}}); strings.Contains(md, "> ") {
		t.Errorf("old answer got a quote:\n%s", md)
	}
}

func TestConclusionDropsFillerLead(t *testing.T) {
	for in, want := range map[string]string{
		"결국 수금 화면에서 입력하면 서버가 저장합니다.":      "수금 화면에서 입력하면 서버가 저장합니다.",
		"요약하면, 서버가 수금을 저장합니다.":            "서버가 수금을 저장합니다.",
		"In short, the server stores it.": "The server stores it.",
		"결국은 서버가 저장합니다.":                  "결국은 서버가 저장합니다.",
		"수금 화면에서 입력하면 서버가 저장합니다.":         "수금 화면에서 입력하면 서버가 저장합니다.",
	} {
		if got := dropLead(in); got != want {
			t.Errorf("dropLead(%q) = %q, want %q", in, got, want)
		}
	}
}
