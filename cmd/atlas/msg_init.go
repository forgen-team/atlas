package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas init` (cli_init.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.init": {
			En: "  atlas [--data-dir DIR] init <folder>... [--name NAME] [--exclude PATTERN]... [--no-open]\n" +
				"      (make a workspace from the git repositories under the folders → collect → read code → map → policy candidates (no LLM) → UI. Run again to resume)",
			Ko: "  atlas [--data-dir DIR] init <폴더>... [--name 이름] [--exclude 패턴]... [--no-open]\n" +
				"      (폴더 아래 git 저장소로 작업 공간 만들기 → 수집 → 코드 읽기 → 지도 → 정책 후보(LLM 없이) → 화면. 다시 실행하면 이어서)"},

		"init.step.find":      {En: "Find repositories", Ko: "저장소 찾기"},
		"init.step.workspace": {En: "Workspace", Ko: "작업 공간"},
		"init.step.add":       {En: "Add git sources", Ko: "git 소스 추가"},
		"init.step.sync":      {En: "Collect (snapshots, git history)", Ko: "수집(스냅샷·git 이력)"},
		"init.step.extract":   {En: "Read code (symbols, imports, calls, routes)", Ko: "코드 읽기(심볼·import·호출·라우트)"},
		"init.step.graph":     {En: "Map (components, areas, system cards)", Ko: "지도(컴포넌트·영역·system 카드)"},
		"init.step.policy":    {En: "Policy candidates (no LLM)", Ko: "정책 후보(LLM 없이)"},

		"init.step_failed":     {En: "failed", Ko: "실패했어요"},
		"init.rerun_resumes":   {En: "Fix it and run the same command again: finished steps are skipped.", Ko: "고친 뒤 같은 명령을 다시 실행하면 끝난 단계는 건너뛰고 이어서 해요."},
		"init.step_done":       {En: "%s (%.1fs)", Ko: "%s (%.1f초)"},
		"init.finished":        {En: "Done — %.1fs in total", Ko: "끝났어요 — 전체 %.1f초"},
		"init.repos_failed":    {En: "%d repositories failed:", Ko: "저장소 %d개는 실패했어요:"},
		"init.rerun_repos":     {En: "Fix them and run the same command again: only those repositories run again.", Ko: "고친 뒤 같은 명령을 다시 실행하면 그 저장소만 다시 해요."},
		"init.open_hint":       {En: "UI: run `%s`, then open http://127.0.0.1:%d%s", Ko: "화면: `%s` 를 실행한 뒤 http://127.0.0.1:%d%s 를 여세요."},
		"init.failed_count":    {En: "%d repositories failed", Ko: "저장소 %d개 실패"},
		"init.not_folder":      {En: "not a folder: %s", Ko: "폴더가 아니에요: %s"},
		"init.no_repos":        {En: "found no git repository (looking %d levels below the folders): %s", Ko: "git 저장소를 찾지 못했어요(폴더 아래 %d단계까지 봐요): %s"},
		"init.found":           {En: "%d", Ko: "%d개"},
		"init.found_excluded":  {En: " (%d left out by --exclude)", Ko: " (--exclude 로 %d개 뺐어요)"},
		"init.found_empty":     {En: " (left out, no commit yet: %s)", Ko: " (커밋이 없어 뺐어요: %s)"},
		"init.ws_exists":       {En: "already exists — resuming", Ko: "이미 있어요 — 이어서 해요"},
		"init.ws_created":      {En: "created", Ko: "만들었어요"},
		"init.none_registered": {En: "no repository was registered", Ko: "등록한 저장소가 없어요"},
		"init.added":           {En: "new %d · already there %d", Ko: "새로 %d · 이미 있음 %d"},
		"init.not_git":         {En: "%s: the folder is gone or is not a git repository", Ko: "%s: 폴더가 없거나 git 저장소가 아니에요"},
		"init.no_snapshot":     {En: "could not make any snapshot", Ko: "스냅샷을 하나도 만들지 못했어요"},
		"init.snapshots":       {En: "snapshots %d (unchanged %d)", Ko: "스냅샷 %d (그대로 %d)"},
		"init.no_code":         {En: "could not read any code", Ko: "코드를 하나도 읽지 못했어요"},
		"init.extracted":       {En: "repositories %d · files %d · symbols %d · routes %d", Ko: "저장소 %d · 파일 %d · 심볼 %d · 라우트 %d"},
		"init.unchanged":       {En: " (unchanged)", Ko: " (그대로)"},
		"init.graph":           {En: "components %d · area candidates %d · system cards %d%s", Ko: "컴포넌트 %d · 영역 후보 %d · system 카드 %d%s"},
		"init.policy":          {En: "policy candidates %d · terms %d · questions %d%s", Ko: "정책 후보 %d · 용어 %d · 질문 %d%s"},
	})
}

// Folders init passed over (findRepos → skippedFolders), one line each.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"init.skipped":          {En: "skipped %s: %s", Ko: "%s 건너뜀: %s"},
		"init.skipped_no_git":   {En: "no git repository in it (looked %d levels down)", Ko: "안에 git 저장소가 없어요(%d단계 아래까지 봤어요)"},
		"init.skipped_git_file": {En: "a worktree or submodule checkout (.git is a file)", Ko: "워크트리나 서브모듈 체크아웃이에요(.git 이 파일)"},
	})
}
