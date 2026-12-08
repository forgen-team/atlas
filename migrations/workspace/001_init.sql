-- 작업 공간 DB(<DATA_DIR>/workspaces/<id>.db) 초기 스키마. 설계 §7 전체에서
-- workspaces 표만 뺐다(목록은 앱 DB atlas.db). workspace_id 열은 §7 과 맞추려고
-- 남기되, 파일 하나가 작업 공간 하나라서 workspaces 를 참조하는 FK 는 없다.
-- 시각 = UTC ISO 텍스트, id = ULID 텍스트, JSON = 텍스트.
-- §7 과 다른 점: jobs 에 input_json·result_json 열 추가(작업 입력·결과 보관).

-- 소스·자격증명·커서
CREATE TABLE credentials (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, label TEXT NOT NULL,
  storage TEXT NOT NULL CHECK (storage IN ('keychain','file_sealed','env')),
  ref TEXT NOT NULL,
  scopes_json TEXT, created_at TEXT NOT NULL, verified_at TEXT);
CREATE TABLE sources (
  id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('git','bitbucket','github','jira','confluence','notion','slack')),
  name TEXT NOT NULL, config_json TEXT NOT NULL,
  credential_id TEXT REFERENCES credentials(id), cursor TEXT, last_ok_at TEXT, last_error TEXT,
  enabled INTEGER NOT NULL DEFAULT 1);

-- 원본(마스킹 후)
CREATE TABLE raw_items (
  id TEXT PRIMARY KEY, source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  external_id TEXT NOT NULL, parent_external_id TEXT, url TEXT,
  author TEXT, created_at TEXT, updated_at TEXT, version TEXT,
  title TEXT, body TEXT NOT NULL, meta_json TEXT NOT NULL DEFAULT '{}',
  body_hash TEXT NOT NULL, redaction_count INTEGER NOT NULL DEFAULT 0,
  UNIQUE (source_id, kind, external_id));
CREATE VIRTUAL TABLE raw_items_fts USING fts5(title, body, content='raw_items', content_rowid='rowid', tokenize='trigram');

-- 코드 스냅샷·IR
CREATE TABLE snapshots (id TEXT PRIMARY KEY, source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
  commit_sha TEXT NOT NULL, committed_at TEXT, taken_at TEXT NOT NULL, analyzer_version TEXT NOT NULL,
  submodules_json TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL, UNIQUE (source_id, commit_sha, analyzer_version));
CREATE TABLE files (id INTEGER PRIMARY KEY, snapshot_id TEXT NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  path TEXT NOT NULL, lang TEXT, lines INTEGER, content_hash TEXT NOT NULL, excluded_reason TEXT, UNIQUE (snapshot_id, path));
CREATE INDEX files_content_hash ON files(content_hash);
CREATE TABLE file_blobs (content_hash TEXT PRIMARY KEY, content TEXT NOT NULL);
-- 스냅샷 최신분만. rowid = files.id.
CREATE VIRTUAL TABLE code_fts USING fts5(path, content, tokenize='trigram');
CREATE TABLE symbols (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  kind TEXT NOT NULL, name TEXT NOT NULL, symbol_path TEXT NOT NULL, start_line INTEGER, end_line INTEGER,
  exported INTEGER NOT NULL DEFAULT 0, span_hash TEXT NOT NULL, complexity INTEGER);
CREATE INDEX symbols_path ON symbols(symbol_path);
CREATE TABLE edges (id INTEGER PRIMARY KEY, snapshot_group TEXT NOT NULL,
  from_symbol INTEGER, from_file INTEGER, to_symbol INTEGER, to_file INTEGER,
  kind TEXT NOT NULL CHECK (kind IN ('import','call_resolved','call_name_only','http','submodule','db','route')),
  certainty TEXT NOT NULL CHECK (certainty IN ('static','string_match','name_only','scip')),
  site_line INTEGER, detail_json TEXT);
