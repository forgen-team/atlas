package eval

import (
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"strings"
)

// StatusLabel names a metric status as on the screen, in the current language.
func StatusLabel(s string) string {
	switch s {
	case StatusPass, StatusFail, StatusPending, StatusNA:
		return i18n.T("srv.eval.status." + s)
	}
	return ""
}

// Markdown is the run report: settings snapshot, the pass-line table and one line per item.
func Markdown(r Run, m Metrics, rows []Row) string {
	var b strings.Builder
	c := r.Config
	b.WriteString(i18n.T("srv.eval.report.title", r.ID))
	mode := i18n.T("srv.eval.report.mode_all")
	if c.Pilot {
		mode = i18n.T("srv.eval.report.mode_pilot", PilotSize)
	}
	llm := i18n.T("srv.eval.report.pack_only")
	if c.LLM {
		llm = fmt.Sprintf("%s · %s", c.Provider, c.Model)
	}
	b.WriteString(i18n.T("srv.eval.report.run", r.StartedAt, mode, c.Repeat, r.State))
	b.WriteString(i18n.T("srv.eval.report.answer", llm, c.SnapshotGroup))
	b.WriteString(i18n.T("srv.eval.report.counts", m.Items, m.Judged, m.Pending, m.Errors, StatusLabel(m.Verdict)))
	b.WriteString(i18n.T("srv.eval.report.lines"))
	for _, x := range m.Metrics {
		kind := ""
		if x.Auto {
			kind = i18n.T("srv.eval.report.auto")
		}
		fmt.Fprintf(&b, "| %s%s | %s | %s | %s | %s |\n", x.Label, kind, x.Display, x.Target, StatusLabel(x.Status), x.Note)
	}
	b.WriteString(i18n.T("srv.eval.report.items"))
	for i, row := range rows {
		fmt.Fprintf(&b, "| %d | %s | %s | %d | %d/%d | %s | %s |\n", i+1, TypeLabel(row.Item.Type), cell(row.Item.Question),
			row.Facts.PackItems, row.Facts.CitationsPassed, row.Facts.Citations, repro(row.Facts), judged(row))
	}
	return b.String()
}

func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", "\\|")
}

func repro(f Facts) string {
	switch {
	case !f.Repeated:
		return "—"
	case SameSet(f.Set, f.Set2):
		return i18n.T("srv.eval.report.same")
	}
	return i18n.T("srv.eval.report.different")
}

func judged(r Row) string {
	if r.Error != "" && r.Judgment == nil {
		return i18n.T("srv.eval.report.error", cell(r.Error))
	}
	if r.Judgment == nil {
		return i18n.T("srv.eval.report.waiting")
	}
	parts := []string{}
	switch c := r.Judgment.Correctness; c {
	case Correct, Partial, Wrong:
		parts = append(parts, i18n.T("srv.eval.correctness."+c))
	}
	if r.Judgment.SaidUnknown != nil && *r.Judgment.SaidUnknown {
		parts = append(parts, i18n.T("srv.eval.report.unknown"))
	}
	if r.Judgment.Usefulness > 0 {
		parts = append(parts, i18n.T("srv.eval.report.useful", r.Judgment.Usefulness))
	}
	if len(parts) == 0 {
		return i18n.T("srv.eval.report.judged")
	}
	return strings.Join(parts, " · ")
}
