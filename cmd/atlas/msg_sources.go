package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas source` and `atlas pull` (cli_sources.go); pull is listed under source.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.source": {
			En: "  atlas [--data-dir DIR] source add-git <workspace> <path>...\n" +
				"  atlas [--data-dir DIR] source add <workspace> <kind> [--name NAME] [--config '<json>'] --token-env ENV_VAR\n" +
				"  atlas [--data-dir DIR] source add <workspace> jira-claude|confluence-claude|slack-claude|notion-claude|bitbucket-claude [--name NAME] --config '<json>'   (no token: reads through the connector linked to Claude)\n" +
				"  atlas [--data-dir DIR] source add <workspace> github-gh [--name NAME] --config '{\"repos\":[\"owner/name\"]}'   (no token: reads with the gh login on this Mac)\n" +
				"  atlas [--data-dir DIR] source test <workspace> <source>\n" +
				"  atlas [--data-dir DIR] pull <workspace> [source]   (waits until done, then prints the result)",
			Ko: "  atlas [--data-dir DIR] source add-git <작업공간> <경로>...\n" +
				"  atlas [--data-dir DIR] source add <작업공간> <종류> [--name 이름] [--config '<json>'] --token-env 환경변수\n" +
				"  atlas [--data-dir DIR] source add <작업공간> jira-claude|confluence-claude|slack-claude|notion-claude|bitbucket-claude [--name 이름] --config '<json>'   (토큰 없음: Claude 에 연결된 커넥터로 읽음)\n" +
				"  atlas [--data-dir DIR] source add <작업공간> github-gh [--name 이름] --config '{\"repos\":[\"owner/name\"]}'   (토큰 없음: 이 맥의 gh 로그인으로 읽음)\n" +
				"  atlas [--data-dir DIR] source test <작업공간> <소스>\n" +
				"  atlas [--data-dir DIR] pull <작업공간> [소스]   (끝날 때까지 기다린 뒤 결과 출력)"},
		"source.token_env_needed": {En: "--token-env is needed (a token is never written on the command line)", Ko: "--token-env 가 필요합니다 (토큰은 명령줄에 직접 쓰지 않습니다)"},
		"source.added":            {En: "Registered: %s (%s) kind=%s config=%s\n", Ko: "등록: %s (%s) 종류=%s 설정=%s\n"},
		"source.test_failed":      {En: "test connection failed: %w", Ko: "시험 연결 실패: %w"},
		"source.test_ok":          {En: "Connected: account=%s reachable items=%d\n", Ko: "연결 성공: 계정=%s 접근 가능 항목=%d\n"},
		"source.token_scope":      {En: "Token scopes: %s\n", Ko: "토큰 범위: %s\n"},
		"source.warning":          {En: "Warning: %s\n", Ko: "경고: %s\n"},
		"pull.no_sources":         {En: "No external sources to pull.", Ko: "수집할 외부 소스가 없습니다."},
		"pull.failed":             {En: "pulling failed for %d sources", Ko: "%d개 소스 수집 실패"},
		"pull.header":             {En: "Source\tNew\tUpdated\tUnchanged\tMasked\tStored items\tTime(s)\tState", Ko: "소스\t새 항목\t갱신\t변경 없음\t마스킹\t저장된 항목\t소요(초)\t상태"},
		"pull.progress":           {En: "pulling… %d new items stored · %s elapsed", Ko: "수집 중… 새 항목 %d개 저장 · %s 경과"},
		"pull.done":               {En: "done", Ko: "완료"},
		"pull.links":              {En: "  Link chain\t%s\n", Ko: "  연결 체인\t%s\n"},
		"source.not_found":        {En: "source not found: %s", Ko: "소스를 찾을 수 없습니다: %s"},
	})
}
