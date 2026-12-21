-- 테스트 HTTP 호출(추출기 10): 테스트가 시험하는 앱에 직접 보내는 요청(app.inject({ method, url }), supertest
-- request(app).post(url))을 http_calls 에 test = 1 로 남긴다. 앱 호출 그래프(http 간선)·기능 사슬·라우트 사용자 수에는
-- 섞이지 않게, 라우트와의 대조는 http 간선이 아닌 test_http_links 에 따로 둔다(LinkWorkspace 가 매번 다시 만든다).
-- 변경 영향은 이 표로 "시드 라우트를 HTTP 로 직접 부르는 테스트"를 찾는다.
ALTER TABLE http_calls ADD COLUMN test INTEGER NOT NULL DEFAULT 0;
CREATE TABLE test_http_links (call_id INTEGER NOT NULL, route_id INTEGER NOT NULL, detail_json TEXT,
  PRIMARY KEY (call_id, route_id));
CREATE INDEX test_http_links_route ON test_http_links(route_id);
