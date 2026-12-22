package ask

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// src splits a code fixture into lines (line 1 is the first line after the opening newline).
func src(s string) []string { return strings.Split(strings.TrimPrefix(s, "\n"), "\n") }

var pathRoute = src(`
instance.patch(
  '/:id',
  {
    preHandler: [
      requirePermission('order_update', 'update'),
    ],
  },
  async (req, reply) => {
    if (!req.params.id) {
      return reply.code(400).send({ message: 'id required' });
    }
    return service.cancel(req.params.id);
  },
);`)

var pathService = src(`
async cancel(id: string) {
  const order = await this.find(id);
  if (!order) {
    throw new NotFoundError({ reason: '주문이 없습니다.' });
  }
  if (order.shipped) throw new BadRequestError('이미 보낸 주문은 취소할 수 없습니다.');
  assertOwner(order);
  if (order.paid) {
    await trx
      .updateTable('orders')
      .set({ status: 'cancelled', updated_at: sql` + "`now()`" + `, refund: { amount: 1 } })
      .execute();
  } else {
    await trx
      .insertInto('order_logs')
      .values({
        order_id: id,
        meta: {
          nested: true,
        },
        ...extra,
      })
      .execute();
  }
  try {
    notify(order);
  } catch (e) {
    throw e;
  }
}`)

var pathHelper = src(`
function format(order) {
  return order.id;
}`)

func pathFixture() []pathNode {
	return []pathNode{
		{step: FlowStep{ID: "n0", Kind: "route", Ref: "E1"}, layer: "route", title: "PATCH /orders/:id", spine: true,
			loc: PathLoc{Source: "api", Path: "routes/orders.ts", Line: 1}, body: &pathBody{lines: pathRoute, from: 1, end: len(pathRoute)}},
		{step: FlowStep{ID: "n2", Kind: "function", Ref: "E2"}, layer: "function", title: "OrderService.cancel", spine: true,
			loc: PathLoc{Source: "api", Path: "services/orders.ts", Line: 1}, body: &pathBody{lines: pathService, from: 1, end: len(pathService)},
			tables: []flow.Step{{Kind: "table", Ref: "tS1:orders", Label: "주문", Op: "update"}, {Kind: "table", Ref: "tS1:stock", Label: "재고", Op: "update"}}},
		{step: FlowStep{ID: "n5", Kind: "function"}, layer: "function", title: "format",
			loc: PathLoc{Source: "api", Path: "lib/format.ts", Line: 1}, body: &pathBody{lines: pathHelper, from: 1, end: len(pathHelper)}},
	}
}

