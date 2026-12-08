package eval

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ruleBody = `## 배경
환불 요청이 몰려 처리 기준을 정했다. 결제 후 7일 이내에만 자동 환불하고, 그 뒤는 운영자 승인이 필요하다.
이유: 정산이 7일 단위로 마감되기 때문에 마감 뒤 환불은 회계 조정이 필요하다.
## 흐름
요청 접수 → refundPolicy 검사 → 승인 대기 또는 즉시 환불 순서로 처리한다. 예외: 부분 환불은 항상 승인 대기.
## 주의
승인 대기 건은 하루 두 번 운영자가 확인한다. 승인되면 원래 결제 수단으로 돌려주고, 결제 수단이 만료됐으면 계좌 환불로 바꾼다.
계좌 환불은 고객이 계좌를 입력해야 진행되므로 안내 문자를 보낸다. 이 규칙은 결제팀과 운영팀이 합의한 결정이다.
`

func draftDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	for _, s := range [][2]string{{"jira", "jira"}, {"wiki", "confluence"}, {"chat", "slack"}, {"bb", "bitbucket"}} {
		mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, ?, ?, '{}')`, s[0], ws, s[1], s[0])
	}
	return db
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

type raw struct{ id, src, kind, ext, parent, url, title, body, meta, updated string }

func addRaw(t *testing.T, db *sql.DB, r raw) {
	t.Helper()
	if r.meta == "" {
		r.meta = "{}"
	}
	mustExec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, parent_external_id, url, author, updated_at, title, body, meta_json, body_hash)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, '김개발', ?, ?, ?, ?, 'h')`, r.id, r.src, r.kind, r.ext, r.parent, r.url, r.updated, r.title, r.body, r.meta)
}

// seedSources: a done issue with comments, a short issue, a policy doc, a
// Slack thread (root + replies), a merged PR with an inline comment and a
// release PR.
func seedSources(t *testing.T, db *sql.DB) {
	t.Helper()
	addRaw(t, db, raw{id: "i1", src: "jira", kind: "issue", ext: "PAY-7", title: "환불 기준 정리", body: ruleBody, meta: `{"status_category":"Done"}`, updated: "2026-10-01"})
	addRaw(t, db, raw{id: "i1c", src: "jira", kind: "issue_comment", ext: "c1", parent: "PAY-7", body: "승인은 운영팀장이 한다.", updated: "2026-10-02"})
	addRaw(t, db, raw{id: "i2", src: "jira", kind: "issue", ext: "PAY-8", title: "오타", body: "문구 오타 수정", updated: "2026-10-03"})
	addRaw(t, db, raw{id: "d1", src: "wiki", kind: "doc", ext: "123", title: "환불 정책", body: ruleBody + "\n규칙: 환불 한도는 1,000,000원이다.", updated: "2026-09-01"})
	addRaw(t, db, raw{id: "s1", src: "chat", kind: "slack_msg", ext: "C1:1.0", url: "https://chat.example/archives/C1/p10", body: ruleBody, updated: "2026-09-05"})
	for _, r := range []string{"2.0", "3.0"} {
		addRaw(t, db, raw{id: "s1-" + r, src: "chat", kind: "slack_msg", ext: "C1:" + r, parent: "C1:1.0", body: "왜 7일인가요? 정산 마감 때문입니다. 그래서 규칙을 그렇게 정했습니다.", updated: "2026-09-06"})
	}
	addRaw(t, db, raw{id: "p1", src: "bb", kind: "pr", ext: "shop#42", title: "환불 기준 적용", body: ruleBody,
		meta: `{"state":"MERGED","repo":"shop"}`, updated: "2026-10-05"})
	addRaw(t, db, raw{id: "p1c", src: "bb", kind: "pr_comment", ext: "shop#42/c1", parent: "shop#42", body: "refundPolicy 를 바꾸면 결제 화면도 같이 봐야 합니다.",
		meta: `{"inline":{"path":"src/refund/policy.ts"}}`, updated: "2026-10-06"})
	addRaw(t, db, raw{id: "p1d", src: "bb", kind: "pr_comment", ext: "shop#42/c2", parent: "shop#42", body: "화면 쪽 확인",
		meta: `{"inline":{"path":"src/pay/PayPage.tsx"}}`, updated: "2026-10-06"})
	addRaw(t, db, raw{id: "p2", src: "bb", kind: "pr", ext: "shop#43", title: "[release/1.2.0] 1.2.0 릴리스", body: strings.Repeat("- 변경 사항 목록\n", 40),
		meta: `{"state":"MERGED","repo":"shop"}`, updated: "2026-10-07"})
}

