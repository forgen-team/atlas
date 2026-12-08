package policy

import (
	"context"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/parse"
)

var testPool *parse.Pool

func scanSrc(t *testing.T, p, src string) fileScan {
	t.Helper()
	if testPool == nil {
		var err error
		if testPool, err = parse.NewPool(2); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := scanFile(context.Background(), testPool, p, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func kinds(fs fileScan, kind string) []Signal {
	var out []Signal
	for _, s := range fs.signals {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

// Each signal kind has a positive and a negative example (design §5.5).
func TestSignalKinds(t *testing.T) {
	cases := []struct {
		name, kind, path, pos, neg, want string
	}{
		{"constant", SigConstant, "src/billing/discount.ts",
			"// 할인 상한\nexport const MAX_DISCOUNT = 50000\nenum ReceiptStatus { RECEIVED = 'RECEIVED', PAID = 'PAID' }\n",
			"export const handler = () => 1\nconst x = foo()\nlet LIMIT = 3\n", "MAX_DISCOUNT"},
		{"condition", SigCondition, "src/billing/rate.ts",
			"function f(age: number) { let rate = 1; if (age < 6) rate = 0.7; return rate }\n",
			"function f(x) { if (x === null) return; if (typeof x === 'string') throw new Error('x'); if (x.length === 0) return 1 }\n", "age < 6"},
		{"schema", SigSchema, "src/api/dto.ts",
			"const S = z.object({ name: z.string().min(1).max(20) })\nclass Dto { @MaxLength(20) memo: string }\nexport const t = pgTable('t', { code: varchar('code', { length: 10 }).default('A') })\n",
			"const n = Math.max(a, 10)\nexport const t = pgTable('t', { id: integer('id').notNull() })\n", "max(20)"},
		{"transition", SigTransition, "src/reception/service.ts",
			"function done(r) { if (r.status === Status.WAITING) { r.status = Status.IN_PROGRESS } }\nawait db.update(t).set({ status: 'PAID' })\n",
			"const style = { state: 'open' }\nr.status = computeStatus(r)\n", "Status.IN_PROGRESS"},
		{"message", SigMessage, "src/reservation/cancel.ts",
			"throw new BadRequestException('주문 30분 전까지만 취소할 수 있습니다')\nreturn { message: '이미 결제된 건입니다' }\nalert('저장할 수 없습니다')\n",
			"console.log('디버그 로그')\nthrow new Error('not found')\nlogger.error('실패했습니다')\n", "주문 30분 전까지만 취소할 수 있습니다"},
		{"permission", SigPermission, "src/cart/guard.ts",
			"function g(user) { if (user.role !== 'SELLER') throw new ForbiddenException('권한 없음') }\nclass C { @Roles('ADMIN') m() {} }\n",
			"function g(user) { if (user.name === 'x') foo() }\n", "user.role !== 'SELLER'"},
		{"test", SigTest, "src/billing/discount.spec.ts",
			"describe('calcDiscount', () => { it('할인 상한 초과 시 0원', () => { expect(1).toBe(1) }) })\n",
			"const it2 = 1\nfoo('x')\n", "할인 상한 초과 시 0원"},
		{"datetime", SigDateTime, "src/reservation/time.ts",
			"const due = dayjs(d).add(30, 'day')\nconst e = addDays(d, 7)\nfunction n(d) { if (d.getHours() >= 22) throw new Error('야간') }\n",
			"const s = dayjs(d).format('YYYY-MM-DD')\nconst x = list.add(3)\n", "30"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pos := kinds(scanSrc(t, c.path, c.pos), c.kind)
			if len(pos) == 0 {
				t.Fatalf("no %s signal in %q; got %+v", c.kind, c.pos, scanSrc(t, c.path, c.pos).signals)
			}
			found := false
			for _, s := range pos {
				if strings.Contains(s.Text+"|"+s.Name+"|"+s.Value+"|"+s.To+"|"+s.Message+"|"+strings.Join(s.Literals, "|"), c.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: want %q in %+v", c.kind, c.want, pos)
			}
			if neg := kinds(scanSrc(t, c.path, c.neg), c.kind); len(neg) > 0 {
				t.Errorf("negative example gave %s signals: %+v", c.kind, neg)
			}
		})
	}
}

func TestLeadingNoteAndComments(t *testing.T) {
	fs := scanSrc(t, "src/billing/discount.ts", "// 할인 상한 금액\nexport const MAX_DISCOUNT = 50000\n// TODO: 2025년 기준으로 바꿀 것\n/* 절대 건드리지 말 것 */\nconst a = 1\n")
	c := kinds(fs, SigConstant)
	if len(c) != 1 || c[0].Note != "할인 상한 금액" || c[0].Start != 1 || c[0].End != 2 {
		t.Fatalf("constant note/span: %+v", c)
	}
	if len(fs.comments) != 2 || fs.comments[0].Tag != "TODO" || fs.comments[1].Tag != "WARN" {
		t.Fatalf("comments: %+v", fs.comments)
	}
}

func TestVueScript(t *testing.T) {
	src := "<template><div/></template>\n<script setup lang=\"ts\">\nconst MAX_ITEMS = 30\n</script>\n"
	c := kinds(scanSrc(t, "src/views/A.vue", src), SigConstant)
	if len(c) != 1 || c[0].Start != 3 {
		t.Fatalf("vue constant: %+v", c)
	}
}

// A presence check that refuses because the thing is already there is a
// uniqueness or rate rule, not missing data (B4 r5: SYSTEM_USER_EXISTS, OSS_FILE_OR_DIR_EXIST).
func TestAlreadyThereIsARule(t *testing.T) {
	fs := scanSrc(t, "src/user.service.ts", `
class UserService {
  async create(username) {
    const exists = await this.repo.findOneBy({ username })
    if (!isEmpty(exists))
      throw new BusinessException(ErrorEnum.SYSTEM_USER_EXISTS)
  }
  async find(id) {
    const user = await this.repo.findOneBy({ id })
    if (!user)
      throw new BusinessException(ErrorEnum.USER_NOT_FOUND)
  }
}`)
	var texts []string
	for _, s := range kinds(fs, SigCondition) {
		texts = append(texts, s.Text)
	}
	if len(texts) != 1 || texts[0] != "!isEmpty(exists)" {
		t.Fatalf("conditions = %q, want only the uniqueness check", texts)
	}
}
