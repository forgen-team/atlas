package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas policy` (cli_policy.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.policy": {
			En: "  atlas [--data-dir DIR] policy <workspace> [--top N] [--kind policy|term|question] [--list] [--all] [--cards N]   (extract policy candidates and cards, show the top N)",
			Ko: "  atlas [--data-dir DIR] policy <작업공간> [--top N] [--kind policy|term|question] [--list] [--all] [--cards N]   (정책 후보 추출·카드, 상위 N개 표시)"},
		"policy.help": {
			En: "atlas policy <workspace> [--top N]   extract policy candidates, then show the top N (default 20) with signal summaries and locations\n" +
				"  --list            do not run; show the stored candidates only\n" +
				"  --all             also show policy candidates that have no card\n" +
				"  --kind K          candidate kind to show: policy (default) | term | question\n" +
				"  --cards N         how many top candidates become policy cards (default 200)",
			Ko: "atlas policy <작업공간> [--top N]   정책 후보 추출 실행 후 상위 N개(기본 20)를 신호 요약·위치와 함께 표시\n" +
				"  --list            실행하지 않고 저장된 후보만 표시\n" +
				"  --all             카드가 없는 정책 후보도 표시\n" +
				"  --kind K          표시할 후보 종류: policy(기본) | term | question\n" +
				"  --cards N         정책 카드를 만들 상위 후보 수(기본 200)"},

		"policy.failed": {En: "policy candidate extraction failed: %s", Ko: "정책 후보 추출 실패: %s"},
		"policy.summary": {
			En: "snapshots %d · code files %d (parse failures %d) · took %.1fs (reading code %.1fs)",
			Ko: "스냅샷 %d · 코드 파일 %d (파서 실패 %d) · 소요 %.1f초 (코드 읽기 %.1f초)"},
		"policy.signals": {En: "signals: %s", Ko: "신호: %s"},
		"policy.noise":   {En: "noise left out: %s", Ko: "노이즈 제외: %s"},
		"policy.candidates": {
			En: "policy candidates %d · candidate changes (policy, term, question in total): new %d · changed %d · same %d · gone %d · returned %d · card events %d",
			Ko: "정책 후보 %d · 후보 변화(정책·용어·질문 합계): 새로 %d · 바뀜 %d · 그대로 %d · 사라짐 %d · 돌아옴 %d · 카드 이벤트 %d"},
		"policy.terms": {
			En: "term candidates %d · comment question candidates %d · document rules with no implementation found %d",
			Ko: "용어 후보 %d · 주석 질문 후보 %d · 구현 확인 안 된 문서 규칙 %d"},
		"policy.rule_grades": {
			En: "document rules matched to code: strong %d · weak %d · none %d · rules linked to policy cards this run %d",
			Ko: "문서 규칙 코드 대조: 강함 %d · 약함 %d · 없음 %d · 이번에 정책 카드에 이은 규칙 %d"},
		"policy.cards": {
			En: "cards (all made from candidates): %s · grades: %s · skipped this run %d",
			Ko: "카드(후보에서 만든 전체): %s · 등급: %s · 이번에 건너뜀 %d"},
		"policy.docs": {
			En: "document check: matches %d · conflicts %d · cards linked to components this run %d\n",
			Ko: "문서 대조: 일치 %d · 충돌 %d · 이번에 컴포넌트에 이은 카드 %d\n"},
		"policy.card_suffix":  {En: " card %s", Ko: " 카드 %s"},
		"policy.more_signals": {En: "       … %d more signals", Ko: "       … 신호 %d개 더"},
		"policy.doc_counts":   {En: "       documents: matches %d · conflicts %d", Ko: "       문서: 일치 %d · 충돌 %d"},
	})
}
