package audit

import (
	"context"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/golden"
	"github.com/forgen-team/atlas/internal/i18n"
)

// goldenRow is one kind of the human judgments.
type goldenRow struct {
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Confirmed int      `json:"confirmed"`
	Rejected  int      `json:"rejected"`
	Unsure    int      `json:"unsure"`
	Value     *float64 `json:"value"`
	Display   string   `json:"display"`
}

// golden: the share of judged samples (policy candidates, impact result
// files, answers) a person said atlas got right — from the judgment queue,
// not re-judged here.
func goldenCheck(ctx context.Context, e *env) Metric {
	m := Metric{Key: MGolden, Label: i18n.T("srv.audit.golden.label"), HigherIsBetter: true,
		Definition: i18n.T("srv.audit.golden.definition"),
		Condition:  i18n.T("srv.audit.golden.condition")}
	s, err := golden.Summarize(ctx, e.db, e.workspaceID)
	if err != nil {
		return failed(m, err)
	}
	var rows []goldenRow
	var parts []string
	for _, c := range s.Kinds {
		r := goldenRow{Kind: c.Kind, Label: c.Label, Confirmed: c.Confirmed, Rejected: c.Rejected, Unsure: c.Unsure, Value: c.Value, Display: i18n.T("srv.audit.golden.none")}
		if c.Value != nil {
			r.Display = fmt.Sprintf("%s (%d/%d)", pct(*c.Value), c.Confirmed, c.Confirmed+c.Rejected)
			parts = append(parts, c.Label+" "+r.Display)
		}
		rows = append(rows, r)
	}
	extra := map[string]any{"unsure": s.All.Unsure, "judged": s.All.Total()}
	if run, ok, err := lastEvalRun(ctx, e); err != nil {
		return failed(m, err)
	} else if ok {
		extra["evalRunId"] = run
	}
	if s.All.Value == nil {
		m = noData(m, i18n.T("srv.audit.golden.no_judged", s.All.Unsure))
		m.Extra, m.Sample = extra, rows
		return m
	}
	m = okMetric(m, s.All.Confirmed, s.All.Confirmed+s.All.Rejected)
	m.Display += " · " + strings.Join(parts, " · ")
	if s.All.Unsure > 0 {
		m.Display += i18n.T("srv.audit.golden.unsure", s.All.Unsure)
	}
	m.Extra, m.Sample = extra, rows
	return m
}

// lastEvalRun is the newest finished evaluation run (the answers the queue samples).
func lastEvalRun(ctx context.Context, e *env) (string, bool, error) {
	runs, err := eval.List(ctx, e.db, e.workspaceID, 50)
	if err != nil {
		return "", false, err
	}
	for _, r := range runs {
		if r.State == eval.StateDone {
			return r.ID, true, nil
		}
	}
	return "", false, nil
}
