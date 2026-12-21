-- 변경 기록(2026-12-17 오너: "기준으로 보는 브랜치에 변경이 있을 때마다 기록 … 기능 단위로 뭐가 바뀌었고,
-- 이걸로 인해 무엇들이 영향 받는지"). 맥 수집이 저장소(git 소스)마다 기준 브랜치의 새 커밋을 읽을 때 한 줄.
-- kind 'start' = 그 저장소·브랜치의 첫 기록(비교할 이전 기록 없음), 'change' = 이전 기록과 비교한 것.
-- features_json: 이 커밋의 기능 요약 [{id,name,files}] — 이 저장소 파일만(다음 기록이 비교한다).
-- diff_json: {added:[{id,name}], removed:[{id,name}], changed:[{id,name,files}]}.
-- impact_run_id: 이전 커밋..이 커밋 변경 영향(impact_runs) — 영향 받는 기능은 그 결과에서 본다.
-- 맥이 쓰고 사본으로 올라간다(서버는 쓰지 않아 fullsync keptTables 에 넣지 않는다).
CREATE TABLE base_changes (
  id TEXT PRIMARY KEY,
  source_id TEXT NOT NULL,
  repo TEXT NOT NULL,
  branch TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('start', 'change')),
  prev_commit TEXT,
  commit_sha TEXT NOT NULL,
  committed_at TEXT,
  snapshot_id TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  commit_count INTEGER NOT NULL DEFAULT 0,
  commits_json TEXT NOT NULL DEFAULT '[]',
  features_json TEXT NOT NULL DEFAULT '[]',
  diff_json TEXT NOT NULL DEFAULT '{}',
  affected INTEGER NOT NULL DEFAULT 0,
  impact_run_id TEXT,
  error TEXT
);
CREATE UNIQUE INDEX base_changes_snapshot ON base_changes(snapshot_id);
CREATE INDEX base_changes_source ON base_changes(source_id, recorded_at);
