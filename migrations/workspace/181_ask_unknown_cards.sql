-- 묻기 답의 "모름" 하나를 물어볼 것(질문 카드)에 넣은 기록(재설계 §2-6):
-- turn_id 의 answer.unknowns[idx] → 질문 카드 card_id. 같은 모름을 두 번 넣지
-- 않고, 화면이 "물어볼 것에 넣음"을 보인다. 추가만(표).
CREATE TABLE ask_unknown_cards (turn_id TEXT NOT NULL REFERENCES ask_turns(id) ON DELETE CASCADE, idx INTEGER NOT NULL,
  card_id TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (turn_id, idx));