func TestPickCandidatesIsDeterministicAndBalanced(t *testing.T) {
	db := draftDB(t)
	seedSources(t, db)
	got, total, err := pickCandidates(ctx, db, DraftKinds, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	// One of each kind in rotation order; the short issue, the Slack replies
	// and the release PR are not candidates.
	if want := []string{"i1", "d1", "s1", "p1"}; !reflect.DeepEqual(ids, want) || total != 4 {
		t.Fatalf("picks = %v (total %d), want %v", ids, total, want)
	}
	if got[2].Replies != 2 || got[0].Replies != 1 || !got[0].finished() {
		t.Fatalf("replies/finished = %+v", got)
	}
	if refs := []string{got[0].Ref(), got[1].Ref(), got[2].Ref(), got[3].Ref()}; !reflect.DeepEqual(refs,
		[]string{"PAY-7", "환불 정책", "https://chat.example/archives/C1/p10", "PR shop#42"}) {
		t.Fatalf("refs = %v", refs)
	}
	again, _, err := pickCandidates(ctx, db, []string{DraftKindPR, DraftKindIssue}, 10, map[string]bool{"PAY-7": true})
	if err != nil || len(again) != 1 || again[0].ID != "p1" {
		t.Fatalf("kinds+skip = %+v %v", again, err)
	}
	m, err := loadMaterial(ctx, db, got[3])
	if err != nil || !reflect.DeepEqual(m.Changed, []string{"shop:src/pay/PayPage.tsx", "shop:src/refund/policy.ts"}) ||
		!strings.Contains(m.Text, "결제 화면도 같이") {
		t.Fatalf("material = %+v %v", m, err)
	}
}

// fakeDraftLLM answers like the Anthropic Messages API; reply picks the text
// by the user message (which names the material's location).
func fakeDraftLLM(t *testing.T, reply func(user string) string) (*httptest.Server, *int) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Model    string                     `json:"model"`
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Errorf("request: %v", err)
		}
		mu.Lock()
		hits++
		mu.Unlock()
		out, _ := json.Marshal(map[string]any{"model": body.Model, "content": []map[string]string{{"type": "text", "text": reply(body.Messages[0].Content)}},
			"usage": map[string]int{"input_tokens": 1000, "output_tokens": 200}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func draftClient(t *testing.T, db *sql.DB, url string, provider string, consent bool) *egress.Client {
	t.Helper()
	s := egress.Defaults()
	s.Provider = provider
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if consent {
		if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: url, RetryDelay: time.Millisecond}}
}

func questionsJSON(qs ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"questions": qs})
	return "```json\n" + string(b) + "\n```"
}

