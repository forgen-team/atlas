package ask

import (
	"reflect"
	"strings"
	"testing"
)

func lines(s string) []string { return strings.Split(strings.TrimPrefix(s, "\n"), "\n") }

// 라우트 경로의 고정 세그먼트만 낱말로 쓴다(파라미터는 뺀다).
func TestRouteWords(t *testing.T) {
	got := routeWords("PATCH /v2/receipts/:id/items/{itemId}")
	want := map[string]bool{"v2": true, "receipts": true, "items": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routeWords = %v, want %v", got, want)
	}
	if len(routeWords("nolabel")) != 0 {
		t.Fatal("공백 없는 라벨은 낱말이 없어야 한다")
	}
}

// 부모가 단 이벤트 중 값을 올리는 것만 센다(닫기·열기 이벤트는 빼고).
func TestValueEvents(t *testing.T) {
	src := lines(`
<template>
  <PartA
    @select="onPick"
    @close="hide"
    @update:open="v => (shown = v)"
  />
  <PartB @update:amount="setAmount" />
</template>`)
	if n := valueEvents(src, "PartA"); n != 1 {
		t.Fatalf("PartA = %d, want 1", n)
	}
	if n := valueEvents(src, "PartB"); n != 1 {
		t.Fatalf("PartB = %d, want 1", n)
	}
	if n := valueEvents(src, ""); n != 0 {
		t.Fatalf("빈 태그 = %d, want 0", n)
	}
}

// v-model 이 보임 여부만 묶으면 입력 부품이 아니다. defineModel 은 입력이다.
func TestTakesInput(t *testing.T) {
	if takesInput(lines(`<Dialog v-model:visible="shown" />`)) {
		t.Fatal("보임 여부만 묶은 v-model 을 입력으로 봤다")
	}
	if !takesInput(lines(`<input v-model="form.name" />`)) {
		t.Fatal("값 v-model 을 입력으로 못 봤다")
	}
	if !takesInput(lines(`const value = defineModel<string>()`)) {
		t.Fatal("defineModel 을 입력으로 못 봤다")
	}
}

// 부품이 보이는 조건(v-if)의 문자열 키를 꺼낸다(같은 줄 또는 몇 줄 위).
func TestShownByKeys(t *testing.T) {
	src := lines(`
<template v-if="actions.has('alpha') || mode === 'beta'">
  <Panel />
</template>
<Other v-if="x" />`)
	got := shownByKeys(src, "Panel")
	if want := []string{"alpha", "beta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shownByKeys = %v, want %v", got, want)
	}
	if got := shownByKeys(src, "Other"); len(got) != 0 {
		t.Fatalf("문자열 키 없는 조건 = %v", got)
	}
}

// 키를 값으로 가진 선언과, 그 선언을 부르는 한 단계 래퍼를 찾는다.
func TestKeySetters(t *testing.T) {
	src := lines(`
const openAlpha = () => {
  open({ panel: 'alpha' })
}
const unrelated = () => {
  open({ panel: 'gamma' })
}
export function useActions() {
  return { start: () => openAlpha() }
}`)
	got := keySetters(src, []string{"alpha"})
	if want := []string{"openAlpha", "useActions"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keySetters = %v, want %v", got, want)
	}
}

// 객체 속성으로 이름을 다른 이름에 넘기는 줄(createX: openX)을 잡는다.
func TestAliasOf(t *testing.T) {
	m := aliasOf.FindStringSubmatch(`    createThing: openThing,`)
	if m == nil || m[1] != "createThing" || m[2] != "openThing" {
		t.Fatalf("aliasOf = %v", m)
	}
	if aliasOf.MatchString(`    title: 'hello',`) {
		t.Fatal("문자열 값을 별칭으로 봤다")
	}
}

// 인자 객체 없이 같은 파일의 빌더를 부르는 대입과, 그 빌더의 정의 줄.
func TestBuilderCallDefLine(t *testing.T) {
	m := builderCall.FindStringSubmatch(`  const payload = await buildPayload()`)
	if m == nil || m[1] != "buildPayload" {
		t.Fatalf("builderCall = %v", m)
	}
	if builderCall.MatchString(`  const payload = build({ a: 1 })`) {
		t.Fatal("인자 객체가 있는 호출을 빌더로 봤다")
	}
	src := lines(`
import x from 'y'
const other = 1
function buildPayload() {
  return {}
}`)
	if n := defLine(src, "buildPayload"); n != 3 {
		t.Fatalf("defLine = %d, want 3", n)
	}
	if n := defLine(src, "missing"); n != 0 {
		t.Fatalf("없는 이름 = %d, want 0", n)
	}
}

