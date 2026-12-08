package review

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/i18n"
)

// policyTitlesKo are extracted titles of a Korean workspace (policy candidateTitle).
var policyTitlesKo = []string{
	"pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환",
	"check: !user.role || retryCount >= MAX_RETRY → 오류",
	"refund: refund.amount > payment.amount → 거절",
	"canActivate: roles.includes(Roles.ADMIN) → 허용",
	"canUpdateBoard: user.isAdmin → 허용",
	"apply: plan === 'pro' → 값 선택",
	"apply: isNight → 계산",
	"apply: age < 6 → 값 지정",
	"LoginDto: username 검증 MinLength(4)",
	"AccountUpdateDto: qq 검증 MinLength(5).MaxLength(11)",
	"delete: id === ROOT_ROLE_ID → 오류 '不能删除超级管理员'",
	"inviteTeamMember: existingMember.length > 0 → 거절 'User is already a member of this team'",
}

// toEnglishTitle is the same title made in an English workspace (policy effectWordEn).
var toEnglishTitle = strings.NewReplacer("→ 반환", "→ return", "→ 오류", "→ error", "→ 거절", "→ denied", "→ 허용", "→ allowed",
	"→ 값 선택", "→ pick value", "→ 계산", "→ compute", "→ 값 지정", "→ set value", " 검증 ", " validates ")

// An English workspace's title reads into the same easy title as its
// Korean twin, whichever language the server speaks.
func TestPlainTitleReadsEnglishPolicyTitles(t *testing.T) {
	for _, l := range []i18n.Lang{i18n.Korean, i18n.English} {
		withLang(t, l)
		for _, ko := range policyTitlesKo {
			en := toEnglishTitle.Replace(ko)
			want := PlainTitle("policy", ko)
			if want == ko {
				t.Fatalf("%s: %q should be put into words", l, ko)
			}
			if got := PlainTitle("policy", en); got != want {
				t.Errorf("%s: PlainTitle(%q)\n got %q\nwant %q (from %q)", l, en, got, want, ko)
			}
		}
	}
}

// The board reads an English workspace's message claims as it reads the Korean ones.
func TestCardMessageReadsEnglishClaims(t *testing.T) {
	withLang(t, i18n.English)
	for _, prefix := range []string{"Error message: ", "오류 문구: "} {
		c := cards.Card{Kind: "policy", Title: "save: !name → error", Claims: []cards.Claim{{Text: prefix + "'Name is required'", Form: cards.FormQuote}}}
		if msg, seen := cardMessage(c); msg != "Name is required" || seen != i18n.T("review.seen.error") {
			t.Errorf("%q: message %q seen %q", prefix, msg, seen)
		}
	}
}
