package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestCardAPI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	defer m.Close()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	ev := evidence.Evidence{WorkspaceID: ws.ID, Kind: evidence.KindDocSection, Quote: "세션은 30분 후 만료", Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, ws.DB(), &ev); err != nil {
		t.Fatal(err)
	}
	created, err := cards.Create(ctx, ws.DB(), cards.NewCard{WorkspaceID: ws.ID, Kind: "policy", Title: "세션 만료", Origin: "extracted",
		Claims: []cards.NewClaim{{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{ev.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	claimID := created.Card.Claims[0].ID
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var list struct{ Cards []cards.Card }
	if code := send(t, h, "GET", "/v1/workspaces/acme/cards?kind=policy&q=세션", "", &list); code != http.StatusOK || len(list.Cards) != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/cards?kind=term", "", &list); code != http.StatusOK || len(list.Cards) != 0 {
		t.Errorf("kind filter: %d %+v", code, list)
	}
	// a code-path system card and a question whose comment tag repeats list with a readable headline
	for _, nc := range []cards.NewCard{{Kind: "system", Title: "demo-shop/apps/mobile/src/shared"}, {Kind: "question", Title: "이 문제는 고쳐졌나? — 주석 FIXME: FIXME: 추후 정리"}} {
		nc.WorkspaceID, nc.Origin = ws.ID, "extracted"
		if _, err := cards.Create(ctx, ws.DB(), nc); err != nil {
			t.Fatal(err)
		}
	}
	for kind, want := range map[string]string{"system": "mobile › shared", "question": "이 문제는 고쳐졌나? — 주석 FIXME: 추후 정리", "policy": ""} {
		var heads struct {
			Cards []struct {
				Title    string `json:"title"`
				Headline string `json:"headline"`
			}
		}
		if code := send(t, h, "GET", "/v1/workspaces/acme/cards?kind="+kind, "", &heads); code != http.StatusOK || len(heads.Cards) != 1 || heads.Cards[0].Headline != want {
			t.Errorf("%s headline: %d %+v, want %q", kind, code, heads, want)
		}
	}
	var card struct {
		cards.Card
		Headline     string `json:"headline"`
		HeadlineFrom string `json:"headlineFrom"`
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/cards/"+created.Card.ID, "", &card); code != http.StatusOK ||
		len(card.Claims) != 1 || card.Claims[0].Grade != evidence.GradeDoc || !card.Claims[0].Evidence[0].Verify.OK {
		t.Fatalf("detail: %d %+v", code, card)
	}
	if card.Headline == "" || card.HeadlineFrom == "" {
		t.Errorf("detail headline: %q from %q", card.Headline, card.HeadlineFrom)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/cards/nope", "", nil); code != http.StatusNotFound {
		t.Errorf("missing card: %d", code)
	}
	var claim cards.Claim
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/review", `{"verdict":"confirmed","note":"맞음"}`, &claim); code != http.StatusOK || claim.Status != cards.Confirmed {
		t.Fatalf("review: %d %+v", code, claim)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/review", `{"verdict":"asked"}`, nil); code != http.StatusConflict {
		t.Errorf("confirmed → asked: %d, want 409", code)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/review", `{"verdict":"maybe"}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad verdict: %d, want 400", code)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/review", `{"verdict":"undo"}`, &claim); code != http.StatusOK ||
		claim.Status != cards.Unreviewed || claim.Undoable {
		t.Errorf("undo: %d %+v", code, claim)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/review", `{"verdict":"undo"}`, nil); code != http.StatusConflict {
		t.Errorf("second undo: %d, want 409", code)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/nope/review", `{"verdict":"confirmed"}`, nil); code != http.StatusNotFound {
		t.Errorf("missing claim: %d, want 404", code)
	}
}
