package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("history", "usage.history",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) < 1 {
				return errUsage
			}
			return historyCLI(ctx, m, args[0], args[1:], out)
		})
	registerJob(history.JobKind, staticJob(history.JobHandler))
}

type historyFlags struct {
	months               int
	people               bool
	hotspots             int
	owners, coupled, src string
	window               string
}

// historyCLI runs `atlas history <ws> …`: the analysis, or one of the reads.
func historyCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	var f historyFlags
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprintln(out, i18n.T("history.help")) }
	fs.IntVar(&f.months, "months", -1, "months (0 = all)")
	fs.BoolVar(&f.people, "people", false, "areas per person")
	fs.IntVar(&f.hotspots, "hotspots", 0, "top N hotspots")
	fs.StringVar(&f.owners, "owners", "", "owners of a path")
	fs.StringVar(&f.coupled, "couplings", "", "files changed together with a path")
	fs.StringVar(&f.src, "source", "", "repository name or id")
	fs.StringVar(&f.window, "window", "", "window (90d, 365d, all)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	switch {
	case f.people:
		if err := printPeople(ctx, ws, or(f.window, history.IslandWindow), out); err != nil {
			return err
		}
		return printShallow(ctx, ws, out)
	case f.hotspots > 0:
		if err := printHotspots(ctx, ws, or(f.window, history.IslandWindow), f.hotspots, out); err != nil {
			return err
		}
		return printShallow(ctx, ws, out)
	case f.owners != "":
		return printOwners(ctx, ws, f.src, f.owners, out)
	case f.coupled != "":
		return printCoupled(ctx, ws, f.src, f.coupled, or(f.window, "all"), out)
	}
	return runHistory(ctx, ws, f.months, out)
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// runHistory queues a history job per enabled git source, waits and prints the results.
func runHistory(ctx context.Context, ws *workspace.Workspace, months int, out io.Writer) error {
	if months >= 0 {
		if err := history.SetMonths(ctx, ws.DB(), months); err != nil {
			return err
		}
	}
	sources, err := git.List(ctx, ws.DB())
	if err != nil {
		return err
	}
	started := time.Now()
	var ids []string
	for _, s := range sources {
		if !s.Enabled {
			continue
		}
		head, _, err := git.Tip(ctx, s.Path, s.Base)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		j, err := history.Enqueue(ctx, ws.DB(), ws.Jobs, s, head, "")
		if err != nil {
			return err
		}
		ids = append(ids, j.ID)
	}
	if len(ids) == 0 {
		fmt.Fprintln(out, i18n.T("sync.no_sources"))
		return nil
	}
	finished, err := ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return err
	}
	if err := printHistory(out, finished); err != nil {
		return err
	}
	if err := printShallow(ctx, ws, out); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("sync.total", time.Since(started).Seconds()))
	return nil
}

func printHistory(out io.Writer, finished []jobs.Job) error {
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, i18n.T("history.header"))
	failed := 0
	for _, j := range finished {
		if j.State != jobs.Done {
			failed++
			fmt.Fprintf(tw, "%s\t\t\t\t\t\t\t\t\t\t\t%s\n", j.Input, i18n.T("sync.job_failed", j.LastError))
			continue
		}
		var r history.Result
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return fmt.Errorf("job %s result: %w", j.ID, err)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%v\t%d\t%d\t%d\t%d\t%d\t%.1f\t\n", r.SourceName, r.Commits, r.RevList, r.NewCommits,
			r.Incremental, r.Identities, r.Couplings, r.KnowledgeIslands, r.Hotspots, r.Untested, float64(r.DurationMS)/1000)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if failed > 0 {
		return i18n.Errorf("history.failed", failed)
	}
	return nil
}

// printShallow notes the shallow-clone repositories, whose history metrics
// are partial or missing (the boundary commit is not counted as a change).
func printShallow(ctx context.Context, ws *workspace.Workspace, out io.Writer) error {
	list, err := history.ShallowSources(ctx, ws.DB())
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.Commits == 0 {
			fmt.Fprintln(out, i18n.T("history.shallow_none", s.Source))
			continue
		}
		fmt.Fprintln(out, i18n.T("history.shallow", s.Source, s.Commits))
	}
	return nil
}

func printPeople(ctx context.Context, ws *workspace.Workspace, window string, out io.Writer) error {
	list, err := history.People(ctx, ws.DB(), window)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, i18n.T("history.people_header"), window)
	for _, p := range list {
		areas := ""
		for i, a := range p.Areas[:min(3, len(p.Areas))] {
			if i > 0 {
				areas += ", "
			}
			areas += fmt.Sprintf("%s/%s %.0f%%", a.Source, a.Path, a.Share*100)
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", p.DisplayName, p.Commits, p.LastActive, areas)
	}
	return tw.Flush()
}

func printHotspots(ctx context.Context, ws *workspace.Workspace, window string, limit int, out io.Writer) error {
	list, err := history.Hotspots(ctx, ws.DB(), window, limit)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, i18n.T("history.hotspot_header"), window)
	for _, h := range list {
		fmt.Fprintf(tw, "%s\t%s\t%.0f\t%d\t%d\n", h.Source, h.Path, h.Score, h.Churn, h.Lines)
	}
	return tw.Flush()
}

func printOwners(ctx context.Context, ws *workspace.Workspace, source, path string, out io.Writer) error {
	list, err := history.Owners(ctx, ws.DB(), source, path)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, i18n.T("history.no_path"))
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	for _, po := range list {
		fmt.Fprintf(tw, "%s/%s\t knowledge island: %v\n", po.Source, po.Path, po.Islands)
		for _, w := range history.Windows {
			fmt.Fprintf(tw, i18n.T("history.owner_churn"), w.Name, po.Churn[w.Name])
			for _, o := range po.Owners[w.Name] {
				fmt.Fprintf(tw, "%s %.0f%%(%d)  ", o.DisplayName, o.Share*100, o.Commits)
			}
			fmt.Fprintln(tw)
		}
	}
	return tw.Flush()
}

func printCoupled(ctx context.Context, ws *workspace.Workspace, source, path, window string, out io.Writer) error {
	list, err := history.Coupled(ctx, ws.DB(), source, path, window)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, i18n.T("history.coupled_header"), window)
	for _, c := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%.2f\n", c.Source, c.Path, c.With, c.Support, c.Confidence)
	}
	return tw.Flush()
}
