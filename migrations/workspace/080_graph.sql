-- S6 그래프·컴포넌트 묶기(internal/graph): 컴포넌트는 다시 만들 수 있는 분석 결과이고 id 는 (소스, 규칙 키)의
-- 해시라 재실행해도 같다. detail_json 은 실행 시점에 계산한 상세(진입점·라우트·표·사람·위험·보지 못한 것).
ALTER TABLE components ADD COLUMN source_id TEXT;
ALTER TABLE components ADD COLUMN kind TEXT NOT NULL DEFAULT 'dir';      -- dir | route | rest | submodule
ALTER TABLE components ADD COLUMN files INTEGER NOT NULL DEFAULT 0;
ALTER TABLE components ADD COLUMN lines INTEGER NOT NULL DEFAULT 0;
ALTER TABLE components ADD COLUMN cohesion REAL;                         -- 내부 import / 같은 저장소로 가는 import
ALTER TABLE components ADD COLUMN detail_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE components ADD COLUMN snapshot_group TEXT NOT NULL DEFAULT '';
CREATE INDEX components_workspace ON components(workspace_id, source_id);
CREATE INDEX components_area ON components(area_id);
CREATE INDEX component_files_component ON component_files(component_id);
-- 영역 후보: rule 은 묶은 근거(예: "token:payment FE 2·BE 1, http 12"), 사람 확정(confirmed=1)은 재실행에서 지우지 않는다.
ALTER TABLE areas ADD COLUMN rule TEXT NOT NULL DEFAULT '';
-- 파일 엣지를 컴포넌트로 올린 것: (보내는 쪽, 받는 쪽, 종류, 확실성)별 개수.
CREATE TABLE component_edges (workspace_id TEXT NOT NULL, from_id TEXT NOT NULL, to_id TEXT NOT NULL,
  kind TEXT NOT NULL, certainty TEXT NOT NULL, count INTEGER NOT NULL, PRIMARY KEY (from_id, to_id, kind, certainty));
CREATE INDEX component_edges_to ON component_edges(to_id);
-- 마지막 graph 실행(작업 공간당 한 줄): 기준 스냅샷 묶음과 결과 요약.
CREATE TABLE graph_runs (workspace_id TEXT PRIMARY KEY, snapshot_group TEXT NOT NULL, finished_at TEXT NOT NULL, result_json TEXT NOT NULL);
