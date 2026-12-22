package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/forgen-team/atlas/internal/audit"
	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/changes/story"
	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/embed"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/workspace"
)

// collect is `atlas collector`'s work before a full sync: snapshot every git
// source and pull every external one, wait for those jobs, then run the
// automatic audit so the server copy carries today's measurements.
func collect(ctx context.Context, ws *workspace.Workspace) error {
	return collectStages(ctx, ws, func(string) {})
}

// embedBudget bounds the embeddings one collection makes; the rest waits
// for the next (the first run of a large workspace takes longer).
const embedBudget = 30 * time.Minute

// collectStages is collect telling stage when the analysis (audit,
// journey narration) begins. It is also 지금 모으기 of the standalone app
// (collectnow) in every build.
func collectStages(ctx context.Context, ws *workspace.Workspace, stage func(string)) error {
	var errs []error
	js, err := snapshot.Sync(ctx, ws.DB(), ws.Jobs, ws.ID)
	var skipped *snapshot.SkippedError
	if errors.As(err, &skipped) {
		errs = append(errs, err) // the other repositories are collected
	} else if err != nil {
		return err
	}
	ids := make([]string, 0, len(js))
	for _, j := range js {
		ids = append(ids, j.ID)
	}
	list, err := connector.ListAll(ctx, ws.DB())
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.Kind == "git" || !s.Enabled {
			continue
		}
		j, _, err := ws.Jobs.Enqueue(ctx, connector.JobKind, ws.ID, connector.PullInput{SourceID: s.ID}, "")
		if err != nil {
			return err
		}
		ids = append(ids, j.ID)
	}
	done, err := ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return err
	}
	for _, j := range done {
		if j.State == jobs.Failed {
			errs = append(errs, fmt.Errorf("%s %s: %s", j.Kind, j.ID, j.LastError))
		}
	}
	stage(collector.StageAnalyze)
	// before the audit: its question recall asks with the embeddings
	if r, err := embed.Index(ctx, ws.DB(), embed.FromEnv(os.Getenv), embedBudget); err != nil {
		if !errors.Is(err, embed.ErrUnavailable) {
			errs = append(errs, fmt.Errorf("embeddings: %w", err))
		}
	} else if r.Embedded+r.Removed > 0 {
		log.Printf("embeddings: %d made, %d removed, %d left for the next run (%s)", r.Embedded, r.Removed, r.Remaining, r.Took.Round(time.Second))
	}
	if err := auditAndWait(ctx, ws); err != nil {
		errs = append(errs, err)
	}
	if err := narrateJourneysAndWait(ctx, ws); err != nil {
		errs = append(errs, err)
	}
	// after the names: the change log names features as the screens do
	if _, err := changes.Record(ctx, ws.DB(), ws.ID, func(ctx context.Context) ([]flow.Feature, error) {
		list, _, err := narrate.Features(ctx, ws.DB())
		return list, err
	}); err != nil {
		errs = append(errs, fmt.Errorf("change log: %w", err))
	}
	// after the change log: the newest weeks' release notes (L13)
	if err := narrateWeeksAndWait(ctx, ws); err != nil {
		errs = append(errs, fmt.Errorf("week notes: %w", err))
	}
	return errors.Join(errs...)
}

// narrateWeeksAndWait queues the release notes of the newest weeks and
// waits for them, unless the model may not be called here (a copy, L13 off
// or provider none, no consent).
func narrateWeeksAndWait(ctx context.Context, ws *workspace.Workspace) error {
	why, err := story.Skip(ctx, ws.DB())
	if err != nil || why != "" {
		return err
	}
	j, _, err := ws.Jobs.Enqueue(ctx, story.JobKind, ws.ID, story.JobInput{WorkspaceID: ws.ID}, "")
	if err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	for _, j := range done {
		if j.State == jobs.Failed {
			return fmt.Errorf("%s %s: %s", j.Kind, j.ID, j.LastError)
		}
	}
	return nil
}

// narrateJourneysAndWait queues the automatic journey narration and the
// feature names and groups (each skips itself when AI is off or there is no
// consent) and waits for every such job of the workspace, so the copy sent
// next carries the narrations and the names.
func narrateJourneysAndWait(ctx context.Context, ws *workspace.Workspace) error {
	if err := narrate.QueueJourneys(ctx, ws.DB(), ws.ID); err != nil {
		return fmt.Errorf("journeys: %w", err)
	}
	if err := narrate.QueueFeatureGroups(ctx, ws.DB(), ws.ID); err != nil {
		return fmt.Errorf("feature names: %w", err)
	}
	rows, err := ws.DB().QueryContext(ctx, `SELECT id FROM jobs WHERE kind IN (?, ?) AND workspace_id = ? AND state IN (?, ?)`,
		narrate.JourneyJobKind, narrate.FeatureGroupsJobKind, ws.ID, jobs.Queued, jobs.Running)
	if err != nil {
		return fmt.Errorf("journeys: %w", err)
	}
	var ids []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, jid)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return fmt.Errorf("journeys: %w", err)
	}
	for _, j := range done {
		if j.State == jobs.Failed {
			return fmt.Errorf("%s %s: %s", j.Kind, j.ID, j.LastError)
		}
	}
	return nil
}

// auditAndWait starts (or joins) an audit run and waits until it ends. A
// failed audit is reported but does not stop the upload.
func auditAndWait(ctx context.Context, ws *workspace.Workspace) error {
	r, err := audit.Start(ctx, ws.DB(), ws.Jobs, ws.ID, audit.Params{}, audit.TriggerDaily)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	t := time.NewTicker(auditPoll)
	defer t.Stop()
	for {
		got, err := audit.Get(ctx, ws.DB(), r.ID)
		if err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		switch got.State {
		case audit.StateDone:
			return nil
		case audit.StateFailed:
			return fmt.Errorf("audit %s: %s", got.ID, got.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

var auditPoll = 2 * time.Second
