-- S16 질문·대화: 대화 목록(최근 순)·대화 안 질문 순서·예측 기록 조회용 색인과, 답을 카드로 저장한 기록(한 번만 저장).
CREATE INDEX ask_threads_ws ON ask_threads(workspace_id, created_at);
CREATE INDEX ask_turns_thread ON ask_turns(thread_id, created_at);
CREATE INDEX learning_events_ref ON learning_events(kind, ref_id);
ALTER TABLE ask_turns ADD COLUMN card_id TEXT;
