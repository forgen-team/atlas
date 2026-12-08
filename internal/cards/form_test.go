package cards

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func TestClassifyForm(t *testing.T) {
	cases := []struct{ kind, text, want string }{
		{"term", "코드 `schedule` 와 문서 용어 '스케줄' 이 같은 문서 절에 함께 나온다", FormTerm},
		{"policy", "테스트: '만료된 패키지는 재시작할 수 없다'", FormTest},
		{"policy", "오류 문구: '종료된 패키지만 삭제할 수 있습니다'", FormQuote},
		{"policy", "안내 문구: '저장했어요'", FormQuote},
		{"system", "이 컴포넌트는 코드 파일 3개, 라우트 0개, DB 표 0개, HTTP 요청 1개를 가진다.", FormFact},
		{"system", "HTTP 요청 `/v1/x` 를 보낸다 (GET /v1/x).", FormFact},
		{"system", "`Modal` 를 내보내고 다른 컴포넌트가 쓴다.", FormFact},
		{"system", "이 컴포넌트는 접수 화면을 그린다.", FormRule}, // narrated: a person judges it
		{"policy", "`status !== 'TERMINATE'` 이면 오류를 낸다", FormRule},
		{"policy", "이 컴포넌트는 코드 파일 3개를 가진다.", FormRule}, // graph sentences only on system cards
	}
	for _, c := range cases {
		if got := ClassifyForm(c.kind, c.text); got != c.want {
			t.Errorf("%s %q → %s, want %s", c.kind, c.text, got, c.want)
		}
	}
}

// TestFormMigrationMatchesClassify: migration 330 filled form for claims stored before the column with the
// same rule as ClassifyForm — run its UPDATE again over claims whose form was reset and compare.
func TestFormMigrationMatchesClassify(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, v1Syms)
	ev := codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	texts := map[string][]string{
		"policy": {"테스트: 'a'", "오류 문구: 'b'", "응답 문구: 'c'", "`SESSION_TIMEOUT_MIN` 는 30 이다", "이 컴포넌트는 코드 파일 1개를 가진다."},
		"system": {"이 컴포넌트는 코드 파일 1개, 라우트 0개, DB 표 0개, HTTP 요청 0개를 가진다.", "라우트 `/x` 를 등록한다.", "DB 표 `t` 를 정의한다.", "`SESSION_TIMEOUT_MIN` 를 내보낸다.", "접수 화면을 그린다."},
		"term":   {"코드 `SESSION_TIMEOUT_MIN` 와 문서 용어 '세션' 이 같은 문서 절에 함께 나온다"},
	}
	want := map[string]string{}
	for kind, list := range texts {
		for _, text := range list {
			c := createCard(t, db, kind, kind+" "+text, NewClaim{Text: text, EvidenceIDs: []string{ev.ID}})
			for _, cl := range c.Card.Claims {
				want[cl.ID] = ClassifyForm(kind, text)
				if cl.Form != want[cl.ID] {
					t.Errorf("stored form %s, want %s (%q)", cl.Form, want[cl.ID], text)
				}
			}
		}
	}
	raw, err := readMigration("330_claim_form.sql")
	if err != nil {
		t.Fatal(err)
	}
	update := raw[strings.Index(raw, "UPDATE claims SET form"):]
	update = update[:strings.Index(update, ";")]
	mustExec(t, db, `UPDATE claims SET form = 'x'`)
	mustExec(t, db, update)
	for claimID, form := range want {
		var got string
		if err := db.QueryRow(`SELECT form FROM claims WHERE id = ?`, claimID).Scan(&got); err != nil || got != form {
			t.Errorf("migration form %s, want %s (err %v)", got, form, err)
		}
	}
}

