//go:build punisher

package export

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/jobs"
)

func TestQuestionTemplate(t *testing.T) {
	cases := []struct{ kind, title, area, want string }{
		{"policy", "할인 상한을 넘으면", "결제", "결제: 할인 상한을 넘으면?"},
		{"policy", "세션은 언제 만료되나?", "", "세션은 언제 만료되나?"},
		{"policy", "환불 규칙.", "", "환불 규칙?"},
		{"term", "할인 금액", "결제", "결제: '할인 금액' 의 뜻은?"},
		{"decision", "결제 재시도를 3회로 둔 이유", "", "결제 재시도를 3회로 둔 이유 — 왜 그렇게 정했나?"},
	}
	for _, c := range cases {
		if got := Question(c.kind, c.title, c.area); got != c.want {
			t.Errorf("Question(%s, %q, %q) = %q, want %q", c.kind, c.title, c.area, got, c.want)
		}
	}
}

func TestAnswerUsesConfirmedClaimsAndLocation(t *testing.T) {
	code := evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: evidence.Locator{Path: "a.ts", StartLine: 3, EndLine: 9, Commit: "abcdef123456"}}
	pr := evidence.Evidence{Kind: "pr", Locator: evidence.Locator{PRNumber: 12}}
	claims := []cards.Claim{
		{Text: "확인된 주장 하나.", Status: cards.Confirmed, Evidence: []cards.ClaimEvidence{{Evidence: code}}},
		{Text: "아직 안 본 주장.", Status: cards.Unreviewed, Evidence: []cards.ClaimEvidence{{Evidence: pr}}},
		{Text: "확인된 주장 둘.", Status: cards.Confirmed, Evidence: []cards.ClaimEvidence{{Evidence: pr}}},
	}
	want := "확인된 주장 하나.\n확인된 주장 둘.\n근거: a.ts:3-9 @abcdef1 외 1곳"
	if got := Answer(claims); got != want {
		t.Fatalf("Answer = %q, want %q", got, want)
	}
	if got := Answer(claims[1:2]); got != "" {
		t.Fatalf("no confirmed claim → %q", got)
	}
}

