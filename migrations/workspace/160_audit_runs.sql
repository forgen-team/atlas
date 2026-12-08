-- 자동 점검(audit): 실행마다 지표 묶음(metrics_json: 지표별 값·분모·표본·측정 조건)과
-- 입력 값(params_json: 표본 수·시드·기간)을 남긴다. 매일 돌려 회차끼리 비교한다.
CREATE TABLE audit_runs (
  id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('queued','running','done','failed')), error TEXT,
  trigger TEXT NOT NULL DEFAULT 'manual',
  started_at TEXT NOT NULL, finished_at TEXT,
  params_json TEXT NOT NULL, metrics_json TEXT);
CREATE INDEX audit_runs_ws ON audit_runs(workspace_id, started_at);
