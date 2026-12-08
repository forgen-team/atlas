package policy

import (
	"strings"
	"testing"
)

// B4 2차 판정: list and card titles read as business rules in English — no
// raw Chinese message, no code expression, the error code's words, the
// constant's value, the test name for a yes/no helper.
func TestPlainEn(t *testing.T) {
	cases := []struct {
		name string
		sigs []Signal
		want string
	}{
		{"constant value, not the Chinese message", []Signal{
			{Kind: SigConstant, Name: "ROOT_ROLE_ID", Value: "1", Symbol: "src/role.service.ts#RoleService.delete"},
			{Kind: SigCondition, Text: "id === ROOT_ROLE_ID", Effect: "throw", Message: "不能删除超级管理员", Symbol: "src/role.service.ts#RoleService.delete"},
		}, "Delete role: refused for the root role (id 1)"},
		{"checkXByYId reads as 'the Y has Xs'", []Signal{
			{Kind: SigCondition, Text: "await this.roleService.checkUserByRoleId(id)", Effect: "throw", Message: "该角色存在关联用户，无法删除", Symbol: "src/role.controller.ts#RoleController.delete"},
		}, "Delete role: refused if the role has users"},
		{"error code words, Dept spelled out", []Signal{
			{Kind: SigCondition, Text: "count > 0", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.DEPARTMENT_HAS_ASSOCIATED_USERS)", Symbol: "src/dept.controller.ts#DeptController.delete"},
		}, "Delete department: refused if the department has associated users"},
		{"an English message as it is", []Signal{
			{Kind: SigCondition, Text: "existingMember.length > 0", Effect: EffectDeny, Message: "User is already a member of this team", Symbol: "app/actions.ts#inviteTeamMember"},
		}, "Invite team member: refused — User is already a member of this team"},
		{"a count limit is a count, not a time", []Signal{
			{Kind: SigConstant, Name: "LIMIT_TIME", Value: "5", Symbol: "src/mailer.service.ts#MailerService.checkLimit"},
			{Kind: SigCondition, Text: "limitCountOfDay > LIMIT_TIME", Effect: "throw", EffectText: "throw new BusinessException( ErrorEnum.MAXIMUM_FIVE_VERIFICATION_CODES_PER_DAY, )", Symbol: "src/mailer.service.ts#MailerService.checkLimit"},
		}, "Mailer: refused — maximum five verification codes per day"},
		{"yes/no helper: its test says what yes means", []Signal{
			{Kind: SigTest, Name: "stops when the configured limit has been consumed", Text: "stops when the configured limit has been consumed"},
			{Kind: SigCondition, Text: "task.limit != null && task.limit > 0 && (run.count ?? 0) >= task.limit", Effect: EffectAllow, Symbol: "src/task.util.ts#shouldRetireRepeatableTask"},
		}, "Retire repeatable task: stops when the configured limit has been consumed"},
		{"a guard reads as allowed, constant names kept", []Signal{
			{Kind: SigPermission, Text: "roles.includes(Roles.ADMIN)", Effect: EffectAllow, Symbol: "src/rbac.guard.ts#RbacGuard.canActivate"},
		}, "Access check (RBAC): the ADMIN role skips the remaining checks"},
		{"a guard's other early yes reads as a skip with its condition", []Signal{
			{Kind: SigCondition, Text: "isPublic", Effect: EffectAllow, Symbol: "src/jwt.guard.ts#JwtAuthGuard.canActivate"},
		}, "Access check (JWT auth): skips the remaining checks if public"},
		{"a request bound with a named limit", []Signal{
			{Kind: SigSchema, Name: "files", Value: "ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)", Parts: []string{"ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)"}, Symbol: "src/manage.dto.ts#DeleteDto"},
		}, "Delete request: files at most NETDISK_HANDLE_MAX_ITEM items"},
		{"a vague reason gives way to who the check is about", []Signal{
			{Kind: SigCondition, Text: "targetUid === rootUserId || targetUid === user.uid", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.NOT_ALLOWED_TO_LOGOUT_USER)", Symbol: "src/online.service.ts#OnlineService.kickUser"},
		}, "Kick user (online): refused for the root user or the signed-in user"},
		{"a vague message gives way to the condition", []Signal{
			{Kind: SigCondition, Text: "existingUser.length > 0", Effect: EffectDeny, Message: "Failed to create user. Please try again.", Symbol: "app/actions.ts#signUp"},
		}, "Sign up: refused if a user already exists"},
		{"yes/no calls read as sentences", []Signal{
			{Kind: SigCondition, Text: "isDemoAdminProtectionEnabled() && isBuiltInAdminAccount(user)", Effect: "throw", Symbol: "src/demo-admin.util.ts#assertDemoAdminAccountProtected"},
		}, "Demo admin account protected: refused if demo admin protection is enabled and the user is built in admin account"},
		{"a plain id compare is no who", []Signal{
			{Kind: SigCondition, Text: "targetId === ownerId", Effect: "throw", Symbol: "src/x.service.ts#XService.move"},
		}, "Move x: refused if target id is owner id"},
		{"options of a bound left out", []Signal{
			{Kind: SigSchema, Name: "name", Value: "MinLength(2, { message: '角色名称长度不能小于2' })", Symbol: "src/role.dto.ts#RoleDto"},
		}, "Role request: name at least 2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Candidate{Signals: tc.sigs}
			got := PlainEn(c)
			if got != tc.want {
				t.Fatalf("PlainEn = %q, want %q", got, tc.want)
			}
			if !isLatin(strings.NewReplacer("—", "", "(", "", ")", "").Replace(got)) {
				t.Fatalf("non-Latin letters in %q", got)
			}
		})
	}
}

