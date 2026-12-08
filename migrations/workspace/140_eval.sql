-- S21 평가: 골든 세트 문항(영향 문항의 바꿀 곳·깨지는 곳, 메모, 시각), 실행 상태,
-- 문항별 결과(실행 당시 문항 사본·자동 사실·반복 실행 turn·영향 실행·사람 판정).
ALTER TABLE eval_items ADD COLUMN change_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE eval_items ADD COLUMN breaks_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE eval_items ADD COLUMN note TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_items ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_items ADD COLUMN updated_at TEXT NOT NULL DEFAULT '';
CREATE INDEX eval_items_ws ON eval_items(workspace_id, created_at);

ALTER TABLE eval_runs ADD COLUMN state TEXT NOT NULL DEFAULT 'done';
ALTER TABLE eval_runs ADD COLUMN error TEXT;
CREATE INDEX eval_runs_ws ON eval_runs(workspace_id, started_at);

ALTER TABLE eval_results ADD COLUMN ord INTEGER NOT NULL DEFAULT 0;
ALTER TABLE eval_results ADD COLUMN item_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE eval_results ADD COLUMN facts_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE eval_results ADD COLUMN turn2_id TEXT;
ALTER TABLE eval_results ADD COLUMN impact_run_id TEXT;
ALTER TABLE eval_results ADD COLUMN error TEXT;
ALTER TABLE eval_results ADD COLUMN said_unknown INTEGER;
ALTER TABLE eval_results ADD COLUMN claim_judgments_json TEXT;
ALTER TABLE eval_results ADD COLUMN note TEXT;
ALTER TABLE eval_results ADD COLUMN judged_at TEXT;
