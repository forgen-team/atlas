# S1 파서 PoC 결과 — D1 결정 근거

측정일 2026-11-25 · 측정자: 단계 0 첫 세션 · 결정: **(b) tree-sitter WASM + wazero(직접 만든 얇은 래퍼)**

## 측정 조건
- 장비: Apple Silicon(arm64) 맥, `hw.ncpu` 15, 메모리 48GB. Go 1.26.0, zig 0.17.1, wazero v1.12.0.
- 입력: `internal-erp-frontend` + `internal-erp-backend` 의 `git ls-files` 중 `.ts/.mts/.cts/.tsx/.js/.jsx/.mjs/.cjs/.vue` **9,921개 파일, 65.0MB**. `.vue` 는 `<script>` 블록만 떼어 파싱(`lang="ts"` 면 typescript 문법, 아니면 tsx 문법). 제외 경로 없음(벤더 JS 포함).
- 원본은 모두 메모리에 먼저 올리고 **파싱 + 트리 전체 순회 시간만** 잰다(디스크 읽기 제외). 피크 메모리는 `/usr/bin/time -l` 의 최대 RSS(원본 65MB 포함).
- 단독 테스트(CLJS·웹 서버 등 다른 부하 없음). 각 방식 8병렬은 2회 실행.
- 문법: 세 방식 모두 tree-sitter-typescript **v0.23.2** 와 같은 `src/`(gotreesitter 는 커밋 75b3874 — v0.23.2 이후 `src/` 변경 없음을 GitHub compare 로 확인).

| 방식 | 구현 |
|---|---|
| (a) CGO | `github.com/tree-sitter/go-tree-sitter` v0.25.0 + 공식 문법 Go 바인딩, TreeCursor 로 순회 |
| (b) WASM | (a) 와 **같은 C 소스**(코어 + TS/TSX 문법)를 zig 로 `wasm32-wasi` 빌드(`wasm/build.sh`, 2.9MB). wasm 안에서 트리를 (기호, 시작, 끝) 배열로 펴고 Go 는 파일당 1회만 경계를 넘는다(`wasm/helper.c`). 작업자마다 모듈 인스턴스 1개 |
| (c) 순수 Go 재구현 | `github.com/odvcencio/gotreesitter` v0.58.0(설계 당시에는 몰랐던 후보) |

참고: `malivvan/tree-sitter`(wazero 래퍼, v0.0.1)는 C/C++ 문법만 들어 있고 노드를 꺼낼 때마다 wasm 메모리를 할당한 뒤 해제하지 않아 제외했다.

## 측정표 [실측]

| 지표 | (a) CGO | (b) WASM | (c) 순수 Go |
|---|---|---|---|
| 파싱+순회, 1병렬 | 12.25초 | 12.75초 | **7.92초** |
| 파싱+순회, 8병렬 (1회 / 2회) | **2.20 / 1.68초** | 2.93 / 1.98초 | 2.65 / 2.19초 |
| 작업자 준비(8개) | 0ms | 74~81ms(모듈 컴파일 포함) | 33~42ms |
| 피크 RSS, 1병렬 | **173MB** | 223MB | 243MB |
| 피크 RSS, 8병렬 | **183MB** | 349~370MB | 312~356MB |
| Go 힙 누적 할당(8병렬) | 541MB | 412~453MB | 1,164~1,207MB |
| 전체 노드 수 | 14,606,774 | 14,606,774 | 14,606,710 |
| 오류/MISSING 노드가 있는 파일 | 187개(1.9%) | 187개(1.9%) | 2개 |
| 선언 심볼 수(함수·클래스·메서드·인터페이스·타입·enum) | 16,945 | 16,945 | 16,954 |
| 같은 입력 2회 → 파일별 결과 동일 | 예 | 예 | 예 |
| 1병렬 결과 = 8병렬 결과 | 예 | 예 | 예 |
| 파일별 결과가 (a) 와 같은 비율 | — | **100%(9,921/9,921)** | 97.1%(9,630) |
| `CGO_ENABLED=0` 빌드 | 불가 | 가능 | 가능 |
| darwin/amd64 교차 빌드 | 가능(`clang -arch x86_64`) | 가능 | 가능 |
| linux/amd64·arm64 교차 빌드 | **zig 필요**, 1회 약 110초 | 가능(약 10초) | 가능(약 10초) |
| linux/arm64 바이너리 실제 실행(Docker alpine) | 성공 | 성공(같은 바이너리) | 성공 |
| PoC 바이너리 크기(linux/amd64) | 40MB(세 방식 포함) | 26MB(b+c 포함) | 〃 |

목표 "`internal-erp-frontend` 전체 파싱 ≤ 3분 [추정 목표]" 은 세 방식 모두 크게 넘는다(두 저장소 합쳐 1병렬 13초 이내).

