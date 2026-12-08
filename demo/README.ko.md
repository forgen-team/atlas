# 데모 — 공개 저장소로 지도·여정·정책 카드 보기

[English](README.md)

회사 코드 없이 atlas 를 보여 주기 위한 재현 스크립트다. 공개 TypeScript 저장소 3개를 고정 커밋까지의 이력과 함께 내려받아 작업 공간 하나로 묶는다. 위험 신호(핫픽스·소유자·함께 바뀜)와 사람은 이 이력을 읽는다. 커밋 하나만 받으면(depth 1) 그 커밋이 모든 파일을 더한 것처럼 보이는데, atlas 는 그 커밋을 빼고 얕은 클론이라고 표시한다.
내려받은 저장소의 스크립트(`npm install`·postinstall·빌드)는 실행하지 않는다 — atlas 는 파일을 읽기만 한다.

| 이름 | 출처 | 라이선스 | 크기(GitHub `size`) | 받은 크기(이력 포함) | 고정 커밋 | 보여 주는 것 |
|---|---|---|---|---|---|---|
| nest-admin | https://github.com/buqiyuan/nest-admin | MIT | 1,477 KB | 3.6 MB (커밋 99) | `5b549e540d52` (2026-11-02) | Nest 컨트롤러 라우트 · TypeORM 엔티티 · 권한·검증 규칙 |
| vue3-antdv-admin | https://github.com/buqiyuan/vue3-antdv-admin | MIT | 5,638 KB | 7.6 MB (커밋 225) | `6a112f4a47f8` (2026-11-26) | Vue Router 화면 → API 호출 → nest-admin (같은 작성자의 짝 프런트엔드) |
| saas-starter | https://github.com/nextjs/saas-starter | MIT | 403 KB | 1.0 MB (커밋 107) | `6e33e58b1e55` (2025-12-11) | Next.js · drizzle 표 · 팀·요금제 규칙 |

전체 커밋 해시는 [`repos.tsv`](repos.tsv).

## 실행

```sh
export ATLAS=atlas DEMO_DIR=/tmp/atlas-demo   # 데이터는 $DEMO_DIR/data — 진짜 데이터 폴더는 쓰지 않는다
demo/fetch.sh      # 고정 커밋까지 이력과 함께 내려받기(약 12 MB, 5초) → $DEMO_DIR/repos
demo/run.sh        # ws create → source add-git → sync → extract → graph → policy (걸린 시간 $DEMO_DIR/logs/times.tsv)
demo/narrate.sh    # (선택) 이 기기의 AI 공급자로 정책 문장화·흐름 서술·여정 설명 몇 개 — 외부 전송 동의를 기록한다
atlas --data-dir "$DEMO_DIR/data" --port 47391   # 화면 보기
```

`run.sh` 는 단계별 시간을 재려고 명령을 하나씩 돌린다. 같은 결과를 한 줄로: `atlas --data-dir "$DEMO_DIR/data" init "$DEMO_DIR/repos" --name demo`.

## 결과 [실측]

조건: main `01caf6a`(2026-12-01), Apple M5 Pro, 빈 데이터 폴더와 임시 `HOME`, 위 고정 커밋, LLM 공급자 `none`, `ATLAS_LANG=en`, 2회 실행(두 번 모두 수치 같음).

| 저장소 | 파일(스냅샷) | 코드 파일 | 라우트 | HTTP 호출(API 에 이어진 것) | 표 | DB 엣지 | 컴포넌트 |
|---|---|---|---|---|---|---|---|
| nest-admin | 274 | 242 | 93 | 1 (1) | 15 | 165 | 17 |
| vue3-antdv-admin | 455 | 350 | 30 (화면) | 94 (92) | 0 | 0 | 19 |
| saas-starter | 55 | 42 | 12 | 5 (5) | 5 | 46 | 5 |