func TestDraftKeepsOnlyGroundedQuestions(t *testing.T) {
	db := draftDB(t)
	seedSources(t, db)
	mustCreate(t, db, Item{Type: TypeHistory, Question: "환불을 7일로 자른 이유는?", Expected: "정산 마감", Answerable: true})
	srv, hits := fakeDraftLLM(t, func(user string) string {
		switch {
		case strings.Contains(user, "위치: PAY-7"):
			return questionsJSON(
				map[string]any{"type": "policy", "question": "자동 환불은 결제 후 며칠까지 되나", "expected": "결제 후 7일 이내만 자동 환불, 그 뒤는 운영자 승인",
					"quotes": []string{"결제 후 7일 이내에만 자동 환불하고"}, "answerable": true},
				map[string]any{"type": "policy", "question": "환불 수수료는", "expected": "수수료 없음", "quotes": []string{"환불 수수료는 받지 않는다"}})
		case strings.Contains(user, "위치: 환불 정책"):
			return questionsJSON(
				map[string]any{"type": "policy", "question": "환불 한도는", "expected": "2,000,000원", "quotes": []string{"규칙: 환불 한도는"}},
				map[string]any{"type": "trap", "question": "백업 보관 기간은", "expected": ""})
		case strings.Contains(user, "위치: https://chat.example"):
			return questionsJSON(map[string]any{"type": "history", "question": "환불을 7일로 자른 이유는?", "expected": "정산이 7일 단위로 마감되기 때문",
				"quotes": []string{"정산이 7일 단위로 마감되기 때문에"}})
		case strings.Contains(user, "위치: PR shop#42"):
			return questionsJSON(
				map[string]any{"type": "impact", "question": "refundPolicy 를 바꾸면 어디를 봐야 하나", "expected": "결제 화면",
					"quotes": []string{"결제 화면도 같이 봐야 합니다"}, "change": []string{"shop:src/refund/policy.ts"}, "breaks": []string{"shop:src/pay/PayPage.tsx"}},
				map[string]any{"type": "impact", "question": "refundPolicy 를 바꾸면?", "expected": "정산",
					"quotes": []string{"결제 화면도 같이 봐야 합니다"}, "change": []string{"src/other.ts"}, "breaks": []string{"shop:src/pay/PayPage.tsx"}})
		}
		return "모르겠습니다"
	})
	c := draftClient(t, db, srv.URL, llm.ProviderAnthropic, true)
	res, err := Draft(ctx, db, c, ws, DraftOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if *hits != 4 || res.Calls != 4 || res.Sent != 4 || res.Proposed != 7 || res.Created != 2 || res.Rejected != 5 {
		t.Fatalf("result = %+v (hits %d)", res, *hits)
	}
	want := map[string]int{RejectQuote: 1, RejectLiteral: 1, RejectType: 1, RejectDuplicate: 1, RejectImpact: 1}
	if !reflect.DeepEqual(res.Reasons, want) {
		t.Fatalf("reasons = %v", res.Reasons)
	}
	items, err := ListItems(ctx, db, ws)
	if err != nil || len(items) != 3 {
		t.Fatalf("items = %+v %v", items, err)
	}
	pol, imp := items[1], items[2]
	if pol.Type != TypePolicy || !reflect.DeepEqual(pol.Refs, []string{"PAY-7"}) || pol.Note != "자동 초안 · 출처 issue PAY-7 · 사람 확인 전" {
		t.Fatalf("policy item = %+v", pol)
	}
	if imp.Type != TypeImpact || !reflect.DeepEqual(imp.Change, []string{"shop:src/refund/policy.ts"}) || imp.Note != "자동 초안 · 출처 pr PR shop#42 · 사람 확인 전" {
		t.Fatalf("impact item = %+v", imp)
	}
	var logged int
	if err := db.QueryRow(`SELECT COUNT(*) FROM egress_log`).Scan(&logged); err != nil || logged != 4 {
		t.Fatalf("egress_log = %d %v", logged, err)
	}

	// Again: the items already drafted from are not sent; the others are, and
	// their questions are now duplicates.
	res, err = Draft(ctx, db, c, ws, DraftOptions{From: []string{"issue", "pr", "doc"}, Max: 5})
	if err != nil || res.Sent != 1 || res.Created != 0 || res.Reasons[RejectLiteral] != 1 {
		t.Fatalf("second draft = %+v %v", res, err)
	}
}

func TestDraftStopsAtMaxAndCountsBadJSON(t *testing.T) {
	db := draftDB(t)
	seedSources(t, db)
	srv, _ := fakeDraftLLM(t, func(user string) string {
		if strings.Contains(user, "위치: PAY-7") {
			return questionsJSON(
				map[string]any{"type": "flow", "question": "환불 요청은 어떤 순서로 처리되나", "expected": "접수 → refundPolicy 검사 → 승인 대기 또는 즉시 환불",
					"quotes": []string{"요청 접수 → refundPolicy 검사"}},
				map[string]any{"type": "policy", "question": "부분 환불은", "expected": "항상 승인 대기", "quotes": []string{"부분 환불은 항상 승인 대기"}})
		}
		return "JSON 없음"
	})
	res, err := Draft(ctx, db, draftClient(t, db, srv.URL, llm.ProviderAnthropic, true), ws, DraftOptions{From: []string{"issue", "doc"}, Max: 1})
	if err != nil || res.Created != 1 || res.Proposed != 1 || res.Failed != 1 || res.Reasons[RejectNoJSON] != 1 || len(res.Items) != 1 {
		t.Fatalf("draft = %+v %v", res, err)
	}
}

func TestStartDraftNeedsProviderAndConsent(t *testing.T) {
	db := draftDB(t)
	q := &fakeQueue{}
	if _, err := StartDraft(ctx, db, q, ws, DraftOptions{}); !errors.Is(err, ErrNeedsLLM) {
		t.Fatalf("provider none: %v", err)
	}
	draftClient(t, db, "http://unused", llm.ProviderAnthropic, false)
	if _, err := StartDraft(ctx, db, q, ws, DraftOptions{}); !errors.Is(err, ErrNeedsLLM) || err.Error() != "설정에서 공급자와 외부 전송 동의가 필요합니다" {
		t.Fatalf("no consent: %v", err)
	}
	if _, err := StartDraft(ctx, db, q, ws, DraftOptions{From: []string{"pr_comment"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad kind: %v", err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := StartDraft(ctx, db, q, ws, DraftOptions{From: []string{"pr", "pr"}, Max: 10}); err != nil || len(q.inputs) != 1 {
		t.Fatalf("start: %v %d", err, len(q.inputs))
	}
	in := q.inputs[0].(DraftInput)
	if !reflect.DeepEqual(in.From, []string{"pr"}) || in.Max != 10 || in.WorkspaceID != ws {
		t.Fatalf("input = %+v", in)
	}
}

func TestPickCandidatesSpreadsOverSourcesAndRepos(t *testing.T) {
	db := draftDB(t)
	mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('gh', ?, 'github', 'gh', '{}')`, ws)
	long := ruleBody + strings.Repeat("\n추가 설명: 이유와 조건을 적는다.", 20) // scores higher than ruleBody alone
	// Repo "big" (source bb) has the three best PRs; "small" (bb) and source gh one each.
	for i, r := range []raw{
		{id: "b1", src: "bb", ext: "big#1", body: long, meta: `{"repo":"big"}`, updated: "2026-10-03"},
		{id: "b2", src: "bb", ext: "big#2", body: long, meta: `{"repo":"big"}`, updated: "2026-10-02"},
		{id: "b3", src: "bb", ext: "big#3", body: long, meta: `{"repo":"big"}`, updated: "2026-10-01"},
		{id: "s1", src: "bb", ext: "small#1", body: ruleBody, meta: `{"repo":"small"}`, updated: "2026-10-01"},
		{id: "g1", src: "gh", ext: "web#1", body: ruleBody, meta: `{"repo":"web"}`, updated: "2026-09-01"},
	} {
		r.kind, r.title = "pr", fmt.Sprintf("변경 %d", i)
		addRaw(t, db, r)
	}
	var first []string
	for run := 0; run < 2; run++ {
		got, _, err := pickCandidates(ctx, db, []string{DraftKindPR}, 4, nil)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range got {
			ids = append(ids, c.ID)
		}
		if want := []string{"b1", "s1", "g1", "b2"}; !reflect.DeepEqual(ids, want) {
			t.Fatalf("run %d picks = %v, want %v", run, ids, want)
		}
		if run == 0 {
			first = ids
		} else if !reflect.DeepEqual(ids, first) {
			t.Fatalf("not deterministic: %v vs %v", ids, first)
		}
	}
}
