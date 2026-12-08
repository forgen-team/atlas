-- 업무 영역 배정 근거(internal/graph areas): token(폴더·라우트 이름이 저장소 두 곳 이상에 있음) | route(API 경로 첫 마디)
-- | http(부르는·불리는 API 의 영역 다수결) | repo(저장소 이름) | pin(사람이 고름). 영역이 없으면 ''.
ALTER TABLE components ADD COLUMN area_basis TEXT NOT NULL DEFAULT '';
-- 사람이 고른 컴포넌트의 영역: graph 재실행이 덮어쓰지 않는다(컴포넌트 id 는 저장소·규칙 키의 해시라 재실행에도 같다).
CREATE TABLE area_pins (component_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, area_id TEXT NOT NULL, pinned_at TEXT NOT NULL);
