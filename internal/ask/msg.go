package ask

import (
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Words the answer check and the export make, in the server's language
// (i18n.Current). A stored answer keeps the words of the moment it was made;
// localize puts the fixed ones (removal reasons, whys) in the current
// language when it is read; the question tail follows its sentence (questionTail).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.ask.removed.unknown_id":     {En: "id not in the evidence pack", Ko: "근거 묶음에 없는 id"},
		"srv.ask.removed.not_sent":       {En: "evidence that was not sent", Ko: "보내지 않은 근거"},
		"srv.ask.removed.location":       {En: "location could not be confirmed again", Ko: "위치를 다시 확인하지 못함"},
		"srv.ask.removed.literal":        {En: "the claim's values or names are not in the evidence", Ko: "주장의 값·이름이 근거에 없음"},
		"srv.ask.removed.quote":          {En: "the quote is not in the evidence text", Ko: "인용문이 근거 원문에 없음"},
		"srv.ask.removed.no_support":     {En: "no verified evidence left", Ko: "검증된 근거가 남지 않음"},
		"srv.ask.removed.unknown_name":   {En: "name not in the evidence pack or the code index", Ko: "근거 묶음·색인에 없는 이름"},
		"srv.ask.removed.unknown_person": {En: "person not in the change history", Ko: "변경 이력에 없는 사람"},
		"srv.ask.why.no_answer":          {En: "no answer found in the evidence pack", Ko: "근거 묶음에서 답을 찾지 못함"},
		"srv.ask.retrying":               {En: "This question is already being asked again in another window. Open it again in a moment to see the answer.", Ko: "이 질문은 다른 창에서 이미 다시 묻고 있어요. 잠시 뒤 다시 열면 답이 보여요."},
		"srv.ask.why.no_evidence":        {En: "no evidence matches the question — it may be outside what was collected", Ko: "질문에 맞는 근거를 찾지 못함 — 수집 범위 밖일 수 있음"},
		"srv.ask.why.unsupported":        {En: "sentence without evidence", Ko: "근거가 없는 문장"},
		"srv.ask.why.failed":             {En: "verification failed: %s", Ko: "검증 실패: %s"},
		// What a sentence that failed verification is missing, for the person
		// asked (in the sentence's language, not the screen's — claimMissing).
		"srv.ask.missing.literal":    {En: "The evidence does not show the values or names in this sentence.", Ko: "근거에서 이 문장의 값이나 이름을 찾지 못했어요."},
		"srv.ask.missing.quote":      {En: "The quoted words are not in the evidence text.", Ko: "인용한 말이 근거 원문에 없어요."},
		"srv.ask.missing.no_support": {En: "No evidence is left that backs this sentence.", Ko: "이 문장을 받쳐 줄 근거가 남지 않았어요."},
		"srv.ask.question_tail":      {En: " — is that right?", Ko: " — 맞나요?"},

		"srv.ask.grade.code":           {En: "● confirmed by code", Ko: "● 코드로 확인됨"},
		"srv.ask.grade.doc":            {En: "◐ matches a document", Ko: "◐ 문서와 일치"},
		"srv.ask.grade.inferred":       {En: "○ guess", Ko: "○ 추정"},
		"srv.ask.grade.unknown":        {En: "? unknown", Ko: "? 모름"},
		"srv.ask.md.question":          {En: "## Question %d. %s\n\n_%s_\n\n", Ko: "## 질문 %d. %s\n\n_%s_\n\n"},
		"srv.ask.md.prediction":        {En: "**My guess**: %s\n\n", Ko: "**내 예상**: %s\n\n"},
		"srv.ask.md.pack_only":         {En: "No AI answer; the evidence pack only (%s).\n\n", Ko: "AI 답 없이 근거 묶음만 보여 줌(%s).\n\n"},
		"srv.ask.md.conflict":          {En: " ⚠ conflict", Ko: " ⚠ 충돌"},
		"srv.ask.md.unknowns":          {En: "\n**Not confirmed by the evidence · Questions for the code's maintainers**\n\n", Ko: "\n**근거로 확인 못 한 것 · 담당자에게 물어볼 질문**\n\n"},
		"srv.ask.md.unknown_seen":      {En: "  - Evidence looked at: %s\n", Ko: "  - 본 근거: %s\n"},
		"srv.ask.md.unknown_missing":   {En: "  - Missing: %s\n", Ko: "  - 빠진 것: %s\n"},
		"srv.ask.md.unknown_look_next": {En: "  - Look next: %s\n", Ko: "  - 다음에 볼 곳: %s\n"},
		"srv.ask.md.unknown_ask_who":   {En: "  - Who to ask: %s\n", Ko: "  - 물어볼 사람: %s\n"},
		"srv.ask.md.commits_days":      {En: "last %d days: %d commits", Ko: "최근 %d일 %d커밋"},
		"srv.ask.md.commit_days":       {En: "last %d days: %d commit", Ko: "최근 %d일 %d커밋"},
		"srv.ask.md.commits_all":       {En: "all time: %d commits", Ko: "전체 기간 %d커밋"},
		"srv.ask.md.commit_all":        {En: "all time: %d commit", Ko: "전체 기간 %d커밋"},
		"srv.ask.md.unseen":            {En: "\n**What this answer did not see**: %s\n", Ko: "\n**이 답이 보지 못한 것**: %s\n"},
		"srv.ask.md.removed":           {En: "\nDropped by verification: %d evidence · %d claims\n", Ko: "\n검증에서 빠짐: 근거 %d개 · 주장 %d개\n"},
		"srv.ask.md.evidence":          {En: "**Evidence**\n\n", Ko: "**근거**\n\n"},
	})
}

