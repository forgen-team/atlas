-- atlas:foreign_keys=off
-- 소스 종류에 github-gh(토큰을 저장하지 않고 이 맥의 gh CLI 로그인으로 GitHub 을 읽는 종류)를 허용한다.
-- CHECK 를 바꾸려고 표를 다시 만든다(SQLite 12단계, 150 과 같은 방식). 자식 표의 REFERENCES sources(id) 는
-- 이름으로 이어지므로 그대로 둔다.
CREATE TABLE sources_new (
  id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('git','bitbucket','github','jira','confluence','notion','slack',
    'jira-claude','confluence-claude','slack-claude','notion-claude','bitbucket-claude','github-gh')),
  name TEXT NOT NULL, config_json TEXT NOT NULL,
  credential_id TEXT REFERENCES credentials(id), cursor TEXT, last_ok_at TEXT, last_error TEXT,
  enabled INTEGER NOT NULL DEFAULT 1);
INSERT INTO sources_new (id, workspace_id, kind, name, config_json, credential_id, cursor, last_ok_at, last_error, enabled)
  SELECT id, workspace_id, kind, name, config_json, credential_id, cursor, last_ok_at, last_error, enabled FROM sources;
DROP TABLE sources;
ALTER TABLE sources_new RENAME TO sources;
