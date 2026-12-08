-- 수집 구성(Witems 앱 모드, 2026-11-27 설계 결정 — chiron targets 방식).
-- 오너가 Witems 화면에서 작업 공간을 만들고 작업 공간마다 저장소(맥이 보고한 로컬 경로)와
-- Jira·Confluence·Slack·Notion(-claude 종류의 설정 그대로)을 고른다. 맥 수집기가
-- GET /v1/collect/targets 로 받아 적용하고 POST /v1/collect/report 로 결과를 알린다.
-- 구성에서 빼면 이 행만 지운다(맥·서버의 작업 공간 데이터는 남고 맥은 더 돌리지 않는다).
CREATE TABLE collect_plan (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  name_key     TEXT NOT NULL UNIQUE,          -- 소문자 이름(같은 이름 두 개 금지)
  repos_json   TEXT NOT NULL DEFAULT '[]',    -- 맥의 절대 경로 목록
  sources_json TEXT NOT NULL DEFAULT '[]',    -- [{kind, config}]
  paused       INTEGER NOT NULL DEFAULT 0,    -- 1 = 맥이 적용·수집하지 않음(데이터는 그대로)
  workspace_id TEXT,                          -- 맥이 적용한 작업 공간 id(전체 사본도 이 id 로 온다)
  applied_json TEXT,                          -- 마지막 적용 결과
  run_json     TEXT,                          -- 마지막 수집·올리기 결과
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL
);
-- 맥이 보고한 저장소 목록(inventory)과 마지막 보고(report) 요약. 코드 내용은 없다.
CREATE TABLE collect_state (
  key        TEXT PRIMARY KEY,
  value_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
