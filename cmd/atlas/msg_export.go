//go:build punisher

package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas export-cards` (cli_export.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.export": {
			En: "  atlas [--data-dir DIR] export-cards <workspace> [--to punisher|json|csv] [--punisher-url URL]\n" +
				"      (punisher: sends confirmed policy and term cards as review cards · json/csv: writes them to standard output for copying\n" +
				"       --punisher-url is saved to the workspace setting export.punisher_url)",
			Ko: "  atlas [--data-dir DIR] export-cards <작업공간> [--to punisher|json|csv] [--punisher-url URL]\n" +
				"      (punisher: 확인된 정책·용어 카드를 복습 카드로 보냄 · json/csv: 복사용으로 표준 출력에 씀\n" +
				"       --punisher-url 은 작업 공간 설정 export.punisher_url 에 저장)",
		},
		"export.result": {En: "sent %d · unchanged %d · evidence-changed synced %d · failed %d\n", Ko: "보냄 %d · 변경 없음 %d · 근거 바뀜 전파 %d · 실패 %d\n"},
		"export.failed": {En: "  failed %s: %s\n", Ko: "  실패 %s: %s\n"},
		"export.err":    {En: "%d cards failed to export", Ko: "%d개 카드 내보내기 실패"},
	})
}
