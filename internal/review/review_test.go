package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ws = "ws1"

var ctx = context.Background()

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func saveEvidence(t *testing.T, db *sql.DB, kind, quote string, loc evidence.Locator) string {
	t.Helper()
	ev := evidence.Evidence{WorkspaceID: ws, Kind: kind, Quote: quote, Locator: loc, Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

func doc(t *testing.T, db *sql.DB, quote string) string {
	return saveEvidence(t, db, evidence.KindDocSection, quote, evidence.Locator{DocID: "위키", Heading: "세션", URL: "https://wiki.example/session"})
}

func newCard(t *testing.T, db *sql.DB, kind, title string, body string, claims ...cards.NewClaim) cards.Card {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // distinct created_at / updated_at
	var raw json.RawMessage
	if body != "" {
		raw = json.RawMessage(body)
	}
	c, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: ws, Kind: kind, Title: title, Body: raw, Origin: "extracted", Claims: claims})
	if err != nil {
		t.Fatal(err)
	}
	return c.Card
}

func doReview(t *testing.T, db *sql.DB, claimID, verdict, note string) {
	t.Helper()
	if _, err := cards.Review(ctx, db, claimID, verdict, note); err != nil {
		t.Fatal(err)
	}
}

// markRecheck confirms a claim, then records a recheck event the way re-anchoring does.
func markRecheck(t *testing.T, db *sql.DB, claimID, reason, diff string) {
	t.Helper()
	doReview(t, db, claimID, cards.VerdictConfirmed, "")
	time.Sleep(2 * time.Millisecond)
	mustExec(t, db, `UPDATE claims SET status = ? WHERE id = ?`, cards.NeedsRecheck, claimID)
	mustExec(t, db, `INSERT INTO recheck_events (claim_id, evidence_id, reason, before_ref, after_ref, diff, created_at) VALUES (?, 'e', ?, 'r:a.ts:1-2@aaa', 'r:a.ts:1-3@bbb', ?, ?)`,
		claimID, reason, diff, id.Now())
}

func claimIDs(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = itemKey(it)
	}
	return out
}

func queue(t *testing.T, db *sql.DB, tab string) []Item {
	t.Helper()
	items, err := Queue(ctx, db, tab)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func sameOrder(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s order = %v, want %v", what, got, want)
	}
}

func TestRecheckTab(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "세션은 30분 후 만료, 재시도 3회")
	policy := newCard(t, db, "policy", "세션 만료", "",
		cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}},
		cards.NewClaim{Text: "재시도는 3회까지다.", EvidenceIDs: []string{e}})
	term := newCard(t, db, "term", "세션", "", cards.NewClaim{Text: "세션은 30분 단위다.", EvidenceIDs: []string{e}})
	a, b, c := policy.Claims[0].ID, policy.Claims[1].ID, term.Claims[0].ID

	markRecheck(t, db, a, cards.ReasonSpanChanged, "- x = 30\n+ x = 60")
	markRecheck(t, db, c, cards.ReasonDocChanged, "")
	markRecheck(t, db, b, cards.ReasonSpanChanged, "- y\n+ z")

	items := queue(t, db, TabRecheck)
	// span_changed before doc_changed even when older; newest event first within a reason.
	sameOrder(t, "recheck", claimIDs(items), b, a, c)
	first := items[1]
	if first.Recheck == nil || first.Recheck.Diff != "- x = 30\n+ x = 60" || first.Recheck.BeforeRef != "r:a.ts:1-2@aaa" || first.Card.Title != "세션 만료" {
		t.Errorf("recheck item = %+v", first)
	}
	// Confirming resolves the event and takes the claim off the tab.
	doReview(t, db, a, cards.VerdictConfirmed, "")
	sameOrder(t, "after confirm", claimIDs(queue(t, db, TabRecheck)), b, c)
}

