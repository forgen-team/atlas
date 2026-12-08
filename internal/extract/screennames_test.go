package extract

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func analyzeWith(t *testing.T, p, src string, d deps) *facts {
	t.Helper()
	pool, err := sharedPool()
	if err != nil {
		t.Fatal(err)
	}
	f, err := analyzeFile(context.Background(), pool, p, []byte(src), d)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func actionsOf(f *facts) []string {
	var out []string
	for _, a := range f.actions {
		sym := "-"
		if a.sym >= 0 {
			sym = f.symbols[a.sym].qual
		}
		out = append(out, fmt.Sprintf("%s %s [%s] %s/%s @%d", a.event, a.handler, a.label, sym, a.bound, a.line))
	}
	return out
}

func labelsOf(f *facts) []string {
	var out []string
	for _, l := range f.labels {
		out = append(out, fmt.Sprintf("%s %s %s (%s) @%d", l.kind, l.path, l.label, l.grp, l.line))
	}
	return out
}

func TestHumanText(t *testing.T) {
	for s, want := range map[string]bool{"결제하기": true, "새 고객 접수": true, "Payments": true, "Save changes": true,
		"home": false, "menu.payment": false, "user-list": false, "": false, "123": false, "OK!": true} {
		if got := humanText(s, false); got != want {
			t.Errorf("humanText(%q) = %v, want %v", s, got, want)
		}
	}
	if humanText("Payments", true) || !humanText("쿠폰내역", true) {
		t.Error("strict: only non-ASCII letters pass")
	}
	for s, want := range map[string]bool{"할인 금액 결제대장 출력": true, "MCP 연동 (API Key)": true,
		"점장님의 근무형태를 선택해주세요. 정산할 때 필요합니다.": false, "저장할까요?": false, "다음 전화부터 이 고객으로 표시됩니다.": false} {
		if got := nameLike(s); got != want {
			t.Errorf("nameLike(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestHandlerName(t *testing.T) {
	for expr, want := range map[string]string{"onPay": "onPay", "onPay($event)": "onPay", "() => save(row)": "save",
		"async () => { await submit() }": "submit", "navigator.move(-1)": "navigator.move", "isOpen = false": "",
		"() => (isOpen = false)": "", "emit('close')": "", "$emit('x', 1)": "", "this.reload()": "reload", "store?.pay()": "store.pay"} {
		if got := handlerName(expr); got != want {
			t.Errorf("handlerName(%q) = %q, want %q", expr, got, want)
		}
	}
}

func TestRouteTitlesAndMenus(t *testing.T) {
	src := `import { createRouter } from 'vue-router'
const routes = [
  { path: '/payment/:visitId', name: 'payment', component: () => import('./PaymentPage.vue'), meta: { title: '결제' } },
  { path: '/reception', name: '접수', component: () => import('./Reception.vue') },
  { path: '/i18n', name: 'i18n', component: () => import('./X.vue'), meta: { title: 'menu.i18n' } },
]
export const sidebar = [
  { href: '/ocs', title: '주문관리', subMenu: [
    { href: '/ocs/coupon/list', title: '쿠폰내역' },
    { href: '/ocs/documents', title: 'docs.title' },
  ] },
  { path: '/desk', label: 'Front desk' },
  { href: 'https://example.com', title: '바깥' },
]
`
	f := analyzeWith(t, "src/router.ts", src, deps{"vue": true, "vue-router": true})
	var titles []string
	for _, r := range f.routes {
		titles = append(titles, r.path+"="+r.title)
	}
	want := []string{"/payment/:visitId=결제", "/reception=접수", "/i18n="}
	if !slices.Equal(titles, want) {
		t.Errorf("route titles = %v, want %v", titles, want)
	}
	got := labelsOf(f)
	wantL := []string{"menu /ocs 주문관리 () @8", "menu /ocs/coupon/list 쿠폰내역 (주문관리) @9", "menu /desk Front desk () @12"}
	if !slices.Equal(got, wantL) {
		t.Errorf("menus = %q, want %q", got, wantL)
	}
}

func TestVueTemplateActions(t *testing.T) {
	src := `<template>
  <div>
    <h1 class="t">결제 <small>{{ visitId }}</small></h1>
    <BaseButton size="lg"
      @click="onPay">
      결제
    </BaseButton>
    <BaseButton :disabled="a > b" @click.stop="() => refund(row)"><i class="x" />환불</BaseButton>
    <button aria-label="닫기" @click="isOpen = false"><i /></button>
    <IconButton label="새로고침" v-on:click="reload" />
    <form @submit.prevent="onSubmit"></form>
    <!-- <button @click="ghost">유령</button> -->
    <BaseButton @click="reload"><span v-if="a">쿠폰 삭제</span><span v-else>쿠폰 추가</span></BaseButton>
    <h1>다음 점장님의 근무형태를 선택해주세요.</h1>
  </div>
</template>
<script setup lang="ts">
async function onPay() {}
const refund = (r: unknown) => r
const reload = () => {}
</script>
`
	f := analyzeWith(t, "src/PaymentPage.vue", src, deps{"vue": true})
	got := actionsOf(f)
	want := []string{
		"click onPay [결제] onPay/name @4",
		"click refund [환불] refund/name @8",
		"click  [닫기] -/ @9",
		"click reload [새로고침] reload/name @10",
		"submit onSubmit [] -/ @11",
		"click reload [쿠폰 삭제] reload/name @13",
	}
	if !slices.Equal(got, want) {
		t.Errorf("actions =\n%q\nwant\n%q", got, want)
	}
	if l := labelsOf(f); !slices.Equal(l, []string{"heading  결제 () @3"}) {
		t.Errorf("heading = %q", l)
	}
}

func TestJSXActions(t *testing.T) {
	src := `export function PaymentPage() {
  const onPay = async () => { await api.post('/v1/pay') }
  return (
    <main>
      <h1>결제 화면</h1>
      <Button onClick={onPay}>결제 <b>하기</b></Button>
      <Button onClick={() => save(1)} aria-label="저장" />
      <button onClick={close}>{label}</button>
    </main>
  )
}
function save(n: number) { return n }
`
	f := analyzeWith(t, "src/PaymentPage.tsx", src, deps{"react": true})
	got := actionsOf(f)
	want := []string{
		"click onPay [결제 하기] PaymentPage/owner @6",
		"click save [저장] save/name @7",
		"click close [] PaymentPage/owner @8",
	}
	if !slices.Equal(got, want) {
		t.Errorf("actions =\n%q\nwant\n%q", got, want)
	}
	if l := labelsOf(f); !slices.Equal(l, []string{"heading  결제 화면 () @5"}) {
		t.Errorf("heading = %q", l)
	}
	if g := analyzeWith(t, "src/PaymentPage.tsx", src, deps{}); len(g.actions) != 0 {
		t.Error("no ui dependency: no actions")
	}
}

func TestBranches(t *testing.T) {
	src := `export function pay(v: Visit) {
  if (!v) {
    throw new Error('no visit')
  }
  if (v.amount > LIMIT) v.amount = LIMIT
  if (v.paid) return
  switch (v.kind) {
    case 'cash': break
    case 'card': break
    default: break
  }
}
if (top) { run() }
`
	f := analyzeWith(t, "src/pay.ts", src, deps{})
	var got []string
	for _, b := range f.branches {
		got = append(got, fmt.Sprintf("%s %d %s @%s", b.kind, b.line, b.cond, f.symbols[b.sym].qual))
	}
	want := []string{"guard 2 !v @pay", "if 5 v.amount > LIMIT @pay", "guard 6 v.paid @pay", "switch 7 v.kind: 'cash' · 'card' · default @pay"}
	if !slices.Equal(got, want) {
		t.Errorf("branches =\n%q\nwant\n%q", got, want)
	}
}
