package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("narrate", "usage.narrate",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) < 1 {
				return errUsage
			}
			return narrateCLI(ctx, m, args[0], args[1:], out)
		})
	registerJob(narrate.JobKind, func(dataDir string) jobs.Handler { return narrate.JobHandler(secrets.New(dataDir)) })
	registerJob(narrate.JourneyJobKind, func(dataDir string) jobs.Handler { return narrate.JourneyJobHandler(secrets.New(dataDir)) })
}

func narrateCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("narrate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	points := fs.String("points", "", "points (comma separated); empty means L1,L2,L3,L4,L5,L8")
	limit := fs.Int("limit", 0, "target cap per point (0 = all)")
	preview := fs.Bool("preview", false, "estimate only, send nothing")
	runs := fs.Bool("runs", false, "measured totals so far")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *limit < 0 {
		return errUsage
	}
	var names []string
	if *points != "" {
		names = strings.Split(*points, ",")
	}
	ps, err := narrate.ParsePoints(names)
	if err != nil {
		return err
	}
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	switch {
	case *runs:
		list, err := narrate.Runs(ctx, ws.DB())
		if err != nil {
			return err
		}
		return printNarrateRuns(out, list)
	case *preview:
		res, err := narrate.Preview(ctx, ws.DB(), narrate.Options{Points: ps, Limit: *limit})
		if err != nil {
			return err
		}
		return printNarratePreview(out, res)
	}
	return runNarrateJob(ctx, ws, names, *limit, out)
}

func runNarrateJob(ctx context.Context, ws *workspace.Workspace, points []string, limit int, out io.Writer) error {
	j, _, err := ws.Jobs.Enqueue(ctx, narrate.JobKind, ws.ID, narrate.JobInput{WorkspaceID: ws.ID, Points: points, Limit: limit}, "cli:"+id.New())
	if err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	if done[0].State != jobs.Done {
		return i18n.Errorf("narrate.failed", done[0].LastError)
	}
	var r narrate.Result
	if err := json.Unmarshal(done[0].Result, &r); err != nil {
		return fmt.Errorf("job %s result: %w", j.ID, err)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("narrate.header"))
	for _, p := range r.Points {
		if p.Disabled {
			fmt.Fprintf(tw, i18n.T("narrate.off"), p.Point)
			continue
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%.4f\n", p.Point, p.Targets, p.Skipped, p.Reapplied, p.Done, p.Failed,
			p.Kept, p.Dropped, p.Unknowns, p.Calls, p.InputTok, p.OutputTok, p.CostUSD)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, p := range r.Points {
		for _, e := range p.Errors {
			fmt.Fprintf(out, i18n.T("narrate.point_failed"), p.Point, e)
		}
	}
	return nil
}

func printNarratePreview(out io.Writer, r narrate.PreviewResult) error {
	fmt.Fprintf(out, i18n.T("narrate.preview_head"), r.Provider, nonBlank(r.Destination), r.ConsentValid)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("narrate.preview_header"))
	for _, p := range r.Points {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%d\t%d\t%d\t%d\t%d\t%d\t%.4f\n", p.Point, pointLabel(string(p.Point), p.Label), p.Model, p.Enabled, p.Targets, p.Pending, p.Calls,
			p.Bytes, p.EstInputTokens, p.EstOutputTokens, p.EstCostUSD)
	}
	fmt.Fprintf(tw, i18n.T("narrate.total_row"), r.Calls, r.EstInputTokens, r.EstOutputTokens, r.EstCostUSD)
	return tw.Flush()
}

func printNarrateRuns(out io.Writer, list []narrate.PointRuns) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("narrate.runs_header"))
	for _, r := range list {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%.4f\t%s\n", r.Point, pointLabel(string(r.Point), r.Label), r.Targets, r.Done, r.Failed, r.Kept, r.Dropped,
			r.Unknowns, r.Calls, r.InputTokens, r.OutputTokens, r.CostUSD, nonBlank(r.LastAt))
	}
	return tw.Flush()
}

func nonBlank(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// pointLabel: the narration point's name in the CLI language. The stored
// label (egress.PointLabel) is in the server language; an unknown point keeps it.
func pointLabel(point, stored string) string {
	if k := "narrate.point." + point; i18n.T(k) != k {
		return i18n.T(k)
	}
	return stored
}