// A Chinese message with nothing else to read falls back to the condition, never the message.
func TestPlainEnNoForeignMessage(t *testing.T) {
	c := &Candidate{Signals: []Signal{{Kind: SigCondition, Text: "userIds.includes(rootUserId)", Effect: "throw", Message: "不能删除root用户!", Symbol: "src/user.service.ts#UserService.delete"}}}
	if got, want := PlainEn(c), "Delete user: refused for the root user"; got != want {
		t.Fatalf("PlainEn = %q, want %q", got, want)
	}
}

// DTO / form length and format bounds, form validators in screen code and
// list-shaping helpers rank below the rules (B4 2차 판정: 입력 검사는 업무 규칙이 아니다).
func TestInputChecksRankBelowRules(t *testing.T) {
	sym := "src/auth.dto.ts#LoginDto"
	input := []Signal{
		{Kind: SigSchema, Name: "username", Text: "@MinLength(4)", Parts: []string{"MinLength(4)"}, Symbol: sym},
		{Kind: SigSchema, Name: "username", Text: "@MaxLength(20)", Parts: []string{"MaxLength(20)"}, Symbol: sym},
	}
	if !inputCheck(input) {
		t.Fatal("plain-number bounds are an input check")
	}
	named := []Signal{{Kind: SigSchema, Name: "files", Text: "@ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)", Parts: []string{"ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)"}, Symbol: sym}}
	if !inputCheck(named) {
		t.Fatal("a DTO bound named by a constant is still an input check (B4 r5)")
	}
	if inputCheck(append(input, Signal{Kind: SigCondition, Text: "count > 0", Effect: "throw"})) {
		t.Fatal("a candidate with a rule signal is not an input check")
	}
	if !formValidator(words("src/views/system/user/formSchemas.ts")) || formValidator(words("src/modules/user/user.service.ts")) {
		t.Fatal("formValidator: screen form code only")
	}
	if !shapingFunc("src/utils/permission.util.ts#filterAsyncRoutes") || shapingFunc("src/role.service.ts#RoleService.delete") {
		t.Fatal("shapingFunc: filter/map/format helpers only")
	}
	if !helperDir("src/utils/ip.util.ts") || helperDir("src/modules/system/task/task.util.ts") {
		t.Fatal("helperDir: a utils folder, not a .util file")
	}
}

// The constant's value from another file of the workspace (B4 r5: #18 had the name only).
func TestPlainEnSharedConstant(t *testing.T) {
	c := &Candidate{Signals: []Signal{{Kind: SigSchema, Name: "files", Value: "ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)", Parts: []string{"ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)"}, Symbol: "src/manage.dto.ts#DeleteDto"}}}
	if got, want := PlainEnWith(c, map[string]string{"NETDISK_HANDLE_MAX_ITEM": "1000"}), "Delete request: files at most NETDISK_HANDLE_MAX_ITEM (1000) items"; got != want {
		t.Fatalf("PlainEnWith = %q, want %q", got, want)
	}
}

