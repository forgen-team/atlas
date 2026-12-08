package llm

import "github.com/forgen-team/atlas/internal/i18n"

// CLIStatus.Error texts (GET /v1/llm/status) in the server language (oss-r4 U1).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.llm.cli_missing":     {En: "the claude command was not found", Ko: "claude 실행 파일을 찾지 못했어요"},
		"srv.llm.cli_unreadable":  {En: "could not read the claude login state: %s", Ko: "로그인 상태를 읽지 못했어요: %s"},
		"srv.llm.cli_badjson":     {En: "could not parse the claude login state", Ko: "로그인 상태 응답을 해석하지 못했어요"},
		"srv.llm.gateway_refused": {En: "the gateway provider is not part of this build, so nothing was sent — set ATLAS_LLM_PROVIDER (or the workspace provider) to claudecli, anthropic or none", Ko: "이 빌드에는 gateway 공급자가 없어 아무것도 보내지 않았어요 — ATLAS_LLM_PROVIDER(또는 작업 공간 공급자)를 claudecli, anthropic, none 중 하나로 바꾸세요"},
		"srv.llm.cli_signed_out":  {En: "not signed in — run claude once in a terminal to sign in", Ko: "로그인되어 있지 않아요 — 터미널에서 claude 를 한 번 실행해 로그인하세요"},
	})
}
