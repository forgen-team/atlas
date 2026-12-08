-- S4·S5 추출기: 스냅샷별 추출 완료 기록(멱등·분석기 버전)과 그래프 조회용 색인.
CREATE TABLE extract_runs (snapshot_id TEXT PRIMARY KEY REFERENCES snapshots(id) ON DELETE CASCADE,
  version TEXT NOT NULL, finished_at TEXT NOT NULL, result_json TEXT NOT NULL);
CREATE INDEX symbols_file ON symbols(file_id, start_line);
CREATE INDEX symbols_name ON symbols(name);
CREATE INDEX edges_from_file ON edges(from_file, kind);
CREATE INDEX edges_to_file ON edges(to_file, kind);
CREATE INDEX edges_from_symbol ON edges(from_symbol);
CREATE INDEX edges_to_symbol ON edges(to_symbol);
CREATE INDEX edges_kind ON edges(kind);
CREATE INDEX routes_file ON routes(file_id);
CREATE INDEX http_calls_file ON http_calls(file_id);
CREATE INDEX db_tables_file ON db_tables(file_id);
CREATE INDEX unseen_snapshot ON unseen(snapshot_id, kind);
-- 호출이 거친 HTTP 클라이언트 인스턴스("<files.id>:<이름>", 직접 axios/fetch 는 NULL): FE→BE 대조에서 같은 경로가
-- 여러 백엔드에 있을 때 그 인스턴스가 주로 맞는 백엔드를 고르는 데 쓴다.
ALTER TABLE http_calls ADD COLUMN client TEXT;
