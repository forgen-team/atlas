-- 사람이 영역을 고정하기 전 그래프가 준 영역·근거(internal/graph area_edit): 고정을 풀면 다음 graph 실행을 기다리지 않고
-- 이 값으로 되돌린다(그 영역이 그새 없어졌으면 영역 없음). 이미 고정된 컴포넌트를 다른 영역으로 옮겨도 처음 값을 둔다.
ALTER TABLE area_pins ADD COLUMN prev_area_id TEXT NOT NULL DEFAULT '';
ALTER TABLE area_pins ADD COLUMN prev_area_basis TEXT NOT NULL DEFAULT '';
