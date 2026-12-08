package ask

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/cards"
)

// 모름을 하나씩 물어볼 것에 넣는 동작은 없어졌지만, 그때 넣어 둔 기록
// (ask_unknown_cards)은 남는다: 턴은 그 번호를 그대로 보여 주고, 카드로
// 저장은 이미 들어간 모름을 다시 넣지 않는다.
func TestStoredAskedUnknownsStay(t *testing.T) {
	d := openDB(t)
	e, _ := engine(t, d, func(user string) string {
		b, err := json.Marshal(map[string]any{
			"answer":   []any{claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", asktest.Ref(user, "token.ts"))},
			"unknowns": []any{map[string]string{"question": "토큰 갱신 주기는?", "why": "근거 없음"}, map[string]string{"question": "만료 뒤 처리는?", "why": "근거 없음"}},
			"unseen":   []string{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.Answer.Claims) != 1 || len(turn.Answer.Unknowns) != 2 {
		t.Fatalf("answer %+v", turn.Answer)
	}
	// 예전에 하나씩 넣어 둔 모름 1번(질문 카드 + 기록).
	q, err := cards.ToQuestion(ctx, d, ws, "narrated", "만료 뒤 처리는?", "근거 없음")
	if err != nil {
		t.Fatal(err)
	}
	if err := recordAsked(ctx, d, turn.ID, 1, q.ID); err != nil {
		t.Fatal(err)
	}
	got, err := GetTurn(ctx, d, ws, turn.ID)
	if err != nil || !reflect.DeepEqual(got.AskedUnknowns, []int{1}) || got.CardID != "" {
		t.Fatalf("turn with stored asked: %+v %v", got.AskedUnknowns, err)
	}
	created, err := SaveCard(ctx, d, ws, turn.ID, "")
	if err != nil || len(created.Questions) != 1 || created.Questions[0].Title != "토큰 갱신 주기는?" {
		t.Fatalf("save card: %+v %v", created.Questions, err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM cards WHERE kind = 'question' AND title = '만료 뒤 처리는?'`); n != 1 {
		t.Errorf("unknown put twice: %d question cards", n)
	}
	got, _ = GetTurn(ctx, d, ws, turn.ID)
	if !reflect.DeepEqual(got.AskedUnknowns, []int{0, 1}) {
		t.Errorf("asked after save: %v", got.AskedUnknowns)
	}
}
