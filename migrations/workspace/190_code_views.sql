-- 이어 보기 "최근 본 코드"(atlas.md §2-3·§3-1, internal/codeview): 코드 대상(/code/:kind/:id)을 연 기록.
-- 대상 하나에 한 줄(같은 대상을 다시 열면 이름·시각만 갱신), 개수 상한은 codeview.Record 가 오래된 것부터 지운다.
CREATE TABLE code_views (kind TEXT NOT NULL, target_id TEXT NOT NULL, name TEXT NOT NULL, viewed_at TEXT NOT NULL,
  PRIMARY KEY (kind, target_id));
CREATE INDEX code_views_viewed ON code_views(viewed_at);
