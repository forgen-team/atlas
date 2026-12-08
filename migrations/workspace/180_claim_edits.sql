-- 고쳐서 승인(재설계 §2-5, 정책 23 §4): 사람이 고친 주장 문장의 이력. 고칠 때
-- claims.text 를 새 문장으로 바꾸고 원래 문장(before_text)을 여기 남긴다.
-- review_id 는 그 승인 판정(reviews.id) — 그 판정을 되돌리면(undo) 원래 문장으로
-- 돌아가고 undone_at 이 찍힌다. 추가만(표·색인).
CREATE TABLE claim_edits (id INTEGER PRIMARY KEY, claim_id TEXT NOT NULL REFERENCES claims(id) ON DELETE CASCADE,
  review_id INTEGER NOT NULL, before_text TEXT NOT NULL, after_text TEXT NOT NULL, at TEXT NOT NULL, undone_at TEXT);
CREATE INDEX claim_edits_claim ON claim_edits (claim_id);
