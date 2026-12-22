package egress

import (
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
)

// Texts the server returns about providers, refusals and budgets
// (GET /v1/llm/status, previews, budget errors) — in the server language
// (oss-r4 U1: an English server answered in Korean). The claude CLI
// destination (Destination) is one fixed English wording, since consent
// compares it; screens and the CLI show it in their own language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.egress.env_off":         {En: "turned off by the environment variable (ATLAS_LLM_PROVIDER=none)", Ko: "환경 변수(ATLAS_LLM_PROVIDER=none)로 꺼져 있어요"},
		"srv.egress.reason_key":      {En: "needs an API key (saved in the workspace settings, or ANTHROPIC_API_KEY)", Ko: "API 키가 필요해요(작업 공간 설정에 저장하거나 ANTHROPIC_API_KEY)"},
		"srv.egress.reason_gateway":  {En: "needs a gateway address (workspace settings or CLAUDE_GATEWAY_URL)", Ko: "게이트웨이 주소가 필요해요(작업 공간 설정 또는 CLAUDE_GATEWAY_URL)"},
		"srv.egress.label.claudecli": {En: "Claude CLI (personal subscription)", Ko: "Claude CLI(개인 구독)"},
		"srv.egress.note.claudecli":  {En: "Sends with your personal Claude subscription. Retention and training use follow that account's privacy settings and the consumer terms — check them against your company's policy.", Ko: "개인 Claude 구독 계정으로 보냅니다. 보관·학습 사용 여부는 계정의 개인정보 설정과 소비자 약관을 따릅니다 — 회사 정책과 대조해 주세요."},
		"srv.egress.label.anthropic": {En: "Anthropic API (API key)", Ko: "Anthropic API(API 키)"},
		"srv.egress.note.anthropic":  {En: "Follows the commercial terms of the organization that owns the API key — check the provider's terms for retention.", Ko: "API 키 소유 조직의 상업 약관을 따릅니다 — 보관 기간은 공급자 약관에서 확인해 주세요."},
		"srv.egress.note.gateway":    {En: "Forwards to the account the gateway operator chose — check the gateway's operating policy.", Ko: "게이트웨이 운영자가 정한 계정으로 다시 보냅니다 — 게이트웨이 운영 정책을 확인해 주세요."},
		"srv.egress.label.none":      {En: "Off (nothing is sent)", Ko: "끔(보내지 않음)"},
		"srv.egress.note.none":       {En: "No LLM calls. No network use besides connector collection.", Ko: "LLM 호출을 하지 않습니다. 커넥터 수집 외에 네트워크를 쓰지 않습니다."},
		"srv.egress.refused.denied":  {En: "on the do-not-send list: %s", Ko: "보내지 않음 목록: %s"},
		"srv.egress.refused.large":   {En: "over the size cap", Ko: "크기 상한 초과"},
		"srv.egress.budget":          {En: "%w (today %d calls · $%.4f, cap %d calls · $%.2f)", Ko: "%w (오늘 %d회 · $%.4f, 상한 %d회 · $%.2f)"},
		"srv.egress.point.L1":        {En: "Filter", Ko: "걸러내기"},
		"srv.egress.point.L2":        {En: "Policy sentences", Ko: "정책 문장화"},
		"srv.egress.point.L3":        {En: "Decision reasons", Ko: "결정 이유 요약"},
		"srv.egress.point.L4":        {En: "Components and flows", Ko: "컴포넌트·흐름 서술"},
		"srv.egress.point.L5":        {En: "Term matches", Ko: "용어 대응 제안"},
		"srv.egress.point.L6":        {En: "Questions and answers", Ko: "질의응답"},
		"srv.egress.point.L7":        {En: "Impact explanation", Ko: "영향 설명"},
		"srv.egress.point.L8":        {En: "Question polish", Ko: "질문 다듬기"},
		"srv.egress.point.L9":        {En: "User journeys", Ko: "사용자 여정 설명"},
		"srv.egress.point.L10":       {En: "Business area draft", Ko: "업무 영역 초안"},
		"srv.egress.point.L11":       {En: "Flow start pick", Ko: "시작점 고르기"},
		"srv.egress.point.L12":       {En: "Feature explanation", Ko: "기능 설명"},
		"srv.egress.point.L13":       {En: "Weekly release notes", Ko: "주간 릴리즈 노트"},
	})
}

// PointLabel names a usage point as on the settings screen (DESIGN §6.2), in
// the server language. An unknown point is returned as is.
func PointLabel(p llm.Point) string {
	k := "srv.egress.point." + string(p)
	if t := i18n.T(k); t != k {
		return t
	}
	return string(p)
}
