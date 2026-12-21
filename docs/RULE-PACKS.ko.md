# 규칙 팩 — 추출 규칙 쓰는 법

[English](RULE-PACKS.md)

코드 추출기(`internal/extract`)는 라우트·밖으로 나가는 HTTP 호출·표 정의·표
사용을 **규칙 팩**으로 읽습니다. 규칙 팩은 어떤 호출 모양·인자 위치·객체 키가
무엇을 뜻하는지 적은 JSON 파일입니다. 내장 팩은
`internal/extract/rulepack/packs/` 에 있고(바이너리에 들어감), 다시 빌드하지
않고 내 팩을 더할 수 있습니다.

## 팩을 읽는 곳

| 폴더 | 적용 범위 |
|---|---|
| 내장(`internal/extract/rulepack/packs/*.json`) | 모든 작업 공간 |
| `<데이터 폴더>/rules/*.json` | 모든 작업 공간 |
| `<데이터 폴더>/workspaces/<작업 공간 id>/rules/*.json` | 그 작업 공간 |

위 순서로, 폴더 안에서는 파일 이름 순으로 읽습니다. 앞서 읽은 팩과 **이름이
같은** 팩은 그 팩을 바꿉니다(내장 팩을 고치려면 복사해서 이름은 두고
`version` 을 올리세요). 다른 팩은 규칙에 더해집니다: 맵은 합치고, 목록은
덧붙이고, 프레임워크는 팩 순서를 지킵니다.

`atlas rules <작업공간>` 은 추출 작업이 쓸 팩과 찾아본 폴더를 보여 주고, 깨진
팩의 문제를 모두 출력합니다. 깨진 사용자 팩이 있으면 추출 작업도 같은
메시지로 실패합니다. 팩을 바꾼 뒤에는 `atlas extract <작업공간> --force` 를
돌리세요(팩은 작업 해시에 들어가지 않습니다).

## 팩 형식

```json
{
  "schema": 2,
  "name": "polka",
  "version": "0.1.0",
  "language": "javascript",
  "description": "polka routers",
  "serverRoutes": { … }
}
```

- `schema` — 팩 형식 판. 이 빌드는 `1`~`4` 를 읽고, 더 새 판은 "atlas 를
  올리라"는 메시지로 거절합니다. 판 2 에서 `tableRefs`·`relationalQueries`
  가 생겼습니다. 판 1 팩은 예전 그대로 읽습니다(이 두 묶음은 못 쓰고, 내장
  팩을 바꾸는 판 1 팩은 내장 팩의 두 묶음을 이어받습니다 — 판 1 에서는 drizzle
  쿼리 종류가 추출기 코드에 있었기 때문). 판 3 에서 `httpWrappers`·
  `httpClients.clientHooks` 가, 판 4 에서 `testClients` 가 생겼습니다.
- `name` — 영문 소문자·숫자·`.`·`_`·`-`. 앞서 읽은 같은 이름의 팩을 바꿉니다.
- `version` — 팩 자체의 판. 추출할 때마다 기록됩니다(`Result.packs`, `"이름@판"`).
- `language` — `javascript`(TS/TSX/JS/JSX/MJS/CJS 와 Vue `<script>`). 지금
  문법이 있는 언어는 이것뿐이고 다른 값은 거절합니다. 언어를 열려면
  `internal/parse` 의 문법, `internal/extract` 의 분석기, `rulepack.languages`
  항목이 필요합니다.
- 아래 규칙 묶음 하나 이상. 모르는 필드는 거절합니다(오타가 드러남).

