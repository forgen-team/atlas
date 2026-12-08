package policy

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

// B4: guards that reject or allow are rules in any language; presence
// checks, bare route flags and sign-in checks are not.
func TestGuardSignals(t *testing.T) {
	cases := []struct {
		name, path, src string
		kind, effect    string // "" kind: no guard signal
		msg             string
	}{
		{"return { error } in English", "app/actions.ts",
			"async function invite(m) { if (existingMember.length > 0) { return { error: 'User is already a member of this team' } } }",
			SigCondition, EffectDeny, "User is already a member of this team"},
		{"response helper with a predicate call", "src/app/api/teams/route.ts",
			"export async function POST(req) { if (!(await canUpdateTeam(auth, teamId))) { return unauthorized({ message: 'You must be the owner/manager of this team.' }) } }",
			SigPermission, EffectDeny, "You must be the owner/manager of this team."},
		{"4xx status in a JSON response", "src/app/api/sites/route.ts",
			"export async function POST(req) { if (count >= websiteLimit) { return NextResponse.json({ error: 'Website limit reached.' }, { status: 403 }) } }",
			SigCondition, EffectDeny, "Website limit reached."},
		{"Chinese throw", "src/modules/role/role.service.ts",
			"class S { async delete(id) { if (await this.svc.checkUserByRoleId(id)) throw new BadRequestException('该角色存在关联用户，无法删除') } }",
			SigCondition, "throw", "该角色存在关联用户，无法删除"},
		{"predicate allows the admin", "src/permissions/board.ts",
			"export async function canUpdateBoard({ user }) { if (user.isAdmin) { return true } return false }",
			SigPermission, EffectAllow, ""},
		{"missing value", "src/a.ts", "function f(user) { if (!user) { return { error: 'User not found' } } }", "", "", ""},
		{"isEmpty call", "src/a.guard.ts", "class G { canActivate(t) { if (isEmpty(token)) throw new UnauthorizedException('未登录') } }", "", "", ""},
		{"empty-or-null with a weak literal", "src/http.ts",
			"function p(value) { if (value === undefined || value === null || value === '') { throw new Error('Missing required path parameter') } }", "", "", ""},
		{"bare route flag allow", "src/auth.guard.ts", "class G { canActivate(c) { if (isPublic) return true } }", "", "", ""},
		{"empty list", "src/a.ts", "function f(user) { if (user.length === 0) { return { error: 'Invalid email or password.' } } }", "", "", ""},
		{"own method named like a helper", "src/modules/user/user.service.ts",
			"class S { async update(id, status) { if (status === 0) { await this.forbidden(id) } } }", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := scanSrc(t, c.path, c.src)
			var got *Signal
			for i := range fs.signals {
				if s := &fs.signals[i]; (s.Kind == SigCondition || s.Kind == SigPermission) && s.Effect != "" {
					got = s
				}
			}
			if c.kind == "" {
				if got != nil {
					t.Fatalf("want no guard signal, got %+v", *got)
				}
				return
			}
			if got == nil || got.Kind != c.kind || got.Effect != c.effect || got.Message != c.msg {
				t.Fatalf("want %s/%s %q, got %+v (all %+v)", c.kind, c.effect, c.msg, got, fs.signals)
			}
		})
	}
}

