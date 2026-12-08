-- 맥 연결 토큰(수집기 토큰, Witems 앱 모드, 2026-11-27 — chiron 012 collector_tokens 와 같은 규칙).
-- 맥(`atlas collector`·`atlas publish`)이 `Authorization: Bearer atc_…` 로 /v1/collect/… 에만 올린다.
-- 토큰 값은 만든 때 한 번만 화면에 보이고, 여기에는 SHA-256(hex)만 둔다. 새로 만들면 이전 것은 폐기.
CREATE TABLE collector_tokens (
  id           TEXT PRIMARY KEY,
  token_hash   TEXT NOT NULL UNIQUE,
  created_at   TEXT NOT NULL,
  last_used_at TEXT,
  revoked_at   TEXT
);