CREATE TABLE routes (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, method TEXT, path_pattern TEXT NOT NULL, handler_symbol INTEGER, framework TEXT);
CREATE TABLE http_calls (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, method TEXT, url_pattern TEXT NOT NULL, symbol INTEGER, line INTEGER);
CREATE TABLE db_tables (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, name TEXT NOT NULL, columns_json TEXT NOT NULL, line INTEGER);
CREATE TABLE unseen (id INTEGER PRIMARY KEY, snapshot_id TEXT NOT NULL, file_id INTEGER, line INTEGER, kind TEXT NOT NULL, note TEXT);
CREATE TABLE components (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, area_id TEXT, name TEXT NOT NULL, rule TEXT NOT NULL, paths_json TEXT NOT NULL);
CREATE TABLE component_files (component_id TEXT NOT NULL REFERENCES components(id) ON DELETE CASCADE, source_id TEXT NOT NULL, path_prefix TEXT NOT NULL);
CREATE TABLE areas (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, name TEXT NOT NULL, confirmed INTEGER NOT NULL DEFAULT 0);

-- 이력
CREATE TABLE commits (sha TEXT NOT NULL, source_id TEXT NOT NULL, author_identity TEXT, authored_at TEXT NOT NULL,
  message TEXT NOT NULL, is_merge INTEGER NOT NULL, files_changed INTEGER NOT NULL, PRIMARY KEY (source_id, sha));
CREATE TABLE commit_files (source_id TEXT NOT NULL, sha TEXT NOT NULL, path TEXT NOT NULL, added INTEGER, deleted INTEGER, PRIMARY KEY (source_id, sha, path));
CREATE TABLE identities (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, display_name TEXT NOT NULL, confirmed INTEGER NOT NULL DEFAULT 0);
CREATE TABLE identity_aliases (identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE, system TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY (system, value));
CREATE TABLE metrics (id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL, subject_kind TEXT NOT NULL, subject_id TEXT NOT NULL,
  name TEXT NOT NULL, value REAL NOT NULL, window TEXT NOT NULL, params_json TEXT NOT NULL, computed_at TEXT NOT NULL, snapshot_group TEXT NOT NULL);
CREATE TABLE couplings (workspace_id TEXT NOT NULL, a_path TEXT NOT NULL, b_path TEXT NOT NULL, support INTEGER NOT NULL, confidence REAL NOT NULL, window TEXT NOT NULL, PRIMARY KEY (workspace_id, a_path, b_path, window));

-- 후보·카드·주장·근거
CREATE TABLE policy_candidates (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, snapshot_group TEXT NOT NULL,
  signals_json TEXT NOT NULL, primary_symbol INTEGER, score REAL NOT NULL, input_hash TEXT NOT NULL, state TEXT NOT NULL);
CREATE TABLE cards (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('system','policy','decision','person','risk','term','tacit','question')),
  title TEXT NOT NULL, area_id TEXT, body_json TEXT NOT NULL, grade TEXT NOT NULL CHECK (grade IN ('code','doc','inferred','unknown')),
  status TEXT NOT NULL CHECK (status IN ('unreviewed','confirmed','rejected','asked','needs_recheck','orphaned')),
  conflict INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL CHECK (origin IN ('extracted','narrated','human')),
  candidate_id TEXT, snapshot_group TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, archived_at TEXT);
CREATE VIRTUAL TABLE cards_fts USING fts5(title, body, content='', tokenize='trigram');
CREATE TABLE claims (id TEXT PRIMARY KEY, card_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE, ord INTEGER NOT NULL,
  text TEXT NOT NULL, grade TEXT NOT NULL, status TEXT NOT NULL, unseen TEXT);
CREATE TABLE evidence (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, kind TEXT NOT NULL, source_id TEXT,
  locator_json TEXT NOT NULL, quote TEXT NOT NULL, span_hash TEXT, symbol_path TEXT, content_version TEXT NOT NULL,
  derived_from TEXT NOT NULL, captured_at TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'live' CHECK (state IN ('live','moved','changed','orphaned')));