func TestNewNoiseRules(t *testing.T) {
	cases := []struct {
		s    Signal
		want string
	}{
		{Signal{Kind: SigCondition, Path: "src/views/log/index.vue", Text: "status", Effect: "return", EffectText: "return '失败';", Literals: []string{"0", "1"}}, "label_value"},
		{Signal{Kind: SigCondition, Path: "app/login.tsx", Text: "mode === 'signin'", Effect: "value", EffectText: "'Sign in' : 'Sign up'", Literals: []string{"'signin'"}}, "label_value"},
		{Signal{Kind: SigCondition, Path: "src/dto/pager.dto.ts", Text: "value === 'asc'", Effect: "value", EffectText: "Order.ASC : Order.DESC", Literals: []string{"'asc'"}}, "label_value"},
		{Signal{Kind: SigConstant, Path: "src/auth/auth.constant.ts", Name: "PERMISSION_KEY", Value: "__permission_key__"}, "key_value"},
		{Signal{Kind: SigConstant, Path: "src/lib/constants.ts", Name: "SHARE_TOKEN_TYPE", Value: "share"}, "key_value"},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "!isPasswordValid", Effect: EffectDeny}, "credential_check"},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "e.message.includes('unique constraint')", Effect: EffectDeny}, "error_branch"},
		{Signal{Kind: SigCondition, Path: "src/lib/clickhouse.ts", Text: "data.length > 1", Effect: "throw"}, "infra_file"},
		{Signal{Kind: SigCondition, Path: "src/task.service.ts", Text: "e instanceof UnknownElementException", Effect: "throw", Message: "任务不存在"}, "error_branch"},
		{Signal{Kind: SigCondition, Path: "src/task.util.ts", Text: "!Number.isInteger(every) || every < 100", Effect: "throw",
			EffectText: "throw new TypeError('interval every must be an integer >= 100')", Literals: []string{"100"}}, "programmer_error"},
		{Signal{Kind: SigSchema, Path: "src/menu.dto.ts", Name: "type", Value: "IsIn([0, 1, 2])", Parts: []string{"IsIn([0, 1, 2])"}}, "enum_check"},
		// rules stay
		{Signal{Kind: SigCondition, Path: "app/actions.ts", Text: "currentPassword === newPassword", Effect: EffectDeny, Message: "New password must be different from the current password."}, ""},
		{Signal{Kind: SigCondition, Path: "src/billing/rate.ts", Text: "age < 6", Effect: "return", EffectText: "return '영유아';", Literals: []string{"6"}}, ""},
		{Signal{Kind: SigConstant, Path: "src/a.ts", Name: "MAX_ATTEMPTS", Value: "5"}, ""},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "count >= websiteLimit", Effect: EffectDeny, Message: "Website limit reached."}, ""},
		{Signal{Kind: SigCondition, Path: "src/a.ts", Text: "id === ROOT_ROLE_ID", Effect: "throw", EffectText: "throw new Error('不能删除超级管理员')", Message: "不能删除超级管理员"}, ""},
		{Signal{Kind: SigSchema, Path: "src/role.dto.ts", Name: "status", Value: "IsIn([0, 1], { message: '状态只能是0或1' })", Parts: []string{"IsIn([0, 1], { message: '状态只能是0或1' })"}}, ""},
	}
	for _, c := range cases {
		if got := noiseOf(&c.s); got != c.want {
			t.Errorf("%+v: got %q want %q", c.s, got, c.want)
		}
	}
	for msg, noise := range map[string]bool{
		"User is already a member of this team": false, "Too many failed attempts": false, "不能删除超级管理员": false,
		"User not found in database.": true, "interval every must be an integer >= 100": true, "Failed to create checkout session": true,
	} {
		if got := messageNoise(&Signal{Kind: SigCondition, Message: msg}); got != noise {
			t.Errorf("messageNoise(%q) = %v, want %v", msg, got, noise)
		}
	}
}

// One rule written in several places is one candidate with every place as
// evidence; a predicate guard joins the predicate's own group; a test no
// rule takes is no candidate.
func TestSameRuleGrouping(t *testing.T) {
	guard := func(path, sym string) Signal {
		s := sig(SigPermission, path, sym, "!(await canUpdateTeam(auth, teamId))", "canUpdateTeam")
		s.Effect, s.Message = EffectDeny, "You must be the owner/manager of this team."
		return s
	}
	inPredicate := sig(SigPermission, "src/permissions/team.ts", "src/permissions/team.ts#canUpdateTeam", "user.isAdmin")
	inPredicate.Effect = EffectAllow
	same := func(path, sym string) Signal {
		s := sig(SigCondition, path, sym, "count >= websiteLimit")
		s.Effect, s.Message = EffectDeny, "Website limit reached."
		return s
	}
	field := func(path, sym, value string) Signal {
		s := sig(SigSchema, path, sym, "password")
		s.Name, s.Value, s.Parts = "password", value, []string{value}
		return s
	}
	sigs := []Signal{
		guard("src/app/api/teams/a/route.ts", "src/app/api/teams/a/route.ts#POST"),
		guard("src/app/api/teams/b/route.ts", "src/app/api/teams/b/route.ts#GET"),
		inPredicate,
		same("src/app/api/websites/route.ts", "src/app/api/websites/route.ts#POST"),
		same("src/app/api/websites/import.ts", "src/app/api/websites/import.ts#POST"),
		field("src/dto/a.ts", "src/dto/a.ts#RegisterDto", "MinLength(6)"),
		field("src/dto/b.ts", "src/dto/b.ts#ResetDto", "MinLength(6)"),
		field("src/dto/c.ts", "src/dto/c.ts#LoginDto", "MinLength(4)"),
		sig(SigTest, "src/z.test.ts", "", "unrelated", "nothing"),
	}
	cands := groupSignals(sigs, outlang.KO)
	var sizes []int
	for _, c := range cands {
		sizes = append(sizes, len(c.Signals))
		if strings.Contains(c.Key, "|test:") {
			t.Errorf("a loose test made a candidate: %+v", c)
		}
	}
	if len(cands) != 4 { // canUpdateTeam (2 guards + predicate), website limit (2), password ≥ 6 (2), password ≥ 4
		t.Fatalf("candidates %d %v: %+v", len(cands), sizes, cands)
	}
	if n := looseTests(sigs, cands); n != 1 {
		t.Errorf("loose tests %d", n)
	}
}