func TestExportSendsOnceAndRecords(t *testing.T) {
	f := newFixture(t)
	p := newFakePunisher(t)
	res, err := ExportAll(ctx, f.db, p.target())
	if err != nil || res.Sent != 1 || res.Unchanged != 0 || len(res.Failed) != 0 {
		t.Fatalf("first export = %+v (%v)", res, err)
	}
	_, reqs := p.snapshot()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].Path != "/v1/cards" {
		t.Fatalf("requests = %+v", reqs)
	}
	b := reqs[0].Body
	ext := "atlas:" + f.card.ID
	if b["sourceKind"] != "external" || b["externalId"] != ext || b["front"] != "결제: 할인 상한을 넘으면?" ||
		b["sourceUrl"] != "http://127.0.0.1:4720/#/cards?card="+f.card.ID || b["stale"] != false ||
		!strings.HasPrefix(b["back"].(string), "`calcDiscount` 는 할인 상한을 50000 원으로 둔다.\n근거: payment/discount.ts:1-4") {
		t.Fatalf("POST body = %#v", b)
	}
	if reqs[0].Header.Get("X-Internal-Token") != "" {
		t.Fatal("standalone call must not carry the internal token")
	}
	var remote string
	if err := f.db.QueryRow(`SELECT remote_id FROM exports WHERE card_id = ? AND target = 'punisher'`, f.card.ID).Scan(&remote); err != nil || remote != "pcard-"+ext {
		t.Fatalf("exports.remote_id = %q (%v)", remote, err)
	}

	// 두 번째 일괄 내보내기는 바뀐 게 없으니 보내지 않는다.
	if res, err = ExportAll(ctx, f.db, p.target()); err != nil || res.Sent != 0 || res.Unchanged != 1 {
		t.Fatalf("second export = %+v (%v)", res, err)
	}
	// 한 장 내보내기(force)는 다시 보내지만 punisher 쪽은 같은 externalId 라 한 장이다.
	if s, err := Send(ctx, f.db, p.target(), f.card.ID, true); err != nil || s.RemoteID != "pcard-"+ext {
		t.Fatalf("send = %+v (%v)", s, err)
	}
	cs, reqs := p.snapshot()
	if len(cs) != 1 || len(reqs) != 2 {
		t.Fatalf("punisher cards = %d, requests = %d", len(cs), len(reqs))
	}
	var events int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM learning_events WHERE kind = 'card_exported' AND ref_id = ?`, f.card.ID).Scan(&events); err != nil || events != 2 {
		t.Fatalf("card_exported events = %d (%v)", events, err)
	}
}

func TestOnlyConfirmedPolicyAndTermCards(t *testing.T) {
	f := newFixture(t)
	p := newFakePunisher(t)
	for _, kind := range []string{"system", "decision", "term"} {
		c, err := cards.Create(ctx, f.db, cards.NewCard{WorkspaceID: ws, Kind: kind, Title: kind + " 카드", Origin: "human",
			Claims: []cards.NewClaim{{Text: "`calcDiscount` 는 50000 을 쓴다.", EvidenceIDs: evidenceOf(t, f)}}})
		if err != nil {
			t.Fatal(err)
		}
		if kind != "term" { // term 은 미확인으로 둔다
			if _, err := cards.Review(ctx, f.db, c.Card.Claims[0].ID, cards.VerdictConfirmed, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if res, err := ExportAll(ctx, f.db, p.target()); err != nil || res.Sent != 1 {
		t.Fatalf("export = %+v (%v): only the policy card", res, err)
	}
	if err := SetSetting(ctx, f.db, SettingIncludeDecision, "true"); err != nil {
		t.Fatal(err)
	}
	if res, err := ExportAll(ctx, f.db, p.target()); err != nil || res.Sent != 1 || res.Unchanged != 1 {
		t.Fatalf("with decisions = %+v (%v)", res, err)
	}
	list, _ := cards.List(ctx, f.db, cards.Filter{Kind: "system"})
	if _, err := Send(ctx, f.db, p.target(), list[0].ID, true); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("system card: %v", err)
	}
}

func evidenceOf(t *testing.T, f fixture) []string {
	t.Helper()
	var evID string
	if err := f.db.QueryRow(`SELECT evidence_id FROM claim_evidence WHERE claim_id = ?`, f.claimID).Scan(&evID); err != nil {
		t.Fatal(err)
	}
	return []string{evID}
}

// runJobs runs the queued jobs with the stale handler until none is queued or running.
func runJobs(t *testing.T, f fixture) []jobs.Job {
	t.Helper()
	r := jobs.NewRunner(f.db, map[string]jobs.Handler{StaleJobKind: StaleJob}, 1)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for c.Err() == nil {
		var open int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind = ? AND state IN ('queued', 'running')`, StaleJobKind).Scan(&open); err != nil {
			t.Fatal(err)
		}
		if open == 0 {
			list, err := jobs.List(ctx, f.db, 100)
			if err != nil {
				t.Fatal(err)
			}
			return list
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("stale jobs did not finish")
	return nil
}

