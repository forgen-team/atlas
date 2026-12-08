package policy

import (
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

var reHangul = regexp.MustCompile(`\p{Hangul}`)

// langSignals cover every claim and title template.
var langSignals = []Signal{
	{Kind: SigConstant, Name: "MAX_DISCOUNT", Value: "50000"},
	{Kind: SigConstant, Name: "LABEL", Value: "basic"},
	{Kind: SigConstant, Name: "ROLES", Value: "ADMIN, USER", Parts: []string{"'ADMIN'", "'USER'"}},
	{Kind: SigConstant, Name: "LIMITS", Value: "{…}", Parts: []string{"free: 3", "pro: 'unlimited'"}},
	{Kind: SigCondition, Symbol: "a.ts#RoleService.delete", Text: "id === ROOT_ROLE_ID", Effect: "throw", Message: "不能删除超级管理员", Literals: []string{"ROOT_ROLE_ID"}},
	{Kind: SigCondition, Symbol: "a.ts#calc", Text: "n > MAX", Effect: "throw"},
	{Kind: SigCondition, Symbol: "a.ts#calc", Text: "age < 6", Effect: "assign", Name: "rate", Value: "0.7", Literals: []string{"6", "0.7"}},
	{Kind: SigCondition, Symbol: "a.ts#calc", Text: "!user", Effect: "return", Value: "null"},
	{Kind: SigCondition, Symbol: "a.ts#calc", Text: "!user", Effect: "return"},
	{Kind: SigCondition, Symbol: "a.ts#calc", Text: "isNight", Effect: "calc", EffectText: "fee * 1.3"},
	{Kind: SigCondition, Symbol: "a.ts#pick", Text: "plan === 'pro'", Effect: "value", Value: "'gold'"},
	{Kind: SigCondition, Symbol: "a.ts#pick", Name: "plan", Text: "plan", Value: "x", Literals: []string{"'free'", "'pro'"}},
	{Kind: SigPermission, Symbol: "a.ts#RolesGuard.canActivate", Text: "roles.includes(Roles.ADMIN)", Effect: EffectAllow},
	{Kind: SigPermission, Symbol: "a.ts#guard", Text: "!ok", Effect: EffectDeny, Message: "권한이 없습니다"},
	{Kind: SigPermission, Symbol: "a.ts#guard", Text: "!ok", Effect: EffectDeny},
	{Kind: SigPermission, Symbol: "a.ts#guard", Name: "hasPermission", Effect: "guard", Literals: []string{"'netdisk:manage'"}},
	{Kind: SigDateTime, Symbol: "a.ts#open", Name: "getHours", Text: "", Literals: []string{"22"}},
	{Kind: SigDateTime, Symbol: "a.ts#open", Text: "hour >= 22", Effect: "throw", Literals: []string{"22"}},
	{Kind: SigSchema, Symbol: "a.ts#AccountUpdateDto", Name: "qq", Value: "MinLength(5).MaxLength(11)", Parts: []string{"MinLength(5)", "MaxLength(11)"}},
	{Kind: SigTransition, Symbol: "a.ts#finish", Name: "status", From: "'open'", To: "'done'"},
	{Kind: SigTransition, Symbol: "a.ts#finish", Name: "status", To: "Status.DONE"},
	{Kind: SigMessage, Symbol: "a.ts#save", Effect: "throw", Message: "Name is required"},
	{Kind: SigMessage, Symbol: "a.ts#save", Effect: "respond", Message: "saved"},
	{Kind: SigMessage, Symbol: "a.ts#save", Message: "Team's plan"},
	{Kind: SigTest, Name: "rejects a deleted user"},
}

func literalNorms(s string) []string {
	var out []string
	for _, l := range evidence.ExtractLiterals(s) {
		out = append(out, l.Kind+":"+l.Norm)
	}
	sort.Strings(out)
	return out
}

// An English sentence states the same literals as its Korean twin, so it
// verifies against a quote exactly when the Korean one does.
func TestClaimsEnglishKeepTheLiterals(t *testing.T) {
	for _, s := range langSignals {
		ko, en := claimVariants(s, outlang.KO), claimVariants(s, outlang.EN)
		if len(ko) != len(en) {
			t.Fatalf("%s %s: %d Korean variants, %d English: %q / %q", s.Kind, s.Text, len(ko), len(en), ko, en)
		}
		for i := range ko {
			if a, b := strings.Join(literalNorms(ko[i]), "|"), strings.Join(literalNorms(en[i]), "|"); a != b {
				t.Errorf("literals differ:\n ko %q %s\n en %q %s", ko[i], a, en[i], b)
			}
			if reHangul.MatchString(stripLiterals(en[i])) {
				t.Errorf("English claim has Korean words: %q", en[i])
			}
		}
		koTitle, enTitle := candidateTitle(&s, outlang.KO), candidateTitle(&s, outlang.EN)
		if reHangul.MatchString(stripLiterals(enTitle)) {
			t.Errorf("English title has Korean words: %q (ko %q)", enTitle, koTitle)
		}
	}
}

// stripLiterals drops the quoted parts (the code's own messages keep their language).
func stripLiterals(s string) string {
	return regexp.MustCompile("'[^']*'|「[^」]*」|`[^`]*`|\"[^\"]*\"").ReplaceAllString(s, "")
}

func TestEnglishTitlesAndClaims(t *testing.T) {
	titles := map[string]string{}
	claims := map[string]string{}
	for _, s := range langSignals {
		titles[candidateTitle(&s, outlang.EN)] = ""
		if v := claimVariants(s, outlang.EN); len(v) > 0 {
			claims[v[0]] = ""
		}
	}
	for _, want := range []string{
		"delete: id === ROOT_ROLE_ID → error '不能删除超级管理员'",
		"AccountUpdateDto: qq validates MinLength(5).MaxLength(11)",
		"canActivate: roles.includes(Roles.ADMIN) → allowed",
		"test 'rejects a deleted user'",
	} {
		if _, ok := titles[want]; !ok {
			t.Errorf("missing title %q in %v", want, titles)
		}
	}
	for _, want := range []string{
		"When `id === ROOT_ROLE_ID`, throws: '不能删除超级管理员'",
		"When `age < 6`, sets `rate` to 0.7",
		"Permission check: when `roles.includes(Roles.ADMIN)`, allows",
		"`qq` validation: `MinLength(5)`, `MaxLength(11)`",
		"changes `status` from 'open' to 'done'",
		"Error message: 'Name is required'",
		"Test: 'rejects a deleted user'",
		"`MAX_DISCOUNT` is 50000",
	} {
		if _, ok := claims[want]; !ok {
			t.Errorf("missing claim %q in %v", want, claims)
		}
	}
	if text, ok := pickClaim(langSignals[5], "if (n > MAX) {", outlang.EN); !ok || text != "When `n > MAX`, throws an error" {
		t.Errorf("pickClaim en = %q %v", text, ok)
	}
	for text, form := range map[string]string{"Error message: 'x'": cards.FormQuote, "Notice message: 'x'": cards.FormQuote, "Test: 'x'": cards.FormTest} {
		if got := cards.ClassifyForm("policy", text); got != form {
			t.Errorf("ClassifyForm(%q) = %s, want %s", text, got, form)
		}
	}
}

// An English workspace gets English titles and claims (the code's own
// words stay), and a workspace whose language changes keeps its
// candidates and cards: same ids, no new card, the reviewed card as it was.
func TestRunFollowsTheOutputLanguage(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	first := run(t, db)
	before := candidateBy(t, db, "#calcDiscount")
	if !strings.Contains(before.Title, "→ 오류") {
		t.Fatalf("a workspace without the setting stays Korean: %q", before.Title)
	}
	if err := outlang.Save(ctx, db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	second := run(t, db)
	if second.Changes.New != 0 || second.Changes.Changed != 0 || second.Changes.Events != 0 || second.Cards.ByKind["policy"] != first.Cards.ByKind["policy"] {
		t.Fatalf("a language change is no candidate change: first %+v second %+v", first.Changes, second.Changes)
	}
	after := candidateBy(t, db, "#calcDiscount")
	if after.ID != before.ID || after.CardID != before.CardID || !strings.Contains(after.Title, "→ error") {
		t.Fatalf("same candidate and card, English title: before %+v after %+v", before, after)
	}
	if c := card(t, db, after.CardID); c.Title != after.Title {
		t.Errorf("an untouched card takes the English title: %q", c.Title)
	}
	if c := card(t, db, after.CardID); c.Summary == "" || c.Summary != PlainEn(&after) || strings.Contains(c.Summary, "→") {
		t.Errorf("an English card carries the rule in plain words as its summary: %q (plain %q)", c.Summary, PlainEn(&after))
	}
	if err := outlang.Save(ctx, db, outlang.KO); err != nil {
		t.Fatal(err)
	}
	run(t, db)
	if c := card(t, db, after.CardID); c.Title != before.Title || c.Summary != "" {
		t.Errorf("back in Korean, the card title is the Korean one again and the English summary is gone: %q %q", c.Title, c.Summary)
	}
	mustExec(t, db, `INSERT INTO reviews (target_kind, target_id, verdict, at, snapshot_group) VALUES ('card', ?, 'confirmed', 'x', 'g')`, after.CardID)
	if err := outlang.Save(ctx, db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	run(t, db)
	if c := card(t, db, after.CardID); c.Title != before.Title || candidateBy(t, db, "#calcDiscount").Title != after.Title {
		t.Errorf("a reviewed card keeps its title: %q", c.Title)
	}

	fresh := openDB(t)
	if err := outlang.Save(ctx, fresh, outlang.EN); err != nil {
		t.Fatal(err)
	}
	seed(t, fresh)
	run(t, fresh)
	list, err := List(ctx, fresh, ws, Filter{All: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	questions, err := List(ctx, fresh, ws, Filter{Kind: KindQuestion, All: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range append(list, questions...) {
		words := c.Title
		for _, s := range c.Signals {
			for _, x := range []string{s.Text, s.Message, s.Note, s.Name} {
				words = strings.ReplaceAll(words, x, "")
			}
		}
		if reHangul.MatchString(stripLiterals(words)) {
			t.Errorf("English title has Korean words: %q", c.Title)
		}
		if c.CardID == "" {
			continue
		}
		for _, cl := range card(t, fresh, c.CardID).Claims {
			if reHangul.MatchString(stripLiterals(cl.Text)) {
				t.Errorf("English claim has Korean words: %q", cl.Text)
			}
		}
	}
	calc := card(t, fresh, candidateBy(t, fresh, "#calcDiscount").CardID)
	want := map[string]bool{"When `age < 6`, sets `rate` to 0.7": false, "`MAX_DISCOUNT` is 50000": false, "Test: '할인 상한 초과 시 오류'": false}
	for _, cl := range calc.Claims {
		if _, ok := want[cl.Text]; ok {
			want[cl.Text] = true
			if cl.Text == "Test: '할인 상한 초과 시 오류'" && cl.Form != cards.FormTest {
				t.Errorf("test claim form %s", cl.Form)
			}
		}
	}
	for text, seen := range want {
		if !seen {
			t.Errorf("missing claim %q in %+v", text, calc.Claims)
		}
	}
	if calc.Grade != evidence.GradeCode {
		t.Errorf("English claims grade like the Korean ones: %s", calc.Grade)
	}
}
