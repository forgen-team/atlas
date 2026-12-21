package ask

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// gradeMark is a grade's mark and words ("" for an unknown grade).
func gradeMark(grade string) string {
	switch grade {
	case evidence.GradeCode:
		return i18n.T("srv.ask.grade.code")
	case evidence.GradeDoc:
		return i18n.T("srv.ask.grade.doc")
	case evidence.GradeInferred:
		return i18n.T("srv.ask.grade.inferred")
	case evidence.GradeUnknown:
		return i18n.T("srv.ask.grade.unknown")
	}
	return ""
}

// Markdown renders a conversation for "대화 내보내기": each question, the
// guess, the verified claims with grades and evidence refs, unknowns, what
// verification removed, and the cited evidence with its quote.
func Markdown(t Thread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", t.Title)
	for i, turn := range t.Turns {
		b.WriteString(i18n.T("srv.ask.md.question", i+1, turn.Question, turn.CreatedAt))
		if turn.Prediction != "" {
			b.WriteString(i18n.T("srv.ask.md.prediction", turn.Prediction))
		}
		writeAnswer(&b, turn)
	}
	return b.String()
}

func writeAnswer(b *strings.Builder, turn Turn) {
	a := turn.Answer
	if a == nil || a.Mode != ModeLLM {
		reason := ""
		if a != nil {
			reason = a.Reason
		}
		b.WriteString(i18n.T("srv.ask.md.pack_only", reason))
		writeEvidence(b, turn.Pack.Items)
		return
	}
	if a.Conclusion != nil { // the gist first, as a quote line
		fmt.Fprintf(b, "> %s\n\n", a.Conclusion.Text)
	}
	for _, c := range a.Claims {
		refs := make([]string, len(c.Evidence))
		for i, ce := range c.Evidence {
			refs[i] = ce.Ref
		}
		conflict := ""
		if c.Conflict {
			conflict = i18n.T("srv.ask.md.conflict")
		}
		fmt.Fprintf(b, "- %s [%s]%s (%s)\n", c.Text, strings.Join(refs, ", "), conflict, gradeMark(c.Grade))
	}
	if len(a.Unknowns) > 0 {
		b.WriteString(i18n.T("srv.ask.md.unknowns"))
		for _, u := range a.Unknowns {
			writeUnknown(b, u)
		}
	}
	if len(a.Unseen) > 0 {
		b.WriteString(i18n.T("srv.ask.md.unseen", strings.Join(a.Unseen, "; ")))
	}
	if a.RemovedEvidence+a.RemovedClaims > 0 {
		b.WriteString(i18n.T("srv.ask.md.removed", a.RemovedEvidence, a.RemovedClaims))
	}
	b.WriteString("\n")
	writeEvidence(b, citedOrPack(*a, turn.Pack))
}

// writeUnknown is one unknown in the screen's order (decision 27): the
// question, then the evidence looked at, what is missing, where to look next
// and who to ask. An answer made before the details keeps "question (why)".
func writeUnknown(b *strings.Builder, u Unknown) {
	if u.Missing == "" && len(u.EvidenceIDs) == 0 && len(u.LookNext) == 0 && len(u.AskWho) == 0 {
		fmt.Fprintf(b, "- %s (%s)\n", u.Question, u.Why)
		return
	}
	fmt.Fprintf(b, "- **%s**\n", u.Question)
	if len(u.EvidenceIDs) > 0 {
		b.WriteString(i18n.T("srv.ask.md.unknown_seen", strings.Join(u.EvidenceIDs, ", ")))
	}
	missing := u.Missing
	if missing == "" {
		missing = u.Why
	}
	if missing != "" {
		b.WriteString(i18n.T("srv.ask.md.unknown_missing", missing))
	}
	if len(u.LookNext) > 0 {
		names := make([]string, len(u.LookNext))
		for i, n := range u.LookNext {
			names[i] = "`" + n + "`"
		}
		b.WriteString(i18n.T("srv.ask.md.unknown_look_next", strings.Join(names, ", ")))
	}
	if len(u.AskWho) > 0 {
		people := make([]string, len(u.AskWho))
		for i, p := range u.AskWho {
			people[i] = p.Name
			if c := commitsIn(p.Window, p.Commits); c != "" {
				people[i] += " (" + c + ")"
			}
		}
		b.WriteString(i18n.T("srv.ask.md.unknown_ask_who", strings.Join(people, ", ")))
	}
}

// commitsIn is the screen's "최근 90일 2커밋" ("" without a window or commits).
func commitsIn(window string, commits int) string {
	if window == "" || commits == 0 {
		return ""
	}
	one := commits == 1
	if days, err := strconv.Atoi(strings.TrimSuffix(window, "d")); err == nil && strings.HasSuffix(window, "d") {
		if one {
			return i18n.T("srv.ask.md.commit_days", days, commits)
		}
		return i18n.T("srv.ask.md.commits_days", days, commits)
	}
	if one {
		return i18n.T("srv.ask.md.commit_all", commits)
	}
	return i18n.T("srv.ask.md.commits_all", commits)
}

func writeEvidence(b *strings.Builder, items []Item) {
	seen := map[string]bool{}
	b.WriteString(i18n.T("srv.ask.md.evidence"))
	for _, it := range items {
		if seen[it.Ref] {
			continue
		}
		seen[it.Ref] = true
		fence := "```"
		if strings.Contains(it.Evidence.Quote, "```") {
			fence = "~~~~"
		}
		fmt.Fprintf(b, "%s · %s · %s\n\n%s\n%s\n%s\n\n", it.Ref, it.Evidence.Kind, it.Label, fence, it.Evidence.Quote, fence)
	}
}
