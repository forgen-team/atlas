-- S14 외부 전송 기록: 날짜별 조회(설정 화면·CSV)와 하루 상한(오늘 호출 수·비용) 계산용 색인.
CREATE INDEX llm_calls_at ON llm_calls(at);
CREATE INDEX egress_log_at ON egress_log(at);
