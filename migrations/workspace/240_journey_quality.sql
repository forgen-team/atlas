-- 사용자 여정 품질(atlas.md §3-7-5): 사람이 읽는 화면·행동 이름, 화면 행동(버튼 → 처리 함수), 갈래 조건.
-- 추출기(internal/extract, Version 5)가 스냅샷마다 지우고 다시 쓴다. 추가만 — 기존 표·열은 그대로.

-- 클라이언트 라우트의 사람이 쓴 이름: meta.title(또는 meta.label), 한글 등 사람이 쓴 글자인 name. NULL = 없음.
ALTER TABLE routes ADD COLUMN title TEXT;

-- 화면 이름 재료: kind = menu(메뉴 배열의 label/title + 경로, grp = 위 묶음 이름) | heading(화면 파일 템플릿의 <h1>·<title> 글자).
CREATE TABLE ui_labels (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, kind TEXT NOT NULL, path TEXT, label TEXT NOT NULL, grp TEXT, line INTEGER);
CREATE INDEX ui_labels_file ON ui_labels(file_id);

-- 화면 행동: 템플릿 @click·v-on:click·@submit / JSX onClick·onPress·onSubmit 과 버튼 글자.
-- handler = 처리 식의 함수 이름(없으면 NULL), symbol = 그 함수 심볼(bound = name) 또는 JSX 를 감싼 심볼(bound = owner).
CREATE TABLE ui_actions (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, line INTEGER NOT NULL, event TEXT NOT NULL,
  handler TEXT, symbol INTEGER, bound TEXT, label TEXT);
CREATE INDEX ui_actions_file ON ui_actions(file_id);

-- 갈래 조건: 함수 안 if(guard = 참이면 return·throw 로 끝남)·switch 의 조건 글과 줄.
CREATE TABLE branch_points (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, symbol INTEGER, line INTEGER NOT NULL, kind TEXT NOT NULL, cond TEXT NOT NULL);
CREATE INDEX branch_points_symbol ON branch_points(symbol);
CREATE INDEX branch_points_file ON branch_points(file_id);
