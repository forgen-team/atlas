<!-- atlas-review-pr -->
## atlas 변경 검토

`origin/main`…`0123456789` · 바뀐 파일 5개(코드 3) · 걸리는 업무 규칙 2 · 물어볼 사람 2 · 빠진 테스트 2 · 규칙 카드 없이 바뀐 조건 1

### 건드리는 업무 규칙

- **확인됨** 환불은 결제 금액을 넘을 수 없어요 @​pay-team \[link\](http://x) &lt;b&gt; — `src/pay/pay.controller.ts#PayController.refund` (바뀐 코드를 쓰는 곳) [코드 근거 · 근거 위치]
- **확인 전 후보** 코드에서 뽑은 규칙 후보 · 카드 `01CARDEXTR` — `src/pay/refund.service.ts#RefundService.refund` (바뀐 줄) [코드 근거 · 근거 위치]
- 반려·근거 사라짐 카드 1개는 뺐어요.
- 바뀐 줄에 있지만 아직 규칙 카드가 없는 것:
  - `src/pay/refund.service.ts#RefundService.refund` 12행 — 권한·역할 조건 [코드 지도]

### 영향 범위

- 직접 변경: 파일 5개 · 심볼 1개 (코드 지도에 있는 파일 3개)
- 바뀐 코드를 쓰는 곳: 1곳 · 바뀐 파일 밖 파일 1개 (import·호출·HTTP·DB 연결)
- 연결 근거: 정적 확정 1
- 컴포넌트: api · pay
- 함께 자주 바뀌는 파일: 1개 [이력 추정]
- 먼저 볼 파일:
  - `api/src/pay/pay.controller.ts` [정적 그래프 · 이력 추정]
  - `api/src/pay/receipt.ts` [함께 쓰임 추정]

### 물어볼 사람

- Kim — 영향 파일 3개, 평균 점유율 62% [이력 소유권 · 365d]
- Lee \`x\` — 바뀐 파일의 최근 커밋 2개 [최근 커밋]

### 빠진 테스트

- 바뀐 코드 파일 3개 중 테스트도 함께 바뀐 파일 1개 · 바뀐 테스트 파일 1개
- `src/pay/new.ts` — 이름이 맞는 테스트 파일이 없어요 [이름 규칙]
- `src/pay/refund.service.ts` — 테스트 `src/pay/refund.service.spec.ts` 가 있지만 이번 변경에서 안 바뀌었어요 [이름 규칙 · 정적 그래프로도 닿는 테스트 없음]

### 이 검토가 보지 못한 것

- 코드 지도가 `aaaaaaaaaa` 기준이라 head 와 달라요 — 새로 생긴 코드는 빠질 수 있어요
- 코드 지도 밖이라 영향을 따지지 못한 코드 파일 1개
- 정적 분석 한계: route\_dynamic\_path 1
- DB 트리거·큐 소비자·환경 변수로 바뀌는 동작·외부 웹훅은 원래 보이지 않아요

<sub>atlas v0.0.0-test · LLM 없이 코드 지도·git 이력으로 만든 결정적 결과예요 · 코드 원문은 싣지 않아요(코드에서 뽑은 후보는 제목도 코드 식이라 빼요) · [ ] 안은 각 항목의 근거예요</sub>
