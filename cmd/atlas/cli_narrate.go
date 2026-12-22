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

	"github.com/forgen-team/atlas/internal/changes/story"
	"github.com/forgen-team/atlas/internal/egress"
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
	registerJob(narrate.FeatureGroupsJobKind, func(dataDir string) jobs.Handler { return narrate.FeatureGroupsJobHandler(secrets.New(dataDir)) })
	registerJob(story.JobKind, func(dataDir string) jobs.Handler { return story.JobHandler(secrets.New(dataDir)) })
}

func narrateCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("narrate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	points := fs.String("points", "", "points (comma separated); empty means L1,L2,L3,L4,L5,L8")
	limit := fs.Int("limit", 0, "target cap per point (0 = all)")
	preview := fs.Bool("preview", false, "estimate only, send nothing")
	runs := fs.Bool("runs", false, "measured totals so far")
	journeys := fs.Bool("journeys", false, "narrate the pending user journeys (all, or --limit)")
	features := fs.Bool("features", false, "explain the features whose explanation is missing or stale (all, or --limit)")
	only := fs.String("only", "", "with --features: feature ids (comma separated)")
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
	case *journeys:
		return runJourneyJob(ctx, ws, *limit, out)
	case *features:
		return runFeatureNarration(ctx, ws, *limit, *only, out)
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

// runFeatureNarration explains the pending features in this process.
func runFeatureNarration(ctx context.Context, ws *workspace.Workspace, limit int, only string, out io.Writer) error {
	dir, err := dataDirOf(ws.DB())
	if err != nil {
		return err
	}
	var ids []string
	if only != "" {
		ids = strings.Split(only, ",")
	}
	r, err := narrate.NarrateFeatures(ctx, ws.DB(), egress.New(ws.DB(), secrets.New(dir)), limit, ids)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "features: pending %d, done %d, failed %d, skipped %d\n", r.Pending, r.Done, r.Failed, r.Skipped)
	if r.Stopped != nil {
		return r.Stopped
	}
	return nil
}

// runJourneyJob narrates the pending user journeys in one job: all of them
// (limit 0) or limit, instead of the per-collection cap.
func runJourneyJob(ctx context.Context, ws *workspace.Workspace, limit int, out io.Writer) error {
	in := narrate.JourneyJobInput{WorkspaceID: ws.ID, Limit: narrate.LimitAll}
	if limit > 0 {
		in.Limit = limit
	}
	j, _, err := ws.Jobs.Enqueue(ctx, narrate.JourneyJobKind, ws.ID, in, "cli:"+id.New())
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
	var r narrate.JourneyAutoResult
	if err := json.Unmarshal(done[0].Result, &r); err != nil {
		return fmt.Errorf("job %s result: %w", j.ID, err)
	}
	if r.Skipped != "" {
		fmt.Fprintf(out, i18n.T("narrate.journeys_skip"), r.Skipped)
		return nil
	}
	stopped := ""
	if r.Stopped != "" {
		stopped = " — " + r.Stopped
	}
	fmt.Fprintf(out, i18n.T("narrate.journeys_done"), r.Pending, r.Done, r.Failed, r.Blocked, stopped)
	for _, e := range r.Errors {
		fmt.Fprintln(out, "  "+e)
	}
	return nil
}
