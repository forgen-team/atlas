package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestReviewQueueAPI(t *testing.T) {
	before := i18n.Current()
	i18n.SetLang(i18n.Korean) // the review package's screen text is checked in Korean
	t.Cleanup(func() { i18n.SetLang(before) })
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
	if _, err := cards.ToQuestion(ctx, ws.DB(), ws.ID, "extracted", "야간 할증 기준 시각은?", "근거 없음"); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var list struct {
		Tab   string
		Items []review.Item
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/review-queue?tab=unreviewed", "", &list); code != http.StatusOK ||
		len(list.Items) != 1 || list.Items[0].Claim.ID != created.Card.Claims[0].ID {
		t.Fatalf("unreviewed: %d %+v", code, list)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/review-queue", "", &list); code != http.StatusOK || list.Tab != "recheck" || len(list.Items) != 0 {
		t.Errorf("default tab: %d %+v", code, list)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/review-queue?tab=nope", "", nil); code != http.StatusBadRequest {
		t.Errorf("bad tab: %d, want 400", code)
	}
	var counts struct {
		Counts review.Counts
		Badge  int
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/review-queue/counts", "", &counts); code != http.StatusOK ||
		counts.Counts != (review.Counts{Questions: 1, Rules: 1, Unreviewed: 1, Total: 1}) || counts.Badge != 0 {
		t.Errorf("counts: %d %+v", code, counts)
	}
	var board review.Board
	if code := send(t, h, "GET", "/v1/workspaces/acme/review?group=area", "", &board); code != http.StatusOK ||
		board.Counts.Total != 1 || len(board.Sections) != 4 || board.Sections[2].Kind != "rule" || board.Sections[2].Groups[0].Label != "영역 없음" ||
		board.Sections[2].Groups[0].Items[0].Card.ID != created.Card.ID {
		t.Errorf("board: %d %+v", code, board)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/review?group=nope", "", nil); code != http.StatusBadRequest {
		t.Errorf("bad group: %d, want 400", code)
	}
	var links struct{ Links []review.RelatedLink }
	if code := send(t, h, "GET", "/v1/workspaces/acme/cards/"+created.Card.ID+"/links", "", &links); code != http.StatusOK || links.Links == nil {
		t.Errorf("links: %d %+v", code, links)
	}

	req := httptest.NewRequest("GET", "/v1/workspaces/acme/questions/export?format=md", nil)
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") ||
		!strings.Contains(rec.Body.String(), "1. **야간 할증 기준 시각은?**") {
		t.Errorf("export: %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/questions/export?format=csv", "", nil); code != http.StatusBadRequest {
		t.Errorf("csv export: %d, want 400", code)
	}

	// 근거 떼기: the claim's last evidence stays (409); a second evidence comes off and back.
	claimID := created.Card.Claims[0].ID
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/"+claimID+"/evidence/"+ev.ID+"/detach", "", nil); code != http.StatusConflict {
		t.Errorf("detach last evidence: %d, want 409", code)
	}
	other := evidence.Evidence{WorkspaceID: ws.ID, Kind: evidence.KindPR, Quote: "세션 화면 15곳", Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, ws.DB(), &other); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DB().ExecContext(ctx, `INSERT INTO claim_evidence (claim_id, evidence_id, verify_json) VALUES (?, ?, '{}')`, claimID, other.ID); err != nil {
		t.Fatal(err)
	}
	var claim cards.Claim
	path := "/v1/workspaces/acme/claims/" + claimID + "/evidence/" + other.ID + "/detach"
	if code := send(t, h, "POST", path, "", &claim); code != http.StatusOK || len(claim.Evidence) != 1 {
		t.Errorf("detach: %d %+v", code, claim)
	}
	if code := send(t, h, "DELETE", path, "", &claim); code != http.StatusOK || len(claim.Evidence) != 2 {
		t.Errorf("undo detach: %d %+v", code, claim)
	}
	if code := send(t, h, "DELETE", path, "", nil); code != http.StatusConflict {
		t.Errorf("undo twice: %d, want 409", code)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/claims/nope/evidence/"+other.ID+"/detach", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown claim: %d, want 404", code)
	}
}
