-- S17 영향 분석: 실행 상태(긴 분석은 jobs 로 — 응답 60초 한계)와 목록 조회 색인.
-- learning_events(kind, ref_id) 색인은 110_ask.sql 이 만든다(같은 이름을 다시 만들면 충돌).
ALTER TABLE impact_runs ADD COLUMN state TEXT NOT NULL DEFAULT 'done';
ALTER TABLE impact_runs ADD COLUMN error TEXT;
ALTER TABLE impact_runs ADD COLUMN finished_at TEXT;
CREATE INDEX impact_runs_created ON impact_runs(workspace_id, created_at);
