package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas extract` (cli_extract.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.extract": {
			En: "  atlas [--data-dir DIR] extract <workspace> [--force]   (extract symbols, imports, calls and routes from each latest snapshot)",
			Ko: "  atlas [--data-dir DIR] extract <작업공간> [--force]   (최신 스냅샷마다 심볼·import·호출·라우트 추출)"},

		"extract.no_snapshot": {En: "No snapshot yet. Run atlas sync first.", Ko: "스냅샷이 없습니다. 먼저 atlas sync 를 실행하세요."},
		"extract.total":       {En: "total %.1fs", Ko: "전체 %.1f초"},
		"extract.failed":      {En: "extraction failed for %d repositories", Ko: "%d개 저장소 추출 실패"},
		"extract.row_failed":  {En: "failed: %s", Ko: "실패: %s"},
		"extract.header": {
			En: "repository\tfiles\tsymbols\timports resolved\t(external)\tsubmodules\tcalls resolved\tname_only\troutes\tHTTP calls\tHTTP edges\ttables\tdb edges\tunseen\ttime (s)\t",
			Ko: "저장소\t파일\t심볼\timport 해석\t(외부)\t서브모듈\t호출 resolved\tname_only\t라우트\tHTTP 호출\tHTTP 엣지\t표\tdb 엣지\t보지 못함\t소요(초)\t"},
	})
}
