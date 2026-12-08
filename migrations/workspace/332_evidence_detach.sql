-- 근거 떼기(재설계 atlas.md §9-5): 주장은 남기고 근거 하나만 뗀다. 뗀 연결은 claim_evidence 에서 빼 여기 두고,
-- 되돌리면(undone_at) 같은 verify_json 으로 다시 붙인다. 떼면 그 근거로 생긴 근거 어긋남이 풀린다.
CREATE TABLE claim_evidence_detached (id INTEGER PRIMARY KEY, claim_id TEXT NOT NULL REFERENCES claims(id) ON DELETE CASCADE,
  evidence_id TEXT NOT NULL, verify_json TEXT NOT NULL, detached_at TEXT NOT NULL, undone_at TEXT);
CREATE INDEX claim_evidence_detached_claim ON claim_evidence_detached (claim_id, evidence_id);
