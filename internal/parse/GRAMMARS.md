# grammars.wasm — 출처와 재현

`grammars.wasm` 은 `scripts/build-grammars.sh` 가 만드는 산출물이고 저장소에 커밋한다(사용자·CI 는 zig·node 없이 `go build` 만 하면 된다). 문법이나 `wasm/helper.c` 를 바꾸면 스크립트를 다시 돌리고 아래 sha256 을 갱신한다(`TestGrammarsWasmHash` 가 대조한다).

sha256: `0e79f28006385059469e928c12a958cd7352f11d2d6c8d69905673462d5ba8e3`

## 소스
| 구성 | 출처 | 버전 | Go 모듈 합(h1) |
|---|---|---|---|
| tree-sitter 코어(`lib.c`) | `github.com/tree-sitter/go-tree-sitter` | v0.25.0 | `h1:sx6kcg8raRFCvc9BnXglke6axya12krCJF5xJ2sftRU=` |
| TypeScript·TSX 문법 | `github.com/tree-sitter/tree-sitter-typescript` | v0.23.2 | `h1:/Odvphn18PniVixb9e97X0DbNVsU6Qocv9mfkyzdXwU=` |
| 문법의 기반(JS, 재생성 때만) | `github.com/tree-sitter/tree-sitter-javascript` | v0.23.1 | `h1:1fWupaRC0ArlHJ/QJzsfQ3Ibyopw7ZfQK4xXc40Zveo=` |
| `parser.c` 재생성 | npm `tree-sitter-cli` | 0.25.10 | — |
| 패치 | `scripts/grammars/typescript-atlas.patch` | — | — |
| 경계 도우미 | `internal/parse/wasm/helper.c` | — | — |

소스는 `go mod download` 로 모듈 캐시에서 받으므로 Go 체크섬 DB(sum.golang.org)로 무결성이 확인된다. 컴파일: zig 0.17.1 `zig cc --target=wasm32-wasi-musl -O2`, reactor 모델, `--strip-all`.

## 재현
```sh
./scripts/build-grammars.sh            # go + zig + node(npx) 필요, 약 20초
NOPATCH=1 OUT=/tmp/official.wasm ./scripts/build-grammars.sh   # 패치 없는 공식 parser.c 로 빌드(비교용)
```
재현성 [실측, 2026-11-25]: 같은 스크립트를 3회(그중 1회는 빈 zig 캐시) 돌려 3회 모두 위 sha256 과 바이트 단위로 같았다. 패치 없는 빌드는 `9458e0e5…ffbeb4` 로 역시 2회 같았다.

## 패치 (`typescript-atlas.patch`, `common/define-grammar.js` → typescript·tsx 둘 다)
1. **제네릭 태그드 템플릿** `` sql<number>`count(*)` `` (drizzle·kysely). 공식 문법은 `call_expression` 의 템플릿 분기에 타입 인자가 없어 `sql < number > `…`` 비교식으로 읽는다(오류 없이 틀리거나 MISSING). 공식 PR #350 은 `template_call` 분기에 `type_arguments` 를 넣는데, 그대로 적용하면 `template_call` 우선순위가 이항 `<` 보다 높아 **`a < b` 가 ERROR 가 된다**(재현함). 그래서 `prec('call', expression type_arguments template_string)` 분기를 따로 추가했다(일반 제네릭 호출 `f<T>()` 와 같은 우선순위·충돌 선언을 공유).
2. **`importOriginal<typeof import('x')>()`** (vitest `vi.mock`). 원인은 정적 우선순위 `[call_expression, _type_query_call_expression]` 이 `import(...)` 를 줄일 때 항상 값 쪽 `call_expression` 을 골라 타입 인자 안의 `typeof import(...)` 해석을 지워 버리는 것. 이 항목을 `precedences` 에서 빼고 `conflicts` 로 옮겨 GLR 이 두 해석을 함께 들고 가게 했다. `shallowRef<typeof import('x') | null>(null)` 처럼 오류 없이 조용히 틀리던 경우도 함께 고쳐진다.

검증 [실측]
- 공식 코퍼스 테스트(`tree-sitter test`, typescript+tsx 112개) 패치 후 112/112 통과.
- `internal-erp-frontend` + `internal-erp-backend` 의 `git ls-files` TS/JS/Vue 9,921개(8병렬): 오류 있는 파일 **186 → 3**. 새로 오류가 생긴 파일 0. 오류가 없던 파일 중 79개는 트리가 바뀌었고 그중 78개는 제네릭 태그드 템플릿, 1개는 `shallowRef<typeof import()…>` — 즉 패치 전에는 오류 표시 없이 틀리게 읽던 파일이다.

## 알려진 한계 (공식 문법 그대로)
- `await f<T>()` 를 `(await f)<T>()` 로 읽는다(`call_expression.function` 이 `await_expression`). 오류 표시는 없다. 정적 우선순위로는 풀 수 없고(`await expression • '<'` 충돌), 추출기에서 `function` 이 `await_expression` 이면 안쪽 식을 호출 대상으로 본다.
- 남은 오류 3개 파일: `export type * from './x'`(TS 5.0 문법 미지원), `import('kysely').ExpressionBuilder<DB, 'x'>` 처럼 타입 위치의 `import()` 뒤 제네릭(2개 파일). 해당 구간은 `ErrorRanges` 로 "보지 못한 것"에 들어간다.
