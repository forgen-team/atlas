//go:build witems

package main

import (
	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/i18n"
)

// Messages of `atlas collector` (cli_collector.go, collector_targets.go,
// collector_requests.go). The job runs under launchd / systemd with no
// ATLAS_LANG or locale, so its log is English unless the job's environment sets one.
//
// Not translated on purpose: the reasons sent to Witems (req.done, the
// Applied.Errors lines) and the source names a plan adds. They are data the
// Korean Witems screen shows, not output of this command.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.collector": {
			En: "  atlas [--data-dir DIR] collector --setup\n" +
				"      (saves the Witems address, the Mac connection token (atc_… made in Witems › Knowledge › Settings › Mac connection) and the repository root folder (default ~/repo) to collector.json (0600))\n" +
				"  atlas [--data-dir DIR] collector [--if-due]\n" +
				"      (as the Witems collection plan says: report the repository list → fetch the plan → apply it to each workspace → collect → audit → upload the full copy → report the result.\n" +
				"       It checks the [Collect now] requests of Witems first and collects those workspaces right away, past the daily rule. --if-due does the rest only once an hour when nothing is requested)\n" +
				"  atlas [--data-dir DIR] collector --workspace <workspace> [--workspace …] [--if-due]\n" +
				"      (without the plan, only these workspaces: collect (git snapshots, external sources) → audit → upload the full copy. --if-due runs once a day (an hour later after a failure))\n" +
				"  atlas [--data-dir DIR] collector --install-agent [--workspace <workspace> …] | --uninstall-agent\n" +
				"      (launchd job " + collector.AgentLabel + " on a Mac, systemd user timer " + collector.UnitName + " on Linux — wakes every 5 minutes, only checks for [Collect now] requests, and collects each workspace once a day. Without --workspace it follows the Witems collection plan)",
			Ko: "  atlas [--data-dir DIR] collector --setup\n" +
				"      (Witems 주소, 맥 연결 토큰(Witems › 지식 › 설정 › 맥 연결에서 만든 atc_…), 저장소 루트 폴더(기본 ~/repo)를 collector.json(0600)에 저장)\n" +
				"  atlas [--data-dir DIR] collector [--if-due]\n" +
				"      (Witems 수집 구성대로: 저장소 목록 알리기 → 구성 받기 → 작업 공간마다 적용 → 수집 → 자동 점검 → 전체 사본 올리기 → 결과 알리기.\n" +
				"       Witems 의 [지금 모으기] 요청을 먼저 확인해 그 작업 공간은 하루 규칙 없이 바로 모은다. --if-due 는 요청이 없으면 1시간에 한 번만 나머지를 한다)\n" +
				"  atlas [--data-dir DIR] collector --workspace <작업공간> [--workspace …] [--if-due]\n" +
				"      (구성 없이 이 작업 공간만: 수집(git 스냅샷·외부 소스) → 자동 점검 → 전체 사본 올리기. --if-due 는 하루 한 번만(실패면 1시간 뒤))\n" +
				"  atlas [--data-dir DIR] collector --install-agent [--workspace <작업공간> …] | --uninstall-agent\n" +
				"      (맥은 launchd 작업 " + collector.AgentLabel + ", 리눅스는 systemd user 타이머 " + collector.UnitName + " — 5분마다 깨어 [지금 모으기] 요청만 확인하고, 작업 공간마다 하루 한 번. --workspace 가 없으면 Witems 수집 구성대로)"},

		// cli_collector.go
		"collector.removed":        {En: "Removed: %s", Ko: "제거했어요: %s"},
		"collector.install_ws":     {En: "workspace %q: %w", Ko: "작업 공간 %q: %w"},
		"collector.plan_target":    {En: "the workspaces of the Witems collection plan", Ko: "Witems 수집 구성의 작업 공간"},
		"collector.installed":      {En: "Installed: %s (checks for [Collect now] requests every 5 minutes, runs once a day per workspace — target: %s, log %s)", Ko: "설치했어요: %s (5분마다 [지금 모으기] 요청 확인, 작업 공간마다 하루 한 번 실행 — 대상: %s, 기록 %s)"},
		"collector.linger":         {En: "To keep it running while you are logged out: loginctl enable-linger $USER", Ko: "로그인하지 않은 동안에도 돌리려면: loginctl enable-linger $USER"},
		"collector.open_failed":    {En: "%s %s: could not open: %v", Ko: "%s %s: 열지 못했어요: %v"},
		"collector.paused_unknown": {En: "  %s: could not read whether it is paused (collecting): %v", Ko: "  %s: 일시 중지 여부를 읽지 못했어요(모읍니다): %v"},
		"collector.paused_skip":    {En: "  %s: paused — not collecting (turn it on again in Settings › Collection › %s)", Ko: "  %s: 일시 중지됨 — 모으지 않아요(설정 › 수집 › %s 에서 다시 켜기)"},

		// collector_requests.go
		// collector_impact.go
		"collector.impact_start":           {En: "%s: impact analysis requested in Witems (%s)", Ko: "%s: Witems 에서 요청한 영향 분석(%s)"},
		"collector.impact_sent":            {En: "  %s: impact run %s sent (%s)", Ko: "  %s: 영향 분석 결과 %s 를 올렸어요(%s)"},
		"collector.impact_failed":          {En: "  %s: impact request %s failed: %v", Ko: "  %s: 영향 분석 요청 %s 실패: %v"},
		"collector.impact_stage_failed":    {En: "  impact request %s: could not report the failure: %v", Ko: "  영향 분석 요청 %s: 실패를 알리지 못했어요: %v"},
		"collector.impact_analyze_problem": {En: "  %s: the analysis failed (stored on the run): %v", Ko: "  %s: 분석이 실패했어요(결과에 남김): %v"},
		"collector.impact_no_workspace":    {En: "no workspace %s on this Mac (the copy came from another Mac?)", Ko: "이 맥에 작업 공간 %s 이(가) 없어요(다른 맥이 올린 사본인가요?)"},
		"collector.impact_kind":            {En: "input kind %q is not analysed on the Mac (branch and PR only)", Ko: "입력 종류 %q 는 맥에서 분석하지 않아요(브랜치·PR 만)"},
		"collector.stage_failed":           {En: "  %s: could not report the Collect now stage (%s): %v", Ko: "  %s: 지금 모으기 단계(%s)를 알리지 못했어요: %v"},

		// collector_targets.go
		"collector.tick_failed":      {En: "  could not write %s: %v", Ko: "  %s 을 쓰지 못했어요: %v"},
		"collector.inventory_failed": {En: "could not upload the repository list: %w", Ko: "저장소 목록을 올리지 못했어요: %w"},
		"collector.inventory_sent":   {En: "%s reported %d repositories to Witems (roots %s)", Ko: "%s 저장소 %d개 목록을 Witems 에 알렸어요(루트 %s)"},
		"collector.plan_failed":      {En: "could not fetch the collection plan: %w", Ko: "수집 구성을 받지 못했어요: %w"},
		"collector.no_targets":       {En: "  no workspace was made in Witems › Knowledge › Collection, so there is nothing to upload", Ko: "  Witems › 지식 › 수집에서 만든 작업 공간이 없어 올릴 것이 없어요"},
		"collector.target_paused":    {En: "  %s: paused — not applying or collecting", Ko: "  %s: 일시 중지됨 — 적용·수집하지 않아요"},
		"collector.apply_failed":     {En: "  %s: could not apply: %s", Ko: "  %s: 적용하지 못했어요: %s"},
		"collector.applied":          {En: "  %s: applied — added %d · on %d · off %d · settings changed %d · repositories %d · external sources %d", Ko: "  %s: 적용 — 추가 %d · 켬 %d · 끔 %d · 설정 바뀜 %d · 저장소 %d개 · 외부 소스 %d개"},
		"collector.apply_problem":    {En: "    problem: %s", Ko: "    문제: %s"},
		"collector.report_failed":    {En: "could not report the result: %w", Ko: "결과를 알리지 못했어요: %w"},
		"collector.run_start":        {En: "%s %s: collect → audit → upload the full copy", Ko: "%s %s: 수집 → 자동 점검 → 전체 사본 올리기"},
		"collector.collect_problem":  {En: "  problem while collecting or auditing (uploading what there is): %v", Ko: "  수집·점검 중 문제(있는 것을 올립니다): %v"},
		"collector.run_failed":       {En: "  failed: %v", Ko: "  실패: %v"},
	})
}
