-- S9 정책 후보: 후보마다 안정 키(멱등·사라짐 감지), 종류(policy·term·question), 표시용 제목·위치, 점수 내역, 문서 대조 결과,
-- 만든 카드. 후보가 바뀌거나 사라지거나 돌아오면 policy_events 에 남긴다(설계 §4.5 4 "후보 변화").
ALTER TABLE policy_candidates ADD COLUMN kind TEXT NOT NULL DEFAULT 'policy';
ALTER TABLE policy_candidates ADD COLUMN cand_key TEXT NOT NULL DEFAULT '';
ALTER TABLE policy_candidates ADD COLUMN title TEXT NOT NULL DEFAULT '';
ALTER TABLE policy_candidates ADD COLUMN source TEXT;
ALTER TABLE policy_candidates ADD COLUMN path TEXT;
ALTER TABLE policy_candidates ADD COLUMN symbol_path TEXT;
ALTER TABLE policy_candidates ADD COLUMN score_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE policy_candidates ADD COLUMN docs_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE policy_candidates ADD COLUMN card_id TEXT;
ALTER TABLE policy_candidates ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
ALTER TABLE policy_candidates ADD COLUMN updated_at TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX policy_candidates_key ON policy_candidates(workspace_id, kind, cand_key);
CREATE INDEX policy_candidates_rank ON policy_candidates(workspace_id, kind, state, score DESC);
CREATE INDEX policy_candidates_card ON policy_candidates(card_id);
CREATE TABLE policy_events (id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL, candidate_id TEXT NOT NULL, card_id TEXT,
  kind TEXT NOT NULL CHECK (kind IN ('appeared','changed','gone','returned')), detail_json TEXT NOT NULL DEFAULT '{}',
  snapshot_group TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX policy_events_candidate ON policy_events(candidate_id, id);
CREATE INDEX policy_events_card ON policy_events(card_id, id);
