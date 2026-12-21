package ask

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

func numbered(src string) []string { return strings.Split(strings.TrimPrefix(src, "\n"), "\n") }

// A lines item quotes "<n>: <code>" rows without indentation, skipping lines out of range.
func TestQuoteLines(t *testing.T) {
	lines := []string{"a", "    b()", "c"}
	if got := quoteLines(lines, []int{1, 2, 9}); got != "1: a\n2: b()" {
		t.Fatalf("quote = %q", got)
	}
	var ls lineSet
	ls.add(3, 1, 3, 2)
	if got := ls.sorted(2); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("sorted = %v (the cap keeps the first added, then sorts)", got)
	}
}

// Every refusal is quoted with its message and condition: throws and guard
// calls alike (the guard throws in its own file).
func TestRefusalLines(t *testing.T) {
	src := numbered(`
async function create(body) {
  const chart = await find(body.id)
  // 차트가 없으면 거부
  if (!chart) {
    throw new InvalidParameterError({
      reason: '차트 정보가 존재하지 않습니다.',
    })
  }
  for (const id of body.ids) {
    await assertNotRemoteOrder(db, id)
  }
  done()
}`)
	got := refusalLines(src, 1, len(src))
	want := []int{3, 4, 5, 6, 9, 10}
	if !slices.Equal(got, want) {
		t.Fatalf("refusals = %v, want %v\n%s", got, want, quoteLines(src, got))
	}
}

// What the server fills in itself: rows under its own literal keys with
// their condition, the values it inserts, the calls after the transaction,
// request field uses and comment heads; plain assignments are not.
func TestServerLines(t *testing.T) {
	src := numbered(`
async function create(body) {
  const total = sum(body.items)
  await db.transaction().execute(async (trx) => {
    if (map.size === 0) {
      if (body.writeOff) {
        map.set('손비처리', { amount: 0 })
      }
    }
    await trx
      .insertInto('수금')
      .values({
        수금일자: body.date,
        과세금액: Math.ceil((total / 11) * 10),
      })
  })
  // 환자 미수금 다시 계산
  await chartService.putUnpaidAmount(body.chartId)
  list.push(total)
  logger.info('done')
}`)
	got := serverLines(src, 2, len(src))
	for _, n := range []int{2, 3, 4, 5, 6, 10, 11, 12, 13, 16, 17} {
		if !slices.Contains(got, n) {
			t.Fatalf("line %d missing: %v\n%s", n, got, quoteLines(src, got))
		}
	}
	for _, n := range []int{18, 19} {
		if slices.Contains(got, n) {
			t.Fatalf("line %d is not the server's decision: %v", n, got)
		}
	}
}

const formParent = `
<script setup lang="ts">
const 담당자 = ref('실장')
const 메모 = ref('')
const isDialogOpen = ref(false)
const { mutateAsync: upload } =
  usePostMutation()
const submit = async () => {
  const payload = {
    담당자: 담당자.value,
    메모: 메모.value,
  }
  await upload(payload)
}
</script>
<template>
  <div>
    <span class="label">수금 메모</span>
    <BaseTextInput
      v-model="메모"
      placeholder="메모 입력" />
    <PaymentForm
      v-model:담당자="담당자"
      v-model:메모="메모" />
    <BaseButton
      @click="submit">
      수금
    </BaseButton>
    <SomeDialog v-model:open="isDialogOpen" />
    <OtherDialog v-model="isDialogOpen" />
  </div>
</template>`

// A screen is quoted by its inputs, labels, buttons, the defaults of what
// they bind and, in the root, the payload it sends (the hook's alias may
// sit on the line above the hook call).
func TestScreenLines(t *testing.T) {
	src := numbered(formParent)
	got := screenLines(src, 6)
	for _, n := range []int{2, 3, 5, 6, 8, 9, 10, 12, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26} {
		if !slices.Contains(got, n) {
			t.Fatalf("line %d missing: %v\n%s", n, got, quoteLines(src, got))
		}
	}
}

// A dialog's v-model:open (whether it shows) is not a form value.
func TestBindingsTo(t *testing.T) {
	src := numbered(formParent)
	if n := bindingsTo(src, "PaymentForm"); n != 2 {
		t.Fatalf("PaymentForm bindings = %d", n)
	}
	if n := bindingsTo(src, "SomeDialog") + bindingsTo(src, "OtherDialog"); n != 0 {
		t.Fatalf("dialog bindings = %d", n)
	}
}

