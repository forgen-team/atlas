# atlas

[English](README.md)

새 회사에서 받은 레포와 PR·이슈·위키·Slack 을 넣으면, **근거가 붙은** 회사 지식 지도(시스템 지도·정책·결정 이유·소유권·위험 지대·용어·미해결 질문)를 만든다. 모든 주장에 검증된 근거 링크와 근거 등급(코드로 확인됨 / 문서와 일치 / 추정 / 모름)을 붙이고, 모르는 것은 "모름 → 사람에게 물을 질문"으로 내놓는다.

- 설계(영어 요약): [docs/DESIGN.md](docs/DESIGN.md) · 구조(영어): [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- 릴리스: [docs/RELEASE.ko.md](docs/RELEASE.ko.md) · 보안: [SECURITY.ko.md](SECURITY.ko.md) · 평가(영어): [docs/EVAL.md](docs/EVAL.md) · 호스트 앱 모드: [docs/HOST-MODE.md](docs/HOST-MODE.md)

단독판(Go + SQLite + 웹, 맥 중심)으로 돈다. 선택으로 요약만 받는 자체 호스팅 셸 안의 앱으로도 돌릴 수 있지만 대부분은 몰라도 된다([docs/HOST-MODE.md](docs/HOST-MODE.md)).

## 설치

맥(Apple 실리콘·Intel):

```sh
brew install forgen-team/tap/atlas
atlas -version
```

전체 이름 `forgen-team/tap/atlas` 로 설치한다 — homebrew-core 에 관계없는 `atlas`(atlasgo.io)가 있고 둘 다 `bin/atlas` 를 설치한다. Homebrew 없이는 [릴리스](https://github.com/forgen-team/atlas/releases)에서 `atlas-v<버전>-darwin-arm64.tar.gz`(Apple 실리콘) 또는 `atlas-v<버전>-darwin-amd64.tar.gz`(Intel)를 받아 풀고 `atlas` 를 PATH 에 있는 폴더에 둔다. 리눅스는 같은 곳에서 `atlas-v<버전>-linux-amd64.tar.gz` 또는 `atlas-v<버전>-linux-arm64.tar.gz` 를 받는다(모든 파일의 sha256 은 `checksums.txt` 에 있다).

바이너리는 Apple 서명·공증을 받지 않았다. brew cask 는 설치할 때 macOS 격리 표시(quarantine)를 지우므로(설치 메시지에 알림) 바로 실행된다. 브라우저로 받은 tar.gz 만 첫 실행이 막히니 둘 중 하나로 한 번 허용한다: 푼 파일에 `xattr -d com.apple.quarantine ./atlas` 를 실행하거나, 한 번 실행해 막힌 뒤 시스템 설정 → 개인정보 보호 및 보안 → 보안 에서 `atlas` 옆 **그래도 열기** 를 누르고 다시 실행한다.

### 소스에서 빌드

소스 빌드에는 Go 1.26+, Node.js 22+·npm(화면 빌드 — 디자인 패키지는 `web/vendor/` 에 들어 있어 레지스트리 토큰 불필요), git, `make build` 는 macOS(lipo)가 필요하다. 선택: 로그인된 Claude Code CLI(`claude`) — `claudecli` 공급자와 `*-claude` 소스에 씀. 순수 Go(SQLite 는 modernc, CGO 없음)라 교차 빌드된다.

```sh
cd atlas                         # 받은(clone·압축 푼) 폴더
make build                       # dist/atlas — macOS 유니버설 바이너리, 화면 포함(처음엔 1~2분)
export PATH="$PWD/dist:$PATH"    # atlas 를 PATH 에 — 이 줄을 셸 프로필에 넣거나 dist/atlas 를 PATH 에 있는 폴더로 복사
atlas -version
```

처음 `make build` 는 Go·npm 캐시가 빈 Apple Silicon 맥에서 내려받기를 포함해 독립 두 번 실행에서 80초와 103초 걸렸고 [실측], 아래 데모 받기와 `atlas init` 은 10초 남짓 더 걸렸다. 그 뒤 빌드는 캐시를 다시 써서 더 빠르다.

그 밖: `make linux`(dist/atlas-linux-amd64, -arm64) · `make test`(go vet + go test + 화면 typecheck·lint·vitest).

## 빠른 시작(단독판)

먼저 공개 코드로 본다 — 데모는 공개 TypeScript 저장소 세 개를 고정 커밋까지의 이력과 함께 받는다(약 12 MB, 받은 코드는 실행하지 않음, [demo/](demo/README.ko.md)):

```sh
DEMO_DIR=/tmp/atlas-demo demo/fetch.sh            # → /tmp/atlas-demo/repos
atlas init /tmp/atlas-demo/repos --name demo      # 몇 초 만에 지도·사용자 여정·정책 후보, 끝나면 브라우저에 화면이 열린다
```

그다음 내 코드로:

```sh
atlas init ~/work            # 폴더 아래 git 저장소로 작업 공간 work → 수집 → 코드 읽기 → 지도 → 정책 후보, 끝나면 atlas 를 띄워 브라우저에 화면을 연다(--no-open 이면 실행할 명령과 주소만 알려 준다)
```

인터넷·LLM 없이 로컬 폴더만 읽는다. 다시 실행하면 끝난 단계는 건너뛰고 이어서 한다. `--name 이름`(작업 공간 이름, 기본은 폴더 이름) · `--exclude 패턴`(저장소 이름 또는 폴더 아래 경로, 여러 번) · `--no-open`(화면을 열지 않고 주소만 — CI·스크립트용). 단계를 하나씩 돌리려면:

```sh
atlas ws create acme                                  # 작업 공간(데이터 폴더 안에 파일 하나)
atlas source add-git acme ~/work/shop-frontend ~/work/shop-backend
atlas sync acme                                       # 스냅샷(+ git 이력 분석)
atlas extract acme                                    # 심볼·import·호출·라우트·DB 표
atlas graph acme                                      # 컴포넌트 묶기·시스템 카드
atlas policy acme --cards 30                          # 정책 후보 → 카드
atlas                                                 # 화면: http://127.0.0.1:4720
```

화면에서는 기능 목록에서 시작해 → 기능 페이지(어떻게 동작해·주의할 규칙)를 열고 → *이걸 바꾸면?* 에서 영향받는 것과 알려 줄 사람을 보고 → 위쪽 입력줄로 무엇이든 묻는다. CLI 로도:

```sh
atlas ask acme "결제 금액은 어디서 계산되나" --no-llm      # 근거 묶음만(외부 전송 없음)
atlas impact acme --symbol shop-backend:src/pay/service.ts#calcDiscount --predict "PayPage"
```

PR·이슈·위키·Slack 은 `atlas source add <작업공간> <종류> --config '<json>' --token-env 환경변수` 로 붙이고 `atlas pull` 로 가져온다(모두 읽기 전용, 저장 전에 마스킹). 전체 명령은 `atlas -h`.

**언어.** CLI·도움말·API 오류·화면·AI 출력은 기본이 영어이고, 한국어 로캘(`--lang ko`, `ATLAS_LANG=ko`)이면 한국어다. 화면은 그 화면을 내주는 서버의 언어를 따른다. 코드에서 온 글(메시지·주석·이름)은 쓰인 그대로 보여 준다. 자세한 순서는 [데이터 위치](#데이터-위치).

| 종류 | 가져오는 것 | 인증 |
|---|---|---|
| `bitbucket` | Bitbucket Cloud PR·코멘트·승인자·머지 커밋 | 이메일 + API 토큰 |
| `github` | GitHub PR(작성자·리뷰어·머지 여부·머지 커밋·바뀐 파일·리뷰 코멘트·닫는 이슈)과 이슈(담당자·라벨·코멘트·닫힘). GitHub Enterprise 는 `base_url` | 토큰(`--token-env GITHUB_TOKEN` 또는 키체인) |
| `jira` · `confluence` | Jira 이슈·코멘트·상태 전이, Confluence 페이지 | 이메일 + API 토큰 |
| `slack` · `notion` | 고른 채널의 메시지·스레드, 공유된 페이지 | 토큰 |
| `*-claude`(jira·confluence·slack·notion·bitbucket) | 위와 같음 | 토큰 없음 — 이 맥의 Claude 연결 커넥터로 읽음 |
| `github-gh` | `github` 와 같음 | 토큰 없음 — 이 맥의 `gh` 로그인 |

예: `atlas source add acme github --config '{"repos":["acme/api"]}' --token-env GITHUB_TOKEN` (`repos` 를 비우면 git 폴더의 origin 에서 채운다). GitLab·Linear 커넥터는 없다.

## 데모

공개 MIT 저장소 3개(nest-admin · vue3-antdv-admin · saas-starter)를 고정 커밋으로 받아 지도·여정·정책 카드를 만드는 재현 스크립트와 결과: [`demo/`](demo/README.ko.md).

이 데모에서의 정확도 [실측, LLM 없음, 조건은 [`demo/`](demo/README.ko.md#결과-실측)]:

- 정책 카드: 상위 20장 중 19장이 업무 규칙(만들지 않은 검토자가 판정, [목록](demo/POLICY-TOP20.md)).
- 영향 recall@20: 47.4%(45 / 95) — 최근 병합 PR 20개에서, 각 PR 이 함께 바꾼 다른 파일 중 atlas 가 점수순으로 내놓는 상위 20개 안에 든 비율([재는 법](demo/README.ko.md#영향-재현율-실측)).

![기능 목록](demo/screenshots/1-features.jpg)

![기능 페이지: 어떻게 동작해](demo/screenshots/2-feature-page.jpg)

![기능 페이지: 이걸 바꾸면](demo/screenshots/3-if-you-change-it.jpg)

위 데모 작업 공간(공개 저장소 3개뿐)을 찍은 화면이다. 화면 글은 영어 서버 기준이다.

## 읽는 것

TypeScript·JavaScript(`.ts`·`.tsx`·`.mts`·`.cts`·`.js`·`.jsx`·`.mjs`·`.cjs`, `.vue` 파일의 스크립트)를 tree-sitter 로 정적 분석하고, Prisma 스키마 파일도 읽는다. 프레임워크·라이브러리는 규칙 팩이 맡는다 — 내장 팩은 아래와 같고, 다시 빌드하지 않고 직접 더할 수 있다([docs/RULE-PACKS.ko.md](docs/RULE-PACKS.ko.md)).

| 영역 | 내장 |
|---|---|
| 서버 라우트 | Express·Fastify·Hono·Koa(`node-server`) · NestJS 컨트롤러(`nestjs`) · Next.js app·pages 라우터(`nextjs`) · Nuxt 페이지·Nitro 서버 라우트(`nuxt`) |
| 화면 | Vue Router·React Router 라우트 레코드(`client-routers`), Next.js·Nuxt 페이지 |
| 나가는 HTTP | axios·ky·ofetch / `$fetch`·`fetch`·Nuxt `useFetch`·SWR·훅 클라이언트(`http-clients`) · `@umijs/openapi`·umi-request 같은 `request(url, { method })` 래퍼(`openapi-request`) |
| DB | Drizzle(`drizzle`) · TypeORM 엔티티·리포지토리(`typeorm`) · Prisma 스키마·클라이언트(`prisma-schema`·`prisma-client`) · 문자열로 표를 고르는 Kysely 꼴 빌더(`kysely`) |
| 정책 후보 | 위 코드 안의 조건·가드·권한 검사·검증 데코레이터·상수·상태 전이·테스트(LLM 없음) |

다른 언어(Go·Python·Java …) 파일은 스냅샷에는 담기지만 아직 분석하지 않는다 — 심볼·라우트·호출이 나오지 않는다.

## 화면

화면 탭은 **기능** · **변경 영향** 둘과 설정이다. 기능 목록에서 시작해 기능을 열고, 바꿀 때 무엇이 걸리는지 보고, 위쪽 입력줄로 평범한 말로 묻는다. 바꾸면 무엇이 깨질지는(브랜치·PR 을 붙이든 말든) 변경 영향에서 묻는다.

| 화면 | 주소 | 하는 일 |
|---|---|---|
| 기능 | `/` | 기능 목록 — 사용자가 하는 일(주문 저장, 로그인 …) — 과 최근 90일 변경·챙길 사람·주의할 규칙 개수. 이름으로 기능 찾기, 업무별 묶기(원하면 AI), 위의 입력줄로 무엇이든 묻기. 처음이면 첫 사용 안내 |
| 기능 페이지 | `/features/<이름>` | **어떻게 동작해**(업무 말로, 그리고 코드 호출 흐름: 화면 → API → 서비스 → DB), **이걸 바꾸면**(쓰고 읽는 데이터, 영향받는 화면·기능, 챙길 사람, API·화면별 *바꾸면 어떻게 돼?*), **주의할 규칙**(이 기능 코드에서 찾은 규칙, 어디서 검사하는지, 테스트가 있는지), **코드 위치**(API·파일·표) |
| 답 | `/answers/<id>` | 질문의 답: 근거 묶음 → 검증된 답, 원하면 "내 예상" 먼저, 답을 카드로 저장 |
| 변경 영향 | `/impact` | 한 칸에 자연어로 묻는다: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?". 선택으로 [PR 붙이기](수집된 PR 검색) · [브랜치 붙이기](저장소 → 바꾼 쪽·기준, 기준을 비우면 저장소의 기본 브랜치 origin/HEAD → main → master), 원하면 "내 예상" 먼저. 붙이지 않으면 질문에서 관련 기능·코드를 찾는다. 붙인 대상은 묻고 돌아와도 이 탭에 남는다(떼기 전까지). 아래 최근 질문 목록(문서·설정만 바꾼 브랜치를 물었으면 "코드 변경 없음") |
| 질문 스레드 | `/impact/threads/<id>` | 진행(대상 찾기 → 영향 분석 → 답 쓰기, 호스트 앱 사본에 붙인 브랜치·PR 은 맥의 받음 → 분석 → 올림), 찾은 대상(기능 이름 먼저, 대상마다 ✕ 로 빼고 다시 분석), **이 변경이 닿는 기능**, 답(영향 곳 · 문제 포인트 · 확인할 테스트 · 물어볼 사람, 문장마다 근거 번호), 전체 결과 링크, 아래 **이어 묻기**("결제 쪽은 빼고")는 같은 분석 위에서 다시 답한다. 이어 묻기에서 "… 빼고"·"…만"이라고 하면 그 대상을 빼거나 남기고 다시 분석한다(✕ 나 이렇게 뺀 차례는 "… 빼고 다시 분석"). 답은 질문의 언어로. AI 를 못 쓰면 찾은 대상·영향 분석과 분석 요점(영향 곳 수와 상위 몇 곳, 테스트 없는 곳, 물어볼 사람, 걸린 규칙), 그리고 실제 이유(공급자 없음 · 환경 변수로 꺼짐 · '영향 설명' 꺼짐 · 동의 없음 · 하루 한도) 한 줄과 그 설정으로 가는 링크. 문서·설정만 바꾼 브랜치는 실패가 아니라 "코드 변경 없음" |
| 영향 결과 | `/impact/runs/<id>` | **이 변경이 닿는 기능**(기능마다 기능 페이지 링크, 영향 곳, 주의할 규칙 → 그 기능의 `#watch`, 테스트, 코드 위치 → `#code`), 그 아래 전체 결과(그래프·목록·물어볼 사람·보지 못한 것). 다시 분석 · 결과 복사. 스레드에서 왔으면 뒤로 가기는 그 질문으로 |
| 설정 | `/settings` | 허브. 수집 `/settings/collect`(소스 연결·수집 상태, 작업 공간 삭제) · 노이즈 빼기 `/settings/noise` · AI·외부 전송 `/settings/ai`(LLM 공급자·상한, 외부 전송 규칙·기록) |

`⌘K` 는 명령 팔레트: 기능·변경 영향·규칙·설정을 이름으로 찾는다. 옛 주소(`/ask`·`/map…`·`/knowledge`·`/today`·`/code…`)는 그대로 열린다 — 그 코드나 카드가 든 기능 페이지로, 못 찾으면 `/` 로 넘어간다. 옛 `/impact?run=<id>` 는 `/impact/runs/<id>` 로 간다.

## 데이터 위치

- 데이터 폴더: macOS `~/Library/Application Support/Atlas`, 그 밖 `~/.local/share/atlas` (`--data-dir`·`ATLAS_DATA_DIR`).
- `atlas.db` = 작업 공간 목록, `workspaces/<id>.db` = 작업 공간 하나(지우면 그 회사 자료가 통째로 지워짐), 토큰은 키체인 또는 봉인 파일([SECURITY.ko.md](SECURITY.ko.md)).
- 환경변수: `ATLAS_PORT`·`ATLAS_DATA_DIR`·`ATLAS_OPEN_BROWSER`·`ATLAS_MODE`·`ATLAS_LISTEN`.
- CLI 언어: `--lang` › `ATLAS_LANG` › 로캘(`LC_ALL` › `LC_MESSAGES` › `LANG`) › 영어 순으로 정한다. 한국어 로캘이면 한국어로 찍고, 스크립트·CI 에서 늘 영어로 두려면 `ATLAS_LANG=en`. API 오류 코드는 [docs/API-ERRORS.ko.md](docs/API-ERRORS.ko.md).
- LLM 환경변수: `ATLAS_LLM_PROVIDER`(`claudecli`·`anthropic`·`none`)는 **작업 공간 설정보다 먼저 적용**된다. `none` 이면 작업 공간이 무엇으로 저장돼 있든 어떤 지점도 밖으로 보내지 않는다(질문·서술·여정 자동 생성·평가·MCP·호스트 앱 사본 모두, 자동 여정 생성 작업도 쌓이지 않음). 모르는 값도 `none` 으로 본다. 다른 공급자를 가리키면 그 공급자로 보내되 그 공급자에 대한 동의가 있어야 한다. `ATLAS_LLM_PROVIDER_<지점>=none`(예 `ATLAS_LLM_PROVIDER_L9=none`)은 그 지점만 끈다. 질의응답(`L6`)과 영향 설명(`L7`)은 비용이 가장 큰 Opus 모델을 쓰고, 공급자가 켜지면 바로 돌 수 있다. 환경 변수로 공급자를 정하면 이 둘은 켜진 채이니 쓰지 않으려면 끈다(`ATLAS_LLM_PROVIDER_L6=none`, `ATLAS_LLM_PROVIDER_L7=none`). 동의 미리보기(`atlas llm consent`, 설정 › AI·외부 전송)가 켜진 Opus 작업을 모두 이름으로 알려 준다. 설정 화면(또는 지점 목록 없이 API)에서 공급자를 처음 고르면 질의응답(`L6`)은 꺼진 채로, 영향 설명(`L7`)은 변경 영향 화면의 질문에 답하므로 켜진 채로 시작한다(이미 저장된 스위치는 바꾸지 않는다). 설정 화면에서 저장한 값은 그대로 남고, 변수를 지우면 다시 적용된다(화면·`atlas llm status` 가 "환경 변수로 꺼짐"을 보여 줌). 그 밖 `ATLAS_LLM_CLAUDE_BIN`·`ANTHROPIC_API_KEY` 는 기계 단위 설정.
- AI 출력 언어: 설정 › AI·외부 전송의 "AI 출력 언어"(`en`·`ko`, 작업 공간 설정 `output.language`). 새 작업 공간은 CLI 언어를 따른다(`--lang`·`ATLAS_LANG`·로캘이 한국어가 아니면 `en`). 이 설정이 생기기 전에 만든 작업 공간(값 없음)은 지금까지처럼 `ko` 이고 만들어 둔 서술 캐시도 그대로 쓴다. 환경 변수 `ATLAS_OUTPUT_LANG`(`en`·`ko`)이 있으면 먼저 적용된다(모르는 값은 무시). 언어는 서술·여정 캐시 키에 들어가 바꾸면 다음 생성 때 그 언어로 다시 만든다.

## LLM 과 동의

- 기본 공급자는 **끔(`none`)** — 지도·카드 후보·영향·인용 검증은 LLM 없이 동작한다.
- 켜면(개인 Claude CLI 구독 `claudecli` 또는 Anthropic API) 첫 전송 전에 보낼 근거 미리보기를 보고 **동의**해야 한다(`atlas llm consent`). 보내는 것은 마스킹한 근거 묶음뿐이고, 모든 호출은 `egress_log` 에 남는다(`atlas egress`).
- 모델 답은 로컬에서 인용을 검증한 문장만 보여 주고, 등급은 모델이 아니라 근거로 계산한다.

## Claude Code 에서 쓰기

**플러그인**은 코드를 쓰는 자리에서 변경을 검토한다. 어느 줄이 깨지는지, 전과 후에 동작이 어떻게 다른지, 무엇을 할지를 열어 두지 않은 저장소까지 알려 준다.

```sh
claude plugin marketplace add forgen-team/atlas
claude plugin install atlas@atlas
```

그다음 atlas 가 색인한 저장소에서 `/atlas:change-impact`(커밋하지 않은 변경), `/atlas:change-impact main`(브랜치), `/atlas:change-impact 123`(PR)을 부른다. `atlas` 가 PATH 에 있어야 한다. 다른 저장소의 코드는 atlas 가 색인한 커밋이므로 가끔 수집을 다시 돌린다.

**MCP 서버만 쓰기**: `atlas mcp` 는 이 맥의 atlas 데이터를 읽는 로컬 MCP 서버(stdio, 읽기 전용)다. 고치기 전에 Claude Code 가 "이 일의 범위·영향"을 atlas 에 물어볼 수 있다.

```sh
claude mcp add atlas -- atlas mcp                                   # 작업 공간이 하나일 때
claude mcp add atlas -- atlas mcp --workspace erp                   # 기본 작업 공간 지정
claude mcp add atlas -- atlas --data-dir /path/to/data mcp          # 데이터 폴더가 기본값이 아닐 때(--data-dir 는 mcp 앞)
claude mcp add --scope project atlas -- atlas mcp                   # 저장소의 .mcp.json 에 넣어 팀과 공유
```

- 도구: `find_code`(코드 찾기) · `impact`(영향 범위: 파일 목록 또는 "하려는 일" 문장) · `other_repos`(바뀐 줄과 이어진 다른 저장소의 코드) · `search_code`·`read_code`(색인된 모든 저장소의 코드 찾기·읽기) · `business_rules`(정책 카드와 근거 등급) · `ask`(근거 인용 답) · `journeys`(사용자 여정). 입력·출력은 [docs/MCP.ko.md](docs/MCP.ko.md).
- 답은 요약 한 줄 + JSON, 긴 목록은 상위 N개와 total(기본 10, 최대 50, 24KB 상한).
- 읽기만 한다. 작업 공간 DB 는 query_only 로 열고, 마이그레이션·작업 큐를 돌리지 않으므로 atlas 앱이 켜져 있어도 된다. DB 가 바이너리보다 오래됐으면 앱을 한 번 실행하라고 답한다.
- `ask` 의 AI 사용은 작업 공간의 LLM 설정·외부 전송 동의를 그대로 따른다. 꺼져 있거나 동의가 없으면 근거 묶음만 준다. AI 를 쓴 호출은 앱과 똑같이 `egress_log` 에 남는다(서버가 쓰는 유일한 기록). 대화는 저장하지 않는다.

## PR 검토 코멘트

PR 하나에 **건드리는 업무 규칙 · 영향 범위 · 물어볼 사람 · 빠진 테스트** 를 코멘트로 단다. LLM 없이(결정적) 코드 지도·git 이력으로 만들고, 항목마다 근거(`[정적 그래프]`·`[이력 소유권]`·`[이름 규칙]`…)를 붙인다.

```sh
atlas review-pr acme --source erp-backend --base origin/main --head feature/refund   # 마크다운
atlas review-pr acme --pr 1501 --format json --lang en                              # gh pr view 로 브랜치를 찾음
```

- 코드 원문은 싣지 않는다 — 경로·심볼 이름·카드 상태·개수까지만. 코드에서 뽑은 정책 후보는 제목이 코드 식이라 제목도 뺀다. 사람이 쓰거나 서술로 바뀐 제목만 싣고, 그것도 `--hide-card-titles`(또는 `ATLAS_REVIEW_HIDE_CARD_TITLES=1`)로 끈다.
- `--summary` 만 작업 공간의 AI 공급자로 인용 검증된 요약을 붙인다(기본 끔).
- 규칙마다 근거가 **바뀐 줄**에 있는지, 바뀐 파일의 다른 줄인지 적는다. 바뀐 줄에 있는데 어느 카드도 덮지 않는 규칙 같은 조건(권한·역할 조건, 조기 반환, 아직 카드가 없는 규칙 후보)은 규칙 아래에 따로 적어, 카드가 생기기 전에도 권한 변경이 보인다. 걸린 규칙이 0이면 이유(정책 카드가 아직 없음 · 바뀐 파일이 코드 지도 밖 · 어느 카드도 변경을 가리키지 않음)를 한 줄로 적는다.
- 머리의 빠진 테스트 수는 그 절이 나열하는 파일 수와 같다(이름 규칙, 정적 그래프는 근거만 더한다).
- 코멘트 언어는 CLI 언어 규칙을 따른다(`--lang` → `ATLAS_LANG` → 로캘 → 영어).
- GitHub Action: [`docs/examples/atlas-review.yml`](docs/examples/atlas-review.yml) 을 `.github/workflows/` 에 복사하고 액션을 전체 릴리스 태그(예시는 `v0.6.1` — `v0` 같은 이동 태그는 없다) 또는 커밋 SHA 로 고정한다. 릴리스 태그면 러너는 그 릴리스의 리눅스 바이너리(`atlas-<태그>-linux-<arch>.tar.gz`, `checksums.txt` 로 검사)를 받아 쓰고, 커밋 SHA·브랜치면 소스에서 빌드한다. 그다음 `atlas init` → `review-pr` 을 돌리고, 표식(`<!-- atlas-review-pr -->`)이 붙은 코멘트 **하나를** 새 커밋마다 고친다. 쓰기 권한은 `pull-requests: write` 하나(`contents: read` 는 checkout 용). 포크 PR 은 토큰이 읽기 전용이라 작업 요약에만 남는다.

## 평가

정답을 아는 질문(골든 세트 40문항, 유형별 8/10/8/6/4/4)으로 atlas 를 CLI 로 잰다:

```sh
atlas eval acme import golden.csv
atlas eval acme run --pilot --repeat 2 --no-llm     # 시범 10문항, 2회 반복(재현성), 외부 전송 없음
atlas eval acme metrics <실행id>                     # 지표 9개 + 합격선 대조표(마크다운)
```

작성법·파일 형식·판정 기준·지표 정의는 [docs/EVAL.md](docs/EVAL.md).

## 실행 모드

```sh
make web && go run ./cmd/atlas                        # 단독판(127.0.0.1:4720, 사용 중이면 빈 포트)
go run ./cmd/atlas -no-browser -port 4725 -data-dir /tmp/atlas-data
```

## 제한(1차)

- 코드 자동 수정·PR 생성은 하지 않는다. 런타임 추적(APM·로그)은 보지 않는다.
- 작업 공간 = 한 사람("수집한 사람 = 보는 사람"). 소스별 접근 권한(ACL) 동기화는 아직 없다.
- 정적 분석은 TS/JS 중심(tree-sitter WASM). 동적 연결(이벤트·큐·DI·동적 import)은 "보지 못한 것"으로 표시할 뿐 따라가지 않는다.
- 합격선과 비용 수치는 [추정]이며 첫 측정 뒤 조정한다.