각 규칙 묶음(`serverRoutes`·`decoratorRoutes`·`clientRoutes`·`httpClients`·
`tables`·`tableStrings`·`tableRefs`·`relationalQueries`)의 필드와 예는 [영문 문서](RULE-PACKS.md#pack-format)와
같습니다. 요점만:

| 묶음 | 뽑는 것 | 핵심 필드 |
|---|---|---|
| `serverRoutes` | 서버 라우트 `router.get('/p', h)`, 마운트 접두 | `frameworks`(이름·의존성), `methodCalls`(속성→METHOD), `pathArg`·`handlerArg`(0부터, `-1`=마지막), `receivers`, `mounts`(`use`·`prefix-option`·`route`·`route-map`) |
| `decoratorRoutes` | 데코레이터 컨트롤러 `@Controller('p')` + `@Get(':id')` | `framework`, `classDecorators`, `methods` |
| `clientRoutes` | 화면 라우트 `{ path, component, children }` | `frameworks`(`markerKeys`), `pathKey`, `childrenKey`, `routeKeys`, `componentKeys` |
| `httpClients` | 밖으로 나가는 HTTP 호출 | `modules`(모듈·import·`role`: `axios`/`ky`/`fetch`·`factories`), `globals`, `functions`, `verbs`, `heuristicReceiver`, `clientHooks`(판 3: `const { get } = useApi()` — 이름이 맞는 훅이 돌려준 클라이언트와 그 동사) |
| `httpWrappers`(판 3) | 다른 파일에서 import 한 프로젝트 요청 함수 `request('/x', { method })`·`useUpdateQuery('/x')` | `function`(export 이름, 기본 export 는 `default`), `modules`(`"*/request"` = `/request` 로 끝나는 모든 경로, 비우면 아무 import), `urlArg`(객체면 설정 객체로 읽음), `configArg`·`methodArg`·`method`(기본 GET), `prefix`(`/` 로 시작하는 URL 앞에 붙임, 예: `/api`) |
| `testClients`(판 4) | 서버 테스트가 자기 앱에 보내는 요청 `app.inject({ method, url })`·`app.inject().post('/x')`·supertest `request(app).post('/x')` — 러너가 돌리는 테스트 파일에서만 읽고 테스트 HTTP 호출(`http_calls.test = 1`)로 따로 둠: http 간선·기능 사슬·라우트 사용자 수에 안 섞이고, 같은 저장소 라우트에만(앞 한두 마디 접두어를 떼고도) 대조해 `test_http_links` 에 남김, 변경 영향은 이것으로 라우트를 부르는 테스트를 찾음 | `methods`(URL·설정 객체를 받거나 인자 없이 동사 사슬을 여는 앱 메서드, 예: `inject`), `modules`(`module`·`imports`: 앱과 함께 불러 동사 사슬을 여는 함수, 예: supertest `default`) |
| `tables` | 표 정의 `pgTable('t', { … })` | `functions`, `schemaFunctions`·`schemaMethod`, `nameArg`·`columnsArg`, `columns` |
| `tableStrings` | 문자열로 표를 부르는 쿼리 `db.selectFrom('t')` | `ops`(속성→op), `tableArg` |
| `tableRefs`(판 2) | 표 정의(바인딩)를 인자로 받는 쿼리 `db.select().from(users)`·`db.insert(users)` | `ops`(속성→op), `tableArg` |
| `relationalQueries`(판 2) | `db.query.<표>.findMany()` — `<표>` 는 스키마 객체의 키(drizzle: 표 바인딩의 export 이름) | `properties`(`query`), `ops`(메서드→op) |
| `fileRoutes` | 파일 경로가 곧 라우트(Next.js·Nuxt) | `framework`, `kind`(`screen` 화면 / `server` 서버), `deps`, `roots`(package.json 기준 폴더), `prefix`, `extensions`, `files`·`index`·`ignore`·`privatePrefix`, `method`·`methodExports`(export 이름 GET 등)·`methodSuffix`(`users.get.ts`) |
| `entities` | TypeORM `@Entity` 클래스 → 표·열·PK·NOT NULL·외래 키 | `classDecorators`, `tableNaming`(`snake_case`/`class`), `columns`(데코레이터→`""`/`pk`/`nullable`), `relations`(`owner`/`join-column`), `joinColumn`, 옵션 키 |
| `repositories` | `getRepository(User).find()`·`Repository<User>`·`@InjectRepository(User)`·`manager.find(User)`·`User.find()` → db 사용(op) | `ops`, `factories`, `types`, `injectDecorators`, `managers`, `activeRecord` |
| `modelClients` | Prisma `prisma.user.findMany()`·`prisma.client.user…`·`client.user…`·`tx.user…` → db 사용(op) | `receivers`, `ops` |
| `schemaTables` | `.prisma` 모델 → 표(`@@map`·`@id`·`@@id`·`?`·`@map`·`@relation`) | `format: "prisma"`(언어 `prisma` 팩, 이 묶음만) |

열 키는 `db_tables.columns_json` 의 `name`·`type`·`dbName`·`pk`·`notNull`·`ref{table,column}`
모양, 사용 선은 `db` 엣지에 `op`(`select`/`insert`/`update`/`delete`/`merge`).
내장 팩 `typeorm`·`prisma-schema`·`prisma-client`. HTTP 래퍼 내장 팩은 `openapi-request`(umi·`@umijs/max`·`umi-request`·`…/request` 의 `request`)와 `http-clients` 의 SWR 키(`useSWR('/api/user', fetcher)`).

같은 파일 안의 래퍼(인자를 URL 로 넘기는 함수)는 추출기가 스스로 찾습니다. `httpWrappers` 는 다른 파일에서 가져오거나 추출기가 못 읽는 클라이언트를 부르는 래퍼를 선언할 때 씁니다.
호출이 자기 경로로 맞는 라우트가 없으면 작업 공간 링크가 두 가지를 더 해 봅니다: 같은 저장소의 `/api` + 경로(풀스택 앱의 클라이언트 도우미가 `/api` 를 붙이는 경우, 선에 `apiPrefix`), 그리고 전역 접두를 설정값으로 정하는 백엔드(`app.setGlobalPrefix(globalPrefix)`, 보지 못한 것 `route_prefix_unknown`)에는 앞 한두 마디를 뗀 경로(선에 `gatewayPrefix`).

`fileRoutes` 경로 규칙: `[id]` → `:id`, `[...slug]`·`[[...slug]]` → `:slug*`,
`(group)`·`@slot` 폴더는 빼고 `(.)x` → `x`. 내장 팩 `nextjs`(app router 의
page·route, pages router, `pages/api`), `nuxt`(`pages/`, `server/api`,
`server/routes`).

### 쿼리 종류 칸 `ops`

쿼리를 읽는 묶음은 모두 같은 칸 `ops`(메서드 이름 → op)로 쿼리 종류를
적습니다: `tableStrings`·`tableRefs`·`relationalQueries`·`repositories`·
`modelClients`. op 는 다음 다섯 가지입니다.

| op | 뜻 |
|---|---|
| `select` | 읽기(find·count·join·쿼리 빌더) |
| `insert` | 행 추가 |
| `update` | 행 변경(소프트 삭제 포함) |
| `delete` | 행 삭제 |
| `merge` | 추가 또는 변경(upsert, TypeORM `save`) |

op 는 `db` 엣지(`detail.op`)에 붙습니다. 여러 팩의 맵은 합쳐지므로(뒤 팩이 이김) 내장 팩을 복사하지 않고도
사용자 팩으로 메서드를 더하거나(`"findFirstOrThrow": "select"`) 바꿀 수
있습니다. 내장: `drizzle`(`tableRefs`·`relationalQueries`), `kysely`
(`tableStrings`), `typeorm`(`repositories`), `prisma-client`(`modelClients`).

예(drizzle 내장 팩):

```json
"tableRefs": {
  "ops": { "from": "select", "innerJoin": "select", "insert": "insert", "update": "update", "delete": "delete" },
  "tableArg": 0
},
"relationalQueries": { "properties": ["query"], "ops": { "findMany": "select", "findFirst": "select" } }
```

## 팩 확인 순서

1. 파일을 `<데이터 폴더>/rules/`(또는 작업 공간 폴더)에 둡니다.
2. `atlas rules <작업공간>` — 출력된 문제를 모두 고칩니다.
3. `atlas extract <작업공간> --force` 후 라우트·HTTP 호출·표 화면이나
   `atlas audit <작업공간>` 으로 결과를 봅니다.
