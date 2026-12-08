package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas judge` (cli_judge.go). The judging keys (a x s z q
// Enter) are not translated. The samples themselves (titles, lines, the
// "nothing to sample" reason) come from internal/golden.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.judge": {
			En: "  atlas [--data-dir DIR] judge <workspace> [--kind policy|impact|answer] [--seed S] [--policy 20] [--impact 20] [--answer 20]\n" +
				"      (golden set judging queue: one card at a time — a confirm · x reject · s unsure · z undo · Enter skip · q quit. A note goes after the key, one space apart)\n" +
				"  atlas [--data-dir DIR] judge <workspace> --progress | --export FILE | --import FILE [--any-workspace]\n" +
				"      (counts and a summary of the judgments / export and import judgments — the file holds only ids, places and verdicts, no source code or notes)",
			Ko: "  atlas [--data-dir DIR] judge <작업공간> [--kind policy|impact|answer] [--seed S] [--policy 20] [--impact 20] [--answer 20]\n" +
				"      (골든 세트 판정 큐: 한 장씩 a 승인 · x 버림 · s 모르겠음 · z 되돌리기 · Enter 넘기기 · q 끝. 글자 뒤에 한 칸 띄고 메모)\n" +
				"  atlas [--data-dir DIR] judge <작업공간> --progress | --export FILE | --import FILE [--any-workspace]\n" +
				"      (진행 수·판정 요약 / 판정 내보내기·가져오기 — 파일에는 id·위치·판정만, 코드 원문·메모는 넣지 않음)"},

		"judge.kind.policy": {En: "policy candidates", Ko: "정책 후보"},
		"judge.kind.impact": {En: "impact results", Ko: "영향 결과"},
		"judge.kind.answer": {En: "question answers", Ko: "질문 답"},
		"judge.kind.all":    {En: "all", Ko: "전체"},

		"judge.verdict.confirmed": {En: "confirmed", Ko: "승인"},
		"judge.verdict.rejected":  {En: "rejected", Ko: "버림"},
		"judge.verdict.unsure":    {En: "unsure", Ko: "모르겠음"},

		"judge.exported":       {En: "Exported the judgments to %s (ids, places and verdicts only).\n", Ko: "판정을 %s 에 내보냈습니다(id·위치·판정만).\n"},
		"judge.imported":       {En: "added %d · skipped %d (already judged here) · failed %d\n", Ko: "추가 %d · 건너뜀 %d(여기서 이미 판정함) · 실패 %d\n"},
		"judge.import_failed":  {En: "  #%d %s: %s\n", Ko: "  %d번째 %s: %s\n"},
		"judge.queue_header":   {En: "Judging queue (seed %s)\n", Ko: "판정 큐 (시드 %s)\n"},
		"judge.summary_header": {En: "Judgment summary (confirmed / (confirmed + rejected), unsure left out)\n", Ko: "판정 요약(승인 / (승인 + 버림), 모르겠음 제외)\n"},
		"judge.summary_line":   {En: "  %s: confirmed %d · rejected %d · unsure %d", Ko: "  %s: 승인 %d · 버림 %d · 모르겠음 %d"},
		"judge.nothing":        {En: "No samples to judge.\n", Ko: "판정할 표본이 없습니다.\n"},
		"judge.prompt":         {En: "a confirm · x reject · s unsure · z undo · Enter skip · q quit > ", Ko: "a 승인 · x 버림 · s 모르겠음 · z 되돌리기 · Enter 넘기기 · q 끝 > "},
		"judge.nothing_undo":   {En: "No judgment to undo.", Ko: "되돌릴 판정이 없습니다."},
		"judge.undone":         {En: "Undone: %s", Ko: "되돌렸습니다: %s"},
		"judge.saved":          {En: "%s saved", Ko: "%s 저장"},
		"judge.bad_key":        {En: "Press one of a · x · s · z · Enter · q.", Ko: "a · x · s · z · Enter · q 중 하나를 누르세요."},
	})
}