// 다른 요청의 경로가 흐름 라우트의 낱말(대시로 나눈 낱말 포함)을 공유하는지 본다.
func TestSharesWord(t *testing.T) {
	a := &around{resource: routeWords("POST /v2/receipts")}
	if !a.sharesWord("/v2/chart/:id/medical-receipts") {
		t.Fatal("대시로 나뉜 낱말 receipts 를 못 봤다")
	}
	if a.sharesWord("/m2/get-data") {
		t.Fatal("공유하지 않는 경로를 공유한다고 봤다")
	}
	if a.sharesWord("/:receipts") {
		t.Fatal("파라미터를 낱말로 봤다")
	}
}

// 라우트 파일의 모듈은 위 두 폴더다.
func TestRouteModule(t *testing.T) {
	for in, want := range map[string]string{
		"src/desk/routes/waiting.ts": "src/desk",
		"src/index.ts":               "src",
		"routes.ts":                  "",
	} {
		if got := routeModule(in); got != want {
			t.Fatalf("routeModule(%q) = %q, want %q", in, got, want)
		}
	}
}

// import 문에서 그 문이 묶는 지역 이름을 읽고, 별칭(@/)·상대 경로 지정자를 파일 경로와 맞춘다.
func TestImportNames(t *testing.T) {
	got := importNames(`import { a, type B, c as d } from '@/utils/formSchema'
import Def, { e } from './local'
import type { T } from '../types/x'
import * as ns from '@/lib/ns'
import {
  f,
  g,
} from '@/views/desk/composables/useX'
import 'side-effect'`)
	want := []importStmt{
		{"@/utils/formSchema", []string{"a", "B", "d"}},
		{"./local", []string{"Def", "e"}},
		{"../types/x", []string{"T"}},
		{"@/lib/ns", []string{"ns"}},
		{"@/views/desk/composables/useX", []string{"f", "g"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imports %v", got)
	}
	for _, c := range []struct {
		spec, path string
		ok         bool
	}{
		{"@/utils/formSchema", "apps/erp/src/utils/formSchema.ts", true},
		{"./local", "apps/erp/src/views/local.vue", true},
		{"@/lib/ns", "apps/erp/src/lib/ns/index.ts", true},
		{"@/utils/form", "apps/erp/src/utils/formSchema.ts", false},
		{"@/utils/formSchema", "apps/erp/src/other/formSchema.ts", false},
	} {
		if specIs(c.spec, c.path) != c.ok {
			t.Fatalf("specIs(%q, %q) want %v", c.spec, c.path, c.ok)
		}
	}
}

// 한 객체에서 필드 둘 이상을 같은 모듈의 이름에 매핑하면 그 모듈이 폼의 필드 규칙이다.
// 한 필드만 매핑하거나 지역 값을 넣는 객체는 아니다.
func TestFieldRules(t *testing.T) {
	rules := aroundFile{id: 1, path: "src/utils/formSchema.ts"}
	other := aroundFile{id: 2, path: "src/constants/colors.ts"}
	byName := map[string]aroundFile{"NAME_SCHEMA": rules, "PHONE_SCHEMA": rules, "PRIMARY": other}
	got := fieldRules(lines(`
useForm({
  validationSchema: object({
    name: NAME_SCHEMA,
    phoneNumber: PHONE_SCHEMA,
  }),
})
const style = {
  color: PRIMARY,
  size: large,
}`), byName)
	if len(got) != 1 || got[0].mod.id != 1 || got[0].line != 3 || !reflect.DeepEqual(got[0].fields, []string{"name", "phoneNumber"}) {
		t.Fatalf("field rules %+v", got)
	}
}

// 요청을 보내는 이름(훅 줄이 묶는 mutateAsync 별칭)을 부르는 선언에서, 보내기 전까지 쓰는
// 이름의 모듈이 요청을 만든다. 훅 호출로 묶인 이름(get환자Payload)은 그 훅 모듈로 센다.
// 보낸 뒤의 처리(토스트)와 훅 모듈 자신은 세지 않는다.
func TestShapers(t *testing.T) {
	src := lines(`
const { getPatientPayload, isExcluded } = usePatientPayload({ id })
const { mutateAsync: addMutate, isPending } =
  useAddMutation()
const toast = useToast()
const save = async () => {
  const payload = {
    name: name.value,
    ...getPatientPayload(),
  }
  await addMutate(payload)
  toast.success(saveMessage())
}
const unrelated = () => format(1)`)
	byName := map[string]aroundFile{
		"usePatientPayload": {id: 1}, "useAddMutation": {id: 2}, "useToast": {id: 3}, "saveMessage": {id: 4}, "format": {id: 5},
	}
	got := shapers(src, 3, byName)
	if !reflect.DeepEqual(got, []shaper{{"usePatientPayload", "getPatientPayload"}}) {
		t.Fatalf("shapers %v", got)
	}
	if got := boundNames("const { a, b: c, ...rest } = f()"); !reflect.DeepEqual(got, []string{"a", "c", "rest"}) {
		t.Fatalf("bound %v", got)
	}
	if got := boundNames("const x: Foo = f()"); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("bound %v", got)
	}
}
