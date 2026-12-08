-- atlas:foreign_keys=off
-- 소스 종류에 Claude 경유 5종(jira-claude, confluence-claude, slack-claude, notion-claude, bitbucket-claude)을
-- 허용한다. CHECK 를 바꾸려고 표를 다시 만든다(SQLite 12단계). 자식 표(raw_items, snapshots,
-- history_cursors)의 REFERENCES sources(id) 는 이름으로 이어지므로 그대로 둔다.
CREATE TABLE sources_new (
  id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('git','bitbucket','github','jira','confluence','notion','slack',
    'jira-claude','confluence-claude','slack-claude','notion-claude','bitbucket-claude')),
  name TEXT NOT NULL, config_json TEXT NOT NULL,
  credential_id TEXT REFERENCES credentials(id), cursor TEXT, last_ok_at TEXT, last_error TEXT,
  enabled INTEGER NOT NULL DEFAULT 1);
INSERT INTO sources_new (id, workspace_id, kind, name, config_json, credential_id, cursor, last_ok_at, last_error, enabled)
  SELECT id, workspace_id, kind, name, config_json, credential_id, cursor, last_ok_at, last_error, enabled FROM sources;
DROP TABLE sources;
ALTER TABLE sources_new RENAME TO sources;
