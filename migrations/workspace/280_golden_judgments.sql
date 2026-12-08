-- 골든 세트 사람 판정(판정 큐): 하네스가 뽑은 표본(정책 후보·영향 결과 파일·평가 답) 하나에
-- 사람의 판정(승인 confirmed · 버림 rejected · 모르겠음 unsure)과 짧은 메모를 남긴다.
-- ref_json 은 id·위치만(저장소 이름·경로·줄·심볼 경로·실행 id) — 회사 코드 원문은 넣지 않는다.
-- prev_json 은 바로 앞 판정(되돌리기 한 단계), origin 은 이 작업 공간에서 한 판정(local)인지 가져온 것(import)인지.
CREATE TABLE golden_judgments (
  workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('policy','impact','answer')),
  target_key TEXT NOT NULL,
  ref_json TEXT NOT NULL DEFAULT '{}',
  verdict TEXT NOT NULL CHECK (verdict IN ('confirmed','rejected','unsure')),
  note TEXT NOT NULL DEFAULT '',
  origin TEXT NOT NULL DEFAULT 'local' CHECK (origin IN ('local','import')),
  judged_at TEXT NOT NULL,
  prev_json TEXT,
  PRIMARY KEY (workspace_id, kind, target_key));