func TestRuleShaped(t *testing.T) {
	for _, c := range []struct {
		c    Candidate
		want bool
	}{
		{Candidate{Signals: []Signal{{Kind: SigConstant, Name: "SALT_ROUNDS", Value: "10"}}}, false},
		{Candidate{Signals: []Signal{{Kind: SigConstant, Name: "CANCEL_DEADLINE_MIN", Value: "30", Note: "예약 취소 마감(분)"}}}, true},
		{Candidate{Signals: []Signal{{Kind: SigCondition, Text: "redirectTo === 'checkout'", Effect: "return", Literals: []string{"'checkout'"}}}}, false},
		{Candidate{Signals: []Signal{{Kind: SigCondition, Text: "count >= LIMIT", Effect: "return", Literals: []string{"LIMIT"}}}}, true},
		{Candidate{Signals: []Signal{{Kind: SigCondition, Text: "existing.length > 0", Effect: EffectDeny}}}, true},
		{Candidate{Signals: []Signal{{Kind: SigSchema, Name: "password", Parts: []string{"min(8)", "max(100)"}}}}, true},
		{Candidate{Signals: []Signal{{Kind: SigSchema, Name: "role", Parts: []string{"notNull()", "default('member')"}}}}, false},
	} {
		if got := ruleShaped(&c.c); got != c.want {
			t.Errorf("ruleShaped(%+v) = %v, want %v", c.c.Signals, got, c.want)
		}
	}
}

func TestDecoratorClaimNamesTheField(t *testing.T) {
	fs := scanSrc(t, "src/modules/auth/dto/auth.dto.ts", "export class LoginDto {\n  @MinLength(4)\n  username: string\n}\n")
	s := kinds(fs, SigSchema)
	if len(s) != 1 || s[0].Start != 2 || s[0].End != 3 {
		t.Fatalf("decorator span should reach the field: %+v", s)
	}
	if text, ok := pickClaim(s[0], "  @MinLength(4)\n  username: string", outlang.KO); !ok || text != "`username` 검증: `MinLength(4)`" {
		t.Fatalf("claim %q %v", text, ok)
	}
}

