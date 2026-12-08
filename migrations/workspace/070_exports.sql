-- S20 punisher 로 카드 보내기: exports.stale 은 atlas 가 원하는 상태(카드가 confirmed 가 아니면 1),
-- sent_stale 은 punisher 에 마지막으로 반영된 상태다. 둘이 다르면 stale 전파 작업이 PATCH 를 보낸다.
-- content_hash 는 마지막으로 보낸 앞/뒤·링크의 해시(같으면 다시 보내지 않음), last_error 는 마지막 실패.
ALTER TABLE exports ADD COLUMN sent_stale INTEGER NOT NULL DEFAULT 0;
ALTER TABLE exports ADD COLUMN content_hash TEXT;
ALTER TABLE exports ADD COLUMN last_error TEXT;
CREATE INDEX exports_pending ON exports(target) WHERE stale != sent_stale;