// 동작 경로: 단계마다 자기 코드의 거부·가드·오류 응답만 붙고(조건 줄·번호·문구), 저장은 표·칼럼과 그 분기, 아무것도 없는 곁가지 함수는 빠진다.
func TestPathOfAttachesConditionsAndWrites(t *testing.T) {
	path, _ := pathOf(pathFixture())
	if len(path) != 2 {
		t.Fatalf("steps %d, want 2 (the helper neither refuses nor stores): %+v", len(path), path)
	}
	route, svc := path[0], path[1]
	if route.Kind != "pass" || route.Layer != "route" || route.Loc.Line != 1 || route.Code != "instance.patch( '/:id'," {
		t.Errorf("route step %+v", route)
	}
	if len(route.Conds) != 2 || route.Conds[0].Kind != "guard" || route.Conds[0].Then.Line != 5 ||
		route.Conds[0].Then.Code != "requirePermission('order_update', 'update')," {
		t.Fatalf("route guard %+v", route.Conds)
	}
	reply := route.Conds[1]
	if reply.Kind != "reply" || reply.Then.Line != 10 || reply.When == nil || reply.When.Line != 9 || reply.When.Code != "if (!req.params.id) {" {
		t.Errorf("route reply %+v when %+v", reply, reply.When)
	}

	if len(svc.Conds) != 3 {
		t.Fatalf("service conds %d: %+v", len(svc.Conds), svc.Conds)
	}
	notFound, shipped, owner := svc.Conds[0], svc.Conds[1], svc.Conds[2]
	if notFound.Kind != "throw" || notFound.Then.Line != 4 || notFound.When == nil || notFound.When.Line != 3 ||
		notFound.When.Code != "if (!order) {" || notFound.Message != "주문이 없습니다." {
		t.Errorf("not found %+v when %+v", notFound, notFound.When)
	}
	if shipped.Kind != "throw" || shipped.Then.Line != 6 || shipped.When != nil || shipped.Message != "이미 보낸 주문은 취소할 수 없습니다." {
		t.Errorf("inline throw %+v", shipped)
	}
	if owner.Kind != "guard" || owner.Then.Line != 7 || owner.When != nil || owner.Message != "" {
		t.Errorf("guard %+v", owner)
	}
	for _, c := range svc.Conds {
		if strings.Contains(c.Then.Code, "throw e") {
			t.Errorf("a rethrow is not a condition: %+v", c)
		}
	}

	if len(svc.Writes) != 3 {
		t.Fatalf("writes %d: %+v", len(svc.Writes), svc.Writes)
	}
	upd, ins, stock := svc.Writes[0], svc.Writes[1], svc.Writes[2]
	if upd.Table != "주문" || upd.Name != "orders" || upd.Op != "update" || upd.Line != 10 ||
		!reflect.DeepEqual(upd.Columns, []string{"status", "updated_at", "refund"}) || upd.When == nil || upd.When.Line != 8 || upd.When.Not {
		t.Errorf("update %+v when %+v", upd, upd.When)
	}
	if ins.Table != "order_logs" || ins.Name != "" || ins.Op != "insert" || ins.Line != 15 ||
		!reflect.DeepEqual(ins.Columns, []string{"order_id", "meta", "...extra"}) {
		t.Errorf("insert %+v", ins)
	}
	if ins.When == nil || !ins.When.Not || ins.When.Line != 8 || ins.When.Code != "if (order.paid) {" {
		t.Errorf("an else runs when its if does not hold: %+v", ins.When)
	}
	if stock.Table != "재고" || stock.Op != "update" || stock.Line != 0 || stock.Columns != nil {
		t.Errorf("a write the chain names but the code does not show %+v", stock)
	}
}

// 조건이 많은 단계는 앞의 몇 개만 싣고 나머지 수를 센다.
func TestPathOfCapsConditions(t *testing.T) {
	var lines []string
	lines = append(lines, "function check(x) {")
	for i := range pathMaxConds + 3 {
		lines = append(lines, "  if (x === "+string(rune('a'+i))+") {", "    throw new Error('no "+string(rune('a'+i))+"');", "  }")
	}
	lines = append(lines, "}")
	path, _ := pathOf([]pathNode{{layer: "function", title: "check", spine: true, loc: PathLoc{Path: "a.ts", Line: 1}, body: &pathBody{lines: lines, from: 1, end: len(lines)}}})
	if len(path) != 1 || len(path[0].Conds) != pathMaxConds || path[0].More != 3 {
		t.Fatalf("conds %d more %d", len(path[0].Conds), path[0].More)
	}
	if path[0].Conds[0].Message != "no a" || path[0].Conds[0].When.Line != 2 {
		t.Errorf("first %+v", path[0].Conds[0])
	}
}

// 여러 줄 조건은 한 줄로 잇고, else if 사슬의 else 는 사슬 전체가 아닐 때로 읽힌다.
func TestEnclosingJoinsAndNegates(t *testing.T) {
	lines := src(`
function f(a, b) {
  if (
    a &&
    b
  ) {
    throw new Error('ab');
  } else if (a) {
    save(1);
  } else {
    throw new Error('none');
  }
}`)
	conds := condsOf(lines, 1, len(lines))
	if len(conds) != 2 {
		t.Fatalf("conds %+v", conds)
	}
	if w := conds[0].When; w == nil || w.Line != 2 || w.Code != "if ( a && b ) {" {
		t.Errorf("multi-line condition %+v", w)
	}
	if w := conds[1].When; w == nil || !w.Not || w.Line != 2 || w.Code != "if ( a && b ) { / else if (a) {" {
		t.Errorf("else %+v", w)
	}
}

