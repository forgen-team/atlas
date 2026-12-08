package golden

import "github.com/forgen-team/atlas/internal/i18n"

// Verdict queue words made when the queue is drawn or summarized, in the
// server's language (i18n.Current). Card line labels and texts are display
// only: the queue is drawn on every request and only Ref and the judgment are
// stored, so nothing here is a data key.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.golden.kind.policy": {En: "Policy candidate", Ko: "정책 후보"},
		"srv.golden.kind.impact": {En: "Impact result", Ko: "영향 결과"},
		"srv.golden.kind.answer": {En: "Question answer", Ko: "질문 답"},

		"srv.golden.sig.constant":   {En: "Constant", Ko: "상수"},
		"srv.golden.sig.condition":  {En: "Condition", Ko: "조건"},
		"srv.golden.sig.schema":     {En: "Schema constraint", Ko: "스키마 제약"},
		"srv.golden.sig.transition": {En: "State transition", Ko: "상태 전이"},
		"srv.golden.sig.message":    {En: "Message", Ko: "메시지"},
		"srv.golden.sig.permission": {En: "Permission", Ko: "권한"},
		"srv.golden.sig.test":       {En: "Test", Ko: "테스트"},
		"srv.golden.sig.datetime":   {En: "Date/time", Ko: "날짜·시간"},

		"srv.golden.reason.node":    {En: "Calls and references", Ko: "호출·참조"},
		"srv.golden.reason.use":     {En: "Used by the place to change", Ko: "바꿀 곳이 쓰는 것"},
		"srv.golden.reason.coupled": {En: "Changed together in history", Ko: "함께 바뀐 이력"},
		"srv.golden.reason.related": {En: "Look together", Ko: "함께 볼 곳"},

		"srv.golden.line.other":         {En: "Other", Ko: "그 밖"},
		"srv.golden.line.more_signals":  {En: "%d more signals", Ko: "신호 %d개 더"},
		"srv.golden.line.docs":          {En: "Document match", Ko: "문서 대조"},
		"srv.golden.line.docs_n":        {En: "places with the same wording: %d", Ko: "같은 말이 나온 곳 %d"},
		"srv.golden.line.seed":          {En: "Place to change", Ko: "바꿀 곳"},
		"srv.golden.line.rank":          {En: "Rank", Ko: "순위"},
		"srv.golden.line.rank_text":     {En: "#%d · %s", Ko: "%d위 · %s"},
		"srv.golden.line.expected":      {En: "Expected answer", Ko: "정답 요지"},
		"srv.golden.line.expected_trap": {En: "Expected answer (trap — not in the material)", Ko: "정답 요지(함정 — 자료에 없음)"},
		"srv.golden.line.mode":          {En: "Answer mode", Ko: "답 방식"},
		"srv.golden.line.mode_pack":     {En: "Evidence pack only, no model", Ko: "모델 없이 근거 묶음만"},
		"srv.golden.line.mode_error":    {En: "Model call failed %s", Ko: "모델 호출 실패 %s"},
		"srv.golden.line.more_claims":   {En: "%d more sentences", Ko: "문장 %d개 더"},
		"srv.golden.line.answer":        {En: "Answer %s", Ko: "답 %s"},
		"srv.golden.line.unknowns":      {En: "Said it does not know", Ko: "모른다고 한 것"},
		"srv.golden.line.unknowns_n":    {En: "%d", Ko: "%d개"},

		"srv.golden.empty.policy":     {En: "No policy candidates (compute policy candidates first)", Ko: "정책 후보가 없음(정책 후보 계산 필요)"},
		"srv.golden.empty.impact":     {En: "No completed impact analysis (analyze in Code > Impact)", Ko: "완료된 영향 분석이 없음(코드 > 영향에서 분석)"},
		"srv.golden.empty.eval_hint":  {En: "No completed evaluation run (add evaluation questions and run)", Ko: "완료된 평가 실행이 없음(평가 문항을 넣고 실행)"},
		"srv.golden.empty.eval":       {En: "No completed evaluation run", Ko: "완료된 평가 실행이 없음"},
		"srv.golden.empty.no_answers": {En: "The last evaluation run has no answers", Ko: "마지막 평가 실행에 답이 없음"},
	})
}
