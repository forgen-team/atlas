package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas llm` and `atlas egress` (cli_llm.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.llm": {
			En: "  atlas llm status                          (which providers can be used — checks the claude CLI login, no secrets)\n" +
				"  atlas [--data-dir DIR] llm consent <workspace> [--by NAME] [--yes] [--revoke]\n" +
				"      (shows a preview of the evidence to send, and records consent to send out only if you answer y · --yes records without asking · --revoke withdraws it)",
			Ko: "  atlas llm status                          (공급자별 사용 가능 여부 — claude CLI 로그인 확인, 비밀 없음)\n" +
				"  atlas [--data-dir DIR] llm consent <작업공간> [--by 이름] [--yes] [--revoke]\n" +
				"      (보낼 근거 미리보기를 보여 주고 y 라고 답할 때만 외부 전송 동의를 기록 · --yes 는 묻지 않고 기록 · --revoke 는 철회)"},
		"usage.egress": {
			En: "  atlas [--data-dir DIR] egress <workspace> [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--csv]\n" +
				"      (log of what was sent out — sha256, bytes and masked count instead of the body)",
			Ko: "  atlas [--data-dir DIR] egress <작업공간> [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--csv]\n" +
				"      (외부 전송 기록 — 본문 대신 sha256·바이트·마스킹 수)"},

		"llm.env_first":      {En: "The environment variable ATLAS_LLM_PROVIDER=%s comes before the workspace setting\n\n", Ko: "환경 변수 ATLAS_LLM_PROVIDER=%s 가 작업 공간 설정보다 먼저 적용돼요\n\n"},
		"llm.status_header":  {En: "Provider\tAvailable\tDestination\tNote", Ko: "공급자\t사용 가능\t목적지\t비고"},
		"llm.yes":            {En: "yes", Ko: "예"},
		"llm.no":             {En: "no", Ko: "아니오"},
		"llm.cli_line":       {En: "\nclaude CLI: %s (%s) · signed in %v · %s %s\n", Ko: "\nclaude CLI: %s (%s) · 로그인 %v · %s %s\n"},
		"llm.env_off":        {En: "turned off by the environment variable (ATLAS_LLM_PROVIDER=none)", Ko: "환경 변수(ATLAS_LLM_PROVIDER=none)로 꺼져 있어요"},
		"llm.cli_missing":    {En: "the claude command was not found", Ko: "claude 실행 파일을 찾지 못했어요"},
		"llm.cli_unreadable": {En: "could not read the claude login state", Ko: "로그인 상태를 읽지 못했어요"},
		"llm.cli_signed_out": {En: "not signed in — run claude once in a terminal to sign in", Ko: "로그인되어 있지 않아요 — 터미널에서 claude 를 한 번 실행해 로그인하세요"},
		"llm.reason_key":     {En: "needs an API key (saved in the workspace settings, or ANTHROPIC_API_KEY)", Ko: "API 키가 필요해요(작업 공간 설정에 저장하거나 ANTHROPIC_API_KEY)"},
		"llm.reason_gateway": {En: "needs a gateway address (workspace settings or CLAUDE_GATEWAY_URL)", Ko: "게이트웨이 주소가 필요해요(작업 공간 설정 또는 CLAUDE_GATEWAY_URL)"},
		"llm.dest_claudecli": {En: "Anthropic — through the local claude CLI (personal Claude subscription)", Ko: "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유"},

		"llm.revoked":       {En: "Withdrew consent to send out. Consent is needed again before the next call.", Ko: "외부 전송 동의를 철회했습니다. 다음 호출 전에 다시 동의가 필요합니다."},
		"llm.ask_consent":   {En: "\nAgree to send this out? [y/N] ", Ko: "\n이 내용을 외부로 보내는 데 동의할까요? [y/N] "},
		"llm.consented":     {En: "\nConsent recorded: %s · %s · %s → %s\n", Ko: "\n동의 기록: %s · %s · %s → %s\n"},
		"llm.not_consented": {En: "not agreed — consent to send out was not recorded", Ko: "동의하지 않았어요 — 외부 전송 동의를 기록하지 않았어요"},

		"llm.preview_head":    {En: "Provider %s · destination %s · model %s (%s)\n", Ko: "공급자 %s · 목적지 %s · 모델 %s(%s)\n"},
		"llm.preview_size":    {En: "%d pieces of evidence to send (%d refused) · about %d tokens · about $%.4f [estimate]\n", Ko: "보낼 근거 %d개(거부 %d) · 약 %d 토큰 · 예상 $%.4f [추정]\n"},
		"llm.preview_sources": {En: "Share by source: %s\n", Ko: "소스별 비율: %s\n"},
		"llm.preview_sample":  {En: "\nSample %d (%d masked):\n%s\n", Ko: "\n표본 %d (마스킹 %d건):\n%s\n"},
		// Opus-tier points that are on: the consent preview names every one (R7 N17).
		"llm.preview_costly": {En: "Tasks that use the Opus model (they cost the most) and are on: %s\nTurn one off: ATLAS_LLM_PROVIDER_<POINT>=none (for example ATLAS_LLM_PROVIDER_%s=none), or in Settings › AI & outbound data.\n", Ko: "Opus 모델을 쓰는(비용이 가장 큰) 켜진 작업: %s\n끄려면 ATLAS_LLM_PROVIDER_<지점>=none (예: ATLAS_LLM_PROVIDER_%s=none) 또는 설정 > AI·외부 전송 화면에서 끄세요.\n"},
		"llm.point.L1":       {En: "Filtering", Ko: "걸러내기"},
		"llm.point.L2":       {En: "Policy wording", Ko: "정책 문장화"},
		"llm.point.L3":       {En: "Decision summary", Ko: "결정 이유 요약"},
		"llm.point.L4":       {En: "Component and flow description", Ko: "컴포넌트·흐름 서술"},
		"llm.point.L5":       {En: "Term matching", Ko: "용어 대응 제안"},
		"llm.point.L6":       {En: "Q&A", Ko: "질의응답"},
		"llm.point.L7":       {En: "Impact explanation", Ko: "영향 설명"},
		"llm.point.L8":       {En: "Question polishing", Ko: "질문 다듬기"},
		"llm.point.L9":       {En: "User journey description", Ko: "사용자 여정 설명"},
		"llm.point.L10":      {En: "Business area draft", Ko: "업무 영역 초안"},
		"llm.point.L11":      {En: "Flow start pick", Ko: "시작점 고르기"},
		"llm.point.L12":      {En: "Feature explanation", Ko: "기능 설명"},
		"llm.point.L13":      {En: "Weekly release notes", Ko: "주간 릴리즈 노트"},

		"egress.none":   {En: "Nothing has been sent out yet — an AI call would be listed here.", Ko: "아직 밖으로 보낸 것이 없습니다 — AI 를 호출하면 여기에 남습니다."},
		"egress.header": {En: "Time\tPoint\tProvider\tModel\tEvidence\tBytes\tMasked\tOK\tsha256", Ko: "시각\t지점\t공급자\t모델\t근거\t바이트\t마스킹\t성공\tsha256"},
	})
}
