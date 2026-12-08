package httpapi

import "github.com/forgen-team/atlas/internal/i18n"

// Words of the 오늘 cards (today*.go, rule_changes.go), in the server's
// language (i18n.Current). The section titles of 맞는지 볼 것 come from
// internal/review.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.today.see_all":           {En: "See all", Ko: "모두 보기"},
		"srv.today.verdict_short":     {En: "Verdicts are made in the Mac app", Ko: "판정은 맥 단독판에서 해요"},
		"srv.today.verdict":           {En: "This copy was uploaded from a Mac, so verdicts are made in the Mac app", Ko: "맥에서 올린 사본이라 판정은 맥 단독판에서 해요"},
		"srv.today.review":            {En: "To check", Ko: "맞는지 볼 것"},
		"srv.today.review_n":          {En: "%d to check", Ko: "맞는지 볼 것 %d개"},
		"srv.today.ask":               {En: "Questions", Ko: "물어볼 것"},
		"srv.today.ask_n":             {En: "%d questions", Ko: "물어볼 것 %d개"},
		"srv.today.todo":              {En: "To do", Ko: "처리할 것"},
		"srv.today.failures_n":        {En: "%d collections failed", Ko: "수집 실패 %d곳"},
		"srv.today.rule_more":         {En: "%[2]d more rules in %[1]s", Ko: "같은 파일 %s 규칙 %d개 더"},
		"srv.today.term_more":         {En: "%s and %d more pairs", Ko: "%s 외 %d쌍"},
		"srv.today.term_meta":         {En: "Go through them one by one: ‘same meaning / not the same’", Ko: "한 줄씩 ‘같은 말이에요 / 아니에요’로 훑어요"},
		"srv.today.none":              {En: "None", Ko: "없어요"},
		"srv.today.badge.conflict":    {En: "Off", Ko: "어긋남"},
		"srv.today.badge.changed":     {En: "Edit", Ko: "바뀜"},
		"srv.today.collect":           {En: "Collection", Ko: "수집"},
		"srv.today.never_collected":   {En: "Not collected yet", Ko: "아직 모으지 않았어요"},
		"srv.today.last_collected":    {En: "Last collected %s", Ko: "마지막 수집 %s"},
		"srv.today.collect_ok":        {En: "%s · OK", Ko: "%s · 정상"},
		"srv.today.collect_failed":    {En: "%s · %d failed · %s", Ko: "%s · 실패 %d · %s"},
		"srv.today.ask_people":        {En: "Ask %s", Ko: "물어볼 사람 %s"},
		"srv.today.kind.symbols":      {En: "Code targets", Ko: "코드 대상"},
		"srv.today.kind.diff":         {En: "Branch comparison", Ko: "브랜치 비교"},
		"srv.today.kind.pr":           {En: "PR", Ko: "PR"},
		"srv.today.untitled":          {En: "Untitled conversation", Ko: "제목 없는 대화"},
		"srv.today.conversation":      {En: "Conversation", Ko: "대화"},
		"srv.today.impact":            {En: "Impact analysis", Ko: "영향 분석"},
		"srv.today.code":              {En: "Code", Ko: "코드"},
		"srv.today.viewed":            {En: "viewed %s", Ko: "%s 봄"},
		"srv.today.resume":            {En: "Pick up where you left off", Ko: "이어 보기"},
		"srv.today.changes":           {En: "Rule changes", Ko: "규칙 바뀜"},
		"srv.today.changes_n":         {En: "%d rule changes this week", Ko: "이번 주 규칙 바뀜 %d건"},
		"srv.today.setup":             {En: "First use", Ko: "첫 사용"},
		"srv.today.setup_label":       {En: "First use %d/3 · %s", Ko: "첫 사용 %d/3 · %s"},
		"srv.today.continue":          {En: "Continue", Ko: "이어 하기"},
		"srv.today.step.ws":           {En: "Create a workspace", Ko: "작업 공간 만들기"},
		"srv.today.step.ws_text":      {En: "There is no workspace yet", Ko: "작업 공간이 아직 없어요"},
		"srv.today.step.repo":         {En: "Choose repositories", Ko: "저장소 고르기"},
		"srv.today.step.repo_text":    {En: "Choose the repository folders to collect", Ko: "모을 저장소 폴더를 골라 주세요"},
		"srv.today.step.repo_action":  {En: "Add repository folder", Ko: "저장소 폴더 추가"},
		"srv.today.step.first":        {En: "First collection", Ko: "첫 수집"},
		"srv.today.step.first_text":   {En: "The first collection takes a few minutes", Ko: "처음 모으는 데 몇 분 걸려요"},
		"srv.today.step.first_action": {En: "Collect now", Ko: "지금 수집"},
		"srv.today.when.now":          {En: "just now", Ko: "방금"},
		"srv.today.when.min":          {En: "%d min ago", Ko: "%d분 전"},
		"srv.today.when.hour":         {En: "%d h ago", Ko: "%d시간 전"},
		"srv.today.when.yesterday":    {En: "yesterday %s", Ko: "어제 %s"},
	})
}
