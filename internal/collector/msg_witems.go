//go:build witems

package collector

import "github.com/forgen-team/atlas/internal/i18n"

// Texts of the Mac link (collector.json, --setup, the agent) in the server language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.collector.agent_os":     {En: "cannot install the automatic run on this OS (%s) — run %v every hour with cron or similar", Ko: "이 OS(%s)에서는 자동 실행을 설치하지 못해요 — cron 등으로 %v 를 1시간마다 실행하세요"},
		"srv.collector.no_config":    {En: "no Mac link: make a token in Witems › Knowledge › Settings › Mac link and run `atlas collector --setup`", Ko: "맥 연결 설정이 없어요. Witems › 지식 › 설정 › 맥 연결에서 토큰을 만들고 `atlas collector --setup` 을 실행하세요"},
		"srv.collector.unreadable":   {En: "could not read the Mac link settings: %s", Ko: "맥 연결 설정을 읽지 못했어요: %s"},
		"srv.collector.bad_format":   {En: "the Mac link settings are malformed: %s — make them again with --setup", Ko: "맥 연결 설정 형식이 맞지 않아요: %s — --setup 으로 다시 만드세요"},
		"srv.collector.bad_url":      {En: "the address is malformed (for example https://witems.example.com/apps-api/atlas)", Ko: "주소 형식이 맞지 않아요(예: https://witems.example.com/apps-api/atlas)"},
		"srv.collector.https_only":   {En: "only https addresses are allowed (except a test server on this computer, http://127.0.0.1)", Ko: "https 주소만 쓸 수 있어요(이 컴퓨터의 시험 서버 http://127.0.0.1 만 예외)"},
		"srv.collector.setup_title":  {En: "atlas Mac link setup", Ko: "atlas 맥 연결 설정"},
		"srv.collector.setup_url":    {En: "1) The Witems atlas address — for example https://witems.example.com/apps-api/atlas", Ko: "1) Witems atlas 주소 — 예: https://witems.example.com/apps-api/atlas"},
		"srv.collector.prompt_url":   {En: "Address: ", Ko: "주소: "},
		"srv.collector.setup_token":  {En: "2) The token from Witems › Knowledge › Settings › Mac link › 'Make a Mac link token' (atc_…)", Ko: "2) Witems › 지식 › 설정 › 맥 연결 › '맥 연결 토큰 만들기' 로 받은 토큰(atc_…)"},
		"srv.collector.prompt_token": {En: "Token: ", Ko: "토큰: "},
		"srv.collector.bad_token":    {En: "the token is malformed (it starts with atc_)", Ko: "토큰 형식이 맞지 않아요(atc_ 로 시작)"},
		"srv.collector.setup_roots":  {En: "3) Root folders to look for repositories in (comma separated, empty = %s) — the list of git folders up to depth %d (no code) goes to the Witems collection screen\n", Ko: "3) 저장소를 찾을 루트 폴더(쉼표로 구분, 비우면 %s) — 깊이 %d 까지의 git 폴더 목록(코드 아님)이 Witems 수집 구성 화면에 올라갑니다\n"},
		"srv.collector.prompt_roots": {En: "Roots: ", Ko: "루트: "},
		"srv.collector.save_failed":  {En: "could not save the settings: %s", Ko: "설정을 저장하지 못했어요: %s"},
		"srv.collector.saved":        {En: "Saved: %s (0600)\nTo run once a day automatically: atlas collector --install-agent (it goes through the workspaces chosen in Witems › Knowledge › Collection)\n", Ko: "저장했어요: %s (0600)\n하루 한 번 자동으로: atlas collector --install-agent (Witems › 지식 › 수집에서 고른 작업 공간을 돕니다)\n"},
		"srv.collector.disconnected": {En: "the Witems link is turned off. To connect again run `atlas collector --setup && atlas collector --install-agent`", Ko: "Witems 연결을 끊어 두었어요. 다시 연결하려면 `atlas collector --setup && atlas collector --install-agent` 를 실행하세요"},
		"srv.collector.body_too_big": {En: "%s: the body is over 1MB (%d bytes)", Ko: "%s: 본문이 1MB 를 넘어요(%d바이트)"},
	})
}
