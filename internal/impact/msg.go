package impact

import "github.com/forgen-team/atlas/internal/i18n"

// Screen lines of the impact analysis, in the server's language (i18n.Current).
// The evidence lines of the L7 summary (summary.go) are prompt text and stay.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.impact.no_extract": {En: "No code has been read yet, so the analysis could not run.", Ko: "아직 코드를 읽은 결과가 없어 분석하지 못했어요."},
		"srv.impact.failed":     {En: "Something went wrong and the analysis did not finish.", Ko: "분석 중 문제가 생겨 끝내지 못했어요."},

		// Bad inputs: stored with the run in the language of that moment.
		"srv.impact.bad.not_found":     {En: "The chosen files or symbols are not in the code that was read.", Ko: "고른 파일·심볼을 읽은 코드에서 찾지 못했어요."},
		"srv.impact.bad.kind":          {En: "Unknown input kind %q (symbols | diff | pr)", Ko: "알 수 없는 입력 종류 %q (symbols | diff | pr)"},
		"srv.impact.bad.diff_source":   {En: "A diff input needs a source.", Ko: "diff 입력에는 소스가 필요해요"},
		"srv.impact.bad.git_source":    {En: "Git source %q not found.", Ko: "git 소스 %q 를 찾지 못했어요"},
		"srv.impact.bad.revision":      {En: "Revision %q cannot be used.", Ko: "리비전 %q 를 쓸 수 없어요."},
		"srv.impact.bad.merge_base":    {En: "%s: no common ancestor of %s and %s.\n%v", Ko: "%s 에서 %s 와 %s 의 공통 조상을 찾지 못했어요.\n%v"},
		"srv.impact.bad.pick":          {En: "Pick at least one file or symbol.", Ko: "파일·심볼을 하나 이상 고르세요"},
		"srv.impact.bad.diff_fields":   {En: "A diff input needs a source, a base and a head.", Ko: "diff 입력에는 source·base·head 가 필요해요"},
		"srv.impact.bad.row":           {En: "The uploaded run has a bad %s.", Ko: "올린 분석 결과의 %s 이(가) 맞지 않아요"},
		"srv.impact.bad.pr_number":     {En: "A PR number is required.", Ko: "PR 번호가 필요해요"},
		"srv.impact.bad.depth":         {En: "Depth must be 1 to %d.", Ko: "깊이는 1~%d"},
		"srv.impact.bad.not_latest":    {En: "id %d is not in the latest snapshot.", Ko: "최신 스냅샷에 없는 id %d"},
		"srv.impact.bad.pr_branch":     {En: "The branch of PR #%d was not found in the %s repository. Collect, then analyze again.\n%v", Ko: "PR #%d 의 브랜치를 %s 저장소에서 찾지 못했어요. 수집 뒤 다시 분석해요.\n%v"},
		"srv.impact.bad.pr_missing":    {En: "PR #%d has not been collected (collect from Bitbucket, then try again).", Ko: "수집된 PR #%d 이(가) 없어요(Bitbucket 수집 후 다시)"},
		"srv.impact.bad.pr_repository": {En: "No git source matches the PR repository %q.", Ko: "PR 저장소 %q 에 맞는 git 소스가 없어요"},

		"srv.impact.note.not_found":      {En: "Target not found: %s", Ko: "찾지 못한 대상: %s"},
		"srv.impact.note.submodule":      {En: "Submodule pointer changed: %s (analyze that repository's changes separately)", Ko: "서브모듈 포인터가 바뀜: %s (그 저장소의 변경은 따로 분석하세요)"},
		"srv.impact.label.selected":      {En: "%d selected", Ko: "선택 %d개"},
		"srv.impact.label.default_base":  {En: "default branch", Ko: "기본 브랜치"},
		"srv.impact.bad.no_default_base": {En: "%s has no default branch (origin/HEAD, main or master): enter the base branch.", Ko: "%s 에 기본 브랜치(origin/HEAD·main·master)가 없어요. 기준 브랜치를 입력하세요."},

		"srv.impact.summary.decode":     {En: "Could not read the AI response: %s", Ko: "AI 응답을 해석하지 못했어요: %s"},
		"srv.impact.summary.verify":     {En: "Citation check failed: %s", Ko: "인용 검증 실패: %s"},
		"srv.impact.summary.record":     {En: "Could not save the check record: %s", Ko: "검증 기록 저장 실패: %s"},
		"srv.impact.summary.disabled":   {En: "The AI provider is off, so only the deterministic result is shown.", Ko: "AI 공급자가 꺼져 있어 결정적 결과만 보여 줘요."},
		"srv.impact.summary.no_consent": {En: "No summary yet: sending data out has not been agreed to (agree in Settings).", Ko: "외부 전송 동의 전이라 요약을 만들지 않았어요(설정에서 동의)."},

		"srv.impact.unseen.triggers": {En: "DB triggers and stored procedures", Ko: "DB 트리거·저장 프로시저"},
		"srv.impact.unseen.queues":   {En: "Queue and event consumers (message brokers)", Ko: "큐·이벤트 소비자(메시지 브로커)"},
		"srv.impact.unseen.config":   {En: "Behavior that changes with settings or environment variables", Ko: "설정·환경 변수로 바뀌는 동작"},
		"srv.impact.unseen.webhooks": {En: "Webhooks called by outside services", Ko: "외부 서비스가 부르는 웹훅"},

		"srv.impact.certainty.static":       {En: "static, confirmed", Ko: "정적 확정"},
		"srv.impact.certainty.scip":         {En: "static, confirmed (types)", Ko: "정적 확정(타입)"},
		"srv.impact.certainty.string_match": {En: "string match", Ko: "문자열 대조"},
		"srv.impact.certainty.file_import":  {En: "file import (names used unknown)", Ko: "파일 import(쓰는 이름 모름)"},
		"srv.impact.certainty.name_only":    {En: "name match only", Ko: "이름만 일치"},
		"srv.impact.certainty.related":      {En: "look together (guess)", Ko: "함께 볼 곳(추정)"},
		"srv.impact.kind.import":            {En: "import", Ko: "import"},
		"srv.impact.kind.submodule":         {En: "submodule import", Ko: "서브모듈 import"},
		"srv.impact.kind.call_resolved":     {En: "call", Ko: "호출"},
		"srv.impact.kind.call_name_only":    {En: "call (name only)", Ko: "호출(이름만)"},
		"srv.impact.kind.http":              {En: "HTTP call", Ko: "HTTP 호출"},
		"srv.impact.kind.db":                {En: "DB table", Ko: "DB 표"},
		"srv.impact.kind.db_shared":         {En: "uses the same table", Ko: "같은 표 사용"},
		"srv.impact.kind.sibling":           {En: "used together by the same file", Ko: "같은 파일이 함께 씀"},
		"srv.impact.kind.co_dependency":     {En: "uses the same target", Ko: "같은 대상을 함께 씀"},
		"srv.impact.kind.test_pair":         {En: "test pair", Ko: "테스트 짝"},
		"srv.impact.kind.same_target":       {En: "another path to the same outside target", Ko: "같은 외부 대상으로 가는 다른 경로"},
		"srv.impact.kind.helper":            {En: "shared helper of a caller", Ko: "호출한 쪽의 공용 도우미"},

		"srv.impact.md.title":        {En: "# Change impact: %s\n\n- Analyzed: %s · state %s\n", Ko: "# 변경 영향: %s\n\n- 분석: %s · 상태 %s\n"},
		"srv.impact.md.error":        {En: "- Error: %s\n", Ko: "- 오류: %s\n"},
		"srv.impact.md.stats":        {En: "- Changed directly %d · affected %d · total files %d · repositories %d\n", Ko: "- 직접 변경 %d · 영향 %d · 전체 파일 %d · 저장소 %d\n"},
		"srv.impact.md.unread":       {En: "- Changed code not in the map: %d changed files, %d of them code atlas has not read (a path it does not read, or new since the last collection)\n\n", Ko: "- 지도에 없는 코드 변경: 바뀐 파일 %d개 중 코드 %d개가 atlas 가 읽지 않은 코드예요(읽지 않는 경로이거나 마지막 수집 뒤 생긴 파일)\n\n"},
		"srv.impact.md.no_code":      {En: "- No code change: %d changed files (%s)\n\n", Ko: "- 코드 변경 없음: 바뀐 파일 %d개 (%s)\n\n"},
		"srv.impact.role.doc":        {En: "docs", Ko: "문서"},
		"srv.impact.role.config":     {En: "settings", Ko: "설정"},
		"srv.impact.role.test":       {En: "tests", Ko: "테스트"},
		"srv.impact.role.generated":  {En: "generated", Ko: "생성"},
		"srv.impact.role.asset":      {En: "images and fonts", Ko: "이미지·글꼴"},
		"srv.impact.role.data":       {En: "data files", Ko: "데이터 파일"},
		"srv.impact.role.submodule":  {En: "submodule pointers", Ko: "서브모듈 포인터"},
		"srv.impact.md.truncated":    {En: "- Over %d nodes, so only part is included\n", Ko: "- 노드가 %d개를 넘어 일부만 담았어요\n"},
		"srv.impact.md.seeds":        {En: "\n## Changed directly\n\n", Ko: "\n## 직접 변경\n\n"},
		"srv.impact.md.related":      {En: "\n## Look together (no direct link · guess)\n\n", Ko: "\n## 함께 볼 곳(직접 연결 없음 · 추정)\n\n"},
		"srv.impact.md.coupled":      {En: "\n## Files that often change together (history guess)\n\n", Ko: "\n## 함께 자주 바뀌는 파일(이력 추정)\n\n"},
		"srv.impact.md.coupled_row":  {En: "- `%s/%s` — %d times with `%s` (confidence %.2f)%s\n", Ko: "- `%[1]s/%[2]s` — `%[4]s` 와 %[3]d번 (신뢰도 %[5].2f)%[6]s\n"},
		"srv.impact.md.static_also":  {En: " · also linked statically", Ko: " · 정적으로도 연결"},
		"srv.impact.md.static_none":  {En: " · not visible statically", Ko: " · 정적으로는 안 보임"},
		"srv.impact.md.policies":     {En: "\n## Related policy cards\n\n", Ko: "\n## 관련 정책 카드\n\n"},
		"srv.impact.md.people":       {En: "\n## People to ask (history ownership)\n\n", Ko: "\n## 물어볼 사람(이력 소유권)\n\n"},
		"srv.impact.md.person":       {En: "- %s — %d affected files, average share %.0f%% (%s)\n", Ko: "- %s — 영향 파일 %d개, 평균 점유율 %.0f%% (%s)\n"},
		"srv.impact.md.tests":        {En: "\n## Tests\n\n- Test files in the affected range %d · changes no test reaches %d\n", Ko: "\n## 테스트\n\n- 영향 범위의 테스트 파일 %d · 테스트가 닿지 않는 변경 %d\n"},
		"srv.impact.md.summary":      {En: "\n## Summary (AI · passed the citation check)\n\n", Ko: "\n## 요약(AI · 인용 검증 통과분)\n\n"},
		"srv.impact.md.depth":        {En: "\n## Depth %d\n\n", Ko: "\n## 깊이 %d\n\n"},
		"srv.impact.md.node":         {En: "- `%s` — %s · %s · score %.2f", Ko: "- `%s` — %s · %s · 점수 %.2f"},
		"srv.impact.md.unseen":       {En: "\n## Not seen\n\n", Ko: "\n## 보지 못한 것\n\n"},
		"srv.impact.md.unseen_count": {En: "- %s: %d places\n", Ko: "- %s: %d곳\n"},
		"srv.impact.md.undetectable": {En: "- %s (cannot be detected)\n", Ko: "- %s(감지 불가)\n"},
	})
}

// unseenAlwaysText is Unseen.Always in the current language.
func unseenAlwaysText() []string {
	return []string{i18n.T("srv.impact.unseen.triggers"), i18n.T("srv.impact.unseen.queues"), i18n.T("srv.impact.unseen.config"), i18n.T("srv.impact.unseen.webhooks")}
}

// localize rewrites the stored lines that are fixed text in the current
// language: what is never seen and the summary's disabled / no-consent line.
func (r *Run) localize() {
	if r.Graph != nil {
		r.Graph.Unseen.Always = unseenAlwaysText()
	}
	if s := r.Summary; s != nil {
		switch s.Status {
		case SummaryDisabled:
			s.Message = i18n.T("srv.impact.summary.disabled")
		case SummaryNoConsent:
			s.Message = i18n.T("srv.impact.summary.no_consent")
		}
	}
}

// label is the text of a certainty or a link kind ("" for an unknown one).
func label(prefix, k string) string {
	if _, ok := i18n.Lookup(prefix + k); !ok {
		return ""
	}
	return i18n.T(prefix + k)
}