func TestStalePropagation(t *testing.T) {
	f := newFixture(t)
	p := newFakePunisher(t)
	if err := SetSetting(ctx, f.db, SettingPunisherURL, p.srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportAll(ctx, f.db, p.target()); err != nil {
		t.Fatal(err)
	}
	ext := "atlas:" + f.card.ID

	f.changeCode(t) // confirmed → needs_recheck: 같은 트랜잭션에서 stale 작업이 줄에 선다
	var stale, sent int
	if err := f.db.QueryRow(`SELECT stale, sent_stale FROM exports WHERE card_id = ?`, f.card.ID).Scan(&stale, &sent); err != nil || stale != 1 || sent != 0 {
		t.Fatalf("after recheck stale=%d sent=%d (%v)", stale, sent, err)
	}
	p.failPatches = 1 // 첫 PATCH 실패 → 작업 재시도
	list := runJobs(t, f)
	if len(list) != 1 || list[0].State != jobs.Done || list[0].Attempts != 2 {
		t.Fatalf("stale job = %+v", list)
	}
	cs, reqs := p.snapshot()
	last := reqs[len(reqs)-1]
	if last.Method != http.MethodPatch || last.Path != "/v1/cards/external/atlas:"+f.card.ID || last.Body["stale"] != true || cs[ext]["stale"] != true {
		t.Fatalf("PATCH = %+v, card = %+v", last, cs[ext])
	}
	if err := f.db.QueryRow(`SELECT sent_stale FROM exports WHERE card_id = ?`, f.card.ID).Scan(&sent); err != nil || sent != 1 {
		t.Fatalf("sent_stale = %d (%v)", sent, err)
	}

	// 다시 확인하면 표시를 지운다.
	f.review(t, cards.VerdictConfirmed)
	runJobs(t, f)
	if cs, _ = p.snapshot(); cs[ext]["stale"] != false {
		t.Fatalf("after re-confirm card = %+v", cs[ext])
	}
	// 재확인 뒤 일괄 내보내기는 바뀐 답(근거 위치는 같고 주장은 그대로)을 다시 보내지 않는다.
	if res, err := ExportAll(ctx, f.db, p.target()); err != nil || res.StaleSynced != 0 {
		t.Fatalf("export after re-confirm = %+v (%v)", res, err)
	}
}

func TestStalePendingWithoutTargetIsSentByNextExport(t *testing.T) {
	f := newFixture(t)
	p := newFakePunisher(t)
	if _, err := ExportAll(ctx, f.db, p.target()); err != nil {
		t.Fatal(err)
	}
	f.changeCode(t)
	list := runJobs(t, f) // 주소 설정이 없으니 건너뛰고(실패 아님) 남겨 둔다
	if len(list) != 1 || list[0].State != jobs.Done || !strings.Contains(string(list[0].Result), "no punisher address") {
		t.Fatalf("job without target = %+v", list)
	}
	res, err := ExportAll(ctx, f.db, p.target())
	if err != nil || res.StaleSynced != 1 || res.Sent != 0 {
		t.Fatalf("next export = %+v (%v)", res, err)
	}
	if cs, _ := p.snapshot(); cs["atlas:"+f.card.ID]["stale"] != true {
		t.Fatal("pending stale not sent")
	}
}

func TestWitemsTargetSendsInternalHeaders(t *testing.T) {
	f := newFixture(t)
	p := newFakePunisher(t)
	t.Setenv("ATLAS_PUNISHER_URL", p.srv.URL)
	t.Setenv("WITEMS_INTERNAL_TOKEN", "secret")
	t.Setenv("ATLAS_OWNER_USER_ID", "owner-id")
	tg, err := ResolveTarget(ctx, f.db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExportAll(ctx, f.db, tg); err != nil {
		t.Fatal(err)
	}
	_, reqs := p.snapshot()
	if h := reqs[0].Header; h.Get("X-Internal-Token") != "secret" || h.Get("X-Internal-User-Id") != "owner-id" {
		t.Fatalf("headers = %v", h)
	}
	t.Setenv("WITEMS_INTERNAL_TOKEN", "")
	if _, err := ResolveTarget(ctx, f.db); err == nil {
		t.Fatal("ATLAS_PUNISHER_URL without a token must be refused")
	}
}

func TestNoTargetAndCopyExport(t *testing.T) {
	f := newFixture(t)
	if _, err := ResolveTarget(ctx, f.db); !errors.Is(err, ErrNoTarget) {
		t.Fatalf("no target: %v", err)
	}
	var js bytes.Buffer
	if err := WriteCopy(ctx, f.db, FormatJSON, &js); err != nil {
		t.Fatal(err)
	}
	var got struct{ Cards []Out }
	if err := json.Unmarshal(js.Bytes(), &got); err != nil || len(got.Cards) != 1 || got.Cards[0].ExternalID != "atlas:"+f.card.ID {
		t.Fatalf("json = %s (%v)", js.String(), err)
	}
	var cs bytes.Buffer
	if err := WriteCopy(ctx, f.db, FormatCSV, &cs); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&cs).ReadAll()
	if err != nil || len(rows) != 2 || rows[0][0] != "external_id" || rows[1][1] != "결제: 할인 상한을 넘으면?" {
		t.Fatalf("csv = %v (%v)", rows, err)
	}
	if err := WriteCopy(ctx, f.db, "xml", &cs); err == nil {
		t.Fatal("unknown format accepted")
	}
}

// Card links default to the standalone address, and to the Witems shell's
// address (never a loopback one) when ATLAS_WITEMS_ORIGIN is set.
func TestDefaultAtlasBase(t *testing.T) {
	f := newFixture(t)
	t.Setenv("ATLAS_WITEMS_ORIGIN", "")
	if o, err := LoadOptions(ctx, f.db); err != nil || o.AtlasURL != DefaultAtlasURL {
		t.Fatalf("standalone default = %+v (%v)", o, err)
	}
	t.Setenv("ATLAS_WITEMS_ORIGIN", "https://witems.example.com/, https://other.example")
	if o, err := LoadOptions(ctx, f.db); err != nil || o.AtlasURL != "https://witems.example.com/apps/atlas" {
		t.Fatalf("witems default = %+v (%v)", o, err)
	}
	if err := SetSetting(ctx, f.db, SettingAtlasURL, "https://atlas.example"); err != nil {
		t.Fatal(err)
	}
	if o, err := LoadOptions(ctx, f.db); err != nil || o.AtlasURL != "https://atlas.example" {
		t.Fatalf("a saved address wins = %+v (%v)", o, err)
	}
}
