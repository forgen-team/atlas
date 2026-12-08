-- S7 이력 분석(internal/history): 소스별 수집 커서와 조회용 색인.
-- history_cursors: 마지막으로 처리한 HEAD 와 수집 시작 시각(since, '' = 전체), 기간 설정(months, 0 = 전체).
CREATE TABLE history_cursors (source_id TEXT PRIMARY KEY REFERENCES sources(id) ON DELETE CASCADE,
  last_sha TEXT NOT NULL, since TEXT NOT NULL, months INTEGER NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX commits_author ON commits(author_identity);
CREATE INDEX identity_aliases_identity ON identity_aliases(identity_id);
CREATE INDEX metrics_subject ON metrics(subject_id, name, window);
CREATE INDEX metrics_name ON metrics(name, window, value);
CREATE INDEX couplings_b ON couplings(b_path, window);
