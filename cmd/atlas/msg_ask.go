package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas ask` (cli_ask.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.ask": {
			En: "  atlas [--data-dir DIR] ask <workspace> \"<question>\" [--no-llm] [--json] [--prediction GUESS] [--thread ID] [--no-save]\n" +
				"      (evidence pack → verified answer. --no-llm sends nothing out and prints the pack only; --json prints the whole result, for trying out golden sets)",
			Ko: "  atlas [--data-dir DIR] ask <작업공간> \"<질문>\" [--no-llm] [--json] [--prediction 예상] [--thread ID] [--no-save]\n" +
				"      (근거 묶음 → 검증된 답. --no-llm 은 외부 전송 없이 근거 묶음만, --json 은 골든 세트 시범용 전체 결과)"},

		"ask.header": {
			En: "question: %s\nthread: %s · question id: %s\n%d evidence items · hash %s · snapshot %s",
			Ko: "질문: %s\n대화: %s · 질문 id: %s\n근거 묶음 %d개 · 해시 %s · 스냅샷 %s"},
		"ask.concepts":     {En: "searched for: %s\n", Ko: "찾은 말: %s\n"},
		"ask.korean_term":  {En: "+%d related term", Ko: "+한국어 %d개"},
		"ask.korean_terms": {En: "+%d related terms", Ko: "+한국어 %d개"},
		"ask.unknown":      {En: "? unknown: %s (%s)", Ko: "? 모름: %s (%s)"},
		"ask.removed":      {En: "dropped by verification: evidence %d · claims %d\n", Ko: "검증에서 빠짐: 근거 %d · 주장 %d\n"},
		"ask.no_answer":    {En: "no AI answer (%s) — evidence pack only:", Ko: "AI 답 없음(%s) — 근거 묶음만:"},
		"ask.prediction":   {En: "\nyour guess compared: matched %d / missed %d / wrong %d", Ko: "\n내 예상과 비교: 일치 %d / 빠뜨림 %d / 틀림 %d"},
	})
}
