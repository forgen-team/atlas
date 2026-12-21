# atlas MCP 서버(`atlas mcp`)

[English](MCP.md)

맥 로컬 전용, stdio, 읽기 전용. 설정은 [README](../README.ko.md#claude-code-에서-쓰기).

## 공통

- 모든 도구가 `workspace`(이름 또는 id)와 `limit`(목록마다 상위 N, 기본 10·최대 50)을 받는다.
  작업 공간은 인자 → `atlas mcp --workspace`(또는 `ATLAS_MCP_WORKSPACE`) → 하나뿐이면 그것 순으로 고른다. 못 고르면 있는 이름을 알려 주는 도구 오류.
- 답: 첫 줄은 요약, 둘째 줄은 JSON 하나. 목록은 `{"total": 전체 수, "items": [상위 N]}`.
  JSON 이 24KB 를 넘으면 N 을 반씩 줄여 다시 만든다.
- JSON 머리: `workspace`, `notes`(코드 색인이 오래됨, 찾지 못한 파일, 추정으로 고른 시작점 같은 경고), `indexedSources`.
- `indexedSources`(코드 스냅샷이 하나도 없으면 빠진다): 코드 소스마다 하나, 이름 순. 코드·API·테이블 결과를 읽는 최신 완료 스냅샷을 알려 준다. 답할 때마다 다시 읽으므로 서버가 떠 있는 동안 atlas 앱이 끝낸 수집도 바로 보인다. `commit` 을 내 체크아웃과 비교하면 색인이 뒤처졌는지 알 수 있다.

  | 필드 | 뜻 |
  |---|---|
  | `source` | 소스(저장소) 이름 |
  | `commit` | 스냅샷이 고정한 커밋(전체 SHA) |
  | `committedAt` | 그 커밋의 커미터 날짜(RFC 3339). 기록되지 않았으면 빠진다 |
  | `snapshotAt` | atlas 가 커밋을 고정한 시각 |
  | `indexedAt` | 이 atlas 의 extract 버전으로 그 스냅샷의 코드 색인(extract)이 끝난 시각. 빠지면 아직 색인 전이거나 다른 atlas 버전이 만든 색인이고, 이때 코드·API·테이블 결과에서 이 소스가 빠진다 |

  문서 소스(Confluence, Jira …)는 커밋이 없어 나오지 않는다. 목록을 읽지 못해도 답은 오고, `notes` 에 그 사실을 적는다.
- 위치 표기: 코드 `저장소:경로[:줄]`, 심볼 `저장소:경로#심볼`, 근거 `저장소/경로:시작-끝 @커밋`.
- 근거 등급: `code` 코드에서 확인 · `doc` 문서 근거 · `inferred` 추정 · `unknown` 근거 없음.
- 입력이 틀리면(빈 질문, 없는 카드 id …) 프로토콜 오류가 아니라 `isError` 도구 오류로 이유를 준다.

## 도구

### `find_code` — 코드 찾기

| 입력 | |
| --- | --- |
| `query` (필수) | 파일 경로 일부, 함수·클래스 이름, API 경로, DB 표 이름, 업무 말 |
| `kinds` | `file`·`symbol`·`api`·`table`·`area` 중 일부(비우면 모두) |

업무 말은 묻기와 같은 확장(`internal/terms`)으로 코드 이름까지 넓힌다 — 용어 카드, 문서·티켓의 풀이("반품(returnItem)"),
내장 사전(예: `환불` → `refund`), 식별자 철자(`cancelOrder` ↔ `cancel_order` ↔ `cancel-order`). 최대 16개 낱말, 낱말마다 돌아가며 고른다.
출력: `terms`, `files[{file, test}]`(구현 파일 먼저), `symbols[{name, kind, location, lines}]`,
`apis[{route, kind: server|client, handler, file, callers}]`, `tables[{name, file, users}]`,
`areas[{name, confirmed, matched: area|component, components[{name, paths}]}]`.

### `impact` — 영향 범위

| 입력 | |
| --- | --- |
| `files` | `경로`, `저장소:경로`, `경로#심볼`. 경로 끝부분(`payment/service.ts`)이나 절대 경로도 최신 스냅샷에서 찾는다(끝부분이 여럿이면 최대 3개) |
| `task` | 하려는 일 문장. `files` 가 없을 때 아래 규칙으로 시작점을 고른다(AI 없음) — 추정이라고 `notes` 에 적는다 |
| `depth` | 거꾸로 따라갈 단계(기본 2, 최대 6) |

`task` 의 시작점(`internal/flow` `Seeds`, 같은 데이터·같은 문장이면 같은 결과):

1. 문장 → 낱말: 묻기와 같은 확장(용어 카드·사전·식별자 철자)으로 코드 이름까지 넓힌다.
2. 후보를 종류별로 모은다 — API(서버 라우트 경로·처리 함수 이름), 표(표 이름, 열 이름은 점수만 더함), 서비스·공용 라이브러리(함수·메서드·클래스 이름, `SCREAMING_SNAKE_CASE` 이름의 규칙 상수),
   묻기 근거 묶음의 코드 파일(내용 일치, 최대 5개 — JSON·YAML 같은 데이터 파일과 시드·픽스처·번역 폴더는 뺀다), 문장에 걸린 정책 카드가 가리키는 코드(카드 먼저, 최대 2개).
   "바꾸기·수정·변경·규칙·조건·처리·확인"·"change"·"update" 같은 일·종류 낱말과 "duration"·"time"·"value" 같은 일반 명사는 점수를 더하지 않고 혼자서는 후보를 만들지 않는다. "싶다"·"I want to" 같은 군말은 버리고, 숫자로 시작하는 약어는 통째로 둔다(`2FA` → two-factor, TwoFactor).
3. 종류마다 위 2개씩(API → 표 → 서비스 → 공용 라이브러리 → 화면, 합쳐 최대 10개). 한 파일에서는 심볼 하나만.
4. 화면 쪽만 맞으면 그 화면이 부르는 API 와 그 API 가 쓰는 표까지 한 단계 넓힌다(흐름 색인).

`internal/impact` 의 정적 분석(앱의 영향 화면과 같은 그래프, AI 없음, 실행 기록을 저장하지 않음)을 그대로 쓴다.
출력: `seeds`, `seedFrom: files|task`, `startedFrom[{seed, kind: api|table|service|lib|screen, why}]`(task 일 때 고른 시작점과 이유), `files[{file, score, why}]`(먼저 볼 순서),
`apis[{route, file, callers}]`(바뀐 파일과 한 단계 거리의 서버 라우트), `tables[{name, ops, via}]`,
`areas[{name, files, changed, components}]`(바뀐 파일의 영역 먼저), `policies[{id, title, grade, gradeLabel, status, on}]`,
`taskCards`(task 일 때 문장 근거의 카드), `people[{name, share, files}]`(담당자 후보),
`tests{files, untested}`, `changedTogether[{file, with, confidence}]`(정적으로 안 보이는데 자주 함께 바뀐 파일),
`unseen{counts, items[{kind, where, note}], always}`(보지 못한 것), `stats{reached, files, sources, truncated}`.

### `other_repos` — 변경과 이어진 다른 저장소의 코드

| 입력 | |
| --- | --- |
| `files` (필수) | 바뀐 파일과 새 쪽의 바뀐 줄: `경로:12-40`, `저장소:경로:12-40`, `경로#심볼`, 파일 전체면 `경로` |
| `repo` | 바뀐 저장소를 받아 둔 폴더의 절대 경로(이때 줄 번호를 git 으로 색인된 커밋에 맞춘다) 또는 저장소 이름 |

바뀐 줄에서 코드 그래프를 따라 HTTP 라우트나 요청까지 간 뒤 건너편으로 넘어가 그곳의 코드를 준다. AI 는 쓰지 않는다.
출력: `changed`(그 줄이 속한 함수·파일), `links[{kind: called_by|calls|same_table, what, here, steps, there{at, in, code}, op, readers[{at, in, code}]}]`. `readers` 는 그 요청의 결과를 쓰는 곳이다.
큐·공유 패키지·실행 중에 만든 이름으로 이어진 곳은 찾지 못한다. 아무것도 없으면 `notes` 에 그 사실을 적는다.

### `search_code` — 글자 그대로 찾기

| 입력 | |
| --- | --- |
| `text` (필수) | 찾을 글자 그대로, 3글자 이상, 대소문자 구분 |
| `repo` · `path` | 이 저장소만 · 경로에 이 글자가 든 파일만 |
| `tests` | 테스트·생성 파일도 찾기 |

출력: `files[{file, count, lines[{line, text}]}]`(파일마다 3줄), 훑은 것보다 맞는 파일이 많으면 `partial`.

### `read_code` — 색인된 파일의 줄 읽기

| 입력 | |
| --- | --- |
| `file` (필수) | `저장소:경로`, `저장소:경로:120`, `저장소:경로:120-180` |
| `start` · `end` | 첫 줄과 끝 줄. 한 번에 최대 200줄 |

줄 번호가 붙은 글과 그 커밋을 준다. 내 체크아웃이 아니라 색인된 커밋의 코드다. atlas 가 제외한 파일은 없고, 비밀값처럼 보이는 것은 가린다. 작업 공간의 「보내지 않을 경로」에 든 파일의 코드는 `other_repos`·`search_code`·`read_code` 가 넘기지 않는다.

### `business_rules` — 업무 규칙

| 입력 | |
| --- | --- |
| `query` | 제목·주장 문장 검색(3글자 이상은 trigram 색인) |
| `id` | 카드 하나를 모든 주장과 근거 인용까지 |
| `area` | 업무 영역 이름으로 좁히기 |
| `status` | 검토 상태. 비우면 `rejected`(사람이 틀렸다고 한 것)를 뺀다 |

출력: `grades`(등급 뜻), `cards[{id, title, grade, gradeLabel, status, conflict, area, claims[{text, grade, status, evidence[{kind, where, state, literalOK, quote}]}], moreClaims}]`.
목록에서는 카드마다 주장 3개·근거 1개, `id` 로는 전부와 인용(240자).

### `ask` — 묻기

| 입력 | |
| --- | --- |
| `question` (필수) | 질문 |
| `ai` | `false` 면 AI 없이. 비우면 작업 공간 설정을 따른다 |

앱의 묻기와 같은 엔진(`ask.Engine`)이다. 근거 묶음 E1… 을 만들고, AI 가 켜져 있고(L6) 외부 전송 동의가 현재 설정을 덮으면
그 근거만 인용한 답을 받아 로컬에서 인용을 검증한다. 꺼져 있으면 근거 묶음만 준다. 대화는 저장하지 않는다.
출력: `mode: llm|pack_only|error`, `aiOff`(AI 를 쓰지 않은 이유), `terms`, `claims[{text, grade, gradeLabel, conflict, refs}]`,
`unknowns[{question, why}]`, `unseen`, `removedByCheck`, `evidence[{ref, from, where, card, matched, quote}]`(인용된 것 먼저).

### `journeys` — 사용자 여정

| 입력 | |
| --- | --- |
| `query` | 업무 이름·단계 문장·코드 이름(화면·API·서비스·표) |
| `id` | 여정 하나의 단계 설명과 코드 흐름 |
| `area` | 업무 영역 이름으로 좁히기 |

출력(목록): `journeys[{id, name, area, screen, function, steps, match}]` (`steps` 가 null 이면 설명이 아직 없음).
출력(`id`): `journey`, `stale`, `steps[{n, text, unknown, cards, branches}]`, `trace[{level, kind, label, where}]`(최소 30단계).
설명을 새로 만들지는 않는다(AI 호출이라 앱에서).

## 읽기 전용의 뜻

- `workspace.Manager` 를 쓰지 않는다. Manager 는 DB 를 마이그레이션하고 작업 큐를 시작하는데, 큐의 시작 단계가 다른 프로세스(실행 중인 atlas 앱)의 `running` 작업을 `queued` 로 되돌리기 때문이다.
- `atlas.db` 와 작업 공간 DB 를 `PRAGMA query_only` 로 연다. 읽기 경로가 무언가 쓰려 하면 조용히 바꾸지 않고 오류가 난다.
- 예외 하나: `ask` 가 실제로 AI 를 부를 때만 그 호출 동안 쓰기 연결을 열어, 앱과 똑같이 `llm_calls`·`egress_log`·`llm_outputs`(인용 검증 기록)를 남긴다.
- 스키마가 바이너리보다 오래되면 거절한다(마이그레이션은 앱의 몫). 코드 색인 버전이 다르면 `notes` 로 알린다.