func TestAutoConfirmOnCreate(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, v1Syms)
	ev := codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	doc := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindDocSection, Quote: "세션 설명", Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, db, &doc); err != nil {
		t.Fatal(err)
	}
	sys := createCard(t, db, "system", "src/session",
		NewClaim{Text: "이 컴포넌트는 코드 파일 7개, 라우트 0개, DB 표 0개, HTTP 요청 0개를 가진다.", EvidenceIDs: []string{ev.ID}},
		NewClaim{Text: "`SESSION_TIMEOUT_MIN` 를 내보낸다.", EvidenceIDs: []string{ev.ID, doc.ID}})
	if got := sys.Card.Claims[0]; got.Status != AutoConfirmed || got.Form != FormFact {
		t.Errorf("fact on code: %s/%s, want auto_confirmed/fact", got.Status, got.Form)
	}
	if got := sys.Card.Claims[1]; got.Status != Unreviewed {
		t.Errorf("fact with a document evidence: %s, want unreviewed", got.Status)
	}
	pol := createCard(t, db, "policy", "세션",
		NewClaim{Text: "테스트: 'SESSION_TIMEOUT_MIN'", EvidenceIDs: []string{ev.ID}},
		NewClaim{Text: "오류 문구: '세션이 끝났습니다'", EvidenceIDs: []string{ev.ID}},
		NewClaim{Text: "`SESSION_TIMEOUT_MIN` 는 30 이다", EvidenceIDs: []string{ev.ID}})
	for i, want := range []string{AutoConfirmed, Unreviewed, Unreviewed} { // the message is not in the quote
		if got := pol.Card.Claims[i].Status; got != want {
			t.Errorf("policy claim %d %q: %s, want %s", i, pol.Card.Claims[i].Text, got, want)
		}
	}
	if sys.Card.Status != Unreviewed || pol.Card.Status != Unreviewed {
		t.Errorf("card status %s / %s, want unreviewed", sys.Card.Status, pol.Card.Status)
	}
	// A person can still judge an auto-confirmed claim; undo puts it back.
	if c := review(t, db, sys.Card.Claims[0].ID, VerdictRejected); c.Status != Rejected {
		t.Errorf("reject auto: %s", c.Status)
	}
	if c := review(t, db, sys.Card.Claims[0].ID, VerdictUndo); c.Status != AutoConfirmed {
		t.Errorf("undo: %s, want auto_confirmed", c.Status)
	}
}

// 결정 14: an auto-confirmed claim whose code changed comes back as 근거 바뀜 (needs_recheck).
func TestReanchorAutoConfirmedNeedsRecheck(t *testing.T) {
	db := openDB(t)
	f := fixture{db: db, source: addSource(t, db, "git", "app")}
	snap := putSnapshot(t, db, f.source, "c1", map[string]string{path: v1}, v1Syms)
	ev := codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	c := createCard(t, db, "system", "src/session", NewClaim{Text: "`SESSION_TIMEOUT_MIN` 를 내보낸다.", EvidenceIDs: []string{ev.ID}})
	auto := c.Card.Claims[0].ID
	if got := claim(t, db, auto).Status; got != AutoConfirmed {
		t.Fatalf("fixture status %s", got)
	}
	res := f.reanchor(t, "c2", strings.Replace(v1, "= 30", "= 60", 1), v1Syms)
	if res.NeedsRecheck != 1 {
		t.Fatalf("result %+v, want 1 recheck", res)
	}
	if got := claim(t, db, auto).Status; got != NeedsRecheck {
		t.Errorf("auto claim after a code change: %s, want needs_recheck", got)
	}
	if evs := events(t, db, auto); len(evs) != 1 || evs[0].reason != ReasonSpanChanged {
		t.Errorf("events %+v", evs)
	}
	if c := review(t, db, auto, VerdictConfirmed); c.Status != Confirmed {
		t.Errorf("confirm after change: %s", c.Status)
	}
}

func TestDetachEvidence(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, v1Syms)
	code := codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	pr := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindPR, Quote: "세션 화면 문구 3곳을 고친다", Anchor: evidence.Anchor{ContentVersion: "1"},
		Locator: evidence.Locator{DocID: "app#12"}}
	if err := evidence.Save(ctx, db, &pr); err != nil {
		t.Fatal(err)
	}
	c := createCard(t, db, "policy", "세션 만료", NewClaim{Text: "'세션' 관련 값: `SESSION_TIMEOUT_MIN` 의 30", EvidenceIDs: []string{code.ID, pr.ID}})
	cl := c.Card.Claims[0]
	if !cl.Conflict || !c.Card.Conflict {
		t.Fatalf("fixture must conflict: claim %v card %v", cl.Conflict, c.Card.Conflict)
	}
	got, err := DetachEvidence(ctx, db, cl.ID, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Conflict || len(got.Evidence) != 1 || got.Status != Unreviewed || got.Text != cl.Text {
		t.Errorf("after detach: conflict %v evidence %d status %s", got.Conflict, len(got.Evidence), got.Status)
	}
	if card, _ := Get(ctx, db, c.Card.ID); card.Conflict {
		t.Error("card still conflicts")
	}
	if _, err := DetachEvidence(ctx, db, cl.ID, code.ID); err == nil || !strings.Contains(err.Error(), ErrLastEvidence.Error()) {
		t.Errorf("last evidence: %v", err)
	}
	if _, err := DetachEvidence(ctx, db, cl.ID, pr.ID); err == nil {
		t.Error("detaching a detached evidence again must fail")
	}
	back, err := UndoDetach(ctx, db, cl.ID, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Conflict || len(back.Evidence) != 2 {
		t.Errorf("after undo: conflict %v evidence %d", back.Conflict, len(back.Evidence))
	}
	if _, err := UndoDetach(ctx, db, cl.ID, pr.ID); err == nil {
		t.Error("undo twice must fail")
	}
}

func readMigration(name string) (string, error) {
	raw, err := wsmigrations.Files.ReadFile(name)
	return string(raw), err
}