// 화면이 요청 훅으로 묶은 이름을 실제로 부르는 줄이 누르는 곳이다(훅이 여러 줄이어도).
func TestPressLine(t *testing.T) {
	lines := src(`
const { mutateAsync: savePayment, isPending } =
  usePostPayment();
const other = 1;
async function onSubmit() {
  if (!valid) return;
  await savePayment(payload);
}`)
	if got := pressLine(lines, 2, nil); got != 6 {
		t.Errorf("pressLine = %d, want 6", got)
	}
	direct := src(`
const mutation = usePostPayment();
function onClick() {
  mutation.mutate(body);
}`)
	if got := pressLine(direct, 1, nil); got != 3 {
		t.Errorf("pressLine(mutate) = %d, want 3", got)
	}
	if got := pressLine(src("api.post('/x', body);"), 1, nil); got != 1 {
		t.Errorf("a direct call stays on its line: %d", got)
	}
}

// 여러 줄 구조분해로 꺼낸 이름 — 그 이름을 부르는 핸들러 함수 줄이 이벤트 바인딩·익명 콜백 호출보다 먼저다.
func TestPressLineDestructuredHandler(t *testing.T) {
	card := src(`
const {
  isConfirmOpen,
  onShowOrderCancelConfirm,
  onCancelOrder: cancel,
  isPending,
} = useOrderActions({
  onDone: () => refresh(),
})
watch(isConfirmOpen, () => {
  isPending()
})
function remove() {
  if (props.readOnly) {
    return
  }
  onShowOrderCancelConfirm({ id: props.id })
}
</script>
<template>
  <Button @click="remove" />
  <ConfirmModal @confirm="cancel" v-model:open="isConfirmOpen" />
</template>`)
	if got := pressLine(card, 6, []string{"orderApi.ts", "PATCH /orders/:id"}); got != 16 {
		t.Errorf("pressLine(handler) = %d, want 16", got)
	}
	// 핸들러 안 호출이 없으면 꺼낸 이름의 이벤트 바인딩 줄
	bound := src(`
const { onCancelOrder: cancel } = useOrderActions()
</script>
<template>
  <ConfirmModal @confirm="cancel" />
</template>`)
	if got := pressLine(bound, 1, nil); got != 4 {
		t.Errorf("pressLine(binding) = %d, want 4", got)
	}
	jsx := src(`
const { mutate } = useCancelOrder();
return <button onClick={() => mutate(id)}>x</button>;`)
	if got := pressLine(jsx, 1, nil); got != 2 {
		t.Errorf("pressLine(jsx) = %d, want 2", got)
	}
	// 같은 순위면 체인 이름과 낱말이 더 겹치는 이름
	two := src(`
const { onReload, onCancelOrder } = useOrderActions()
function a() { onReload() }
function b() { onCancelOrder() }`)
	if got := pressLine(two, 1, []string{"cancelOrder"}); got != 3 {
		t.Errorf("pressLine(words) = %d, want 3", got)
	}
	// 아무 데서도 안 부르면 훅 줄
	if got := pressLine(src("const { data } = useOrders()\nconst n = data.length"), 1, nil); got != 1 {
		t.Errorf("pressLine(unused) = %d, want 1", got)
	}
}

func TestWordsOf(t *testing.T) {
	if got := strings.Join(wordsOf("onShowBookingCancel_confirm예약"), ","); got != "show,booking,cancel,confirm,예약" {
		t.Errorf("wordsOf = %s", got)
	}
}