func TestConflictsTab(t *testing.T) {
	db := openDB(t)
	thirty, sixty := doc(t, db, "세션은 30분 후 만료"), doc(t, db, "세션은 60분 후 만료")
	ok := newCard(t, db, "policy", "만료 문서", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{thirty}})
	bad := newCard(t, db, "term", "만료 충돌", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{thirty, sixty}})
	if !bad.Conflict || ok.Conflict {
		t.Fatalf("fixture: conflict flags %v %v", bad.Conflict, ok.Conflict)
	}
	items := queue(t, db, TabConflicts)
	sameOrder(t, "conflicts", claimIDs(items), bad.Claims[0].ID)
	sides := items[0].Conflicts
	if len(sides) != 2 || sides[1].Location.Label != "위키 › 세션" || len(sides[1].OtherNumbers) == 0 {
		t.Errorf("conflict sides = %+v", sides)
	}
	// A judged (here confirmed) claim no longer counts as an open conflict.
	doReview(t, db, bad.Claims[0].ID, cards.VerdictConfirmed, "")
	if got := queue(t, db, TabConflicts); len(got) != 0 {
		t.Errorf("judged conflict still listed: %+v", got)
	}
}

func TestQuestionsTabAndMarkdown(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "세션은 30분 후 만료, 재시도 3회")
	policy := newCard(t, db, "policy", "세션 만료", `{"suggestedPeople":["김선임"]}`,
		cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}},
		cards.NewClaim{Text: "재시도는 3회까지다.", EvidenceIDs: []string{e}})
	lonely, err := cards.ToQuestion(ctx, db, ws, "extracted", "야간 할증 기준 시각은?", "근거 없는 주장")
	if err != nil {
		t.Fatal(err)
	}
	blocking := newCard(t, db, "question", "토큰 갱신은 누가 하나?", `{"question":"토큰 갱신은 누가 하나?","why":"두 주장이 막힘","suggestedPeople":["박리드"],"blockedClaims":["`+
		policy.Claims[0].ID+`","`+policy.Claims[1].ID+`","gone"]}`)
	newCard(t, db, "question", "답한 질문", `{"question":"답한 질문","answer":"이미 들음"}`)
	doReview(t, db, policy.Claims[1].ID, cards.VerdictAsked, "선임 확인 필요")

	items := queue(t, db, TabQuestions)
	// blocked count desc (3, 1, 0), the answered question left out.
	sameOrder(t, "questions", claimIDs(items), blocking.ID, policy.Claims[1].ID, lonely.ID)
	asked := items[1].Question
	if asked.From != "asked" || !strings.Contains(asked.Why, "선임 확인 필요") || len(asked.SuggestedPeople) != 1 || len(asked.Locations) != 1 {
		t.Errorf("asked question = %+v", asked)
	}
	if got := items[0].Question; got.Blocked != 3 || len(got.Locations) != 1 || got.SuggestedPeople[0] != "박리드" {
		t.Errorf("blocking question = %+v", got)
	}

	md := QuestionsMarkdown(items)
	for _, want := range []string{
		"# 선임에게 물을 질문 (3개)",
		"1. **토큰 갱신은 누가 하나?**\n   - 왜: 두 주장이 막힘\n   - 근거 위치: [`위키 › 세션`](https://wiki.example/session)\n   - 물어볼 사람: 박리드",
		"2. **재시도는 3회까지다.**",
		"3. **야간 할증 기준 시각은?**\n   - 왜: 근거 없는 주장\n   - 근거 위치: 없음\n   - 물어볼 사람: 추천 없음",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if !strings.Contains(QuestionsMarkdown(nil), "지금 열린 질문이 없습니다.") {
		t.Error("empty markdown")
	}
}

func TestUnreviewedTabAndCounts(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "세션은 30분 후 만료")
	metric := saveEvidence(t, db, evidence.KindMetric, "최근 90일 커밋 61%", evidence.Locator{})
	term := newCard(t, db, "term", "세션", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}})
	policy := newCard(t, db, "policy", "세션 만료", "",
		cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}},
		cards.NewClaim{Text: "로그인 담당이 주로 고친다.", EvidenceIDs: []string{metric}})
	if policy.Claims[1].Grade != evidence.GradeInferred {
		t.Fatalf("fixture grade = %s", policy.Claims[1].Grade)
	}
	if _, err := cards.ToQuestion(ctx, db, ws, "extracted", "질문 카드는 미확인에 없다?", "x"); err != nil {
		t.Fatal(err)
	}
	// policy before term; within the card the weaker (inferred) claim first.
	sameOrder(t, "unreviewed", claimIDs(queue(t, db, TabUnreviewed)), policy.Claims[1].ID, policy.Claims[0].ID, term.Claims[0].ID)

	markRecheck(t, db, term.Claims[0].ID, cards.ReasonSpanChanged, "")
	counts, err := CountAll(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// cards, each once: the term card is 근거 바뀜 now, the policy card a new rule.
	if want := (Counts{Recheck: 1, Rules: 1, Questions: 1, Unreviewed: 1, Total: 2}); counts != want || counts.Badge() != 1 {
		t.Errorf("counts = %+v, want %+v", counts, want)
	}
	if _, err := Queue(ctx, db, "nope"); err == nil {
		t.Error("unknown tab accepted")
	}
}