// The screen whose payload reads what its template binds is the form people fill.
func TestFormFed(t *testing.T) {
	src := numbered(formParent)
	if n := formFed(src, 6); n != 2 {
		t.Fatalf("fed = %d", n)
	}
	paste := numbered(`
<script setup lang="ts">
const copied = ref(null)
const { mutateAsync: add } = useAddMutation()
const paste = async () => {
  const payload = { 이름: copied.value.이름 }
  await add(payload)
}
</script>
<template>
  <Planner v-model:date="date" @paste="paste" />
</template>`)
	if n := formFed(paste, 3); n != 0 {
		t.Fatalf("paste fed = %d", n)
	}
}

// Tables do not use up the step cap, repeat at most once per parent, and
// shown-above steps are dropped; shallow steps come before deep ones.
func TestChainSteps(t *testing.T) {
	steps := []flow.Step{
		{ID: "c0", Kind: "screen"},
		{ID: "n0", Kind: "route", Level: 0},
		{ID: "n1", Parent: "n0", Kind: "handler", Level: 1},
		{ID: "n2", Parent: "n1", Kind: "function", Level: 2},
		{ID: "t1", Parent: "n2", Kind: "table", Label: "수금", Op: "insert", Level: 3},
		{ID: "t2", Parent: "n2", Kind: "table", Label: "수금", Op: "insert", Level: 3},
		{ID: "t3", Parent: "n2", Kind: "table", Label: "수금", Op: "update", Level: 3},
		{ID: "f1", Parent: "n2", Kind: "function", Level: 3},
		{ID: "f1a", Parent: "f1", Kind: "function", Level: 4},
		{ID: "f2", Parent: "n2", Kind: "function", Level: 3},
		{ID: "f3", Parent: "n2", Kind: "function", Level: 3, Repeat: true},
	}
	got, more := chainSteps(steps, 1, 6)
	var ids []string
	for _, st := range got {
		ids = append(ids, st.ID)
	}
	want := []string{"c0", "n0", "n1", "n2", "t1", "t3", "f1", "f2"}
	if !slices.Equal(ids, want) || more != 3 {
		t.Fatalf("steps = %v more %d, want %v more 3", ids, more, want)
	}
}

func TestPageDir(t *testing.T) {
	if !pageDir("apps/erp/src/views/desk/visit/A.vue") || pageDir("apps/erp/src/components/payment/A.vue") {
		t.Fatal("views/ is a page, components/ a part")
	}
	if !guardName.MatchString("assertNotRemoteOrder") || guardName.MatchString("assets") || guardName.MatchString("checkout") {
		t.Fatal("guard names")
	}
}

// 다른 입력 화면: 폼이 요청을 채우고(formFed), 인용할 줄이 있고, 대표 화면 점수의 절반 이상이며
// 대표 화면의 파일이 아닌 것만 점수 순으로 screenAlts 개까지 — 루트 파일 하나씩.
func TestAltScreens(t *testing.T) {
	f := func(id int64, nums ...int) *screen {
		return &screen{id: id, path: "f" + strconv.FormatInt(id, 10) + ".vue", nums: nums}
	}
	best := screenCand{files: []*screen{f(1, 3), f(2, 4)}, score: 900, fed: 6}
	rest := []screenCand{
		{files: []*screen{f(3, 1), f(9, 2)}, score: 720, fed: 6}, // 다른 입력 화면
		{files: []*screen{f(4, 1)}, score: 800, fed: 0},          // 폼이 채우지 않음(붙여넣기·단축)
		{files: []*screen{f(5)}, score: 700, fed: 3},             // 인용할 줄 없음
		{files: []*screen{f(6, 1)}, score: 300, fed: 2},          // 점수가 절반 미만
		{files: []*screen{f(2, 1)}, score: 600, fed: 2},          // 대표 화면의 파일
		{files: []*screen{f(7, 1)}, score: 460, fed: 1},
		{files: []*screen{f(8, 1)}, score: 450, fed: 1}, // screenAlts 넘침
	}
	got := altScreens(best, rest)
	var ids []int64
	for _, s := range got {
		ids = append(ids, s.id)
	}
	if len(ids) != 2 || ids[0] != 3 || ids[1] != 7 {
		t.Fatalf("alts = %v, want [3 7]", ids)
	}
	if altScreens(best, nil) != nil {
		t.Fatal("no other roots: no alts")
	}
}
