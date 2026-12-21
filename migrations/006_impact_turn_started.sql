-- 변경 영향 차례의 일 시작 시각(2026-12-14). [다시 시도]는 차례를 제자리에서 다시 돌린다: 대화 안 자리
-- (created_at)는 그대로 두고, 이 칸만 지금으로 바꾼다. 끊긴 차례(서버가 멈춤) 판정과 동시 [다시 시도] 막기
-- (읽은 값과 같을 때만 바꾸는 조건부 UPDATE)가 이 칸을 본다. NULL 이면 created_at 과 같다(이전 행).
ALTER TABLE impact_turns ADD COLUMN started_at TEXT;
