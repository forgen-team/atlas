//go:build witems

package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas fullcopy` (cli_fullcopy.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.fullcopy": {
			En: "  atlas fullcopy keep --from <old.db> --into <current.db> [--dry-run]\n" +
				"      (carries the rows the Witems server wrote into an earlier full copy — questions and their turns, LLM calls and egress log, impact and eval runs — into the current one. Stop the app first. --dry-run prints the rows per table and changes nothing)",
			Ko: "  atlas fullcopy keep --from <이전.db> --into <현재.db> [--dry-run]\n" +
				"      (Witems 서버가 이전 전체 사본에 쓴 행(묻기 thread·turn, LLM 호출·외부 전송 기록, 변경 영향·평가 실행)을 현재 사본으로 옮긴다. 앱을 먼저 멈출 것. --dry-run 은 표별 행 수만 보여 주고 아무것도 바꾸지 않는다)"},
		"fullcopy.dry_run": {En: "dry run: %d rows would be carried (nothing changed)", Ko: "드라이런: %d행을 옮길 예정(바꾼 것 없음)"},
		"fullcopy.kept":    {En: "carried %d rows", Ko: "%d행을 옮겼어요"},
	})
}
