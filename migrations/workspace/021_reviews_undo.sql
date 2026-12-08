-- atlas:foreign_keys=off
-- 확인 취소(verdict undo): reviews.verdict 에 'undo' 를 넣고, 판정 직전 상태(from_status)를
-- 남겨 되돌릴 때 그 상태로 돌아가게 한다. CHECK 를 바꾸려고 표를 다시 만든다(SQLite 12단계).
CREATE TABLE reviews_new (id INTEGER PRIMARY KEY, target_kind TEXT NOT NULL CHECK (target_kind IN ('card','claim')), target_id TEXT NOT NULL,
  verdict TEXT NOT NULL CHECK (verdict IN ('confirmed','rejected','asked','unsure','undo')), note TEXT, at TEXT NOT NULL,
  snapshot_group TEXT NOT NULL, from_status TEXT);
INSERT INTO reviews_new (id, target_kind, target_id, verdict, note, at, snapshot_group)
  SELECT id, target_kind, target_id, verdict, note, at, snapshot_group FROM reviews;
DROP TABLE reviews;
ALTER TABLE reviews_new RENAME TO reviews;
CREATE INDEX reviews_target ON reviews(target_kind, target_id);
