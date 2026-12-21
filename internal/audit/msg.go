package audit

import "github.com/forgen-team/atlas/internal/i18n"

// Audit words made when a run measures, in the server's language
// (i18n.Current at that time): metric labels, definitions, conditions,
// displays and no-data reasons are stored in the run's report as text, so a
// run keeps the language it was measured in.
//
// The probe bases (basisPhrase, basisValue) are not here: they are data keys
// stored in the report (Sample.Basis, Extra.byBasis) and compared across runs,
// so they stay Korean in every language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		// shared
		"srv.audit.ask.label":       {En: "Question impact recall (real PR titles)", Ko: "질문 영향 재현율(실제 PR 제목)"},
		"srv.audit.ask.definition":  {En: "Ask a merged PR's title as the impact question (no file given) and measure the share of the PR's changed code files (indexed ones) the answer lists — the targets found from the words and what the analysis reaches from them. Measures the whole question path on questions nobody wrote for it", Ko: "병합된 PR 의 제목을 영향 질문으로 넣었을 때(파일은 주지 않음), PR 이 바꾼 코드 파일(색인된 것) 중 답이 보여 주는 비율 — 낱말로 찾은 대상과 거기서 분석이 닿은 곳. 누가 맞춰 쓴 질문이 아니라서 질문 경로 전체의 실제 성능을 잰다"},
		"srv.audit.ask.condition":   {En: "Latest %d merged PRs with a descriptive title, rotating across repositories (up to %d changed files; merges, back-merges and reverts left out; ticket keys and tags cut from the title) · impact defaults (depth %d) · co-change before the PR's merge · no external LLM", Ko: "설명이 있는 제목의 최근 병합 PR %d개, 저장소별로 돌아가며(바뀐 파일 %d개 이하, 병합·백머지·되돌리기 제외, 제목의 티켓 키·태그는 뺌) · 영향 기본값(깊이 %d) · 함께 바뀜은 PR 병합 전으로 · 외부 LLM 없음"},
		"srv.audit.ask.display":     {En: " · %d/%d PRs with a file found · %d with no target", Ko: " · 파일을 하나라도 찾은 PR %d/%d · 대상 못 찾음 %d"},
		"srv.audit.ask.no_match":    {En: "No merged PR with a descriptive title matches the conditions", Ko: "조건에 맞는 설명 있는 제목의 병합 PR 이 없음"},
		"srv.audit.no_data":         {En: "No data", Ko: "자료 없음"},
		"srv.audit.error":           {En: "Error", Ko: "오류"},
		"srv.audit.no_linked_pr":    {En: "No PRs linked to merge commits (needs a PR connector and a local repository)", Ko: "병합 커밋과 연결된 PR 이 없음(PR 커넥터·로컬 저장소 필요)"},
		"srv.audit.assignees_none":  {En: "no data", Ko: "자료 없음"},
		"srv.audit.assignees_n":     {En: "%d issues", Ko: "%d건"},
		"srv.audit.no_snapshot_idx": {En: "No indexed snapshot", Ko: "색인된 스냅샷이 없음"},
		"srv.audit.no_snapshot_ext": {En: "No extracted snapshot", Ko: "추출된 스냅샷이 없음"},

		// policy
		"srv.audit.policy.label":      {En: "Policy candidate support rate", Ko: "정책 후보 뒷받침률"},
		"srv.audit.policy.definition": {En: "Share of the top policy candidates whose wording (message, test title, comment sentence) or compared value (code value, constant) appears verbatim in issues, documents, Slack, or PR descriptions and comments. Overlap in function, error class, or column names alone is not counted", Ko: "상위 정책 후보 중 그 규칙의 문구(메시지·테스트 제목·주석 문장)나 조건이 비교하는 값(코드값·상수 값)이 이슈·문서·Slack·PR 설명/코멘트에 그대로 나온 비율. 함수·오류 클래스·열 이름만 겹치는 것은 세지 않는다"},
		"srv.audit.policy.condition":  {En: "Top %d by score (live) · up to %d probes per candidate (wording: fragments of 8+ Hangul characters and 3+ words; value: code values of 3+ Hangul characters or upper-case constants of 5+ letters) · common phrases excluded (more than %d candidates, %d outside items, or %d code files) · rule version %d", Ko: "점수 상위 %d개(live) · 후보당 탐침 %d개까지(문구: 한글 8자·3어절 이상 조각, 값: 한글 3자 이상 코드값·대문자 5자 이상 상수) · 흔한 말 제외(후보 %d개·바깥 글 %d개·코드 파일 %d개 초과) · 판정판 %d"},
		"srv.audit.policy.no_cands":   {En: "No policy candidates (compute policy candidates first)", Ko: "정책 후보가 없음(정책 후보 계산 필요)"},
		"srv.audit.policy.no_outside": {En: "No issue, document, Slack, or PR material (only the in-repository document check is in Extra.repoDocs)", Ko: "이슈·문서·Slack·PR 자료가 없음(저장소 안 문서 대조만 Extra.repoDocs 에)"},
		"srv.audit.policy.repo_docs":  {En: " · repo docs %s", Ko: " · 저장소 문서 %s"},

		// areas
		"srv.audit.areas.label":      {En: "Business area quality (share of generic names)", Ko: "업무 영역 품질(범용 이름 비율)"},
		"srv.audit.areas.definition": {En: "Share of business area candidates whose name token is generic: at least half of the files with that token in their path are in other areas, and the token is spread over 3+ areas and 2+ repositories. Lower is better", Ko: "업무 영역 후보 중 이름 토큰이 범용인 비율 — 그 토큰을 경로에 가진 파일의 절반 이상이 다른 영역에 있고, 영역 3곳·저장소 2곳 이상에 퍼진 토큰. 낮을수록 좋음"},
		"srv.audit.areas.condition":  {En: "Latest snapshot file paths · by path words (kebab/snake/camel) · area membership by component path prefix · decided statistically (no fixed word list)", Ko: "최신 스냅샷 파일 경로 · 경로 단어(kebab/snake/camel) 기준 · 영역 소속은 컴포넌트 경로 접두사 · 통계 판정(고정 단어 목록 없음)"},
		"srv.audit.areas.no_cands":   {En: "No business area candidates (compute the map first)", Ko: "업무 영역 후보가 없음(지도 계산 필요)"},
		"srv.audit.areas.largest":    {En: " · largest area %s %s", Ko: " · 가장 큰 영역 %s %s"},

		// routes
		"srv.audit.routes.label":      {En: "Route count cross-check", Ko: "라우트 수 교차 확인"},
		"srv.audit.routes.definition": {En: "Server route count per repository: sum of differences between the extractor's result and an independent plain-text scan (router.get( in express, koa, fastify, hono; @Get( in nest) ÷ sum of scans. Lower means closer agreement", Ko: "저장소별 서버 라우트 수: 추출기 결과와 별개의 단순 텍스트 스캔(express·koa·fastify·hono 의 router.get( 꼴, nest 의 @Get( 꼴)의 차이 합 ÷ 스캔 합. 낮을수록 일치"},
		"srv.audit.routes.condition":  {En: "Latest snapshot · .ts/.js family (excluding .d.ts and tests) · the extractor excludes vue-router/react-router · the scan cannot count the chained router.route('/x').get( form", Ko: "최신 스냅샷 · .ts/.js 계열(.d.ts·테스트 제외) · 추출기는 vue-router/react-router 제외 · 체인형 router.route('/x').get( 은 스캔이 못 셈"},
		"srv.audit.routes.no_servers": {En: "No server repository with routes", Ko: "라우트가 있는 서버 저장소가 없음"},
		"srv.audit.routes.no_scan":    {En: "The text scan found no routes (the framework may be unsupported)", Ko: "텍스트 스캔이 라우트를 하나도 찾지 못함(지원하지 않는 프레임워크일 수 있음)"},
		"srv.audit.routes.display":    {En: "Diff %s (|extracted−scanned| %d / scanned %d)", Ko: "차이 %s (|추출−스캔| %d / 스캔 %d)"},

		// owners
		"srv.audit.owners.label":       {En: "Owner match", Ko: "담당자 일치"},
		"srv.audit.owners.definition":  {En: "Share of directories where the person who most often appears in PRs (author, approver, linked issue assignee) is among the top %d history owners", Ko: "디렉터리마다 PR 에 가장 자주 나온 사람(작성자·승인자·연결된 이슈 담당자)이 이력 소유권 상위 %d명 안에 있는 비율"},
		"srv.audit.owners.condition":   {En: "%d sampled directories (level 2, rotating across repositories) · each with %d+ PRs · history window %s (matched to the PR period) · issue assignees %s · fixed seed", Ko: "디렉터리(2단계) 표본 %d개(저장소별로 돌아가며) · 각각 PR %d건 이상 · 이력 기간 %s(PR 기간에 맞춤) · 이슈 담당자 %s · 시드 고정"},
		"srv.audit.owners.no_dirs":     {En: "No directory changed by %d+ PRs has history ownership", Ko: "PR %d건 이상이 바꾼 디렉터리 중 이력 소유권이 있는 곳이 없음"},
		"srv.audit.owners.resolve_by":  {En: "name rule (history.NormName) + majority vote of PR commit authors", Ko: "이름 규칙(history.NormName) + PR 커밋 작성자 다수결"},
		"srv.audit.owners.author_only": {En: " · author-only basis %s", Ko: " · 작성자만 기준 %s"},

		// impact
		"srv.audit.impact.label":      {En: "Impact recall (real PRs)", Ko: "영향 재현율(실제 PR)"},
		"srv.audit.impact.definition": {En: "Give only the most-changed code file of a merged PR as the place to change, and measure the share of the PR's other changed code files (indexed ones) that the impact analysis finds. Precision = share of result files (excluding the place to change) that the PR really changed. Widening the result raises recall and lowers precision", Ko: "병합된 PR 에서 가장 많이 바뀐 코드 파일 하나만 바꿀 곳으로 넣었을 때, 같은 PR 에서 함께 바뀐 다른 코드 파일(색인된 것) 중 영향 분석이 찾은 비율. 정밀도 = 결과 파일(바꿀 곳 제외) 중 PR 이 실제로 바꾼 파일 비율 — 결과를 넓히면 재현율은 오르고 정밀도는 내려간다"},
		"srv.audit.impact.condition":  {En: "Latest %d merged PRs, rotating across repositories (%d~%d changed files, linked to a local merge commit) · impact defaults (depth %d) · co-change from the year of commits before that PR's merge (excluding the PR itself) · no external LLM", Ko: "최근 병합 PR %d개, 저장소별로 돌아가며(바뀐 파일 %d~%d개, 로컬 병합 커밋과 연결된 것) · 영향 기본값(깊이 %d) · 함께 바뀜은 그 PR 병합 전 1년 커밋으로(PR 자신 제외) · 외부 LLM 없음"},
		"srv.audit.impact.precision":  {En: " · precision %s (%d/%d)", Ko: " · 정밀도 %s (%d/%d)"},
		"srv.audit.impact.median":     {En: " · median result files %.0f · %d PRs", Ko: " · 결과 파일 중앙값 %.0f · PR %d개"},
		"srv.audit.impact.no_match":   {En: "No merged PR matches the conditions (%d~%d changed files, 2+ indexed code files)", Ko: "조건(바뀐 파일 %d~%d개, 색인된 코드 파일 2개 이상)에 맞는 병합 PR 이 없음"},
		"srv.audit.impact.topk_label": {En: "Impact recall@%d (real PRs)", Ko: "영향 재현율@%d(실제 PR)"},
		"srv.audit.impact.topk_def":   {En: "Share of cases where, with the impact result sorted by score (files to look at first), the top %d contain another code file changed together in the same PR. Precision@%d = share of the top %d (fewer if the result is shorter) that the PR really changed", Ko: "영향 결과를 점수순(먼저 볼 파일)으로 정렬했을 때 위 %d개 안에 같은 PR 에서 함께 바뀐 다른 코드 파일이 든 비율. 정밀도@%d = 위 %d개(결과가 적으면 그만큼) 중 PR 이 실제로 바꾼 파일 비율"},
		"srv.audit.impact.topk_cond":  {En: "Same PR sample as impact recall · ranked by impact.Rank (excluding the place to change) · top %d", Ko: "영향 재현율과 같은 PR 표본 · 순위는 impact.Rank(바꿀 곳 제외) · 상위 %d개"},
		"srv.audit.impact.topk_prec":  {En: " · precision@%d %s (%d/%d)", Ko: " · 정밀도@%d %s (%d/%d)"},

		// golden
		"srv.audit.golden.label":      {En: "Golden set (human verdicts)", Ko: "골든 세트(사람 판정)"},
		"srv.audit.golden.definition": {En: "Among samples people gave a verdict on in the verdict queue (policy candidates, impact result files, question answers), the share marked [approve] (atlas's result is right) = approved / (approved + discarded). Not sure is not counted", Ko: "판정 큐에서 사람이 판정한 표본(정책 후보·영향 결과 파일·질문 답) 중 [승인](atlas 결과가 맞음)의 비율 = 승인 / (승인 + 버림). 모르겠음은 세지 않음"},
		"srv.audit.golden.condition":  {En: "Verdicts in this workspace (including imported ones) · values per kind are in the sample column", Ko: "이 작업 공간의 판정(가져온 판정 포함) · 종류별 값은 표본 칸"},
		"srv.audit.golden.none":       {En: "No verdicts", Ko: "판정 없음"},
		"srv.audit.golden.no_judged":  {En: "No approve or discard verdicts (not sure: %d) — give verdicts in Settings > Evaluation > Verdict queue", Ko: "승인·버림 판정이 없음(모르겠음 %d) — 설정 > 평가 > 판정 큐에서 판정"},
		"srv.audit.golden.unsure":     {En: " · not sure %d", Ko: " · 모르겠음 %d"},
	})
}
