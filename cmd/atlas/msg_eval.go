package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas eval` (cli_eval.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.eval": {
			En: "  atlas [--data-dir DIR] eval <workspace> import <file.json|file.csv>\n" +
				"  atlas [--data-dir DIR] eval <workspace> export [--format json|csv]\n" +
				"  atlas [--data-dir DIR] eval <workspace> run [--pilot] [--repeat 2] [--no-llm] [--json]\n" +
				"  atlas [--data-dir DIR] eval <workspace> metrics <run-id> [--json]\n" +
				"  atlas [--data-dir DIR] eval <workspace> draft [--from issue,doc,slack_msg,pr] [--max 40] [--json]\n" +
				"      (golden set evaluation: import and export the question file, run it (pilot of 10 questions, 2 repeats = reproducibility), 9 metrics checked against the pass lines.\n" +
				"       --no-llm checks only the evidence pack and sends nothing out. draft asks the AI to pull questions that have written answers\n" +
				"       from issues, documents, Slack and PRs, and adds them as draft questions (needs a provider and consent to send out). Format: docs/EVAL.md)",
			Ko: "  atlas [--data-dir DIR] eval <작업공간> import <파일.json|파일.csv>\n" +
				"  atlas [--data-dir DIR] eval <작업공간> export [--format json|csv]\n" +
				"  atlas [--data-dir DIR] eval <작업공간> run [--pilot] [--repeat 2] [--no-llm] [--json]\n" +
				"  atlas [--data-dir DIR] eval <작업공간> metrics <실행id> [--json]\n" +
				"  atlas [--data-dir DIR] eval <작업공간> draft [--from issue,doc,slack_msg,pr] [--max 40] [--json]\n" +
				"      (골든 세트 평가: 문항 파일 넣기·내보내기, 실행(시범 10문항, 2회 반복 = 재현성), 지표 9개 + 합격선 대조표.\n" +
				"       --no-llm 은 외부 전송 없이 근거 묶음만 평가. draft 는 이슈·문서·Slack·PR 에서 답이 적힌 질문을\n" +
				"       AI 로 뽑아 초안 문항으로 넣음(공급자·외부 전송 동의 필요). 형식은 docs/EVAL.md)"},

		"eval.bad_line":        {En: "question %d: %s\n", Ko: "%d번째 문항: %s\n"},
		"eval.import_rejected": {En: "some questions are not valid, so nothing was added", Ko: "올바르지 않은 문항이 있어 아무것도 넣지 않았습니다"},
		"eval.imported":        {En: "added %d questions (skipped %d already there).\n", Ko: "문항 %d개를 넣었습니다(이미 있던 %d개는 건너뜀).\n"},
		"eval.run_started":     {En: "evaluation run %s — %d questions\n", Ko: "평가 실행 %s — 문항 %d개\n"},
		"eval.run_failed":      {En: "evaluation run failed: %s", Ko: "평가 실행 실패: %s"},
		"eval.draft_started":   {En: "question draft job %s\n", Ko: "평가 문항 초안 작업 %s\n"},
		"eval.draft_failed":    {En: "drafting failed: %s", Ko: "초안 만들기 실패: %s"},
		"eval.draft_summary":   {En: "candidates %d · sent %d · calls %d (failed %d) · proposed %d · dropped %d · added %d · tokens %d/%d · $%.4f\n", Ko: "후보 %d · 보냄 %d · 호출 %d (실패 %d) · 제안 %d · 버림 %d · 넣음 %d · 토큰 %d/%d · $%.4f\n"},
		"eval.draft_reason":    {En: "  dropped because %s: %d\n", Ko: "  버린 이유 %s: %d\n"},
		"eval.draft_error":     {En: "  failed: %s\n", Ko: "  실패: %s\n"},
		"eval.draft_note":      {En: "Drafts carry a \"not checked by a person\" mark in their note — check and edit them on screen before use.", Ko: "초안은 메모에 \"사람 확인 전\" 표시가 있습니다 — 화면에서 확인·수정 후 쓰세요."},
	})
}
