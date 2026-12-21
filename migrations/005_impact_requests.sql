-- 영향 분석 요청(Witems 앱 모드, 2026-12-09 — 변경 영향 메뉴). Witems 사본에는 git 저장소가 없어
-- 브랜치·PR 입력은 서버에서 돌릴 수 없다(403 NO_REPOSITORY). 오너가 Witems 화면에서 브랜치·PR 영향을
-- 요청하면 한 행이 생기고, 맥 수집기가 5분마다 GET /v1/collect/requests 로 함께 받아 실제 git 으로 분석한
-- 뒤 단계(받음·분석·올림)를 POST /v1/collect/impact/{id}/stage 로, 결과 run 을
-- PUT /v1/collect/impact/{id}/run 으로 올린다. 결과 run 은 서버 사본(impact_runs)에 같은 id 로 들어가고,
-- 맥의 작업 공간 DB 에도 같은 run 이 있어 다음 전체 사본 동기화 뒤에도 남는다.
-- 새 표만 만든다(기존 표·행은 건드리지 않음).
CREATE TABLE impact_requests (
  id           TEXT PRIMARY KEY,                    -- 요청 id(ULID) — 맥이 단계·결과를 올릴 때 그대로 쓴다
  workspace_id TEXT NOT NULL,                       -- 서버 사본 id(= 맥 작업 공간 id)
  input_json   TEXT NOT NULL,                       -- impact.Input(kind diff | pr)
  requested_at TEXT NOT NULL,
  stage        TEXT NOT NULL DEFAULT 'requested',   -- requested | received | analyze | upload | done | failed
  stage_at     TEXT,
  run_id       TEXT,                                -- done: 서버 사본의 impact_runs.id
  error        TEXT                                 -- failed: 맥이 알린 이유(화면에 보이는 한 줄)
);
CREATE INDEX impact_requests_workspace ON impact_requests(workspace_id, requested_at);

-- 변경 영향 묻기(2026-12-09 오너: 자연어로 묻는 변경 영향). 질문 한 칸 + 선택으로 붙인 브랜치·PR →
-- (대상이 없으면 질문에서 기능·코드 후보를 찾아) 영향 분석 → 그 결과 위에서 질문에 답한다. 이어 묻기는 같은 스레드.
-- 작업 공간 DB 가 아니라 앱 DB 에 둔다: Witems 사본의 작업 공간 DB 는 다음 전체 사본이 통째로 바꾸므로
-- 묻고 답한 기록이 거기 있으면 사라진다. 새 표만 만든다(기존 표·행은 건드리지 않음).
CREATE TABLE impact_threads (
  id           TEXT PRIMARY KEY,                    -- ULID
  workspace_id TEXT NOT NULL,
  title        TEXT NOT NULL,                       -- 첫 질문(80자까지)
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL                        -- 마지막 질문 시각(최근 목록 순서)
);
CREATE INDEX impact_threads_workspace ON impact_threads(workspace_id, updated_at);
CREATE TABLE impact_turns (
  id           TEXT PRIMARY KEY,                    -- ULID
  thread_id    TEXT NOT NULL REFERENCES impact_threads(id) ON DELETE CASCADE,
  workspace_id TEXT NOT NULL,
  question     TEXT NOT NULL,
  prediction   TEXT,                                -- '내 예상 먼저 쓰기'(선택)
  attach_json  TEXT,                                -- 붙인 대상: impact.Input(kind diff | pr), 없으면 NULL
  targets_json TEXT NOT NULL DEFAULT '[]',          -- 분석한 대상(질문에서 찾았거나 빼기를 반영해 넘겨받은 것)
  found        INTEGER NOT NULL DEFAULT 0,          -- 1: 대상을 질문에서 찾았다
  run_id       TEXT,                                -- 영향 분석 impact_runs.id(작업 공간 DB)
  request_id   TEXT,                                -- Witems: 맥에 보낸 impact_requests.id
  state        TEXT NOT NULL,                       -- finding | analyzing | mac | answering | done | failed
  answer_json  TEXT,                                -- 근거 확인을 거친 답(문장·근거 번호), AI 를 못 쓰면 이유만
  error        TEXT,                                -- failed: 화면에 보이는 한 줄
  created_at   TEXT NOT NULL,
  finished_at  TEXT
);
CREATE INDEX impact_turns_thread ON impact_turns(thread_id, created_at);
