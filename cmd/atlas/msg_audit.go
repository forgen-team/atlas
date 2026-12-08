package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas audit` (cli_audit.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.audit": {
			En: "  atlas [--data-dir DIR] audit <workspace> [--sample 20] [--seed S] [--json]\n" +
				"      (self-check: impact recall (real PRs), owner match, cross-check of the route count, policy candidate support rate, business area quality and the golden set.\n" +
				"       All are [estimate] figures; where there is no evidence it says \"no data\". Results are kept in audit_runs, so runs can be compared)",
			Ko: "  atlas [--data-dir DIR] audit <작업공간> [--sample 20] [--seed S] [--json]\n" +
				"      (자동 점검: 영향 재현율(실제 PR)·담당자 일치·라우트 수 교차 확인·정책 후보 뒷받침률·업무 영역 품질·골든 세트.\n" +
				"       모두 [추정] 지표, 근거가 없으면 \"자료 없음\". 결과는 audit_runs 에 남아 회차끼리 비교된다)"},

		"audit.started":    {En: "audit %s started\n", Ko: "자동 점검 %s 시작\n"},
		"audit.failed":     {En: "audit failed: %s", Ko: "자동 점검 실패: %s"},
		"audit.header":     {En: "audit %s (%s → %s) — every value is an [estimate]\n\n", Ko: "자동 점검 %s (%s → %s) — 모든 값 [추정]\n\n"},
		"audit.reason":     {En: "  reason: %s\n", Ko: "  사유: %s\n"},
		"audit.definition": {En: "  definition: %s\n  condition: %s\n", Ko: "  정의: %s\n  조건: %s\n"},
	})
}
