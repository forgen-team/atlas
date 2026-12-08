package review

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

func TestBoardSectionsCountsAndJudgeRows(t *testing.T) {
	db := openDB(t)
	pin := saveEvidence(t, db, evidence.KindCodeSpan, "/** 고정은 카테고리마다 3개까지 */\nexport const MEMO_PIN_LIMIT = 3",
		evidence.Locator{Repo: "orbit-tablet", Path: "src/memo/memoWrite.ts", StartLine: 11, EndLine: 12})
	pr := saveEvidence(t, db, evidence.KindPR, "포장비 분류 대상(카테고리 `3300`·`290`·`930` 접두)이 맞는지 봐 주세요.",
		evidence.Locator{DocID: "orbit-api#3422", URL: "https://example/pr/3422"})
	wordOnly := newCard(t, db, "policy", "pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환", "",
		cards.NewClaim{Text: "'카테고리' 관련 값: `MEMO_PIN_LIMIT` 의 3", EvidenceIDs: []string{pin, pr}})

	ad := saveEvidence(t, db, evidence.KindCodeSpan, "// 광고 문자 야간 제한(정보통신망법)\nexport const AD_MIN_HOUR_24 = 8",
		evidence.Locator{Repo: "orbit-web", Path: "features/crm/schedule.ts", StartLine: 26, EndLine: 27})
	// 폐기 폴더의 문서가 다른 값(9시)을 말함 = 실제 어긋남(낱말만 같은 것이 아님)
	law := saveEvidence(t, db, evidence.KindDocSection, "정보통신망법상 광고는 오전 9시 이전에 보내지 않는다",
		evidence.Locator{Repo: "orbit-specs", Path: "spec_deprecated/crm/광고.md", StartLine: 85, EndLine: 85})
	stale := newCard(t, db, "policy", "AD_MIN_HOUR_24: 8", "",
		cards.NewClaim{Text: "'정보통신망법' 관련 값: `AD_MIN_HOUR_24` 의 8", EvidenceIDs: []string{ad, law}})

	pkg := saveEvidence(t, db, evidence.KindCodeSpan, "if (현재상태 !== 'TERMINATE') throw new Error('종료 상태가 아닌 패키지는 재시작할 수 없습니다')",
		evidence.Locator{Repo: "orbit-api", Path: "src/customers/packages.ts", StartLine: 919, EndLine: 919})
	rule := newCard(t, db, "policy", "restart: 현재상태 !== 'TERMINATE' → 오류", "",
		cards.NewClaim{Text: "`현재상태 !== 'TERMINATE'` 이면 오류를 낸다", EvidenceIDs: []string{pkg}},
		cards.NewClaim{Text: "오류 문구: '종료 상태가 아닌 패키지는 재시작할 수 없습니다'", EvidenceIDs: []string{pkg}},
		cards.NewClaim{Text: "테스트: '이 문장은 근거에 없다'", EvidenceIDs: []string{pkg}})

	sys := newCard(t, db, "system", "orbit-api/src/customers", "",
		cards.NewClaim{Text: "이 컴포넌트는 코드 파일 4개, 라우트 1개, DB 표 0개, HTTP 요청 0개를 가진다.", EvidenceIDs: []string{pkg}})
	termEv := doc(t, db, "캔버스 UpCanvasPaper")
	term := newCard(t, db, "term", "용어 후보: 캔버스 ↔ UpCanvasPaper (141개 절)",
		`{"cooccurrence":141,"term":{"label":"캔버스","codeIdentifiers":["UpCanvasPaper"]}}`,
		cards.NewClaim{Text: "코드 `UpCanvasPaper` 와 문서 용어 '캔버스' 이 같은 문서 절에 함께 나온다", EvidenceIDs: []string{termEv}})

	if sys.Claims[0].Status != cards.AutoConfirmed || rule.Claims[1].Status != cards.AutoConfirmed || rule.Claims[2].Status != cards.Unreviewed {
		t.Fatalf("fixture statuses: fact %s quote %s test %s", sys.Claims[0].Status, rule.Claims[1].Status, rule.Claims[2].Status)
	}
	counts, err := CountAll(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// 낱말만 같은 PR(‘카테고리’)은 근거 어긋남이 아니다: 새 규칙으로 가고 근거 정리(unrelated)로 센다.
	want := Counts{Conflicts: 1, Rules: 2, Terms: 1, Unreviewed: 3, Total: 4, Auto: AutoCounts{Fact: 1, Quote: 1, Total: 2}, Unrelated: 1}
	if counts != want || counts.Badge() != 1 {
		t.Fatalf("counts %+v, want %+v", counts, want)
	}

	b, err := BuildBoard(ctx, db, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if b.Counts != counts || len(b.Sections) != 4 {
		t.Fatalf("board counts %+v sections %d", b.Counts, len(b.Sections))
	}
	for i, sec := range Sections {
		if b.Sections[i].Kind != sec || b.Sections[i].Count != counts.Of(sec) {
			t.Errorf("section %d = %s/%d, want %s/%d", i, b.Sections[i].Kind, b.Sections[i].Count, sec, counts.Of(sec))
		}
	}
	byCard := map[string]JudgeItem{}
	for _, s := range b.Sections {
		for _, g := range s.Groups {
			for _, it := range g.Items {
				byCard[it.Card.ID] = it
			}
		}
	}
	w := byCard[wordOnly.ID]
	if w.Section != SecRule || w.Tag != "" || w.Kind != "" || len(w.Evidence) != 1 || !w.Evidence[0].Code {
		t.Errorf("word-only card must be a new rule with its code line, got %+v", w)
	}
	var unrelated *JudgeAction
	for i, a := range w.Actions {
		if a.ID == "detach_unrelated" {
			unrelated = &w.Actions[i]
		}
	}
	if unrelated == nil || !unrelated.Menu || unrelated.Label != "관계없는 PR 근거 떼기" || len(unrelated.Detach) != 1 || unrelated.Detach[0].EvidenceID != pr {
		t.Errorf("unrelated detach action %+v in %+v", unrelated, w.Actions)
	}
	s := byCard[stale.ID]
	if s.Kind != ConflictStaleDoc || !strings.Contains(s.Evidence[1].Where, "폐기된 문서 › spec_deprecated/") || !strings.Contains(s.Why, "폐기된 문서 폴더") ||
		s.Actions[0].Label != "문서 근거 떼기" {
		t.Errorf("stale row %+v", s)
	}
	r := byCard[rule.ID]
	if r.Title != "종료 상태가 아닌 패키지는 재시작할 수 없습니다" || r.TitleFrom != "message" || r.Why != "이 문구가 오류로 보여요" ||
		r.WhyLabel != "사용자에게는" || r.Rules != 2 || r.File != "orbit-api · src/customers/packages.ts" || r.Tag != "" {
		t.Errorf("rule row %+v", r)
	}
	if len(r.Actions) < 2 || r.Actions[0].Label != "맞아요" || r.Actions[1].Label != "틀려요" {
		t.Errorf("rule actions %+v", r.Actions)
	}
	tm := byCard[term.ID]
	if tm.Title != "캔버스 ↔ UpCanvasPaper" || tm.Why != "문서 141곳에서 함께 나와요" || tm.Actions[0].Label != "같은 말이에요" {
		t.Errorf("term row %+v", tm)
	}
	if _, ok := byCard[sys.ID]; ok {
		t.Error("a card with auto-confirmed claims only is out of the queue")
	}
	if b.Auto[0].Count != 1 || b.Auto[1].Count != 1 || b.Auto[2].Count != 0 {
		t.Errorf("auto table %+v", b.Auto)
	}
	if ro, _ := BuildBoard(ctx, db, GroupArea, true); len(ro.Sections[0].Groups[0].Items[0].Actions) != 0 {
		t.Error("read-only rows have no actions")
	}
	if _, err := BuildBoard(ctx, db, "nope", false); err == nil {
		t.Error("unknown group accepted")
	}

	// 오늘: conflict 1 + rule 1 = 2 judge rows (결정 15).
	today, err := TodayJudges(ctx, db, false)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(today.Judges[SecConflict]) + len(today.Judges[SecChanged]) + len(today.Judges[SecRule]); n != 2 || today.FirstTerm != "캔버스 ↔ UpCanvasPaper" {
		t.Errorf("today judges %d first term %q", n, today.FirstTerm)
	}

	// Taking the unrelated PR off leaves nothing to tidy; the card stays a new rule.
	if _, err := cards.DetachEvidence(ctx, db, w.ClaimIDs[0], pr); err != nil {
		t.Fatal(err)
	}
	after, err := CountAll(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if after.Conflicts != 1 || after.Rules != 2 || after.Total != 4 || after.Unrelated != 0 {
		t.Errorf("after detach %+v", after)
	}
}

func TestTodayJudgesCapsAtThree(t *testing.T) {
	db := openDB(t)
	for i := 0; i < 3; i++ {
		e := saveEvidence(t, db, evidence.KindCodeSpan, "export const LIMIT = 3", evidence.Locator{Repo: "r", Path: "a.ts", StartLine: 1})
		p := saveEvidence(t, db, evidence.KindPR, "한도 5곳", evidence.Locator{DocID: "r#1"})
		newCard(t, db, "policy", "LIMIT", "", cards.NewClaim{Text: "'한도' 관련 값: `LIMIT` 의 3", EvidenceIDs: []string{e, p}})
	}
	changed := newCard(t, db, "policy", "세션", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{doc(t, db, "세션은 30분 후 만료")}})
	markRecheck(t, db, changed.Claims[0].ID, cards.ReasonDocChanged, "- 세션은 30분\n+ 세션은 60분")
	today, err := TodayJudges(ctx, db, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(today.Judges[SecConflict]) != 2 || len(today.Judges[SecChanged]) != 1 || len(today.Judges[SecRule]) != 0 || today.Counts.Conflicts != 3 {
		t.Errorf("today %+v", today.Judges)
	}
	ch := today.Judges[SecChanged][0]
	if ch.Tag != "근거 바뀜" || len(ch.Evidence) != 2 || ch.Evidence[0].Label != "이전" || ch.Evidence[1].Quote != "세션은 60분" || ch.Actions[0].Label != "맞아요" {
		t.Errorf("changed row %+v", ch)
	}
	for _, a := range ch.Actions {
		if a.Verdict == cards.VerdictAsked {
			t.Error("needs_recheck claims cannot be asked")
		}
	}
}
