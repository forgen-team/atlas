package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage and help of `atlas history` (cli_history.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.history": {
			En: "  atlas [--data-dir DIR] history <workspace> [--months N | --people | --hotspots N | --owners PATH | --couplings PATH]",
			Ko: "  atlas [--data-dir DIR] history <작업공간> [--months N | --people | --hotspots N | --owners 경로 | --couplings 경로]"},
		"history.help": {
			En: "atlas history <workspace> [--months N]   run the history analysis (N months, 0 = all, default 24)\n" +
				"  read: --people | --hotspots N | --owners <path> | --couplings <path>  [--source <repository>] [--window 90d|365d|all]",
			Ko: "atlas history <작업공간> [--months N]   이력 분석 실행(기간 N개월, 0 = 전체, 기본 24)\n" +
				"  조회: --people | --hotspots N | --owners <경로> | --couplings <경로>  [--source <저장소>] [--window 90d|365d|all]"},
		"history.header": {En: "Repository\tCommits\trev-list\tNew commits\tIncremental\tidentity\tcoupling\tisland\thotspot\tUntested\tTime(s)\t", Ko: "저장소\t커밋\trev-list\t새 커밋\t증분\tidentity\tcoupling\tisland\thotspot\t테스트 공백\t소요(초)\t"},
		"history.shallow": {En: "note: %s is a shallow clone — the oldest fetched commit is not counted as a change; history metrics use %d commits (fetch more history for fuller numbers)",
			Ko: "참고: %s 는 얕은 클론입니다 — 가져온 이력의 가장 오래된 커밋은 변경으로 세지 않으며, 이력 지표는 커밋 %d개로 계산했습니다(이력을 더 받으면 정확해집니다)"},
		"history.shallow_none": {En: "note: %s is a shallow clone with no earlier history — history metrics (risk, people) are not computed for it; fetch more history (git fetch --unshallow)",
			Ko: "참고: %s 는 이전 이력이 없는 얕은 클론입니다 — 이력 지표(위험·사람)를 계산하지 않았습니다. 이력을 더 받으세요(git fetch --unshallow)"},
		"history.failed":         {En: "history analysis failed for %d repositories", Ko: "%d개 저장소 이력 분석 실패"},
		"history.people_header":  {En: "Name\tCommits\tLast active\tMain areas (%s, directories they own most)\n", Ko: "이름\t커밋\t마지막 활동\t주 영역(%s, 1순위 소유 디렉터리)\n"},
		"history.hotspot_header": {En: "Repository\tPath\tScore (changes×lines)\tChanges (%s)\tLines\n", Ko: "저장소\t경로\t점수(변경×줄)\t변경(%s)\t줄\n"},
		"history.no_path":        {En: "No history for this path (a file, or a directory up to two levels deep).", Ko: "이 경로의 이력이 없습니다(파일 또는 2단계까지의 디렉터리)."},
		"history.owner_churn":    {En: "  %s\tchanges %d\t", Ko: "  %s\t변경 %d\t"},
		"history.coupled_header": {En: "Repository\tPath\tChanged together\tTimes\tConfidence (%s)\n", Ko: "저장소\t경로\t함께 바뀐 파일\t횟수\t신뢰도(%s)\n"},
	})
}
