-- S15 서술 파이프라인(internal/narrate): 지점(L1~L5·L8)·대상마다 마지막 서술 결과 한 줄.
-- input_hash(프롬프트 버전·모델·근거 묶음)가 같으면 LLM 을 다시 부르지 않고, 카드에서 주장이 사라졌으면
-- result_json(검증을 통과한 출력)으로 다시 붙인다. claim_ids·question_ids 는 이 서술이 만든 주장·질문 카드
-- (다음 실행에서 확인 안 된 것만 바꾸고 확인한 것은 남긴다). call_ids 는 이 대상에 쓴 llm_calls(재시도 포함).
CREATE TABLE narrate_outputs (
  point TEXT NOT NULL, target_id TEXT NOT NULL,
  input_hash TEXT NOT NULL, model TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('done','failed')),
  card_id TEXT, claim_ids_json TEXT NOT NULL DEFAULT '[]', question_ids_json TEXT NOT NULL DEFAULT '[]',
  result_json TEXT NOT NULL DEFAULT '{}', call_ids_json TEXT NOT NULL DEFAULT '[]',
  kept INTEGER NOT NULL DEFAULT 0, dropped INTEGER NOT NULL DEFAULT 0, unknowns INTEGER NOT NULL DEFAULT 0,
  error TEXT, updated_at TEXT NOT NULL,
  PRIMARY KEY (point, target_id));
CREATE INDEX narrate_outputs_card ON narrate_outputs(card_id);
-- L1 걸러내기 결과: PR·이슈·Slack 스레드마다 결정·정책 포함 여부와 주제. L3 은 has_decision = 1 인 PR 만 서술한다.
CREATE TABLE narrate_flags (item_id TEXT PRIMARY KEY REFERENCES raw_items(id) ON DELETE CASCADE,
  has_decision INTEGER NOT NULL, has_policy INTEGER NOT NULL, topics_json TEXT NOT NULL DEFAULT '[]', updated_at TEXT NOT NULL);
CREATE INDEX narrate_flags_decision ON narrate_flags(has_decision);
