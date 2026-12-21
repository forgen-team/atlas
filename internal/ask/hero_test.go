package ask

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/outlang"
)

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Sentence numbers map to the claims they became; a number that failed
// verification leaves the item, an item with none left is dropped.
func TestHeroItemsFollowKeptClaims(t *testing.T) {
	out := modelOutput{
		Answer: []sentence{{N: 1.0}, {N: 2.0}, {N: "3"}, {N: 4.0}},
		Hero: rawJSON(t, map[string]any{"kind": "Fields", "items": []any{
			map[string]any{"label": "수금일", "key": "수금일자", "default": "오늘", "claims": []any{1, 2}},
			map[string]any{"label": "담당자", "claims": []any{2}}, // sentence 2 was dropped
			map[string]any{"label": "메모", "key": "메모", "claims": []any{"3", 4, 4}},
			map[string]any{"label": "", "claims": []any{1}},          // no label
			map[string]any{"label": "번호 없음", "claims": []any{9}}, // no such sentence
		}}),
	}
	kept := []int{0, 2, 3} // sentence 2 (index 1) failed verification
	claims := []Claim{
		{Text: "a", Evidence: []Cited{{Ref: "E1"}}},
		{Text: "c", Evidence: []Cited{{Ref: "E2"}}},
		{Text: "d", Evidence: []Cited{{Ref: "E2"}}},
	}
	quotes := map[string]string{"E1": "const 수금일자 = today()", "E2": "memo: 메모"}
	hero, faces := heroBlocks(out, kept, claims, quotes, nil)
	if hero == nil || hero.Kind != HeroFields || len(faces) != 0 {
		t.Fatalf("hero %+v faces %+v", hero, faces)
	}
	want := []HeroItem{
		{Label: "수금일", Key: "수금일자", Default: "오늘", Claims: []int{1}},
		{Label: "메모", Key: "메모", Claims: []int{2, 3}},
	}
	if !reflect.DeepEqual(hero.Items, want) {
		t.Errorf("items\n got %+v\nwant %+v", hero.Items, want)
	}
}

// Without "n" the position is the number; a key not in the cited code nor
// the call chain is cleared; layers outside the kind's list are dropped.
func TestHeroKeyMustBeCited(t *testing.T) {
	out := modelOutput{
		Answer: []sentence{{}, {}},
		Hero: rawJSON(t, map[string]any{"kind": "steps", "items": []any{
			map[string]any{"label": "등록 요청", "key": "POST /v2/receipts", "layer": "API", "claims": []any{1}},
			map[string]any{"label": "기록", "key": "insertReceiptRow", "layer": "db", "claims": []any{2}},
		}}),
	}
	claims := []Claim{{Evidence: []Cited{{Ref: "E1"}}}, {Evidence: []Cited{{Ref: "E1"}}}}
	hero, _ := heroBlocks(out, []int{0, 1}, claims, map[string]string{"E1": "post('', handler)"}, []string{"POST /v2/receipts"})
	if hero == nil || len(hero.Items) != 2 {
		t.Fatalf("hero %+v", hero)
	}
	if got := hero.Items[0]; got.Key != "POST /v2/receipts" || got.Layer != "api" {
		t.Errorf("route key is in the chain, layer api: %+v", got)
	}
	if got := hero.Items[1]; got.Key != "" || got.Layer != "" {
		t.Errorf("made-up key and unknown layer cleared: %+v", got)
	}
}

// Unknown kinds and malformed blocks are dropped (the answer still stands);
// faces repeat no kind and a face leads when the hero is gone.
func TestHeroFacesAndMalformed(t *testing.T) {
	item := map[string]any{"label": "x", "claims": []any{1}}
	out := modelOutput{
		Answer: []sentence{{}},
		Hero:   json.RawMessage(`"not a block"`),
		Faces: rawJSON(t, []any{
			map[string]any{"kind": "table", "items": []any{item}},
			map[string]any{"kind": "checks", "items": []any{item}},
			map[string]any{"kind": "checks", "items": []any{item}},
			map[string]any{"kind": "steps", "items": []any{item}},
			map[string]any{"kind": "people", "items": []any{item}},
			map[string]any{"kind": "fields", "items": []any{item}},
		}),
	}
	hero, faces := heroBlocks(out, []int{0}, []Claim{{}}, nil, nil)
	if hero == nil || hero.Kind != HeroChecks {
		t.Fatalf("first valid face leads: %+v", hero)
	}
	kinds := []string{}
	for _, f := range faces {
		kinds = append(kinds, f.Kind)
	}
	if !reflect.DeepEqual(kinds, []string{HeroSteps, HeroPeople}) {
		t.Errorf("faces %v", kinds)
	}
	if h, f := heroBlocks(modelOutput{Answer: []sentence{{}}}, []int{0}, []Claim{{}}, nil, nil); h != nil || f != nil {
		t.Errorf("no hero: %+v %+v", h, f)
	}
}

// The contract asks for the hero on a feature question, not on an impact one.
func TestContractHero(t *testing.T) {
	c := contractFor(outlang.KO, false)
	for _, want := range []string{`"hero":{"kind":"fields|steps|checks|people"`, `"faces":[`, `number "n"`} {
		if !strings.Contains(c, want) {
			t.Errorf("contract lacks %q", want)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(c), "}") || strings.Count(c, `"unseen":[`) != 1 {
		t.Errorf("schema broken:\n%s", c[strings.LastIndex(c, "Output:"):])
	}
	if strings.Contains(contractFor(outlang.KO, true), `"hero"`) {
		t.Errorf("impact contract has no hero")
	}
}

// End to end: the hero reaches the stored answer and points at the claims
// that passed; the item resting on a removed sentence is gone.
func TestAskHeroEndToEnd(t *testing.T) {
	d := openDB(t)
	e, _ := engine(t, d, func(user string) string {
		code := asktest.Ref(user, "token.ts")
		b, _ := json.Marshal(map[string]any{
			"answer": []any{
				map[string]any{"n": 1, "role": "answer", "text": "`createAuthToken` 이 토큰을 발급한다.", "evidenceIds": []string{code}},
				map[string]any{"n": 2, "role": "behavior", "text": "토큰 유효 시간은 60 분이다.", "evidenceIds": []string{code}},
				map[string]any{"n": 3, "role": "behavior", "text": "`createAuthToken` 은 `ttl` 을 30 으로 둔다.", "evidenceIds": []string{code}},
			},
			"hero": map[string]any{"kind": "steps", "items": []any{
				map[string]any{"label": "토큰 발급", "key": "createAuthToken", "layer": "process", "claims": []int{1}},
				map[string]any{"label": "60분 유효", "claims": []int{2}},
				map[string]any{"label": "30으로 둠", "key": "ttl", "claims": []int{3}},
			}},
			"unknowns": []any{}, "unseen": []string{},
		})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	a := turn.Answer
	if len(a.Claims) != 2 || a.Hero == nil {
		t.Fatalf("claims %d hero %+v", len(a.Claims), a.Hero)
	}
	if got := a.Hero.Items; len(got) != 2 || got[0].Label != "토큰 발급" || got[0].Key != "createAuthToken" || !reflect.DeepEqual(got[1].Claims, []int{2}) {
		t.Errorf("hero items %+v", got)
	}
	saved, err := GetThread(ctx, d, ws, turn.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if h := saved.Turns[0].Answer.Hero; h == nil || len(h.Items) != 2 {
		t.Errorf("hero not stored: %+v", h)
	}
}