// 경로의 단계·조건·저장은 그 줄을 든 근거(그 줄을 든 줄 목록 먼저, 없으면 가장 좁은 창)로, 없으면 단계 근거로 이어진다.
func TestLinkPathRefs(t *testing.T) {
	ev := func(path string, from, to int, quote string) evidence.Evidence {
		return evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: quote, Locator: evidence.Locator{Repo: "api", Path: path, StartLine: from, EndLine: to}}
	}
	items := []Item{
		{Ref: "E1", Evidence: ev("services/orders.ts", 1, 12, "async cancel(id) {")},
		{Ref: "E2", Evidence: ev("services/orders.ts", 3, 30, "3: if (!order) {\n4: throw new NotFoundError()")},
		{Ref: "E3", Evidence: ev("services/orders.ts", 1, 40, "async cancel(id) {")},
		{Ref: "E4", Evidence: ev("other.ts", 1, 40, "x")},
	}
	path := []PathStep{{Step: "n2", Loc: PathLoc{Source: "api", Path: "services/orders.ts", Line: 1},
		Conds:  []PathCond{{Then: PathLine{Line: 4}}, {Then: PathLine{Line: 20}}, {Then: PathLine{Line: 99}}},
		Writes: []PathWrite{{Line: 10}, {Table: "x"}}}}
	linkPath(path, nil, []FlowStep{{ID: "n2", Ref: "E9"}}, items)
	p := path[0]
	if p.Ref != "E1" {
		t.Errorf("step ref %q", p.Ref)
	}
	if p.Conds[0].Ref != "E2" || p.Conds[1].Ref != "E3" || p.Conds[2].Ref != "E9" {
		t.Errorf("cond refs %q %q %q", p.Conds[0].Ref, p.Conds[1].Ref, p.Conds[2].Ref)
	}
	if p.Writes[0].Ref != "E1" || p.Writes[1].Ref != "" {
		t.Errorf("write refs %+v", p.Writes)
	}
}