func TestLocationOf(t *testing.T) {
	code := evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: evidence.Locator{Repo: "auth", Path: "src/a.ts", StartLine: 3, EndLine: 9, Commit: "abcdef1234"}}
	if got := LocationOf(code).Label; got != "auth/src/a.ts:3-9@abcdef1" {
		t.Errorf("code label = %q", got)
	}
	issue := evidence.Evidence{Kind: evidence.KindIssue, Locator: evidence.Locator{IssueKey: "SHOP-881", URL: "https://jira/SHOP-881"}}
	if got := LocationOf(issue); got.Label != "SHOP-881" || got.URL == "" {
		t.Errorf("issue location = %+v", got)
	}
}

func TestRelated(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "세션은 30분 후 만료")
	a := newCard(t, db, "policy", "세션 만료", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}})
	b := newCard(t, db, "term", "세션", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}})
	if _, err := cards.AddLink(ctx, db, cards.Link{WorkspaceID: ws, FromKind: "card", FromID: b.ID, ToKind: "card", ToID: a.ID, Rel: "term_of", Method: "human"}); err != nil {
		t.Fatal(err)
	}
	links, err := Related(ctx, db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Outgoing || links[0].OtherID != b.ID || links[0].OtherTitle != "세션" {
		t.Errorf("related = %+v", links)
	}
}

// QA-11: a card's link to a component carries the component's name
// ("<저장소>/<이름>"), not only its raw cmp_ id; an unknown component keeps none.
func TestRelatedComponentName(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "세션은 30분 후 만료")
	a := newCard(t, db, "term", "세션", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{e}})
	mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S1', ?, 'git', 'nest-admin', '{}')`, ws)
	mustExec(t, db, `INSERT INTO components (id, workspace_id, name, rule, paths_json, source_id) VALUES ('cmp_1f38ed', ?, 'netdisk', 'dir', '[]', 'S1')`, ws)
	for _, to := range []string{"cmp_1f38ed", "cmp_gone"} {
		if _, err := cards.AddLink(ctx, db, cards.Link{WorkspaceID: ws, FromKind: "card", FromID: a.ID, ToKind: "component", ToID: to, Rel: "explains", Method: "static"}); err != nil {
			t.Fatal(err)
		}
	}
	links, err := Related(ctx, db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, l := range links {
		titles[l.OtherID] = l.OtherTitle
	}
	if titles["cmp_1f38ed"] != "nest-admin/netdisk" || titles["cmp_gone"] != "" {
		t.Errorf("component titles = %v", titles)
	}
}

// Among policy cards of the same grade the strongest rule comes first, its
// claims together, whatever card a run touched last (B4 2차 판정: 맞는지 볼 것
// 앞 20개가 점수 낮은 화면 카드의 주장 반복).
func TestUnreviewedByCandidateScore(t *testing.T) {
	db := openDB(t)
	e := doc(t, db, "역할 삭제 규칙")
	strong := newCard(t, db, "policy", "delete role", "",
		cards.NewClaim{Text: "루트 역할은 지울 수 없다.", EvidenceIDs: []string{e}},
		cards.NewClaim{Text: "사용자가 있는 역할은 지울 수 없다.", EvidenceIDs: []string{e}})
	weak := newCard(t, db, "policy", "getRelativeTime", "", cards.NewClaim{Text: "60초 안은 방금 전이다.", EvidenceIDs: []string{e}})
	for _, c := range []struct {
		card  cards.Card
		score float64
	}{{strong, 9.4}, {weak, 1.3}} {
		cand := id.New()
		mustExec(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, cand_key, card_id)
			VALUES (?, ?, 'g', '[]', ?, 'h', 'live', ?, ?)`, cand, ws, c.score, cand, c.card.ID)
		mustExec(t, db, `UPDATE cards SET candidate_id = ? WHERE id = ?`, cand, c.card.ID)
	}
	sameOrder(t, "unreviewed", claimIDs(queue(t, db, TabUnreviewed)), strong.Claims[0].ID, strong.Claims[1].ID, weak.Claims[0].ID)
}
