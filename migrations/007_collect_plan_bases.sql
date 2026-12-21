-- 저장소마다 기준 브랜치(2026-12-17 오너: "기준으로 보는 브랜치에 변경이 있을 때마다 기록").
-- {"<맥 저장소 절대경로>": "<브랜치>"} — 고른 저장소(repos_json)의 것만. 비면 지금 규칙(HEAD, 뒤처지면 origin).
-- 맥은 수집 대상(Target.repoBases)으로 받아 git 소스 설정 base 에 쓰고, 그 브랜치를 읽는다.
ALTER TABLE collect_plan ADD COLUMN repo_bases_json TEXT NOT NULL DEFAULT '{}';
