package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas narrate` (cli_narrate.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.narrate": {
			En: "  atlas [--data-dir DIR] narrate <workspace> [--points L2,L4] [--limit N] [--preview] [--runs] [--journeys]\n" +
				"      (LLM narration L1~L5·L8 — --preview sends nothing and shows the target count, estimated tokens and expected cost; --runs shows the measured totals so far;\n" +
				"       --journeys narrates the pending user journeys, all of them or --limit N, instead of the per-collection cap)",
			Ko: "  atlas [--data-dir DIR] narrate <작업공간> [--points L2,L4] [--limit N] [--preview] [--runs] [--journeys]\n" +
				"      (LLM 서술 L1~L5·L8 — --preview 는 보내지 않고 대상 수·추정 토큰·예상 비용, --runs 는 지금까지 실측 합계;\n" +
				"       --journeys 는 수집마다의 한도 대신 설명이 없거나 낡은 사용자 여정을 전부(또는 --limit N 개) 서술)"},
		"narrate.journeys_done":  {En: "journeys: %d pending, %d done, %d failed, %d skipped after repeated failures%s\n", Ko: "여정: 대기 %d · 완료 %d · 실패 %d · 반복 실패로 건너뜀 %d%s\n"},
		"narrate.journeys_skip":  {En: "journeys not narrated (%s)\n", Ko: "여정 서술 안 함 (%s)\n"},
		"narrate.failed":         {En: "narration failed: %s", Ko: "서술 실패: %s"},
		"narrate.header":         {En: "Point\tTargets\tSkipped\tReapplied\tDone\tFailed\tKept claims\tDropped by checks\tQuestion cards\tCalls\tInput tokens\tOutput tokens\tCost (USD)", Ko: "지점\t대상\t건너뜀\t다시 붙임\t완료\t실패\t통과 문장\t검증 제거\t질문 카드\t호출\t입력 토큰\t출력 토큰\t비용(USD)"},
		"narrate.off":            {En: "%s\t(off — provider none or the point is off)\n", Ko: "%s\t(꺼짐 — 공급자 none 또는 지점 꺼짐)\n"},
		"narrate.point_failed":   {En: "  %s failed: %s\n", Ko: "  %s 실패: %s\n"},
		"narrate.preview_head":   {En: "Provider %s · destination %s · consent %v  (all figures [estimate] — the same estimate as egress.Preview)\n", Ko: "공급자 %s · 목적지 %s · 동의 %v  (모든 수치 [추정] — egress.Preview 와 같은 추정식)\n"},
		"narrate.preview_header": {En: "Point\tName\tModel\tOn\tAll targets\tTo send\tCalls\tBytes to send\tInput tokens\tOutput tokens\tExpected cost (USD)", Ko: "지점\t이름\t모델\t켜짐\t전체 대상\t보낼 대상\t호출\t보낼 바이트\t입력 토큰\t출력 토큰\t예상 비용(USD)"},
		"narrate.total_row":      {En: "Total\t\t\t\t\t\t%d\t\t%d\t%d\t%.4f\n", Ko: "합계\t\t\t\t\t\t%d\t\t%d\t%d\t%.4f\n"},
		"narrate.runs_header":    {En: "Point\tName\tTargets\tDone\tFailed\tKept claims\tDropped by checks\tQuestion cards\tCalls\tInput tokens\tOutput tokens\tCost (USD)\tLast", Ko: "지점\t이름\t대상\t완료\t실패\t통과 문장\t검증 제거\t질문 카드\t호출\t입력 토큰\t출력 토큰\t비용(USD)\t마지막"},
		"narrate.point.L1":       {En: "Filter", Ko: "걸러내기"},
		"narrate.point.L2":       {En: "Policy sentences", Ko: "정책 문장화"},
		"narrate.point.L3":       {En: "Decision reasons", Ko: "결정 이유 요약"},
		"narrate.point.L4":       {En: "Components and flows", Ko: "컴포넌트·흐름 서술"},
		"narrate.point.L5":       {En: "Term matches", Ko: "용어 대응 제안"},
		"narrate.point.L6":       {En: "Questions and answers", Ko: "질의응답"},
		"narrate.point.L7":       {En: "Impact explanation", Ko: "영향 설명"},
		"narrate.point.L8":       {En: "Question polish", Ko: "질문 다듬기"},
		"narrate.point.L9":       {En: "User journeys", Ko: "사용자 여정 설명"},
		"narrate.point.L10":      {En: "Business area draft", Ko: "업무 영역 초안"},
		"narrate.point.L11":      {En: "Flow start pick", Ko: "시작점 고르기"},
		"narrate.point.L12":      {En: "Feature explanation", Ko: "기능 설명"},
		"narrate.point.L13":      {En: "Weekly release notes", Ko: "주간 릴리즈 노트"},
	})
}