// Branches that guard the code rank below the rules (B4 r5 판정 1~3): an outside
// service's state, a token check in an auth guard, decorator metadata, a no-op
// compare of two fields, a reusable validator file. A role check in a guard stays.
func TestTechnicalBranches(t *testing.T) {
	cases := []struct {
		name string
		path string
		sig  Signal
		want bool
	}{
		{"stripe state", "lib/payments/stripe.ts", Signal{Kind: SigCondition, Text: "!product.active", Effect: "throw", Message: "Team's product is not active in Stripe", Symbol: "lib/payments/stripe.ts#createCustomerPortalSession"}, true},
		{"token uid in a guard", "src/auth/guards/jwt-auth.guard.ts", Signal{Kind: SigPermission, Text: "Number(uid) !== request.user.uid", Effect: "throw", Symbol: "x#JwtAuthGuard.canActivate"}, true},
		{"role in a guard", "src/auth/guards/rbac.guard.ts", Signal{Kind: SigPermission, Text: "roles.includes(Roles.ADMIN)", Effect: EffectAllow, Symbol: "x#RbacGuard.canActivate"}, false},
		{"decorator metadata", "src/task/task.service.ts", Signal{Kind: SigCondition, Text: "!hasMission", Effect: "throw", Symbol: "x#TaskService.checkHasMissionMeta"}, true},
		{"no-op compare", "src/netdisk/manage.controller.ts", Signal{Kind: SigCondition, Text: "dto.originPath === dto.toPath", Effect: "throw", Symbol: "x#C.cut"}, true},
		{"a rule", "src/role/role.service.ts", Signal{Kind: SigCondition, Text: "id === ROOT_ROLE_ID", Effect: "throw", Symbol: "x#RoleService.delete"}, false},
		{"two objects compared", "src/order/order.service.ts", Signal{Kind: SigCondition, Text: "order.userId === user.id", Effect: "throw", Symbol: "x#OrderService.cancel"}, false},
	}
	for _, tc := range cases {
		if got := technical(tc.sig, tc.path); got != tc.want {
			t.Errorf("%s: technical = %v, want %v", tc.name, got, tc.want)
		}
	}
	rule := &Candidate{Path: "src/role/role.service.ts", Signals: []Signal{{Kind: SigCondition, Text: "id === ROOT_ROLE_ID", Effect: "throw", Message: "不能删除超级管理员", Symbol: "x#RoleService.delete"}}}
	stripe := &Candidate{Path: "lib/payments/stripe.ts", Signals: []Signal{cases[0].sig}}
	score(rule, false, 0)
	score(stripe, false, 0)
	if stripe.Breakdown["technical"] != technicalWeight || stripe.Breakdown["decision"] != 0 || stripe.Score >= rule.Score {
		t.Fatalf("stripe %v %.1f vs rule %v %.1f", stripe.Breakdown, stripe.Score, rule.Breakdown, rule.Score)
	}
	if !validatorFile("src/modules/tools/upload/file.constraint.ts") || validatorFile("src/modules/user/user.service.ts") {
		t.Fatal("validatorFile: *.constraint.ts / *.validator.ts only")
	}
}

