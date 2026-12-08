-- 앱 수준 메타 정보. 작업 공간(회사)마다 DB 파일이 따로이므로(설계 D7),
-- 이 파일(atlas.db)에는 작업 공간 목록만 둔다. 소스·카드·그래프 같은 표는
-- 작업 공간 DB 쪽 마이그레이션에서 이후 세션(S3~)에 추가한다.
-- 시각 = UTC ISO 텍스트, id = ULID 텍스트.
CREATE TABLE workspaces (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  db_file    TEXT NOT NULL UNIQUE,   -- 데이터 폴더 안의 파일 이름(경로 아님)
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
