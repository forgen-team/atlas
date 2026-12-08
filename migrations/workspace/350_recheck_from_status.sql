-- 규칙 바뀜 주간 요약(internal/review/digest.go): 근거가 바뀐 때 주장이 어떤 상태였는지(사람이 확정 confirmed ·
-- 자동 확인 auto_confirmed · 이미 근거 바뀜 needs_recheck)를 사건에 남긴다. 이 열이 생기기 전 사건은 NULL 이고,
-- 요약은 사유(reason)로 대신 판단한다. 주 단위로 created_at 범위를 읽으므로 색인을 더한다.
ALTER TABLE recheck_events ADD COLUMN from_status TEXT;
CREATE INDEX recheck_events_created ON recheck_events (created_at);
-- 바꾼 커밋 찾기(근거 파일을 건드린 가장 최근 커밋): 소스·경로로 commit_files 를 찾는다.
CREATE INDEX commit_files_path ON commit_files (source_id, path);