// A gone policy candidate takes its untouched card with it; a card a person
// confirmed stays. A loose test never makes a card.
func TestGoneRuleCardsRetire(t *testing.T) {
	db := openDB(t)
	app := addSource(t, db, "app")
	limit := "export function add(list) {\n  if (list.length >= 5) {\n    throw new Error('최대 5개까지 등록할 수 있습니다')\n  }\n}\n"
	owner := "export function remove(user) {\n  if (user.role !== 'OWNER') {\n    throw new Error('소유자만 삭제할 수 있습니다')\n  }\n}\n"
	spec := "describe('nothing', () => { it('renders the list in order of creation', () => {}) })\n"
	syms := []sym{{"src/memo/add.ts", "add", 1, 5}, {"src/memo/remove.ts", "remove", 1, 5}}
	putSnapshot(t, db, app, "c1", map[string]string{"src/memo/add.ts": limit, "src/memo/remove.ts": owner, "src/memo/z.spec.ts": spec}, syms)
	first := run(t, db)
	if first.Noise["test_only"] != 1 {
		t.Errorf("loose test should be counted, not carded: %+v", first.Noise)
	}
	add, rm := candidateBy(t, db, "#add"), candidateBy(t, db, "#remove")
	if add.CardID == "" || rm.CardID == "" {
		t.Fatalf("rule cards: %+v %+v", add, rm)
	}
	mustExec(t, db, `UPDATE cards SET status = 'confirmed' WHERE id = ?`, rm.CardID)
	putSnapshot(t, db, app, "c2", map[string]string{"src/memo/other.ts": "export const x = 1\n"}, nil)
	second := run(t, db)
	if second.Changes.Gone < 2 {
		t.Fatalf("both rules gone: %+v", second.Changes)
	}
	var addArchived, rmArchived bool
	if err := db.QueryRow(`SELECT archived_at IS NOT NULL FROM cards WHERE id = ?`, add.CardID).Scan(&addArchived); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT archived_at IS NOT NULL FROM cards WHERE id = ?`, rm.CardID).Scan(&rmArchived); err != nil {
		t.Fatal(err)
	}
	if !addArchived || rmArchived {
		t.Errorf("untouched card archived %v (want true), confirmed card archived %v (want false)", addArchived, rmArchived)
	}
}

// B4: a branch that only says who a record is (the built-in admin is user 1)
// and a state set with no check are no rules; a refusal that says why is.
func TestRuleShapeIdentityAndBareTransition(t *testing.T) {
	ident := Signal{Kind: SigCondition, Text: "user.id != null && user.id !== '' && Number(user.id) === ROOT_USER_ID", Effect: EffectAllow, EffectText: "return true"}
	if !identityCheck(ident) {
		t.Fatal("id equality with no message is an identity check")
	}
	if ruleShaped(&Candidate{Signals: []Signal{ident}}) {
		t.Fatal("an identity check alone is no rule")
	}
	refuse := Signal{Kind: SigCondition, Text: "id === ROOT_ROLE_ID", Effect: "throw", Message: "不能删除超级管理员"}
	if identityCheck(refuse) || !ruleShaped(&Candidate{Signals: []Signal{refuse}}) {
		t.Fatal("a refusal with a message is a rule")
	}
	bare := Signal{Kind: SigTransition, Text: "status: TaskStatus.Activited", To: "TaskStatus.Activited"}
	if ruleShaped(&Candidate{Signals: []Signal{bare}}) {
		t.Fatal("a state set with no check restates the action")
	}
	from := bare
	from.From = "TaskStatus.Disabled"
	if !ruleShaped(&Candidate{Signals: []Signal{from}}) {
		t.Fatal("from → to is a rule")
	}
	guard := Signal{Kind: SigCondition, Text: "order.paid", Effect: EffectDeny, Message: "already paid"}
	if !ruleShaped(&Candidate{Signals: []Signal{bare, guard}}) {
		t.Fatal("a state set past a check is a rule")
	}
}

// A function that refuses for two different reasons states two rules: two
// candidates. A reason repeated in the same function stays one; a condition
// with no reason stays with the function's first rule.
func TestSplitRulesPerReason(t *testing.T) {
	const path, sym = "src/dept.controller.ts", "src/dept.controller.ts#DeptController.delete"
	refuse := func(line int, text, code string) Signal {
		s := sig(SigCondition, path, sym, text)
		s.Start, s.End = line, line+1
		s.Effect, s.EffectText = "throw", "throw new BusinessException(ErrorEnum."+code+")"
		return s
	}
	plain := sig(SigCondition, path, sym, "id > 0")
	plain.Start, plain.Effect = 1, "return"
	sigs := []Signal{
		plain,
		refuse(3, "count > 0", "DEPARTMENT_HAS_ASSOCIATED_USERS"),
		refuse(7, "count2 > 0", "DEPARTMENT_HAS_CHILD_DEPARTMENTS"),
		refuse(9, "count3 > 0", "DEPARTMENT_HAS_CHILD_DEPARTMENTS"),
	}
	cands := groupSignals(sigs, outlang.EN)
	if len(cands) != 2 {
		t.Fatalf("candidates %d: %+v", len(cands), cands)
	}
	var sizes []int
	for _, c := range cands {
		sizes = append(sizes, len(c.Signals))
	}
	if sizes[0]+sizes[1] != 4 || sizes[0] != 2 || sizes[1] != 2 {
		t.Errorf("sizes %v, want [2 2]", sizes)
	}
}
