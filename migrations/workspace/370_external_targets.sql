-- 외부 대상 키(추출기 12): 코드가 밖으로 보내는 대상의 이름을 한 가지 꼴로 남긴다. 함수 호출(Lambda invoke 등)에
-- 넘기는 배포 이름(`integration-x-${stage}-Post` → name:integration-x-*-post)은 via = 'invoke', HTTP 호출의
-- 주소(env 이름·호스트·기본 주소 상수의 낱말 → addr:…)는 via = 'http'. 변경 영향은 바뀐 코드 아래에서 쓰는 키를
-- 다른 저장소에서 같은 키로 쓰는 곳을 「다른 경로」로 묶는다.
CREATE TABLE external_targets (id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL, symbol INTEGER, line INTEGER,
  key TEXT NOT NULL, via TEXT NOT NULL);
CREATE INDEX external_targets_file ON external_targets(file_id);
CREATE INDEX external_targets_key ON external_targets(key);
