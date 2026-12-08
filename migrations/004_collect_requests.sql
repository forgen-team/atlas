-- 지금 모으기 요청(Witems 앱 모드, 2026-11-30). 오너가 화면에서 [지금 모으기]를 누르면 수집 구성의
-- 작업 공간마다 한 행이 생긴다. 맥 수집기가 5분마다 GET /v1/collect/requests 로 이것만 확인해 그 작업
-- 공간을 하루 규칙(--if-due) 없이 바로 돌리고, 단계(받음·수집·분석·올림)를 POST /v1/collect/report 의
-- stage 로 알리며, 끝나면 이 행을 지운다(끝난 결과는 collect_plan.run_json 에 남는다).
CREATE TABLE collect_requests (
  id           TEXT PRIMARY KEY,                -- 요청 id(ULID) — 맥이 단계를 알릴 때 그대로 돌려준다
  plan_id      TEXT NOT NULL UNIQUE,            -- collect_plan.id(작업 공간마다 하나)
  requested_at TEXT NOT NULL,
  stage        TEXT NOT NULL DEFAULT 'requested', -- requested | received | collect | analyze | upload
  stage_at     TEXT
);
