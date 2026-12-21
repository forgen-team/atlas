# API 오류 코드

[English](API-ERRORS.md)

atlas HTTP API(단독판 `/v1`, Witems 앱 `/apps-api/atlas/v1`)의 오류는 모두 한 모양이다.

```json
{"error": {"code": "PAUSED", "message": "the workspace is paused: resume it before collecting"}}
```

문장에 넣을 값이 있는 오류는 `params` 가 하나 더 붙는다: `{"error": {"code": "NOT_GIT_REPO", "message": "…: /x/y", "params": {"path": "/x/y"}}}`.

- **`code` 가 약속이다.** 화면은 `code` 로 문구를 고른다(번역은 화면에서). 코드는 바꾸지 않고 더하기만 한다.
- **`message` 는 영어, 개발자·로그용.** 화면에 그대로 띄우는 것을 전제로 쓰지 않는다. 예외는 아래 [아직 한국어 message](#아직-한국어-message) 표.
- **`params`**(선택, 문자열 값 맵): 화면이 `code` 문장에 끼워 넣는 값(경로·환경변수 이름). 화면 사전의 `{path}`·`{name}` 자리에 들어간다. 원문(git·OS 오류)은 서버 로그에만 남는다.
- 몇 응답은 같은 단계에 필드를 더 둔다: `INVALID_ITEMS` 의 `lines`(줄별 사유), `CONSENT_REQUIRED` 의 `preview`(미리 보기 주소).
- 묻기 스트림(`POST …/ask`, SSE)은 첫 이벤트 전 실패면 위 모양의 HTTP 오류, 그 뒤 실패면 `event: error` + `{code, message}` 다.
- 구현: 단독판 `internal/http/errors.go`(`writeError` 가 상태·알려진 오류로 코드를 고른다), Witems(사내판, 이 저장소에 없음)의 `writeError`·전체 사본 수신. `/v1` 아래 없는 경로·메서드도 같은 모양이다.
- 웹: `web/src/shared/api/client.ts` 의 `errorFromBody`·`errorFromText` 가 읽고, `describeError` 가 문구를 고른다(`CODE_TEXT` 임시 대응표 → 상태별 규칙).

## 공통(상태로 정해지는 코드)

다른 코드가 없을 때 `writeError` 가 상태로 붙인다. message 는 그 오류의 원문(대개 영어 검증 문장 — 예 `format must be md`).

| 코드 | 상태 | 뜻 |
|---|---|---|
| `BAD_REQUEST` | 400 | 입력 값이 맞지 않음(쿼리·본문 필드) |
| `INVALID_BODY` | 400 | JSON 본문을 읽지 못함 |
| `FORBIDDEN` | 403 | 거부(더 구체적인 코드가 없을 때) |
| `NOT_FOUND` | 404 | 대상(카드·실행·문항 등)이 없음 |
| `ROUTE_NOT_FOUND` | 404 | `/v1` 아래 없는 경로 |
| `METHOD_NOT_ALLOWED` | 405 | 그 경로에 없는 메서드 |
| `CONFLICT` | 409 | 지금 상태로는 못 함(이미 저장됨 등) |
| `PAYLOAD_TOO_LARGE` | 413 | 본문·파일이 너무 큼 |
| `UNPROCESSABLE` | 422 | 처리할 수 없는 입력 |
| `UPSTREAM_FAILED` | 502 | 바깥 서비스(punisher 등) 실패 |
| `UNAVAILABLE` | 503 | 잠시 쓸 수 없음 |
| `INTERNAL` | 500 | 서버 오류(원인은 로그에만) |

## 단독판·공용(`internal/http`)

| 코드 | 상태 | 뜻 | 화면 문구(임시 대응표) |
|---|---|---|---|
| `WORKSPACE_NOT_FOUND` | 404 | 작업 공간 id·이름이 없음 | 상태 규칙(404) |
| `COLLECT_BUSY` | 409 | 그 작업 공간은 이미 모으는 중(`POST …/collect/now`) | 이 작업 공간은 이미 모으는 중이에요 |
| `CORE_FLOW_FULL` | 400 | 핵심 흐름이 이미 10개(`PATCH …/areas/{id}` band core, `PUT …/areas/flow`) | 핵심 흐름에는 영역을 10개까지 둘 수 있어요 |
| `PUBLISH_BUSY` | 409 | 이미 올리는 중(`POST …/publish/full`) | 이 작업 공간은 이미 올리는 중입니다 |
| `MAC_LINK_MISSING` | 400 | 맥 연결 설정(collector.json)이 없음 | 맥 연결 설정이 없어요. … `atlas collector --setup` 을 실행하세요 |
| `MAC_LINK_DISCONNECTED` | 400 | 맥 연결을 끊었음 | 상태 규칙(message) |
| `INVALID_SETTINGS` | 400 | 설정(제외 경로·저장소 역할) 값이 틀림 | message(한국어, 아래) |
| `HINT_DISMISS_ONLY` | 400 | 닫은 안내는 다시 켜지 않음(`PUT /witems-link/hint`) | 닫은 안내는 다시 켜지 않아요 — … |
| `LLM_REQUIRED` | 400 | 골든 세트 초안에 공급자·외부 전송 동의가 필요 | 설정에서 공급자와 외부 전송 동의가 필요합니다 |
| `INVALID_ITEMS` | 400 | 문항 가져오기: 일부 줄이 틀려 아무것도 넣지 않음(+`lines`) | 일부 문항이 올바르지 않아 아무것도 넣지 않았어요 |
| `EXPORT_NO_TARGET` | 409 | punisher 주소가 없음(복사용 내보내기를 쓸 것) | punisher 주소가 없습니다: … |
| `EXPORT_NOT_ELIGIBLE` | 422 | 내보낼 수 없는 카드 | 내보낼 수 없는 카드입니다: … |
| `STANDALONE_ONLY` | 403 | 맥에서 올린 사본: 여정 설명 만들기·고치기는 맥에서 | 이 요청은 맥 단독판에서 해요. … |
| `GEN_NO_STEPS` | 502 | 근거 있는 여정 설명 단계를 못 만듦 | AI 응답을 만들지 못했어요. 근거가 있는 설명 단계를 만들지 못했어요 |
| `CONSENT_REQUIRED` | 409 | 외부 전송 동의 필요(+`preview`) | 상태 규칙(message) |
| `LLM_DISABLED` | 409 | AI 공급자가 꺼져 있음(message 는 `AI is off: …`, 라이브러리 원문 `llm: disabled (provider none)` 은 내보내지 않음) | AI 가 꺼져 있어요. 설정 › AI 에서 먼저 켜세요 |
| `NOT_GIT_REPO` | 400 | 폴더 추가: 폴더가 없거나 git 저장소가 아님(`params.path`; git 원문은 로그에만) | 이 폴더를 찾을 수 없거나 git 저장소가 아니에요: {path} |
| `ENV_VAR_EMPTY` | 400 | 외부 소스: 지정한 환경변수가 비었거나 없음(`params.name`) | 환경변수 {name} 가 비어 있어요. 값을 넣은 뒤 atlas 를 다시 시작하세요 |
| `BUDGET_EXCEEDED` | 429 | 하루 호출·비용 상한 초과 | 상태 규칙(429) |
| `EGRESS_REFUSED` | 422 | 마스킹 규칙·크기로 보내지 않음 | 상태 규칙 |
| `GEN_UNAVAILABLE` | 503 | AI 공급자에 연결 못 함 | 상태 규칙(503) |
| `GEN_FAILED` | 502 | AI 호출 실패 | 상태 규칙(502) |
| `NO_EXTRACT` | 400 | 영향 분석: 아직 코드를 읽은 결과가 없음 | message(한국어, 아래) |
| `BAD_INPUT` | 400 | 영향 분석: 입력이 풀리지 않음 | message(한국어, 아래) |
| `ANALYZE_FAILED` | — | 영향 분석 실행 실패(`run.errorCode`, 응답 오류 아님) | `run.errorMessage` |

## Witems 앱(사내판)

| 코드 | 상태 | 뜻 |
|---|---|---|
| `UNAUTHORIZED` | 401 | 로그인 필요 / 내부 토큰이 틀림 |
| `COLLECTOR_TOKEN` | 401 | 맥 연결 토큰이 없거나 폐기됨(맥 `atlas collector` 가 받는다) |
| `FORBIDDEN_ORIGIN` | 403 | 허용하지 않은 Origin |
| `OWNER_ONLY` | 403 | 오너 계정만 |
| `AUTH_UNAVAILABLE` | 503 | 로그인·토큰을 확인하지 못함 |
| `STANDALONE_ONLY` | 403 | Witems 는 수집·골든 세트 판정을 하지 않음(맥에서) |
| `READ_ONLY` | 409 | 요약으로 받은 읽기 전용 작업 공간 |
| `FULL_COPY_READ_ONLY` | 403 | 맥이 올린 전체 사본은 서버에서 바꾸지 않음 |
| `NO_REPOSITORY` | 403 | 서버에 저장소가 없어 diff·PR 입력 불가 — Witems 는 `POST /v1/impact-requests` 로 맥에 요청 |
| `NOT_FULL_COPY` | 409 | 영향 분석 요청(`POST /v1/impact-requests`, Witems 만): 맥이 올린 전체 사본이 아니다 |
| `REQUEST_OVER` | 409 | 영향 분석 요청이 이미 끝났다(맥이 단계·결과를 다시 올림) |
| `PAUSED` | 409 | 일시 중지된 작업 공간 |
| `INVALID_PLAN` | 400 | 수집 구성 입력이 틀림 |
| `INVALID_BUNDLE` | 400 | 요약 묶음이 틀림 |
| `OUT_OF_ORDER` · `NOT_PUBLISHED` | 409 | 요약 묶음 순서가 맞지 않음 |
| `INVALID_UPLOAD` · `HASH_MISMATCH` · `CHUNK_HASH_MISMATCH` | 400 | 전체 사본 업로드가 틀림 |
| `VERIFYING` · `INCOMPLETE` · `SCHEMA_NEWER` | 409 | 업로드 확인 중 / 조각이 덜 옴 / 사본 스키마가 서버보다 새로움 |
| `DISK_FULL` | 507 | 서버 디스크 부족 |
| `NOT_FOUND` · `PAYLOAD_TOO_LARGE` · `INVALID_BODY` · `INTERNAL` | — | 위 공통과 같음 |

## 아직 한국어 message

이번에 message 를 영어로 바꾸지 않은 것. 줄마다 사유(경로·값)가 들어 있어 화면이 그 문장을 그대로 보여 주기 때문이다. 다음 단계에서 `params`(예 `{"path": "…"}`)로 나누고 화면 사전이 문장을 만든다.

| 코드 | 어디서 | 왜 그대로 |
|---|---|---|
| `BAD_INPUT` · `NO_EXTRACT` | `internal/impact` `DescribeError`(#54 `errorMessage`) | 영향 분석 화면 문구(해요체 한 줄) — 오류 응답과 `run.errorMessage` 가 같은 문장 |
| `INVALID_PLAN` | 사내판의 계획 점검 | 어느 저장소·소스가 왜 틀렸는지 |
| `INVALID_SETTINGS` | `internal/filerole` `ErrBadSettings`(설정 › 잡음 저장) | 어느 제외 경로·역할이 틀렸는지 |
| `BUDGET_EXCEEDED` | `internal/egress` | 오늘 사용량·상한 숫자 |
| `CONFLICT` · `NOT_FOUND` 일부 | `internal/export`, `internal/collector`(설정 파일 경로) 등 도메인 오류 | CLI 와 같은 문장을 쓴다 — CLI 카탈로그로 옮길 때 함께 |

## 화면 문구(오류 아님)는 이번 범위 밖

오늘 카드(`today-cards`)·첫 사용 안내(`today_setup.go`)·영향 분석 `errorMessage`·내보내기 마크다운처럼 서버가 만드는 **화면 문구**는 한국어 그대로 둔다. 오류 응답과 달리 `code` 로 번역할 수 없는 본문이라, 화면 번역 사전을 들일 때 따로 정한다.

## CLI 와의 관계

CLI(`atlas …`)의 출력은 `internal/i18n` 카탈로그로 영어 기본 + 한국어판이다(`--lang` › `ATLAS_LANG` › 로캘 `LC_ALL`·`LC_MESSAGES`·`LANG` › 영어). 맥의 `atlas collector` 가 Witems 오류를 받으면 `code` 와 `message` 를 그대로 찍는다(`internal/collector` `Client.do`).
