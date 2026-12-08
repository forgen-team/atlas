package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas graph` (cli_graph.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.graph": {
			En: "  atlas [--data-dir DIR] graph <workspace> [--areas | --repos | --component <id>]   (group components, build the graph and system cards)",
			Ko: "  atlas [--data-dir DIR] graph <작업공간> [--areas | --repos | --component <id>]   (컴포넌트 묶기·그래프·system 카드)"},
		"graph.help": {
			En: "atlas graph <workspace>                  rebuild components, area candidates, the component graph and system cards\n" +
				"  reads for review: --areas (area candidates and members) | --repos (components per repository) | --component <id> (node detail)",
			Ko: "atlas graph <작업공간>                  컴포넌트 묶기·영역 후보·컴포넌트 그래프·system 카드 다시 만들기\n" +
				"  판정용 조회: --areas (영역 후보와 구성) | --repos (저장소별 컴포넌트) | --component <id> (노드 상세)"},

		"graph.failed":        {En: "graph failed: %s", Ko: "graph 실패: %s"},
		"graph.header":        {En: "repository\trole\tcode files\tcomponents\tmin\tmedian\tmax\t", Ko: "저장소\t역할\t코드 파일\t컴포넌트\t최소\t중간\t최대\t"},
		"graph.summary":       {En: "%d components %v · %d area candidates (%d member components) · %d component edge pairs", Ko: "컴포넌트 %d개 %v · 영역 후보 %d개(소속 컴포넌트 %d개) · 컴포넌트 엣지 %d쌍"},
		"graph.cards":         {En: "system cards: new %d · updated %d · kept %d · archived %d (claims added %d, removed %d)", Ko: "system 카드: 새로 %d · 갱신 %d · 그대로 %d · 보관 %d (주장 추가 %d, 삭제 %d)"},
		"graph.time":          {En: "graph %.1fs · total %.1fs", Ko: "graph %.1f초 · 전체 %.1f초"},
		"graph.area_head":     {En: "■ %s  components %d · files %d · routes %d · tables %d · risk %d", Ko: "■ %s  컴포넌트 %d · 파일 %d · 라우트 %d · 표 %d · 위험 %d"},
		"graph.no_area":       {En: "    (%d components without an area — see --repos)", Ko: "    (영역 없는 컴포넌트 %d개 — --repos 로 보기)"},
		"graph.area_member":   {En: "    %s/%s  files %d · routes %d  %s", Ko: "    %s/%s  파일 %d · 라우트 %d  %s"},
		"graph.repo_head":     {En: "■ %s (%s)  components %d · files %d", Ko: "■ %s (%s)  컴포넌트 %d · 파일 %d"},
		"graph.repo_row":      {En: "    %s\tfiles %d\troutes %d\tcohesion %s\t%s\t%s", Ko: "    %s\t파일 %d\t라우트 %d\t응집 %s\t%s\t%s"},
		"graph.comp_head":     {En: "%s/%s  (%s, %s)\n  rule: %s\n  paths: %s", Ko: "%s/%s  (%s, %s)\n  규칙: %s\n  경로: %s"},
		"graph.comp_area":     {En: "  area candidate: %s [%s]", Ko: "  영역 후보: %s [%s]"},
		"graph.comp_totals":   {En: "  files %d · lines %d · routes %d · tables %d · system card %s", Ko: "  파일 %d · 줄 %d · 라우트 %d · 표 %d · system 카드 %s"},
		"graph.entry_route":   {En: "  entrypoint route %s (%s)", Ko: "  진입점 라우트 %s (%s)"},
		"graph.entry_export":  {En: "  entrypoint export %s (%s:%d, %d calls from other components)", Ko: "  진입점 export %s (%s:%d, 다른 컴포넌트에서 %d회)"},
		"graph.dep_to":        {En: "depends on →", Ko: "의존 →"},
		"graph.dep_from":      {En: "← depended on by", Ko: "← 의존받음"},
		"graph.person":        {En: "  person %s %.0f%% (%d changes)", Ko: "  사람 %s %.0f%% (변경 %d)"},
		"graph.risk":          {En: "  risk: hotspots %d · co-changes %d · single owner %d · hotfixes %d · untested %d", Ko: "  위험: 핫스팟 %d · 함께 바뀜 %d · 1인 소유 %d · 핫픽스 %d · 테스트 공백 %d"},
		"graph.shallow_none":  {En: "  risk: not computed — the repository is a shallow clone with no earlier history", Ko: "  위험: 계산하지 않음 — 저장소가 이전 이력 없는 얕은 클론"},
		"graph.shallow":       {En: "  (shallow clone: history signals count %d commits)", Ko: "  (얕은 클론: 이력 신호는 커밋 %d개 기준)"},
		"graph.unseen":        {En: "  not seen: %s\n  card kind coverage: %s", Ko: "  보지 못한 것: %s\n  카드 종류 커버리지: %s"},
		"graph.none":          {En: "none", Ko: "없음"},
		"graph.coverage_kind": {En: "%s(confirmed %d)", Ko: "%s(확인 %d)"},
	})
}
