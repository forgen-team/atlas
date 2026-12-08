-- 같은 입력으로 잇달아 실패한 횟수(사용자 여정 설명 L9 의 자동 생성 재시도 상한, atlas.md §3-7-5).
-- 성공하거나 입력 해시가 바뀌면 0 부터 다시 센다. 추가만: 기존 행은 0.
ALTER TABLE narrate_outputs ADD COLUMN fail_count INTEGER NOT NULL DEFAULT 0;
