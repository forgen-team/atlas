package impactask

import "github.com/forgen-team/atlas/internal/i18n"

// Screen lines of 변경 영향 묻기, in the server's language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.impactask.bad.empty":        {En: "Write what you change and what you want to know.", Ko: "무엇을 어떻게 바꾸는지, 무엇이 궁금한지 적어 주세요."},
		"srv.impactask.bad.long":         {En: "A question is at most %d characters.", Ko: "질문은 %d자까지 적을 수 있어요."},
		"srv.impactask.bad.attach":       {En: "Only a branch or a pull request can be attached.", Ko: "브랜치나 PR 만 붙일 수 있어요."},
		"srv.impactask.bad.retry":        {En: "This question is still being answered or already has its answer.", Ko: "아직 답을 쓰는 중이거나 이미 답이 나온 질문이에요."},
		"srv.impactask.bad.no_targets":   {En: "Leave at least one target to analyse.", Ko: "분석할 대상을 하나 이상 남겨 주세요."},
		"srv.impactask.no_target":        {En: "Nothing in the question matched a feature or code that was read. Name a feature or screen, or attach a branch or a pull request.", Ko: "질문에서 읽은 기능·코드를 찾지 못했어요. 기능·화면 이름을 넣어 다시 묻거나 브랜치·PR 을 붙여 주세요."},
		"srv.impactask.unread":           {En: "This change touches %d code files that atlas has not read (a path the map does not read, like scripts/, or files new since the last collection), so there is no impact to follow.", Ko: "바뀐 코드 파일 %d개가 atlas 가 읽은 코드에 없어요(scripts/ 처럼 읽지 않는 경로이거나 마지막 수집 뒤 생긴 파일). 따라가 볼 영향이 없어요."},
		"srv.impactask.no_code":          {En: "This change touches no code (documents or settings only), so there is no impact to answer about.", Ko: "코드가 바뀌지 않은 변경이에요(문서·설정만). 답할 영향이 없어요."},
		"srv.impactask.noai.no_provider": {En: "No AI provider is chosen, so only the targets and the impact analysis are shown.", Ko: "AI 공급자를 고르지 않아 대상과 영향 분석만 보여 줘요."},
		"srv.impactask.noai.env_off":     {En: "AI is turned off by an environment variable (ATLAS_LLM_PROVIDER or ATLAS_LLM_PROVIDER_L7), so only the targets and the impact analysis are shown.", Ko: "환경 변수(ATLAS_LLM_PROVIDER·ATLAS_LLM_PROVIDER_L7)로 AI 가 꺼져 있어 대상과 영향 분석만 보여 줘요."},
		"srv.impactask.noai.point_off":   {En: "The AI task 'Impact explanation' is off, so only the targets and the impact analysis are shown.", Ko: "AI 작업 '영향 설명'이 꺼져 있어 대상과 영향 분석만 보여 줘요."},
		"srv.impactask.noai.no_consent":  {En: "Sending data out has not been agreed to, so only the targets and the impact analysis are shown.", Ko: "외부 전송에 동의하지 않아 대상과 영향 분석만 보여 줘요."},
		"srv.impactask.noai.budget":      {En: "Today's AI limit is used up, so only the targets and the impact analysis are shown.", Ko: "오늘 AI 한도를 다 써서 대상과 영향 분석만 보여 줘요."},
		"srv.impactask.failed":           {En: "Something went wrong and the answer did not finish.", Ko: "문제가 생겨 답을 끝내지 못했어요."},
		"srv.impactask.stale":            {En: "This question stopped before it finished (the app was closed). Ask again.", Ko: "끝나기 전에 멈췄어요(앱이 닫혔어요). 다시 물어 주세요."},
		"srv.impactask.mac_failed":       {En: "The Mac could not analyse it", Ko: "맥이 분석하지 못했어요"},
		"srv.impactask.mac_gone":         {En: "The request to the Mac is gone (cleared or expired). Ask again.", Ko: "맥에 보낸 요청이 없어졌어요(지웠거나 기간이 지났어요). 다시 물어 주세요."},
	})
}
