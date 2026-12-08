-- 제품 지도·영역 정하기(재설계 atlas.md §8-5·§8-7, 결정 18): 업무 영역의 역할 한 줄, 띠, 하루 업무 순서.
-- band: '' 아직 안 정함 | core 핵심 흐름 줄(고객 주문이 들어와 나가기까지의 하루) | support 돕는 일 | foundation 공통 기반(업무 영역 아님).
-- ord: core 안의 순서(1부터, 그 밖은 0). 사람이 셋 중 하나라도 고치면 영역이 확정된다(confirmed = 1) —
-- 확정 전 영역은 graph 재실행이 지우고 다시 만드므로(internal/graph/store.go) 이 값을 지키려면 확정이 필요하다.
-- AI 초안(L10 업무 영역 초안)은 여기에 쓰지 않고 narrate_outputs 에 둔다 — 사람이 영역 정하기에서 확정할 때만 이 열이 바뀐다.
ALTER TABLE areas ADD COLUMN role TEXT NOT NULL DEFAULT '';
ALTER TABLE areas ADD COLUMN band TEXT NOT NULL DEFAULT '';
ALTER TABLE areas ADD COLUMN ord INTEGER NOT NULL DEFAULT 0;
