package review

import (
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// 운영 사본에서 본 오탐(2026-11-30): 근거 어긋남 2건이 모두 "문서는 ‘정규화’/‘상담톡’
// 낱말만 같고 다른 이야기예요"였다. 낱말 하나만 겹치고 값을 말하지 않는 문서는 관계없는
// 근거라 근거 어긋남이 아니다 — 새 규칙으로 가고 근거 정리(unrelated)로 센다. 저장된
// cards.conflict 가 예전 판정(1)이어도 읽을 때 다시 본다.
func TestUnrelatedDocIsNotAConflict(t *testing.T) {
	db := openDB(t)
	emoji := saveEvidence(t, db, evidence.KindCodeSpan, "export const MAX_EMOJI_LENGTH = 32;",
		evidence.Locator{Repo: "shop-chat", Path: "apis/src/lib/emoji.ts", StartLine: 60, EndLine: 60})
	story := saveEvidence(t, db, evidence.KindDocSection, "우선 5개 기본 시나리오로 정규화합니다.",
		evidence.Locator{Repo: "shop-web", Path: ".claude/manuals/frontend/story-generator.md", StartLine: 442, EndLine: 442})
	c1 := newCard(t, db, "policy", "이모지를 입력해 주세요.", "",
		cards.NewClaim{Text: "이모지는 '정규화' 뒤 `MAX_EMOJI_LENGTH` 인 32자까지 받는다", EvidenceIDs: []string{emoji, story}})

	billing := saveEvidence(t, db, evidence.KindCodeSpan, "const MIN_BILLING_YEAR = 2026;",
		evidence.Locator{Repo: "shop-chat", Path: "apis/src/services/counsel/counsel-billing.ts", StartLine: 36, EndLine: 36})
	talk := saveEvidence(t, db, evidence.KindDocSection, "상담톡/카톡DM 관련 | `journeyDefaults.ts` | §8-2 | 저장된 `counsel_talk` 값을 변환",
		evidence.Locator{Repo: "shop-web", Path: "src/features/crm/canvas/CLAUDE.md", StartLine: 71, EndLine: 71})
	c2 := newCard(t, db, "policy", "month는 YYYY-MM 형식이어야 합니다", "",
		cards.NewClaim{Text: "'상담톡' 정산 연도는 `MIN_BILLING_YEAR` 인 2026 부터", EvidenceIDs: []string{billing, talk}})

	// 예전 판정으로 저장된 플래그(재채점 전 운영 사본과 같은 상태)
	if _, err := db.Exec(`UPDATE cards SET conflict = 1 WHERE id IN (?, ?)`, c1.ID, c2.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		c, err := cards.Get(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Conflict || c.Claims[0].Conflict {
			t.Errorf("%s: a document that shares one word only must not make a conflict (card %v claim %v, verify %+v)",
				c.Title, c.Conflict, c.Claims[0].Conflict, c.Claims[0].Evidence[1].Verify)
		}
	}
	counts, err := CountAll(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Conflicts != 0 || counts.Rules != 2 || counts.Unrelated != 2 {
		t.Errorf("counts %+v, want conflicts 0 · rules 2 · unrelated 2", counts)
	}
	// Count (오늘 홈) 은 같은 수를 내고 근거 정리만 세지 않는다.
	home, err := Count(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if want := counts; home.Unrelated != 0 || home.Total != want.Total || home.Rules != want.Rules || home.Conflicts != want.Conflicts {
		t.Errorf("Count %+v, want CountAll %+v without unrelated", home, want)
	}
	// 코드 근거는 낱말 하나만 겹쳐도 근거 정리가 아니다(근거 표를 읽지 않고 거르기 전과 같은 판정).
	code := saveEvidence(t, db, evidence.KindCodeSpan, "// 정규화 helper", evidence.Locator{Repo: "shop-chat", Path: "apis/src/lib/norm.ts", StartLine: 1, EndLine: 1})
	newCard(t, db, "policy", "정규화 코드", "", cards.NewClaim{Text: "'정규화' 는 `MAX_NORM` 인 5개까지", EvidenceIDs: []string{code}})
	if again, err := CountAll(ctx, db); err != nil || again.Unrelated != 2 {
		t.Errorf("a code span sharing one word is not 근거 정리: %+v %v", again, err)
	}

	// 같은 낱말에 다른 값을 말하는 문서는 여전히 근거 어긋남.
	limit := saveEvidence(t, db, evidence.KindCodeSpan, "export const NIGHT_HOUR = 22", evidence.Locator{Repo: "shop-api", Path: "night.ts", StartLine: 1})
	night := doc(t, db, "야간할증은 21시 이후 적용한다")
	newCard(t, db, "policy", "야간할증", "", cards.NewClaim{Text: "'야간할증' 관련 값: `NIGHT_HOUR` 의 22", EvidenceIDs: []string{limit, night}})
	if counts, err = CountAll(ctx, db); err != nil {
		t.Fatal(err)
	}
	if counts.Conflicts != 1 || counts.Unrelated != 2 {
		t.Errorf("a document stating another value is a conflict: %+v", counts)
	}
}
