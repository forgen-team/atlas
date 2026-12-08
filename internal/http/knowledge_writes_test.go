package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/review"
)

// 고쳐서 승인 through the API: the card detail shows the fixed sentence,
// undo the original; text with another verdict is 400.
func TestFixClaimAPI(t *testing.T) {
	ctx := context.Background()
	m := todayManager(t)
	ws := todayWorkspace(t, m, "acme")
	ev := evidence.Evidence{WorkspaceID: ws.ID, Kind: evidence.KindDocSection, Quote: "세션은 30분 후 만료", Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, ws.DB(), &ev); err != nil {
		t.Fatal(err)
	}
	created, err := cards.Create(ctx, ws.DB(), cards.NewCard{WorkspaceID: ws.ID, Kind: "policy", Title: "세션 만료", Origin: "extracted",
		Claims: []cards.NewClaim{{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{ev.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	base := "/v1/workspaces/acme"
	path := base + "/claims/" + created.Card.Claims[0].ID + "/review"
	if code := send(t, h, "POST", path, `{"verdict":"rejected","text":"다른 문장"}`, nil); code != http.StatusBadRequest {
		t.Errorf("text with rejected: %d, want 400", code)
	}
	var claim cards.Claim
	if code := send(t, h, "POST", path, `{"verdict":"confirmed","text":"세션은 30분 동안 쓰지 않으면 만료된다."}`, &claim); code != http.StatusOK ||
		claim.Text != "세션은 30분 동안 쓰지 않으면 만료된다." || claim.OriginalText != "세션은 30분 후 만료된다." || claim.Status != cards.Confirmed {
		t.Fatalf("fix: %d %+v", code, claim)
	}
	var card cards.Card
	if send(t, h, "GET", base+"/cards/"+created.Card.ID, "", &card); card.Claims[0].Text != claim.Text {
		t.Errorf("card detail shows %q", card.Claims[0].Text)
	}
	var undone cards.Claim
	if code := send(t, h, "POST", path, `{"verdict":"undo"}`, &undone); code != http.StatusOK || undone.Text != "세션은 30분 후 만료된다." || undone.OriginalText != "" {
		t.Fatalf("undo: %d %+v", code, undone)
	}
}

// 답 붙여넣기 on a question card: the answer becomes a confirmed tacit card
// and the question leaves 물어볼 것; a second answer is 409, a non-question 400.
func TestAnswerQuestionAPI(t *testing.T) {
	ctx := context.Background()
	m := todayManager(t)
	ws := todayWorkspace(t, m, "acme")
	q, err := cards.ToQuestion(ctx, ws.DB(), ws.ID, "narrated", "정률을 바꾼 이유는?", "근거에 이유가 없음")
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	base := "/v1/workspaces/acme"
	if code := send(t, h, "POST", base+"/cards/"+q.ID+"/answer", `{"answer":"  "}`, nil); code != http.StatusBadRequest {
		t.Errorf("empty answer: %d, want 400", code)
	}
	var out cards.Answered
	if code := send(t, h, "POST", base+"/cards/"+q.ID+"/answer", `{"answer":"보험 고시가 바뀌어서","who":"이도윤"}`, &out); code != http.StatusCreated {
		t.Fatalf("answer: %d", code)
	}
	c := out.Card
	if c.Kind != "tacit" || c.Origin != "human" || c.Status != cards.Confirmed || c.Title != "정률을 바꾼 이유는?" ||
		len(c.Claims) != 1 || c.Claims[0].Text != "보험 고시가 바뀌어서" || c.Claims[0].Evidence[0].Evidence.Kind != evidence.KindHuman {
		t.Fatalf("tacit card %+v", c)
	}
	items, err := review.Queue(ctx, ws.DB(), review.TabQuestions)
	if err != nil || len(items) != 0 {
		t.Fatalf("questions after answer: %+v %v", items, err)
	}
	if code := send(t, h, "POST", base+"/cards/"+q.ID+"/answer", `{"answer":"또"}`, nil); code != http.StatusConflict {
		t.Errorf("second answer: %d, want 409", code)
	}
	if code := send(t, h, "POST", base+"/cards/"+c.ID+"/answer", `{"answer":"x"}`, nil); code != http.StatusBadRequest {
		t.Errorf("not a question: %d, want 400", code)
	}
	if code := send(t, h, "POST", base+"/cards/nope/answer", `{"answer":"x"}`, nil); code != http.StatusNotFound {
		t.Errorf("missing card: %d, want 404", code)
	}
}
