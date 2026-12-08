package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas impact` (cli_impact.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.impact": {
			En: "  atlas [--data-dir DIR] impact <workspace> --symbol <[source:]path[#name]> … | --diff <source> <base>..<head> | --pr [<source>] <number>\n" +
				"      [--depth N] [--predict \"places that may break, …\"] [--no-llm] [--json]\n" +
				"      (change impact: reverse call, import, HTTP and DB graph + co-changes, policies, tests and what was not seen)",
			Ko: "  atlas [--data-dir DIR] impact <작업공간> --symbol <[소스:]경로[#이름]> … | --diff <소스> <base>..<head> | --pr [<소스>] <번호>\n" +
				"      [--depth N] [--predict \"깨질 것 같은 곳, …\"] [--no-llm] [--json]\n" +
				"      (변경 영향: 역방향 호출·import·HTTP·DB 그래프 + 함께 바뀜·정책·테스트·보지 못한 것)"},

		"impact.failed": {En: "impact analysis failed: %s", Ko: "영향 분석 실패: %s"},
	})
}