CREATE TABLE claim_evidence (claim_id TEXT NOT NULL REFERENCES claims(id) ON DELETE CASCADE, evidence_id TEXT NOT NULL REFERENCES evidence(id),
  verify_json TEXT NOT NULL, PRIMARY KEY (claim_id, evidence_id));
CREATE TABLE links (id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL, from_kind TEXT NOT NULL, from_id TEXT NOT NULL,
  to_kind TEXT NOT NULL, to_id TEXT NOT NULL, rel TEXT NOT NULL, method TEXT NOT NULL, evidence_id TEXT);
CREATE TABLE reviews (id INTEGER PRIMARY KEY, target_kind TEXT NOT NULL CHECK (target_kind IN ('card','claim')), target_id TEXT NOT NULL,
  verdict TEXT NOT NULL CHECK (verdict IN ('confirmed','rejected','asked','unsure')), note TEXT, at TEXT NOT NULL,
  snapshot_group TEXT NOT NULL);
CREATE TABLE recheck_events (id INTEGER PRIMARY KEY, claim_id TEXT NOT NULL, evidence_id TEXT NOT NULL, reason TEXT NOT NULL,
  before_ref TEXT, after_ref TEXT, diff TEXT, created_at TEXT NOT NULL, resolved_at TEXT);

-- 질의·영향·학습·평가
CREATE TABLE ask_threads (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, title TEXT, created_at TEXT NOT NULL);
CREATE TABLE ask_turns (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL REFERENCES ask_threads(id) ON DELETE CASCADE,
  question TEXT NOT NULL, prediction TEXT, pack_json TEXT NOT NULL, answer_json TEXT, llm_call_id TEXT, created_at TEXT NOT NULL);
CREATE TABLE impact_runs (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, input_json TEXT NOT NULL, prediction TEXT,
  graph_json TEXT NOT NULL, summary_json TEXT, created_at TEXT NOT NULL);
CREATE TABLE learning_events (id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL, kind TEXT NOT NULL,
  ref_id TEXT NOT NULL, payload_json TEXT NOT NULL, at TEXT NOT NULL);
CREATE TABLE exports (card_id TEXT PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE, target TEXT NOT NULL, remote_id TEXT, exported_at TEXT NOT NULL, stale INTEGER NOT NULL DEFAULT 0);
CREATE TABLE eval_items (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, type TEXT NOT NULL, question TEXT NOT NULL,
  expected TEXT NOT NULL, expected_refs_json TEXT NOT NULL, answerable INTEGER NOT NULL);
CREATE TABLE eval_runs (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, config_json TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT);
CREATE TABLE eval_results (run_id TEXT NOT NULL, item_id TEXT NOT NULL, turn_id TEXT NOT NULL, correctness TEXT, usefulness INTEGER,
  evidence_judgments_json TEXT, honest_unknown INTEGER, PRIMARY KEY (run_id, item_id));

-- LLM·외부 전송·작업
CREATE TABLE llm_calls (id TEXT PRIMARY KEY, point TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL,
  input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER, cost_usd REAL, ok INTEGER NOT NULL, error TEXT, at TEXT NOT NULL);
CREATE TABLE egress_log (id INTEGER PRIMARY KEY, llm_call_id TEXT NOT NULL REFERENCES llm_calls(id), destination TEXT NOT NULL,
  evidence_ids_json TEXT NOT NULL, bytes INTEGER NOT NULL, redactions_json TEXT NOT NULL, payload_sha256 TEXT NOT NULL, at TEXT NOT NULL);
CREATE TABLE llm_outputs (llm_call_id TEXT PRIMARY KEY, raw TEXT NOT NULL, verify_log_json TEXT NOT NULL);
CREATE TABLE jobs (id TEXT PRIMARY KEY, kind TEXT NOT NULL, workspace_id TEXT, input_hash TEXT, state TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0, last_error TEXT, created_at TEXT NOT NULL, started_at TEXT, finished_at TEXT,
  input_json TEXT NOT NULL DEFAULT '{}', result_json TEXT);
CREATE INDEX jobs_state ON jobs(state, created_at);
CREATE INDEX jobs_input ON jobs(kind, input_hash);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
