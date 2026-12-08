package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of the server (atlas with no subcommand), the usage text, and the
// ws / sync / source add-git commands (main.go, registry.go, cli.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"flag.verbose":    {En: "also print routine details (applied migrations)", Ko: "일상 세부 정보도 출력(적용한 마이그레이션)"},
		"flag.version":    {En: "print the version and exit", Ko: "버전을 출력하고 종료"},
		"flag.port":       {En: "port (0 = %d; a free port when it is taken)", Ko: "포트 (0 = %d, 사용 중이면 빈 포트)"},
		"flag.data_dir":   {En: "data folder (where atlas.db is)", Ko: "데이터 폴더 (atlas.db 위치)"},
		"flag.no_browser": {En: "do not open the browser on start", Ko: "시작할 때 브라우저를 열지 않음"},
		"flag.lang":       {En: "output language: en or ko; when not given ATLAS_LANG, then the locale (LC_ALL, LC_MESSAGES, LANG), then en", Ko: "출력 언어: en 또는 ko. 없으면 ATLAS_LANG, 그다음 로캘(LC_ALL·LC_MESSAGES·LANG), 그다음 en"},

		"serve.already_running": {En: "atlas is already running: %s", Ko: "atlas 가 이미 실행 중입니다: %s"},
		"serve.running": {En: "\natlas is running: %s\ndata: %s\nPress Ctrl+C in this window to stop.\n\n",
			Ko: "\natlas 실행 중: %s\n데이터: %s\n종료하려면 이 창에서 Ctrl+C 를 누르세요.\n\n"},
		"serve.stopping":       {En: "Stopping...", Ko: "종료합니다..."},
		"serve.port_busy":      {En: "port %d is not available: %w", Ko: "포트 %d 를 사용할 수 없습니다: %w"},
		"serve.browser_failed": {En: "could not open the browser (%v). Open %s yourself.", Ko: "브라우저를 열지 못했습니다(%v). 직접 %s 를 여세요."},

		"usage.header":  {En: "Usage:", Ko: "사용법:"},
		"usage.all":     {En: "All commands: atlas -h", Ko: "모든 명령: atlas -h"},
		"usage.wrong":   {En: "atlas %s: missing or wrong arguments — usage: atlas %s -h", Ko: "atlas %s: 인자가 없거나 틀렸습니다 — 사용법: atlas %s -h"},
		"usage.flag":    {En: "all commands and flags: atlas -h", Ko: "모든 명령과 플래그: atlas -h"},
		"usage.unknown": {En: "atlas: unknown command %q — all commands: atlas -h\n", Ko: "atlas: 모르는 명령 %q — 모든 명령: atlas -h\n"},
		"usage.footer": {En: "<workspace> is an id or a name. Output language: --lang ko|en, ATLAS_LANG, or the locale (default English).",
			Ko: "<작업공간> 은 id 또는 이름. 출력 언어: --lang ko|en, ATLAS_LANG, 또는 로캘(기본 영어)."},
		"usage.footer_lang": {En: "Output language: --lang ko|en, ATLAS_LANG, or the locale (default English).",
			Ko: "출력 언어: --lang ko|en, ATLAS_LANG, 또는 로캘(기본 영어)."},
		"usage.version": {En: "  atlas version      (same as atlas -version)", Ko: "  atlas version      (atlas -version 과 같음)"},
		"usage.ws": {En: "  atlas [--data-dir DIR] ws create <name>\n  atlas [--data-dir DIR] ws list",
			Ko: "  atlas [--data-dir DIR] ws create <이름>\n  atlas [--data-dir DIR] ws list"},
		"usage.sync": {En: "  atlas [--data-dir DIR] sync <workspace>      (waits until done, then prints one line per repository)",
			Ko: "  atlas [--data-dir DIR] sync <작업공간>      (끝날 때까지 기다린 뒤 저장소별 결과 출력)"},

		"ws.created":     {En: "Created the workspace: %s (%s)", Ko: "작업 공간을 만들었습니다: %s (%s)"},
		"ws.none":        {En: "No workspaces yet — make one: atlas init <folder> --name <name>", Ko: "작업 공간이 아직 없습니다 — 만들기: atlas init <폴더> --name <이름>"},
		"ws.list_header": {En: "ID\tName\tCreated", Ko: "ID\t이름\t만든 시각"},

		"source.registered":         {En: "registered", Ko: "등록"},
		"source.already_registered": {En: "already registered", Ko: "이미 등록됨"},

		"sync.no_sources":   {En: "No git sources are registered.", Ko: "등록된 git 소스가 없습니다."},
		"sync.total":        {En: "Total %.1fs", Ko: "전체 %.1f초"},
		"sync.failed":       {En: "%d repository snapshot(s) failed", Ko: "%d개 저장소 스냅샷 실패"},
		"sync.header":       {En: "Repository\tCommit\tFiles\tExcluded\tMasked\tSubmodules(linked)\tTime(s)\tState\t", Ko: "저장소\t커밋\t파일\t제외\t마스킹\t서브모듈(연결)\t소요(초)\t상태\t"},
		"sync.job_failed":   {En: "failed: %s", Ko: "실패: %s"},
		"sync.new_snapshot": {En: "new snapshot", Ko: "새 스냅샷"},
		"sync.unchanged":    {En: "unchanged (skipped)", Ko: "변경 없음(건너뜀)"},
	})
}
