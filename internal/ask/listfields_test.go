package ask

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

func quoteItem(ref, quote string) Item {
	return Item{Ref: ref, Evidence: evidence.Evidence{Quote: quote}}
}

func rowKeys(fs []HeroItem) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, f.Key)
	}
	return out
}

// A list row gets its element's fields under it, from the element's type
// when the list is declared with one, else from where the list is walked.
func TestListElemFields(t *testing.T) {
	typed := []Item{
		quoteItem("E1", "export interface SaveBody {\n  orders: OrderLine[];\n  memo?: string;\n}"),
		quoteItem("E2", "/** one line */\nexport type OrderLine = {\n  /** product code */\n  code: string;\n  qty?: number;\n  options: { color: string; size: string };\n  price: number | null;\n};"),
	}
	walked := []Item{
		quoteItem("E3", "for (const [i, line] of 수리견적.entries()) {\n  const {\n    id,\n    견적명: 입력견적명,\n    일투여량,\n    투약일수 = 1,\n    // 앞서 처리된 줄\n    단가,\n    ...rest\n  } = line"),
	}
	cases := []struct {
		name  string
		items []Item
		hero  []HeroItem
		want  []string
		ref   string
	}{
		{"from the element's type: its own fields, not nested ones", typed,
			[]HeroItem{{Label: "주문 줄", Key: "orders", Claims: []int{1}}, {Label: "메모", Key: "memo", Claims: []int{2}}},
			[]string{"orders", "code", "qty", "options", "price", "memo"}, "E2"},
		{"from where the list is walked: the destructured names", walked,
			[]HeroItem{{Label: "견적 목록", Key: "body.수리견적", Claims: []int{1}}},
			[]string{"body.수리견적", "id", "견적명", "일투여량", "투약일수", "단가"}, "E3"},
		{"a field the answer already lists is not added again", walked,
			[]HeroItem{{Label: "견적 목록", Key: "수리견적", Claims: []int{1}}, {Label: "단가", Key: "단가", Claims: []int{2}}},
			[]string{"수리견적", "id", "견적명", "일투여량", "투약일수", "단가"}, "E3"},
		{"a list the answer already broke down keeps its rows", walked,
			[]HeroItem{{Label: "견적 목록", Key: "수리견적", Claims: []int{1}}, {Label: "일투여량", Key: "일투여량", Sub: true, Claims: []int{1}}},
			[]string{"수리견적", "일투여량"}, ""},
		{"no code shows the element: nothing added", typed,
			[]HeroItem{{Label: "메모", Key: "memo", Claims: []int{1}}},
			[]string{"memo"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &Hero{Kind: HeroFields, Items: c.hero}
			listElemFields(h, c.items)
			if got := rowKeys(h.Items); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("rows %v, want %v", got, c.want)
			}
			for _, it := range h.Items {
				if len(it.Claims) > 0 { // the answer's own rows
					continue
				}
				if !it.Sub || it.Ref != c.ref || it.Label != it.Key {
					t.Errorf("added row %+v: sub, read from %s, no sentence", it, c.ref)
				}
			}
		})
	}
	h := &Hero{Kind: HeroFields, Items: []HeroItem{{Label: "주문 줄", Key: "orders", Claims: []int{1}}}}
	listElemFields(h, typed)
	if h.Items[1].Detail != "string" || h.Items[4].Detail != "number | null" {
		t.Errorf("a type's field keeps its type as the format: %+v", h.Items)
	}
	steps := &Hero{Kind: HeroSteps, Items: []HeroItem{{Label: "저장", Key: "orders", Claims: []int{1}}}}
	if listElemFields(steps, typed); len(steps.Items) != 1 {
		t.Errorf("only a fields block gets element rows: %+v", steps.Items)
	}
}

// A list whose elements only the code read for an unknown shows gets its
// element rows once the rounds are done.
func TestListElemFieldsAfterReading(t *testing.T) {
	d := openDB(t)
	body, syms := functionsFile([][2]string{{"loopRows", "export function loopRows() {\n  for (const [i, t] of userId.entries()) {\n    const { ttl, scope } = t\n  }\n  return 7;\n}"}})
	addCodeFile(t, d, "src/rows/loop.ts", body, syms)
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			s := claim("`createAuthToken` 이 토큰을 만든다.", code)
			s["n"] = 1
			b, _ := json.Marshal(map[string]any{
				"answer":   []any{s},
				"hero":     map[string]any{"kind": "fields", "items": []any{map[string]any{"label": "사용자 목록", "key": "userId", "detail": "목록", "claims": []int{1}}}},
				"unknowns": []any{map[string]any{"question": "`loopRows` 는 무엇을 반환하나요?", "evidenceIds": []string{code}, "missing": "`loopRows` 의 반환값"}},
			})
			return string(b)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     "U1",
			"answer": []any{map[string]any{"text": "`loopRows` 는 7 을 반환한다.", "evidenceIds": []string{refWith(user, "return 7;")}}},
		}}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Answer.Hero == nil {
		t.Fatal("no hero")
	}
	if got := rowKeys(turn.Answer.Hero.Items); !reflect.DeepEqual(got, []string{"userId", "ttl", "scope"}) {
		t.Errorf("rows %v: the list's element fields from the code read in the rounds", got)
	}
}
