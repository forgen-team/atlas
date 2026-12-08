package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas review-pr` (cli_reviewpr.go). The comment text itself is
// made by internal/prreview in the --lang language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.review-pr": {
			En: "  atlas [--data-dir DIR] review-pr <workspace> (--base <ref> --head <ref> | --pr <number>) [--source NAME]\n" +
				"      [--format md|json] [--lang ko|en] [--hide-card-titles] [--summary] [--depth N] [--max N]\n" +
				"      (PR review comment: the business rules it touches, impact scope, people to ask, missing tests. No LLM, no source code.\n" +
				"       --pr finds the branches with gh pr view in the repository folder. Only --summary calls the workspace's AI provider.)",
			Ko: "  atlas [--data-dir DIR] review-pr <작업공간> (--base <ref> --head <ref> | --pr <번호>) [--source 이름]\n" +
				"      [--format md|json] [--lang ko|en] [--hide-card-titles] [--summary] [--depth N] [--max N]\n" +
				"      (PR 검토 코멘트: 건드리는 업무 규칙·영향 범위·물어볼 사람·빠진 테스트. LLM 없이, 코드 원문 없이.\n" +
				"       --pr 은 저장소 폴더에서 gh pr view 로 브랜치를 찾아요. --summary 만 작업 공간의 AI 공급자를 불러요.)"},

		"reviewpr.impact_failed": {En: "impact analysis failed: %s", Ko: "영향 분석 실패: %s"},
		"reviewpr.no_changes":    {En: "No changes between %s and %s — nothing to review.", Ko: "%s 와 %s 사이에 바뀐 것이 없어요 — 검토할 게 없어요."},
		"reviewpr.no_source":     {En: "no git source %q (sources: %s)", Ko: "git 소스 %q 가 없어요 (있는 소스: %s)"},
		"reviewpr.pick_source":   {En: "the workspace has %d git sources — pick one with --source (%s)", Ko: "git 소스가 %d개예요 — --source 로 하나를 골라요 (%s)"},
		"reviewpr.gh_no_branch":  {En: "gh pr view %d: could not read the branches (%v)", Ko: "gh pr view %d: 브랜치를 읽지 못했어요 (%v)"},
		"reviewpr.no_base":       {En: "PR #%d: the base branch %s is not in this repository — run git fetch origin %s and try again", Ko: "PR #%d 의 기준 브랜치 %s 가 이 저장소에 없어요 — git fetch origin %s 뒤 다시 해요"},
		"reviewpr.no_head":       {En: "PR #%d: the head commit %.10s is not in this repository — run git fetch origin pull/%d/head and try again", Ko: "PR #%d 의 head 커밋 %.10s 가 이 저장소에 없어요 — git fetch origin pull/%d/head 뒤 다시 해요"},
	})
}
