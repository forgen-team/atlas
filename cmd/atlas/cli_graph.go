package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("graph", "usage.graph",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) < 1 {
				return errUsage
			}
			return graphCLI(ctx, m, args[0], args[1:], out)
		})
	registerJob(graph.JobKind, staticJob(graph.JobHandler))
}

// graphCLI runs `atlas graph <ws> …`: the graph job, or one of the reads.
func graphCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprintln(out, i18n.T("graph.help")) }
	areas := fs.Bool("areas", false, "area candidates")
	repos := fs.Bool("repos", false, "components per repository")
	comp := fs.String("component", "", "component id")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	switch {
	case *areas:
		if err := printAreas(ctx, ws, out); err != nil {
			return err
		}
		return printShallow(ctx, ws, out) // area risk counts are missing or partial for these
	case *repos:
		return printRepos(ctx, ws, out)
	case *comp != "":
		return printComponent(ctx, ws, *comp, out)
	}
	return runGraph(ctx, ws, out)
}

func runGraph(ctx context.Context, ws *workspace.Workspace, out io.Writer) error {
	started := time.Now()
	j, _, err := ws.Jobs.Enqueue(ctx, graph.JobKind, ws.ID, map[string]string{"workspaceId": ws.ID}, id.New())
	if err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	if done[0].State != jobs.Done {
		return i18n.Errorf("graph.failed", done[0].LastError)
	}
	var r graph.Result
	if err := json.Unmarshal(done[0].Result, &r); err != nil {
		return fmt.Errorf("graph result: %w", err)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, i18n.T("graph.header"))
	for _, s := range r.Sources {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t\n", s.Source, s.Role, s.Files, s.Components, s.MinFiles, s.MedFiles, s.MaxFiles)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("graph.summary", r.Components, r.Kinds, r.Areas, r.AreaMembers, r.Edges))
	c := r.Cards
	fmt.Fprintln(out, i18n.T("graph.cards", c.Created, c.Updated, c.Kept, c.Archived, c.Claims, c.Removed))
	fmt.Fprintln(out, i18n.T("graph.time", float64(r.DurationMS)/1000, time.Since(started).Seconds()))
	return nil
}

func printAreas(ctx context.Context, ws *workspace.Workspace, out io.Writer) error {
	v, err := graph.Map(ctx, ws.DB(), "area")
	if err != nil {
		return err
	}
	for _, g := range v.Groups {
		fmt.Fprint(out, i18n.T("graph.area_head", g.Name, g.Totals.Components, g.Totals.Files,
			g.Totals.Routes, g.Totals.Tables, g.Totals.Risk))
		if g.Rule != "" {
			fmt.Fprintf(out, "  [%s]", g.Rule)
		}
		fmt.Fprintln(out)
		if g.Key == "" {
			fmt.Fprintln(out, i18n.T("graph.no_area", len(g.Components)))
			continue
		}
		for _, n := range g.Components {
			fmt.Fprintln(out, i18n.T("graph.area_member", n.Source, n.Name, n.Files, n.Routes, n.ID))
		}
	}
	return nil
}

func printRepos(ctx context.Context, ws *workspace.Workspace, out io.Writer) error {
	v, err := graph.Map(ctx, ws.DB(), "repo")
	if err != nil {
		return err
	}
	for _, g := range v.Groups {
		fmt.Fprintln(out, i18n.T("graph.repo_head", g.Name, g.Role, g.Totals.Components, g.Totals.Files))
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		for _, n := range g.Components {
			coh := "-"
			if n.Cohesion != nil {
				coh = fmt.Sprintf("%.2f", *n.Cohesion)
			}
			fmt.Fprintln(tw, i18n.T("graph.repo_row", n.Name, n.Files, n.Routes, coh, n.Rule, n.ID))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	return nil
}

func printComponent(ctx context.Context, ws *workspace.Workspace, componentID string, out io.Writer) error {
	v, err := graph.Get(ctx, ws.DB(), componentID)
	if err != nil {
		return err
	}
	d := v.Detail
	fmt.Fprintln(out, i18n.T("graph.comp_head", v.Source, v.Name, v.Kind, v.Role, v.Rule, strings.Join(v.Paths, ", ")))
	if v.Area != nil {
		fmt.Fprintln(out, i18n.T("graph.comp_area", v.Area.Name, v.Area.Rule))
	}
	fmt.Fprintln(out, i18n.T("graph.comp_totals", v.Files, v.Lines, d.RouteCount, d.TableCount, v.SystemCardID))
	for _, e := range d.Entrypoints[:min(8, len(d.Entrypoints))] {
		if e.Kind == "route" {
			fmt.Fprintln(out, i18n.T("graph.entry_route", e.Name, e.Path))
			continue
		}
		fmt.Fprintln(out, i18n.T("graph.entry_export", e.Name, e.Path, e.Line, e.Callers))
	}
	printDeps(out, "graph.dep_to", d.DependsOn)
	printDeps(out, "graph.dep_from", d.DependedBy)
	for _, p := range d.People {
		fmt.Fprintln(out, i18n.T("graph.person", p.IdentityID, p.Share*100, p.Changes))
	}
	r := d.Risk
	switch {
	case r.ShallowHistory && r.HistoryCommits == 0:
		fmt.Fprintln(out, i18n.T("graph.shallow_none"))
	case r.ShallowHistory:
		fmt.Fprintln(out, i18n.T("graph.risk", r.Hotspots, r.Couplings, r.KnowledgeIslands, r.Hotfixes, r.Untested))
		fmt.Fprintln(out, i18n.T("graph.shallow", r.HistoryCommits))
	default:
		fmt.Fprintln(out, i18n.T("graph.risk", r.Hotspots, r.Couplings, r.KnowledgeIslands, r.Hotfixes, r.Untested))
	}
	fmt.Fprintln(out, i18n.T("graph.unseen", counts(d.Unseen), coverageText(v.Coverage)))
	return nil
}

// printDeps prints up to 8 dependencies; labelKey is an i18n key.
func printDeps(out io.Writer, labelKey string, deps []graph.Dep) {
	label := i18n.T(labelKey)
	for _, d := range deps[:min(8, len(deps))] {
		fmt.Fprintf(out, "  %s %s/%s %s\n", label, d.Source, d.Name, counts(d.Weights))
	}
}

func counts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	if len(parts) == 0 {
		return i18n.T("graph.none")
	}
	return strings.Join(parts, ", ")
}

func coverageText(m map[string]graph.KindCount) string {
	flat := map[string]int{}
	for k, v := range m {
		flat[i18n.T("graph.coverage_kind", k, v.Confirmed)] = v.Cards
	}
	return counts(flat)
}