// fixedKeys are the texts localize recognises in either language.
var fixedKeys = []string{"srv.ask.removed.unknown_id", "srv.ask.removed.not_sent", "srv.ask.removed.location", "srv.ask.removed.literal",
	"srv.ask.removed.quote", "srv.ask.removed.no_support", "srv.ask.removed.unknown_name", "srv.ask.removed.unknown_person", "srv.ask.why.no_answer", "srv.ask.why.no_evidence", "srv.ask.why.unsupported"}

// fixedText is a fixed text of either language in the current one (others as they are).
func fixedText(s string) string {
	for _, k := range fixedKeys {
		if m, _ := i18n.Lookup(k); s == m.En || s == m.Ko {
			return i18n.T(k)
		}
	}
	return s
}

// claimMissing is the "missing" line of a sentence that failed verification:
// what the evidence did not show, as a person reads it, in the sentence's
// own language. reasons are removal reasons in either language.
func claimMissing(reasons []string, text string) string {
	has := map[string]bool{}
	for _, r := range reasons {
		has[reasonKey(r)] = true
	}
	var keys []string
	for _, k := range []string{"literal", "quote"} {
		if has["srv.ask.removed."+k] {
			keys = append(keys, "srv.ask.missing."+k)
		}
	}
	if len(keys) == 0 {
		keys = []string{"srv.ask.missing.no_support"}
	}
	ko := outlang.ForQuestion(text, outlang.EN) == outlang.KO
	out := make([]string, len(keys))
	for i, k := range keys {
		m, _ := i18n.Lookup(k)
		out[i] = m.En
		if ko {
			out[i] = m.Ko
		}
	}
	return strings.Join(out, " ")
}

// reasonKey is the key of a fixed removal reason in either language ("" for others).
func reasonKey(s string) string {
	for _, k := range fixedKeys {
		if m, _ := i18n.Lookup(k); s == m.En || s == m.Ko {
			return k
		}
	}
	return ""
}

// failedWhy is the why of a sentence that failed verification.
func failedWhy(reasons []string) string {
	return i18n.T("srv.ask.why.failed", strings.Join(reasons, ", "))
}

// localize puts a stored answer's fixed words in the current language.
func (a *Answer) localize() {
	if a == nil {
		return
	}
	if a.Mode == ModeError { // answers saved before screen lines kept the raw error
		a.Reason = llm.StoredFailLine(a.Reason, false)
	}
	for i := range a.Removed {
		a.Removed[i].Reason = fixedText(a.Removed[i].Reason)
	}
	failed, _ := i18n.Lookup("srv.ask.why.failed")
	tail, _ := i18n.Lookup("srv.ask.question_tail")
	for i := range a.Unknowns {
		u := &a.Unknowns[i]
		u.Why = fixedText(u.Why)
		var reasons []string
		for _, prefix := range []string{strings.TrimSuffix(failed.En, "%s"), strings.TrimSuffix(failed.Ko, "%s")} {
			if rest, ok := strings.CutPrefix(u.Why, prefix); ok {
				reasons = strings.Split(rest, ", ")
				parts := make([]string, len(reasons))
				for j, p := range reasons {
					parts[j] = fixedText(p)
				}
				u.Why = failedWhy(parts)
				break
			}
		}
		if u.FromClaim == "" {
			continue
		}
		if u.Missing == "" { // an answer stored before claimMissing: the internal why stays off the screen
			u.Missing = claimMissing(reasons, u.FromClaim)
		}
		for _, t := range []string{tail.En, tail.Ko} {
			if q, ok := strings.CutSuffix(u.Question, t); ok {
				u.Question = q + questionTail(q)
				break
			}
		}
	}
}
