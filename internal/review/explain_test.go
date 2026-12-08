package review

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

func TestPlainTitle(t *testing.T) {
	cases := []struct{ kind, in, want string }{
		// a condition put into words (the owner's example)
		{"policy", "pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환", "고정된 것 개수가 메모 고정 상한보다 적으면 여기서 끝냄"},
		{"policy", "check: !user.role || retryCount >= MAX_RETRY → 오류", "사용자 역할이 없거나 재시도 개수가 최대 재시도 이상이면 오류"},
		{"policy", "f: (status === 'done' || status === 'paid') && amount > 0 → 값 지정", "상태가 'done'이거나 상태가 'paid'이고 금액이 0보다 많으면 값을 정함"},
		{"policy", "g: row.기준 !== '잔여 횟수' → 반환", "기준이 '잔여 횟수'가 아니면 여기서 끝냄"},
		{"policy", "h: memo.deletedAt === null → 반환", "메모 삭제가 없으면 여기서 끝냄"},
		// an emptiness check keeps its subject and its sense (oss-r7 N13: "!isEmpty(exists)" read "빈 값이 없으면")
		{"policy", "createOrder: !isEmpty(exists) → 오류", "기존 항목이 있으면 오류"},
		{"policy", "createOrder: isEmpty(items) → 오류", "항목이 비어 있으면 오류"},
		{"policy", "payOrder: isNil(amount) → 오류", "금액이 없으면 오류"},
		// the message the code shows, templates as …
		{"policy", "calculatePrice: '고객 정보가 없는 경우 할인 금액을 계산할 수 없습니다'", "고객 정보가 없는 경우 할인 금액을 계산할 수 없습니다"},
		{"policy", "'고객 ${threeDigitComma(n)}명의 등급을 바꿨습니다'", "고객 …명의 등급을 바꿨습니다"},
		{"policy", "getKey: key.length !== KEY_LENGTH → 오류 '키는 32바이트여야 합니다'", "키는 32바이트여야 합니다"},
		// the code comment the rule came with, plus its message
		{"policy", "전화번호 유효성 검증: !접수.전화번호 || 접수.전화번호.length < 8 → 오류 '전화번호가 저장되지 않았습니다'",
			"전화번호 유효성 검증 — 전화번호가 저장되지 않았습니다"},
		// a compared literal is not a message: the clipped note alone
		{"policy", "잔여 횟수는 즉시 발송이라 야간제한 무…: row.기준 === '잔여 횟수' → 반환", "잔여 횟수는 즉시 발송이라 야간제한 무…"},
		// a constant
		{"policy", "MEMO_PIN_LIMIT = 3", "메모 고정 상한은 3"},
		// words already, other kinds, and what cannot be put into words stay
		{"policy", "세션 만료 규칙", "세션 만료 규칙"},
		{"system", "acme-shop-frontend/components/baseCalendar", "baseCalendar"},
		{"term", "용어 후보: 루틴 ↔ routineCount (89개 절)", "용어 후보: 루틴 ↔ routineCount (89개 절)"},
		{"policy", "a: cell.getAttribute('col-id') !== X → 반환", "a: cell.getAttribute('col-id') !== X → 반환"},
	}
	for _, c := range cases {
		if got := PlainTitle(c.kind, c.in); got != c.want {
			t.Errorf("PlainTitle(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestLooksLikeCode(t *testing.T) {
	for _, s := range []string{"a.b < C", "pinToRelease: x", "MAX_RETRY", "'안녕 ${name}'", "f(x)", "x === 'a'"} {
		if !LooksLikeCode(s) {
			t.Errorf("%q should look like code", s)
		}
	}
	for _, s := range []string{"세션 만료 규칙", "'이미 사용 중인 아이디입니다.'", "고정 메모가 3개를 넘으면 가장 오래된 것을 푼다"} {
		if LooksLikeCode(s) {
			t.Errorf("%q should read as words", s)
		}
	}
}

func TestExplainConflict(t *testing.T) {
	it := Item{Tab: TabConflicts, Card: CardRef{Kind: "policy", Title: "pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환"},
		Conflicts: []ConflictSide{
			{Location: Location{Kind: evidence.KindCodeSpan, Label: "repo/apps/lib/memoWrite.ts:11-12@f196b63"},
				Quote:   "/** 고정은 카테고리마다 3개까지 */\nexport const MEMO_PIN_LIMIT = 3",
				Matched: []string{"`MEMO_PIN_LIMIT`", "3"}},
			{Location: Location{Kind: evidence.KindPR, Label: "backend#3422"}, Quote: "- 포장비 13020 치환을 봐 주세요.",
				Missing: []string{"`MEMO_PIN_LIMIT`", "3"}, OtherNumbers: []string{"13020"}},
		}}
	ex := Explain(it)
	if ex.Title != "고정된 것 개수가 메모 고정 상한보다 적으면 여기서 끝냄" {
		t.Fatalf("title %q", ex.Title)
	}
	if ex.What != "코드 memoWrite.ts:12 「export const MEMO_PIN_LIMIT = 3」 ↔ PR #3422 「포장비 13020 치환을 봐 주세요.」" {
		t.Fatalf("what %q", ex.What)
	}
	if ex.Why != "PR엔 3이 없고 13020이 있어요" || ex.Action != i18n.T(ActionConflict) {
		t.Fatalf("why %q action %q", ex.Why, ex.Action)
	}
	// two documents with no names: the kind word, both quotes
	ex = Explain(Item{Tab: TabConflicts, Card: CardRef{Title: "세션 만료 규칙"}, Conflicts: []ConflictSide{
		{Location: Location{Kind: evidence.KindDocSection, Label: "doc_section E1"}, Quote: "세션은 30분 후 만료", Matched: []string{"30"}},
		{Location: Location{Kind: evidence.KindDocSection, Label: "doc_section E2"}, Quote: "세션은 60분 후 만료", Missing: []string{"30"}, OtherNumbers: []string{"60"}},
	}})
	if ex.What != "문서 「세션은 30분 후 만료」 ↔ 문서 「세션은 60분 후 만료」" || ex.Why != "문서엔 30이 없고 60이 있어요" {
		t.Fatalf("doc vs doc %+v", ex)
	}
}

func TestExplainRecheckAndUnreviewed(t *testing.T) {
	ex := Explain(Item{Tab: TabRecheck, Card: CardRef{Title: "결제 금액 계산"},
		Recheck: &Recheck{Reason: cards.ReasonSpanChanged, Diff: "  if (x) {\n- const LIMIT = 3\n+ const LIMIT = 5\n  }"}})
	if ex.What != "이전 「const LIMIT = 3」 → 지금 「const LIMIT = 5」" || ex.Why != "확정했던 규칙의 코드가 바뀌었어요" || ex.Action != i18n.T(ActionRecheck) {
		t.Fatalf("recheck %+v", ex)
	}
	if ex := Explain(Item{Tab: TabRecheck, Recheck: &Recheck{Reason: cards.ReasonOrphaned}}); ex.What != "근거 바뀜" || ex.Why != "근거를 더는 찾을 수 없어요" {
		t.Fatalf("recheck without diff %+v", ex)
	}
	ex = Explain(Item{Tab: TabUnreviewed, Card: CardRef{Title: "반품 반려 처리", Grade: evidence.GradeCode},
		Claim: &ClaimRef{Grade: evidence.GradeInferred}})
	if ex.What != "근거 추정" || ex.Why != "추정이라 사람이 확인해야 해요" || ex.Action != i18n.T(ActionUnreviewed) {
		t.Fatalf("unreviewed %+v", ex)
	}
	if !strings.Contains(i18n.T(ActionConflict), "[근거 떼기]") || !strings.Contains(i18n.T(ActionConflict), "[둘 다 맞아요]") {
		t.Fatal("conflict action names the verdict buttons")
	}
}

// B4: validation, permission and other-language titles in business words.
func TestPlainTitleB4(t *testing.T) {
	cases := []struct{ in, want string }{
		{"LoginDto: username 검증 MinLength(4).MaxLength(20)", "사용자 이름은 4자 이상, 20자 이하"},
		{"password 검증 min(8).max(100)", "비밀번호는 최소 8, 최대 100"},
		{"MenuDto: type 검증 IsIn([0, 1, 2])", "종류는 0, 1, 2 중 하나"},
		{"canActivate: roles.includes(Roles.ADMIN) → 허용", "역할에 관리자가 있으면 허용함"},
		{"canUpdateBoard: user.isAdmin → 허용", "보드 수정 권한: 사용자 관리자이면 허용함"},
		{"GET: teamId && !(await canViewTeamSubscription(auth, teamId)) → 거절", "팀 ID가 있고 구독 팀 보기 권한이 없으면 막음"},
		{"inviteTeamMember: existingMember.length > 0 → 거절 'User is already a member of this team'", "User is already a member of this team"},
		{`createCustomerPortalSession: !product.active → 오류 "Team's product is not active in Stripe"`, "Team's product is not active in Stripe"},
		{"delete: id === ROOT_ROLE_ID → 오류 '不能删除超级管理员'", "不能删除超级管理员"},
		{"open: hasPermission('netdisk:manage:download')", "권한 'netdisk:manage:download' 이 있어야 함"},
		// an error code is no message
		{"POST: !payload → 거절 'two-factor-error-invalid-partial-token'", "POST: !payload → 거절 'two-factor-error-invalid-partial-token'"},
	}
	for _, c := range cases {
		if got := PlainTitle("policy", c.in); got != c.want {
			t.Errorf("PlainTitle(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}