- 작업 공간 전체: 컴포넌트 41 · 영역 후보 5(system, account, netdisk, storage, todos) · 사용자 여정 57(화면 → API 호출 → nest-admin 처리 함수 → 표) · 정책 후보 143 → 정책 카드 68·질문 카드 3.
- 정책 카드 상위 20장: **20장 중 19장이 업무 규칙**(독립 판정 r9, 2026-12-01: ✓ 19 · △ 1 · ✗ 0, 애매한 것을 빼면 16). 구현자는 목록만 내고, 만들지 않은 검토자가 판정한다. 입력 길이·형식 검사는 세지 않는다. 목록, 화면에 보이는 제목, 판정 기준과 이력은 [POLICY-TOP20.md](POLICY-TOP20.md)(영어).
- 저장소 3개 `atlas init`(네트워크 없음, LLM 공급자 `none`)의 걸린 시간은 처음 실행인지에 따라 다르다.
  - **처음 실행**(새로 빌드한 바이너리, 새 `HOME`): 전체 6.9초, 그중 수집 4.8초 [독립 검토자가 main `73cc3a4` 의 공개판으로 잼, 2026-12-01, 빈 Go·npm 캐시 — 여기서 다시 재지는 않음].
  - **두 번째 실행**: 2.9초 [같은 검토자, 같은 세션].
  - 앞서 main `01caf6a`(Apple M5 Pro)에서 빈 데이터 폴더와 임시 `HOME` 으로 잰 값은 1.9초였다. 바이너리를 새로 빌드했는지는 기록이 없다(새 바이너리 첫 실행이 느리다는 것은 [가설]). 기대치는 3~7초.
  - 이력을 함께 받은 경우(지금의 `fetch.sh`)와 depth 1 클론을 같은 바이너리·같은 기기에서 다른 작업이 돌던 중(load average 14~21)에 비교: 3.6~4.4초 대 3.9~4.6초, 각 두 번 [실측, 2026-12-01] — 이력을 읽어도 눈에 띄는 시간은 늘지 않는다. 위 수치는 두 경우 모두 같다.

  `run.sh` 로는 `sync` 2.1~2.4초(이어서 큐에 넣는 extract → 지도 → 정책 사슬까지 포함), 그 뒤 따로 돈 `extract` 0.5~0.7초·`graph` 0.3~0.4초·`policy` 0.7~0.9초는 바뀌지 않은 입력을 다시 돈 시간이다.
- AI(선택, `claudecli`, L2·L4 각 6개 + 여정 1개)는 앞서 main `eef3aaf` 에서 잰 값: 호출 5회 · 입력 7,841 / 출력 5,297 토큰(L2·L4) · 약 $0.085 [추정] · 약 45초. 이번에는 다시 재지 않았다.

보지 못한 것: vue3-antdv-admin 29곳, nest-admin 8곳(동적 URL·동적 import 등)은 추측하지 않고 "보지 못한 것"으로 표시한다.

## 영향 재현율 [실측]

영향 분석이 실제로 함께 바뀐 것을 얼마나 찾는지: 저장소 3개의 최근 병합 PR 20개(7 · 7 · 6)마다 PR 에서 가장 많이 바뀐 코드 파일 하나만 atlas 에 주고, 같은 PR 에서 함께 바뀐 다른 코드 파일 중 몇 개를 내놓는지 센다. 직접 돌리려면 [`recall.sh`](recall.sh)(공개 저장소를 읽을 수 있는 토큰 필요, GitHub 에서 PR·이슈를 읽기 전용으로 가져온다).

조건: main `bd44728`(2026-12-01), Apple M5 Pro, 빈 데이터 폴더와 임시 `HOME`, 위 고정 커밋을 전체 이력으로 클론, PR 277개 수집(그중 94개가 로컬 머지 커밋에 이어짐), 영향 기본값(깊이 2), 함께 바뀜은 각 PR 머지 전 1년치 커밋(그 PR 제외), LLM 공급자 `none`, 2회 실행(두 번 모두 같음).

| 점검 | 결과 |
|---|---|
| recall@20 — 점수순 상위 20개 파일 안에 함께 바뀐 파일 | **47.4%** (45 / 95) · precision@20 12.1% |
| recall@10 | 33.7% (32 / 95) · precision@10 16.1% |
| 결과 전체 재현율 | 54.7% (52 / 95) · 정밀도 8.2% · 결과 파일 중앙값 31 |

읽는 법: 실제 PR 이 함께 고쳐야 했던 파일 가운데 절반쯤이 atlas 가 먼저 보라고 내놓는 20개 안에 있다. 표본이 작다(PR 20개, 파일 95개). 이 저장소들에서의 값이지 일반 수치가 아니다.

## 화면

| 기능 목록 | 기능 페이지(어떻게 동작해) | 기능 페이지(이걸 바꾸면) |
|---|---|---|
| ![기능 목록](screenshots/1-features.jpg) | ![어떻게 동작해](screenshots/2-feature-page.jpg) | ![이걸 바꾸면](screenshots/3-if-you-change-it.jpg) |

스크린샷: 이 데모 작업 공간(위 공개 저장소 3개)만, 영어 화면, 1120 × 578(다크 테마, 폭 1280 창에서 잘라 냄), LLM 공급자 `none`(그래서 "업무 말로 풀어 보기(AI)"와 AI 묶기·이름 짓기 버튼은 쓰지 않았다). 세 번째는 `GET /api/team` 의 *바꾸면 어떻게 돼?* 결과다.
