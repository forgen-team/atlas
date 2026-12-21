-- 코드 조각 임베딩(질문 → 출발점 찾기의 보조, internal/embed). 맥 수집이 추출 뒤 바뀐 심볼만
-- 만들고 사본으로 올라간다(서버는 쓰지 않아 fullsync keptTables 에 넣지 않는다).
-- 키는 내용 기반: 재추출 때 symbols 행이 지워지고 새 id 로 다시 들어가므로 symbols.id 에 걸지 않는다.
-- model 은 모델 이름과 조각 형식 버전(embed.Version)을 합친 것 — 바뀌면 다시 만든다.
-- vec: 정규화한 벡터를 int8 로(값 = round(x / scale)), scale = max|x| / 127.
CREATE TABLE symbol_embeddings (
  source_id TEXT NOT NULL,
  symbol_path TEXT NOT NULL,
  span_hash TEXT NOT NULL,
  model TEXT NOT NULL,
  dim INTEGER NOT NULL,
  scale REAL NOT NULL,
  vec BLOB NOT NULL,
  PRIMARY KEY (source_id, symbol_path, span_hash, model)
);
