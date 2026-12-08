-- 맞는지 볼 것(재설계 atlas.md §9-5, 결정 14): 주장 성격 claims.form 과 자동 확인 상태.
-- form: fact(컴포넌트 사실) · quote(문구 인용) · test(테스트 이름) · rule(조건·값) · term(용어 짝).
-- 새 주장은 저장할 때 cards.ClassifyForm 이 정한다. 여기서는 이미 있는 주장을 같은 규칙으로 채운다
-- (internal/cards/form.go 와 같은 판정 — form_test 가 둘이 같은지 본다).
ALTER TABLE claims ADD COLUMN form TEXT NOT NULL DEFAULT 'rule';

UPDATE claims SET form = CASE
  WHEN (SELECT kind FROM cards WHERE cards.id = claims.card_id) = 'term' THEN 'term'
  WHEN text LIKE '테스트: %' THEN 'test'
  WHEN text LIKE '오류 문구: %' OR text LIKE '응답 문구: %' OR text LIKE '안내 문구: %' THEN 'quote'
  WHEN (SELECT kind FROM cards WHERE cards.id = claims.card_id) = 'system' AND (
    text LIKE '이 컴포넌트는 코드 파일 %' OR text LIKE '라우트 `%' OR text LIKE 'DB 표 `%' OR text LIKE 'HTTP 요청 `%'
    OR (text LIKE '`%' AND (text LIKE '%` 를 내보내고 다른 컴포넌트가 쓴다.' OR text LIKE '%` 를 내보낸다.'))) THEN 'fact'
  ELSE 'rule' END;

-- 자동 확인(코드로 확인됨): 사람이 판단할 내용이 없는 미확인 주장을 큐에서 뺀다. 근거가 바뀌면 재고정(reanchor)이
-- needs_recheck(근거 바뀜)로 돌려보낸다. fact 는 그래프가 코드에서 집계·추출한 문장이라 근거가 모두 코드면 확인,
-- quote·test 는 모든 근거에서 literal 이 다 찾아질 때(verify ok)만 확인.
UPDATE claims SET status = 'auto_confirmed'
WHERE status = 'unreviewed' AND EXISTS (SELECT 1 FROM claim_evidence ce WHERE ce.claim_id = claims.id) AND (
  (form = 'fact' AND NOT EXISTS (SELECT 1 FROM claim_evidence ce JOIN evidence e ON e.id = ce.evidence_id
    WHERE ce.claim_id = claims.id AND (e.kind != 'code_span' OR e.state = 'orphaned')))
  OR (form IN ('quote', 'test') AND NOT EXISTS (SELECT 1 FROM claim_evidence ce JOIN evidence e ON e.id = ce.evidence_id
    WHERE ce.claim_id = claims.id AND (COALESCE(json_extract(ce.verify_json, '$.ok'), 0) != 1 OR e.state = 'orphaned'))));

-- 카드 상태: 자동 확인은 사람 확인이 아니라 카드 상태를 confirmed 로 올리지 않는다(cards.cardStatus). 사람이 확인한 주장이
-- 있고 남은 것이 자동 확인·버림뿐이면 confirmed.
UPDATE cards SET status = 'confirmed'
WHERE status = 'unreviewed'
  AND EXISTS (SELECT 1 FROM claims c WHERE c.card_id = cards.id AND c.status = 'confirmed')
  AND NOT EXISTS (SELECT 1 FROM claims c WHERE c.card_id = cards.id AND c.status IN ('unreviewed', 'needs_recheck', 'orphaned', 'asked'));

CREATE INDEX claims_status_form ON claims (status, form);