## 트리 차이 분석 [실측]

**(a)/(b) 공식 문법이 틀리게 읽는 것** — 오류 파일 187개의 표본 원인
1. 제네릭 태그드 템플릿 `` sql<number>`count(*)` `` (drizzle·kysely 에서 흔함) → `sql < number > ...` 비교식으로 읽고 MISSING 노드를 만든다. 공식 저장소에 수정 PR #350 이 열려 있지만 머지되지 않았다(공식 문법은 2025-01 이후 커밋 없음).
2. `` importOriginal<typeof import('@/x')>() `` (vitest `vi.mock` 패턴, 프런트 테스트에 흔함) → ERROR.
3. 오류는 해당 구간에만 국한되고 나머지 트리는 정상이다. 오류 구간은 "보지 못한 것"으로 표시할 수 있다.

**(c) 가 다르게 읽는 것** — 오류 없는 파일 중 1.1%(106개)도 (a) 와 트리가 다르다
1. 1번 경우를 올바르게 `call_expression(type_arguments, template_string)` 로 읽는다(맞음).
2. 2번 경우를 `call_expression(await_expression(importOriginal), type_arguments, ...)`, 즉 `(await importOriginal)<…>()` 로 읽는다. **오류 표시 없이 우선순위가 틀린 트리**다.
3. 진짜 문법 오류(`function f( { return 1`, `const c = ;`)는 ERROR 로 정직하게 보고한다.

## 결정: (b) WASM + wazero

이유
- **단독 바이너리·순수 Go 원칙 유지**: punisher 와 같은 `CGO_ENABLED=0` Makefile·CI·교차 빌드를 그대로 쓴다. (a) 는 릴리스마다 zig 가 필요하고 Linux 빌드가 1회 약 110초 걸린다.
- **트리가 C 기준과 100% 같다**: tree-sitter 쿼리·문서·다른 도구의 결과와 그대로 대조할 수 있다. 오류는 ERROR 로 드러나므로 "확정" 엣지가 조용히 틀릴 일이 없다(atlas 핵심 원칙: 모르는 것은 모른다고 표시).
- **문법을 우리가 고칠 수 있다**: wasm 은 개발자가 미리 빌드해 넣는 산출물이라 공식 문법에 PR #350 같은 수정을 얹어 다시 만들 수 있다(문법 재생성에는 tree-sitter CLI 가 개발 시점에만 필요, 배포에는 불필요).
- 속도·메모리 비용은 목표 대비 무시할 수준이다(8병렬 2~3초, 피크 370MB 이하).

포기한 것(트레이드오프)
- (a) 대비 8병렬 약 1.2배 느리고 피크 메모리 약 2배. 맥 단독판 기준 문제없음 [추정].
- (c) 의 장점(1병렬 1.5배 빠름, 최신 TS 를 더 잘 읽음, Vue·Go·Java 등 문법 내장)을 버린다. (c) 를 고르지 않은 이유: 오류 없이 틀린 트리(우선순위)가 나오고, 1인 저자·v0.58 의 빠른 변경·기본 엔진 전환(ccore 졸업 문법)으로 버전마다 트리가 바뀔 수 있다 [추정 — 저장소 CHANGELOG 기준]. 근거 등급이 붙는 제품에서는 "명시적 오류" 가 "조용한 오답" 보다 낫다.
- 직접 유지할 코드가 생긴다: `wasm/helper.c`(약 80줄) + 빌드 스크립트.

다시 볼 조건
- S4 추출기에서 ERROR 구간 때문에 놓치는 심볼·호출이 전체의 5% 를 넘으면 → 문법 패치(PR #350 등)를 먼저 적용하고, 그래도 부족하면 (c) 를 재평가.
- Vue `<template>` 파싱이 필요해지면 → vue 문법을 같은 wasm 에 추가(같은 방식).

## 재현 방법
```sh
cd poc/parser
./wasm/build.sh                       # zig 필요, wasm/ts.wasm 생성(약 20초)
go build -o bin/poc-cgo . && CGO_ENABLED=0 go build -o bin/poc-pure .
./run.sh cgo 8 cgo-w8 ; ./run.sh wasm 8 wasm-w8 ; ./run.sh pure 8 pure-w8   # out/<tag>.{json,tsv,err}
DIAG_FILE=<파일> DIAG_KIND=call_expression go test -run TestDiag -v      # (a) 와 (c) 트리 차이 원문
go test -run TestSExpr -v                                                 # (c) 의 수정·오류 사례
```
이 폴더는 별도 go 모듈이라 본 모듈(`github.com/forgen-team/atlas`)의 의존성·CGO 설정에 영향이 없다. S4 에서 (b) 래퍼를 `internal/parse` 로 옮기면 폴더째 지워도 된다.