// 동작 경로는 JSON 에서 flow.path 로 실리고, 없으면 빠진다(옛 답 호환).
func TestPathJSONOmitted(t *testing.T) {
	pf := &PackFlow{Start: "a:GET /x", Label: "GET /x", Steps: []FlowStep{}}
	b := mustJSON(t, pf)
	if strings.Contains(b, `"path"`) {
		t.Errorf("empty path written: %s", b)
	}
	pf.Path = []PathStep{{Kind: "pass", Layer: "route", Title: "GET /x", Loc: PathLoc{Source: "a", Path: "r.ts", Line: 3}}}
	if b := mustJSON(t, pf); !strings.Contains(b, `"path":[{"kind":"pass","layer":"route","title":"GET /x","loc":{"source":"a","path":"r.ts","line":3}}]`) {
		t.Errorf("path json %s", b)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 읽기: 쿼리 빌더가 읽는 표(조인 포함, 표 객체는 체인이 아는 것만), 코드에 없으면 체인의 select 표(줄 0).
// 보냄: 프로세스 밖으로 나가는 호출(SDK 명령·HTTP·발행·메일).
func TestReadsAndSendsOf(t *testing.T) {
	lines := src(`
const row = await trx.selectFrom('patients as p')
  .innerJoin('visits as v', 'v.pid', 'p.id')
const list = await db.select().from(orders)
const xs = Array.from(ids)
await client.send(new PutEventsCommand(params))
await fetch(url, { method: 'POST' })
cache.prefetch(key)
await queue.publish(msg)`)
	tables := []flow.Step{{Label: "환자", Ref: "t1:patients", Op: "select"}, {Label: "주문", Ref: "t1:orders", Op: "select"}, {Label: "설정", Ref: "t1:settings", Op: "select"}, {Label: "예약", Ref: "t1:appointments", Op: "update"}}
	got := readsOf(lines, 1, len(lines), tables)
	if s := mustJSON(t, got); s != `[{"table":"환자","name":"patients","line":1,"code":"const row = await trx.selectFrom('patients as p')"},{"table":"visits","line":2,"code":".innerJoin('visits as v', 'v.pid', 'p.id')"},{"table":"주문","name":"orders","line":3,"code":"const list = await db.select().from(orders)"},{"table":"설정"}]` {
		t.Errorf("readsOf = %s", s)
	}
	sends := sendsOf(lines, 1, len(lines))
	var at []int
	for _, l := range sends {
		at = append(at, l.Line)
	}
	if fmt.Sprint(at) != "[5 6 8]" {
		t.Errorf("sendsOf lines = %v", at)
	}
}

// 조건·저장이 없어도 밖으로 보내는 함수는 경로에 남고, 읽기만 하는 함수는 빠진다.
func TestPathOfKeepsSenders(t *testing.T) {
	send := src(`
export const publish = async (e) => {
  await bus.send(new PutEventsCommand(e))
}`)
	only := src(`
export const find = async (id) => db.selectFrom('orders').where('id', '=', id)`)
	path, _ := pathOf([]pathNode{
		{layer: "function", title: "publish", loc: PathLoc{Path: "a.ts", Line: 1}, body: &pathBody{lines: send, from: 1, end: len(send)}},
		{layer: "function", title: "find", loc: PathLoc{Path: "b.ts", Line: 1}, body: &pathBody{lines: only, from: 1, end: len(only)}},
	})
	if len(path) != 1 || path[0].Title != "publish" || len(path[0].Sends) != 1 || path[0].Sends[0].Line != 2 || path[0].Sends[0].To != "PutEventsCommand" {
		t.Errorf("path = %s", mustJSON(t, path))
	}
	_, omitted := pathOf([]pathNode{
		{layer: "function", title: "find", step: FlowStep{Ref: "E3"}, loc: PathLoc{Source: "be", Path: "b.ts", Line: 1}, body: &pathBody{lines: only, from: 1, end: len(only)}},
	})
	if s := mustJSON(t, omitted); s != `[{"func":"find","loc":{"source":"be","path":"b.ts","line":1},"ref":"E3"}]` {
		t.Errorf("omitted = %s", s)
	}
}

// 보냄 줄의 대상: SDK 명령 클래스, HTTP 주소 문자열, 받는 쪽 식별자(첫 문자열 인자).
func TestSendTarget(t *testing.T) {
	for code, want := range map[string]string{
		"await eventBridge.send(new PutEventsCommand({ Entries }))": "PutEventsCommand",
		"await fetch(`/api/orders/${id}`, { method: 'POST' })":      "/api/orders/${id}",
		"await axios.post('/hooks/paid', body)":                     "/hooks/paid",
		"await queue.publish('order.cancelled', msg)":               "queue · order.cancelled",
		"await mailer.sendMail(opts)":                               "mailer",
		"await fetch(url)":                                          "",
	} {
		if got := sendTarget(code); got != want {
			t.Errorf("sendTarget(%q) = %q, want %q", code, got, want)
		}
	}
}

// 가드가 막을 때의 결과: 피호출 함수의 첫 거부 문구, 없으면 오류 클래스나 상태.
func TestRefusalOf(t *testing.T) {
	msg := src(`
export const requireRole = (role) => async (req, reply) => {
  if (!req.user.roles.includes(role)) {
    return reply.code(403).send({ message: '권한이 없습니다' })
  }
}`)
	if got := refusalOf(msg, 1, len(msg)); got != "권한이 없습니다" {
		t.Errorf("refusalOf(message) = %q", got)
	}
	cls := src(`
function assertOwner(user, row) {
  if (row.owner !== user.id) {
    throw new ForbiddenError()
  }
}`)
	if got := refusalOf(cls, 1, len(cls)); got != "ForbiddenError" {
		t.Errorf("refusalOf(class) = %q", got)
	}
	status := src(`
function check(req, reply) {
  if (!req.ok) return reply.status(401)
}`)
	if got := refusalOf(status, 1, len(status)); got != "401" {
		t.Errorf("refusalOf(status) = %q", got)
	}
}

// 확인 창: 훅 함수가 자식 컴포넌트 이벤트에 걸려 있으면 그 태그·이벤트, 컴포넌트는 그 이벤트를 보내는 줄(핸들러 안 먼저).
func TestChildEventAndEmitLine(t *testing.T) {
	card := src(`
import CancelDialog from '@/views/orders/CancelDialog.vue'
const { onShowCancel, onCancelOrder } = useOrderActions()
function remove() { onShowCancel() }
</script>
<template>
  <div @click="remove">x</div>
  <CancelDialog
    v-model:open="open"
    @on-cancel-order="onCancelOrder" />
</template>`)
	ev, ok := childEvent(card, 2, nil)
	if !ok || ev.tag != "CancelDialog" || ev.event != "on-cancel-order" || ev.line != 9 {
		t.Errorf("childEvent = %+v %v", ev, ok)
	}
	if got := importOf(card, "cancel-dialog"); got != "@/views/orders/CancelDialog.vue" {
		t.Errorf("importOf(kebab) = %q", got)
	}
	dialog := src(`
const emit = defineEmits<{ (e: 'onCancelOrder', d: { reason: string }): void }>()
const reason = ref('')
function onConfirm() {
  if (!reason.value) {
    return
  }
  emit('onCancelOrder', { reason: reason.value })
}`)
	if got := emitLine(dialog, "on-cancel-order"); got != 7 {
		t.Errorf("emitLine(vue) = %d, want 7", got)
	}
	jsx := src(`
export function Confirm({ onConfirm }) {
  const ok = () => { props.onConfirm?.(value) }
  return <button onClick={ok}>ok</button>
}`)
	if got := emitLine(jsx, "confirm"); got != 2 {
		t.Errorf("emitLine(prop) = %d, want 2", got)
	}
	if _, ok := childEvent(src("const { save } = useSave()\n<div @click=\"save\" />"), 1, nil); ok {
		t.Error("a plain element is not a child component")
	}
}

// 보인 단계 + 접힌 단계 = 전체: 조건·저장·보냄이 없는 단계도, 단계 상한에 잘린 단계도 접힌 목록에 든다.
// 접힌 목록은 상한(pathMaxSteps)까지 — 넘는 수는 전체에서 뺀 나머지다.
func TestPathOfOmitsAllNotShown(t *testing.T) {
	only := src(`
export const find = async (id) => db.selectFrom('orders').where('id', '=', id)`)
	nodes := func(n int) []pathNode {
		var out []pathNode
		for i := range n {
			nd := pathNode{layer: "function", title: fmt.Sprint("f", i), spine: true, loc: PathLoc{Path: "a.ts", Line: i + 1}}
			if i == 3 {
				nd.spine, nd.loc.Line, nd.body = false, 1, &pathBody{lines: only, from: 1, end: len(only)}
			}
			out = append(out, nd)
		}
		return out
	}
	path, omitted := pathOf(nodes(15))
	if len(path) != pathMaxSteps || len(path)+len(omitted) != 15 {
		t.Fatalf("15 steps: shown %d + omitted %d", len(path), len(omitted))
	}
	if omitted[0].Func != "f3" || omitted[1].Func != "f13" || omitted[2].Func != "f14" {
		t.Errorf("omitted = %s", mustJSON(t, omitted))
	}
	path, omitted = pathOf(nodes(30))
	if len(path) != pathMaxSteps || len(omitted) != pathMaxSteps {
		t.Errorf("30 steps: shown %d, omitted %d (want %d each; 6 more counted by the total)", len(path), len(omitted), pathMaxSteps)
	}
}
