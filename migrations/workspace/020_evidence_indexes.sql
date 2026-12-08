-- S10 근거·등급·재고정: 재고정(근거 → 주장)과 카드 상세·연결 조회에 쓰는 색인.
CREATE INDEX evidence_source ON evidence(source_id, kind, state);
CREATE INDEX claim_evidence_evidence ON claim_evidence(evidence_id);
CREATE INDEX claims_card ON claims(card_id, ord);
CREATE INDEX recheck_events_claim ON recheck_events(claim_id, resolved_at);
CREATE INDEX links_from ON links(from_kind, from_id);
CREATE INDEX links_to ON links(to_kind, to_id);
CREATE INDEX reviews_target ON reviews(target_kind, target_id);
