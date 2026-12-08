-- 업무 말 요약(재설계 atlas.md §9-5): 카드 제목의 코드 식 대신 쓰는 한 문장. 서술 파이프라인이 근거와 함께 채운다.
-- 비어 있으면 같은 카드의 오류 문구 → 제목 순으로 대신 쓴다(internal/review headline).
ALTER TABLE cards ADD COLUMN summary TEXT NOT NULL DEFAULT '';
