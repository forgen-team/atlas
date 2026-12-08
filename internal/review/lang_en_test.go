package review

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// TestPlainTitleEn: the easy title in English — the same rules as the
// Korean one, English words; the code's own messages stay in their language.
func TestPlainTitleEn(t *testing.T) {
	withLang(t, i18n.English)
	cases := []struct{ in, want string }{
		{"pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환", "Stops here when number of pinned is less than memo pin limit"},
		{"check: !user.role || retryCount >= MAX_RETRY → 오류", "Error when user role is not set or retry count is at least max retry"},
		{"h: memo.deletedAt === null → 반환", "Stops here when memo deleted at is not set"},
		{"MEMO_PIN_LIMIT = 3", "Memo pin limit is 3"},
		{"refund: refund.amount > payment.amount → 거절", "Refused when refund amount is more than payment amount"},
		{"checkLimit: limitCountOfDay > LIMIT_TIME → 오류", "Error when limit count of day is more than limit time"},
		{"check: dto.type === 2 && !dto.parentId → 오류", "Error when type is 2 and parent id is not set"},
		{"canActivate: roles.includes(Roles.ADMIN) → 허용", "Allowed when admin is in roles"},
		{"canUpdateBoard: user.isAdmin → 허용", "Update board permission: allowed when user is admin"},
		{"GET: teamId && !(await canViewTeamSubscription(auth, teamId)) → 거절", "Refused when team id is set and cannot view team subscription"},
		{"x: !product.active → 거절", "Refused when product is not active"},
		{"LoginDto: username 검증 MinLength(4)", "Username: at least 4 characters"},
		{"RegisterDto: password 검증 MinLength(6).MaxLength(16)", "Password: 6–16 characters"},
		{"password 검증 min(8).max(100)", "Password: at least 8, at most 100"},
		{"AccountUpdateDto: qq 검증 MinLength(5).MaxLength(11)", "qq: 5–11 characters"},
		{"MenuDto: type 검증 IsIn([0, 1, 2])", "Type: one of 0, 1, 2"},
		{"open: hasPermission('netdisk:manage:download')", "Requires permission 'netdisk:manage:download'"},
		// the message, the code comment: as written
		{"inviteTeamMember: existingMember.length > 0 → 거절 'User is already a member of this team'", "User is already a member of this team"},
		{"delete: id === ROOT_ROLE_ID → 오류 '不能删除超级管理员'", "不能删除超级管理员"},
		{"Only the owner may delete a team: !isOwner → 거절", "Only the owner may delete a team"},
		// what cannot be put into words stays
		{"a: cell.getAttribute('col-id') !== X → 반환", "a: cell.getAttribute('col-id') !== X → 반환"},
		{"POST: !payload → 거절 'two-factor-error-invalid-partial-token'", "POST: !payload → 거절 'two-factor-error-invalid-partial-token'"},
	}
	for _, c := range cases {
		if got := PlainTitle("policy", c.in); got != c.want {
			t.Errorf("PlainTitle(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	if got := PlainTitle("system", "repo/src/customers"); got != "customers" {
		t.Errorf("system: a readable name: %q", got)
	}
}

func TestExplainEn(t *testing.T) {
	withLang(t, i18n.English)
	ex := Explain(Item{Tab: TabConflicts, Card: CardRef{Kind: "policy", Title: "MEMO_PIN_LIMIT = 3"},
		Conflicts: []ConflictSide{
			{Location: Location{Kind: evidence.KindCodeSpan, Label: "repo/apps/lib/memoWrite.ts:11-12@f196b63"},
				Quote: "export const MEMO_PIN_LIMIT = 3", Matched: []string{"`MEMO_PIN_LIMIT`", "3"}},
			{Location: Location{Kind: evidence.KindPR, Label: "backend#3422"}, Quote: "- fee 13020",
				Missing: []string{"`MEMO_PIN_LIMIT`", "3"}, OtherNumbers: []string{"13020"}},
		}})
	want := Explanation{Title: "Memo pin limit is 3", What: "code memoWrite.ts:11 「export const MEMO_PIN_LIMIT = 3」 ↔ PR #3422 「fee 13020」",
		Why: "The PR does not have 3 but has 13020", Action: "If the evidence is unrelated, [Detach evidence]; if both are correct, [Both correct]"}
	if ex != want {
		t.Fatalf("conflict\n got %+v\nwant %+v", ex, want)
	}
	ex = Explain(Item{Tab: TabRecheck, Card: CardRef{Title: "Payment"},
		Recheck: &Recheck{Reason: cards.ReasonSpanChanged, Diff: "- const LIMIT = 3\n+ const LIMIT = 5"}})
	if ex.What != "Before 「const LIMIT = 3」 → now 「const LIMIT = 5」" || ex.Why != "The code of a confirmed rule changed" {
		t.Fatalf("recheck %+v", ex)
	}
	ex = Explain(Item{Tab: TabUnreviewed, Card: CardRef{Title: "x"}, Claim: &ClaimRef{Grade: evidence.GradeInferred}})
	if ex.What != "Evidence: inferred" || ex.Why != "Inferred, so a person has to check it" {
		t.Fatalf("unreviewed %+v", ex)
	}
}

// TestBoardEn: the section names, the judge row's words and actions follow
// the server language; Korean stays the deprecated maps' text.
func TestBoardEn(t *testing.T) {
	db := openDB(t)
	pkg := saveEvidence(t, db, evidence.KindCodeSpan, "if (status !== 'TERMINATE') throw new Error('Only a terminated package can restart')",
		evidence.Locator{Repo: "api", Path: "src/packages.ts", StartLine: 9, EndLine: 9})
	rule := newCard(t, db, "policy", "restart: status !== 'TERMINATE' → 오류", "",
		cards.NewClaim{Text: "`status !== 'TERMINATE'` 이면 오류를 낸다", EvidenceIDs: []string{pkg}},
		cards.NewClaim{Text: "오류 문구: 'Only a terminated package can restart'", EvidenceIDs: []string{pkg}})

	withLang(t, i18n.English)
	b, err := BuildBoard(ctx, db, "", false)
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, s := range b.Sections {
		titles = append(titles, s.Title)
		if s.Desc == "" || s.Desc != SectionDescOf(s.Kind) {
			t.Errorf("section %s desc %q", s.Kind, s.Desc)
		}
	}
	if strings.Join(titles, "|") != "Conflicting evidence|Evidence changed|New rules|Term pairs" {
		t.Errorf("titles %q", titles)
	}
	if b.Auto[0].Label != "Component facts" || b.Auto[1].Label != "Quoted messages" || b.Auto[2].Label != "Test names" {
		t.Errorf("auto table %+v", b.Auto)
	}
	r := b.Sections[2].Groups[0].Items[0]
	if r.Card.ID != rule.ID || r.Title != "Only a terminated package can restart" || r.WhyLabel != "What users see" ||
		r.Why != "This message shows as an error" || r.Actions[0].Label != "Correct" || r.Actions[0].Done != "Marked as correct" ||
		r.Actions[1].Label != "Wrong" || r.Actions[len(r.Actions)-1].Label != "Later" {
		t.Errorf("rule row %+v", r)
	}
	for _, sec := range Sections {
		i18n.SetLang(i18n.Korean)
		ko, koDesc := SectionTitleOf(sec), SectionDescOf(sec)
		i18n.SetLang(i18n.English)
		if ko != SectionTitle[sec] || koDesc != SectionDesc[sec] {
			t.Errorf("%s: Korean %q/%q, the map says %q/%q", sec, ko, koDesc, SectionTitle[sec], SectionDesc[sec])
		}
	}
	if SectionTitleOf("nope") != "" || StateLabel("nope") != "" || WasLabel("nope") != "" {
		t.Error("an unknown key names nothing")
	}
	if StateLabel(StateRecheck) != "To look at again" || WasLabel(WasAuto) != "Confirmed automatically" {
		t.Errorf("digest labels %q %q", StateLabel(StateRecheck), WasLabel(WasAuto))
	}
	if md := QuestionsMarkdown(nil); md != "# Questions for senior colleagues (0)\n\nNo open questions right now.\n" {
		t.Errorf("questions markdown %q", md)
	}
}

// TestCatalogKeys: every review.* key the package names is registered, with
// the same fmt verbs in both languages (a typo would show the bare key).
func TestCatalogKeys(t *testing.T) {
	for _, p := range i18n.Problems() {
		if strings.HasPrefix(p, "review.") {
			t.Error(p)
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	used := regexp.MustCompile(`"(review\.[a-z_.]+[a-z_])"`)
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "msg.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range used.FindAllStringSubmatch(string(src), -1) {
			seen++
			if _, ok := i18n.Lookup(m[1]); !ok {
				t.Errorf("%s: key %q is not in the catalog", f, m[1])
			}
		}
	}
	if seen < 50 {
		t.Fatalf("found only %d keys in the code: the pattern is stale", seen)
	}
}

// TestVerdictWordsEn: the English verdict words are the ones of the web card
// detail (Correct / Wrong / Correct with edits), 1:1 with 맞아요 / 틀려요 /
// 고쳐서 맞아요; "right" never names a verdict.
func TestVerdictWordsEn(t *testing.T) {
	want := map[string]string{"review.act.right": "Correct", "review.act.wrong": "Wrong", "review.act.fix": "Correct with edits",
		"review.act.right.done": "Marked as correct", "review.act.wrong.done": "Marked as wrong"}
	for key, en := range want {
		if m, ok := i18n.Lookup(key); !ok || m.En != en {
			t.Errorf("%s = %q, want %q", key, m.En, en)
		}
	}
	banned := regexp.MustCompile(`(?i)\bright\b|fix, then`)
	for _, key := range i18n.Keys() {
		if !strings.HasPrefix(key, "review.act") && !strings.HasPrefix(key, "review.action") {
			continue
		}
		if m, _ := i18n.Lookup(key); banned.MatchString(m.En) {
			t.Errorf("%s uses another word for a verdict: %q", key, m.En)
		}
	}
}
