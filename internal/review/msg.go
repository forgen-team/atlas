package review

import "github.com/forgen-team/atlas/internal/i18n"

// Screen text the review package sends through the API, in the server's
// language (i18n.Current): English, or Korean with the original wording.
// Computed when read, so a language switch changes every screen at once.
func init() {
	i18n.Register(map[string]i18n.Msg{
		// board.go — sections of 맞는지 볼 것
		"review.sec.conflict":      {En: "Conflicting evidence", Ko: "근거 어긋남"},
		"review.sec.changed":       {En: "Evidence changed", Ko: "근거 바뀜"},
		"review.sec.rule":          {En: "New rules", Ko: "새 규칙"},
		"review.sec.term":          {En: "Term pairs", Ko: "용어 짝"},
		"review.sec.conflict.desc": {En: "Same rule, but the evidence disagrees", Ko: "같은 규칙인데 근거끼리 말이 달라요"},
		"review.sec.changed.desc":  {En: "The code or document behind a confirmed rule changed", Ko: "사람이 확인한 규칙의 근거 코드·문서가 바뀌었어요"},
		"review.sec.rule.desc":     {En: "Taken from the code; nobody has looked yet", Ko: "코드에서 뽑았고 아직 아무도 안 봤어요"},
		"review.sec.term.desc":     {En: "Whether a word in the documents and a name in the code mean the same", Ko: "문서 말과 코드 이름이 같은 뜻인지"},
		"review.group.no_area":     {En: "No area", Ko: "영역 없음"},
		"review.group.no_code":     {En: "No code evidence", Ko: "코드 근거 없음"},

		"review.auto.fact":          {En: "Component facts", Ko: "컴포넌트 사실"},
		"review.auto.fact.example":  {En: "This component has n code files … · sends HTTP request /x", Ko: "이 컴포넌트는 코드 파일 n개 … 를 가진다 · HTTP 요청 /x 를 보낸다"},
		"review.auto.quote":         {En: "Quoted messages", Ko: "문구 인용"},
		"review.auto.quote.example": {En: "Error message: '…' — the code has those exact words", Ko: "오류 문구: '…' — 코드에 그 글자가 그대로 있음"},
		"review.auto.test":          {En: "Test names", Ko: "테스트 이름"},
		"review.auto.test.example":  {En: "Test: '…' — the test's title, copied", Ko: "테스트: '…' — 테스트 제목을 옮김"},

		// judge.go — judge rows
		"review.why.look":           {En: "Why look", Ko: "왜 봐야 하나"},
		"review.why.user":           {En: "What users see", Ko: "사용자에게는"},
		"review.conflict.why":       {En: "The evidence disagrees; following the wrong side gives wrong guidance", Ko: "근거끼리 말이 달라 틀린 쪽을 따르면 잘못 안내돼요"},
		"review.missing":            {En: "no ‘%s’", Ko: "‘%s’ 없음"},
		"review.act.detach":         {En: "Detach %s evidence", Ko: "%s 근거 떼기"},
		"review.act.detach.done":    {En: "Detached the %s evidence", Ko: "%s 근거를 뗐어요"},
		"review.act.unrelated":      {En: "Detach unrelated %s evidence", Ko: "관계없는 %s 근거 떼기"},
		"review.ev.before":          {En: "Before", Ko: "이전"},
		"review.ev.now":             {En: "Now", Ko: "지금"},
		"review.recheck.ask":        {En: "%s. Check that it still holds", Ko: "%s. 지금도 맞는지 봐 주세요"},
		"review.act.still.done":     {En: "Marked as still correct", Ko: "지금도 맞다고 했어요"},
		"review.act.right":          {En: "Correct", Ko: "맞아요"},
		"review.act.right.done":     {En: "Marked as correct", Ko: "맞다고 했어요"},
		"review.act.later":          {En: "Later", Ko: "나중에"},
		"review.act.later.done":     {En: "Left for later", Ko: "나중에 보기로 했어요"},
		"review.term.cooccur":       {En: "Appear together in %d documents", Ko: "문서 %d곳에서 함께 나와요"},
		"review.act.same":           {En: "Same meaning", Ko: "같은 말이에요"},
		"review.act.same.done":      {En: "Marked as the same meaning", Ko: "같은 말이라고 했어요"},
		"review.act.notsame":        {En: "Not the same", Ko: "아니에요"},
		"review.act.notsame.done":   {En: "Marked as a different meaning", Ko: "다른 말이라고 했어요"},
		"review.act.both":           {En: "Both correct", Ko: "둘 다 맞아요"},
		"review.act.both.done":      {En: "Marked both as correct", Ko: "둘 다 맞다고 했어요"},
		"review.act.wrong":          {En: "Wrong", Ko: "틀려요"},
		"review.act.wrong.done":     {En: "Marked as wrong", Ko: "틀리다고 했어요"},
		"review.act.codewrong":      {En: "The code is wrong", Ko: "코드가 틀렸어요"},
		"review.act.codewrong.done": {En: "Marked the code as wrong", Ko: "코드가 틀렸다고 했어요"},
		"review.act.ask":            {En: "Add to questions", Ko: "물어볼 것에 넣기"},
		"review.act.ask.done":       {En: "Added to questions", Ko: "물어볼 것에 넣었어요"},
		"review.act.fix":            {En: "Correct with edits", Ko: "고쳐서 맞아요"},
		"review.act.open":           {En: "Open card", Ko: "카드 열기"},
		"review.why.stale":          {En: "This %s is in a deprecated documents folder. While it stays as evidence, answers quote the old document.", Ko: "이 %s는 폐기된 문서 폴더에 있어요. 근거로 남아 있으면 묻기 답에 옛 문서가 나와요."},
		"review.why.word_only":      {En: "The %s shares only one word %sand is about something else. It is attached as unrelated %s evidence.", Ko: "%s %s낱말만 같고 다른 이야기예요. 관계없는 %s 근거로 붙어 있어요."},
		"review.why.value_differs":  {En: "The %s does not have %s but has %s. Ask someone who knows which is right.", Ko: "%s엔 %s 대신 %s 있어요. 어느 쪽이 맞는지 아는 사람에게 물어봐요."},
		"review.why.value_missing":  {En: "The %s does not have %s. Evidence that does not state the value cannot back this rule.", Ko: "%s엔 %s 없어요. 값을 말하지 않는 근거라 이 규칙을 받치지 못해요."},
		"review.where.stale":        {En: "Deprecated documents › ", Ko: "폐기된 문서 › "},
		"review.user.none":          {En: "No message shows on screen", Ko: "화면에 보이는 문구는 없어요"},
		"review.user.this":          {En: "This message shows %s", Ko: "이 문구가 %s 보여요"},
		"review.user.quote":         {En: "‘%s’ shows %s", Ko: "‘%s’ %s 보여요"},
		"review.seen.error":         {En: "as an error", Ko: "오류로"},
		"review.seen.notice":        {En: "as a notice", Ko: "안내로"},
		"review.seen.response":      {En: "as a response", Ko: "응답으로"},

		// explain.go — explanations and source words
		"review.action.conflict":     {En: "If the evidence is unrelated, [Detach evidence]; if both are correct, [Both correct]", Ko: "관계없는 근거면 [근거 떼기], 둘 다 맞으면 [둘 다 맞아요]"},
		"review.action.recheck":      {En: "If it still holds, [Correct]; if it changed, [Correct with edits]", Ko: "지금도 맞으면 [맞아요], 달라졌으면 [고쳐서 맞아요]"},
		"review.action.unreviewed":   {En: "If it is correct, [Correct]; if not, [Wrong]", Ko: "맞으면 [맞아요], 틀리면 [틀려요]"},
		"review.grade.what":          {En: "Evidence: %s", Ko: "근거 %s"},
		"review.grade.code":          {En: "code", Ko: "코드"},
		"review.grade.doc":           {En: "document", Ko: "문서"},
		"review.grade.inferred":      {En: "inferred", Ko: "추정"},
		"review.grade.unknown":       {En: "none", Ko: "없음"},
		"review.unreviewed.code":     {En: "A rule taken from the code; confirming it makes it final", Ko: "코드에서 뽑은 규칙이라 확인하면 확정돼요"},
		"review.unreviewed.doc":      {En: "Only in documents; whether the code agrees is unknown", Ko: "문서에만 있어 코드와 맞는지 몰라요"},
		"review.unreviewed.inferred": {En: "Inferred, so a person has to check it", Ko: "추정이라 사람이 확인해야 해요"},
		"review.unreviewed.unknown":  {En: "No evidence, so a person has to check it", Ko: "근거가 없어 사람이 확인해야 해요"},
		"review.recheck.span":        {En: "The code of a confirmed rule changed", Ko: "확정했던 규칙의 코드가 바뀌었어요"},
		"review.recheck.doc":         {En: "The document of a confirmed rule changed", Ko: "확정했던 규칙의 문서가 바뀌었어요"},
		"review.recheck.grade":       {En: "The evidence got weaker", Ko: "근거가 약해졌어요"},
		"review.recheck.ev_orphaned": {En: "Part of the evidence can no longer be found", Ko: "근거 일부를 더는 찾을 수 없어요"},
		"review.recheck.orphaned":    {En: "The evidence can no longer be found", Ko: "근거를 더는 찾을 수 없어요"},
		"review.recheck.default":     {En: "The evidence changed", Ko: "근거가 바뀌었어요"},
		"review.recheck.auto":        {En: "The code changed but the value is the same, so it was re-checked automatically", Ko: "코드가 바뀌었지만 같은 값이라 자동으로 다시 확인했어요"},
		"review.what.diff":           {En: "Before %s → now %s", Ko: "이전 %s → 지금 %s"},
		"review.what.new":            {En: "New %s", Ko: "새로 %s"},
		"review.what.gone":           {En: "Gone %s", Ko: "사라짐 %s"},
		"review.what.differ":         {En: "The evidence disagrees", Ko: "근거가 서로 달라요"},
		"review.why.missing_others":  {En: "The %s does not have %s but has %s", Ko: "%s엔 %s 없고 %s 있어요"},
		"review.why.missing":         {En: "The %s does not have %s", Ko: "%s엔 %s 없어요"},
		"review.why.others":          {En: "The %s has other values %s", Ko: "%s엔 다른 값 %s 있어요"},
		"review.side.code":           {En: "code", Ko: "코드"},
		"review.side.commit":         {En: "commit", Ko: "커밋"},
		"review.side.pr":             {En: "PR", Ko: "PR"},
		"review.side.ticket":         {En: "ticket", Ko: "티켓"},
		"review.side.chat":           {En: "conversation", Ko: "대화"},
		"review.side.human":          {En: "person's note", Ko: "사람 기록"},
		"review.side.doc":            {En: "document", Ko: "문서"},
		"review.where.code":          {En: "code %s:%d", Ko: "코드 %s:%d"},

		// digest.go — 규칙 변경 (weekly)
		"review.state.recheck":        {En: "To look at again", Ko: "다시 볼 것"},
		"review.state.auto_rechecked": {En: "Re-checked automatically", Ko: "자동 재확인됨"},
		"review.state.reconfirmed":    {En: "Confirmed again", Ko: "다시 확인함"},
		"review.state.rejected":       {En: "Dropped", Ko: "버림"},
		"review.state.orphaned":       {En: "Evidence gone", Ko: "근거 사라짐"},
		"review.was.confirmed":        {En: "Confirmed", Ko: "확정됨"},
		"review.was.auto":             {En: "Confirmed automatically", Ko: "자동 확인"},

		// questions.go — 물어볼 것
		"review.q.asked":       {En: "Sent to questions while reviewing — %s", Ko: "확인하다 질문으로 보냄 — %s"},
		"review.q.note":        {En: " (note: %s)", Ko: " (메모: %s)"},
		"review.q.doc":         {En: "document", Ko: "문서"},
		"review.q.md.title":    {En: "# Questions for senior colleagues (%d)\n", Ko: "# 선임에게 물을 질문 (%d개)\n"},
		"review.q.md.none":     {En: "\nNo open questions right now.\n", Ko: "\n지금 열린 질문이 없습니다.\n"},
		"review.q.md.why":      {En: "   - Why: %s\n", Ko: "   - 왜: %s\n"},
		"review.q.md.where":    {En: "   - Evidence: %s\n", Ko: "   - 근거 위치: %s\n"},
		"review.q.md.people":   {En: "   - Who to ask: %s\n", Ko: "   - 물어볼 사람: %s\n"},
		"review.q.md.nopeople": {En: "no suggestion", Ko: "추천 없음"},
		"review.q.md.noloc":    {En: "none", Ko: "없음"},

		// plain.go — easy title of a policy card
		"review.plain.perm": {En: "Requires permission %s", Ko: "권한 %s 이 있어야 함"},
	})
}

// korean reports whether screen text is Korean now (word order and 조사
// differ, so some sentences are built per language).
func korean() bool { return i18n.Current() == i18n.Korean }