// Carded lists what the card list shows: no candidate without a card (B4: rank 18 had none).
func TestListCarded(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	run(t, db)
	all, err := List(ctx, db, ws, Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	carded, err := List(ctx, db, ws, Filter{Limit: 100, Carded: true})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range all {
		if c.CardID != "" {
			n++
		}
	}
	if len(carded) != n || n == 0 {
		t.Fatalf("carded %d, candidates with a card %d (of %d)", len(carded), n, len(all))
	}
	for _, c := range carded {
		if c.CardID == "" {
			t.Fatalf("no card: %s", c.Title)
		}
	}
}

func TestCodeCondition(t *testing.T) {
	for code, want := range map[string]string{
		"system user exists":                      "the system user already exists",
		"oss file or dir exist":                   "the oss file or dir already exists",
		"permission requires parent":              "a permission has no parent",
		"parent menu not found":                   "the parent menu does not exist",
		"department has child departments":        "the department has child departments",
		"maximum five verification codes per day": "",
		"too many requests":                       "",
	} {
		if got := codeCondition(code); got != want {
			t.Errorf("codeCondition(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestActionEnVerbs(t *testing.T) {
	for sym, want := range map[string]string{
		"NetDiskManageController.mkdir": "Create folder (net disk)",
		"MenuService.check":             "Menu",
		"MailerService.checkLimit":      "Mailer",
	} {
		if got := actionEn(sym); got != want {
			t.Errorf("actionEn(%q) = %q, want %q", sym, got, want)
		}
	}
}

func TestPlainEnRefusalContext(t *testing.T) {
	enum := Signal{Kind: SigConstant, Name: "MenuType", Parts: []string{"MENU_GROUP", "MENU", "PERMISSION"}, EnumValues: []string{"0", "1", "2"}}
	nested := Signal{Kind: SigCondition, Symbol: "a.ts#MenuService.check", Text: "parent && parent.type === 1",
		Within: "dto.type === 1 && dto.parentId", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.ILLEGAL_OPERATION_DIRECTORY_PARENT)"}
	same := Signal{Kind: SigCondition, Symbol: "a.ts#signUp", Text: "existingUser.length > 0", Effect: EffectDeny,
		Message: "Failed to create user. Please try again.", Lookup: []string{"email"}, Record: "user"}
	limits := []Signal{
		{Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "count > LIMIT", Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_CODES_PER_DAY)"},
		{Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "limit", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.TOO_MANY_REQUESTS)"},
	}
	guard := Signal{Kind: SigCondition, Symbol: "a.ts#assertDemoAdminAccountProtected", Text: "isDemoAdminProtectionEnabled() && isBuiltInAdminAccount(user)",
		Effect: "throw", EffectText: "throw new ForbiddenException(DEMO_ADMIN_MESSAGE)"}
	test := func(name string) Signal { return Signal{Kind: SigTest, Name: name} }
	for _, tc := range []struct {
		name string
		c    *Candidate
		want string
	}{
		{"nested check with enum names", &Candidate{Signals: []Signal{nested, enum}}, "Menu: refused if type is MENU and parent type is MENU"},
		{"the enum check of the if around a refusal", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MenuService.check", Text: "isEmpty(parent)",
			Within: "dto.type === 1 && dto.parentId", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.PARENT_MENU_NOT_FOUND)"}, enum}},
			"Menu: refused if type is MENU and the parent menu does not exist"},
		{"the refusal's own enum check", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MenuService.check", Text: "dto.type === 1 && dto.parentId",
			Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.PARENT_MENU_NOT_FOUND)"}, enum}},
			"Menu: refused if type is MENU and the parent menu does not exist"},
		{"an enum check the reason already names is not repeated", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MenuService.check", Text: "dto.type === 2 && !dto.parentId",
			Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.PERMISSION_REQUIRES_PARENT)"}, enum}},
			"Menu: refused if a permission has no parent"},
		{"no enum in the if around: the refusal alone", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MenuService.check", Text: "isEmpty(parent)",
			Within: "dto.parentId", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.PARENT_MENU_NOT_FOUND)"}, enum}},
			"Menu: refused if the parent menu does not exist"},
		{"a limit nobody writes is not enforced", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "count > LIMIT",
			Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_CODES_PER_DAY)",
			StoreKey: "captcha:*:limit-day", Unwritten: true}, limits[1]}},
			"Mailer: refused — maximum five codes per day (not enforced: no code writes captcha:*:limit-day); too many requests"},
		{"every unwritten key of the same reason is named", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "count > LIMIT",
			Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_CODES_PER_DAY)",
			StoreKey: "captcha:*:limit-day", Unwritten: true}, {Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "ipCount > LIMIT",
			Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_CODES_PER_DAY)",
			StoreKey: "ip:*:send:limit-day", Unwritten: true}, limits[1]}},
			"Mailer: refused — maximum five codes per day (not enforced: no code writes captcha:*:limit-day or ip:*:send:limit-day); too many requests"},
		{"other reasons that do not fit are dropped, not cut", &Candidate{Signals: []Signal{{Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "count > LIMIT",
			Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_VERIFICATION_CODES_PER_DAY)",
			StoreKey: "captcha:*:limit-day", Unwritten: true}, {Kind: SigCondition, Symbol: "a.ts#MailerService.checkLimit", Text: "ipCount > LIMIT",
			Literals: []string{"LIMIT"}, Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_VERIFICATION_CODES_PER_DAY)",
			StoreKey: "ip:*:send:limit-day", Unwritten: true}, limits[1]}},
			"Mailer: refused — maximum five verification codes per day (not enforced: no code writes captcha:*:limit-day or ip:*:send:limit-day)"},
		{"lookup keys", &Candidate{Signals: []Signal{same}}, "Sign up: refused if a user with the same email already exists"},
		{"other reasons", &Candidate{Signals: limits}, "Mailer: refused — maximum five codes per day; too many requests"},
		{"tests name what is blocked", &Candidate{Signals: []Signal{guard,
			test("rejects deleting the built-in admin in demo mode"), test("rejects admin force password reset from user management"),
			test("still lets other users change their password"), test("rejects when there is no user")}},
			"Demo admin account protected: refused — admin force password reset, deleting the built-in admin"},
	} {
		if got := PlainEnWith(tc.c, SharedConstants([]*Candidate{tc.c})); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
