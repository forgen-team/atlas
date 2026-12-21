//go:build witems

package main

// collector_impact.go: 영향 분석 요청 on the Mac side (2026-12-09). A Witems
// copy has no repository, so the owner's branch or PR impact comes here with
// the 5-minute check. Each request runs in the Mac workspace with the same id
// as the copy (impact.Create + Execute — deterministic, no LLM summary: the
// job runs unattended) and the stored run goes up; the run stays in the Mac's
// database, so the next full copy carries it as well.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/workspace"
)

// runImpactRequests answers each request; one that fails does not stop the others.
func runImpactRequests(ctx context.Context, m *workspace.Manager, client *collector.Client, reqs []collector.ImpactRequest, out io.Writer) {
	for _, req := range reqs {
		if err := runImpactRequest(ctx, m, client, req, out); err != nil {
			fmt.Fprintln(out, i18n.T("collector.impact_failed", req.Workspace, req.ID, err))
			// the reason goes to the Korean Witems screen as data (msg_collector.go)
			why := "맥에서 분석하지 못했어요: " + err.Error()
			if serr := client.SendImpactStage(ctx, req.ID, collector.ImpactStage{Stage: collector.StageFailed, Error: why}); serr != nil {
				fmt.Fprintln(out, i18n.T("collector.impact_stage_failed", req.ID, serr))
			}
		}
	}
}

// impactWorkspace opens the Mac workspace of a copy: the same id, never a name match.
func impactWorkspace(ctx context.Context, m *workspace.Manager, wsID string) (*workspace.Workspace, error) {
	info, err := m.Resolve(ctx, wsID)
	if err != nil || info.ID != wsID {
		return nil, i18n.Errorf("collector.impact_no_workspace", wsID)
	}
	return m.Open(ctx, info.ID)
}

func runImpactRequest(ctx context.Context, m *workspace.Manager, client *collector.Client, req collector.ImpactRequest, out io.Writer) error {
	stage := func(s string) error { return client.SendImpactStage(ctx, req.ID, collector.ImpactStage{Stage: s}) }
	if err := stage(collector.StageReceived); err != nil {
		return err
	}
	var in impact.Input
	if err := json.Unmarshal(req.Input, &in); err != nil {
		return err
	}
	if in.Kind != impact.KindDiff && in.Kind != impact.KindPR {
		return i18n.Errorf("collector.impact_kind", in.Kind)
	}
	ws, err := impactWorkspace(ctx, m, req.WorkspaceID)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("collector.impact_start", ws.Name, in.Label()))
	if err := stage(collector.StageAnalyze); err != nil {
		return err
	}
	run, err := impact.Create(ctx, ws.DB(), ws.ID, in)
	if err != nil {
		return err
	}
	// A failed analysis (unknown branch, PR not collected) is stored on the run: it goes up too, the screen says why.
	if _, err := impact.Execute(ctx, ws.DB(), nil, run.ID); err != nil {
		fmt.Fprintln(out, i18n.T("collector.impact_analyze_problem", ws.Name, err))
	}
	row, err := impact.ExportRow(ctx, ws.DB(), run.ID)
	if err != nil {
		return err
	}
	if err := stage(collector.StageUpload); err != nil {
		return err
	}
	if err := client.SendImpactRun(ctx, req.ID, row); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("collector.impact_sent", ws.Name, run.ID, row.State))
	return nil
}
