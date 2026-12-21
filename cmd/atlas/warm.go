package main

import (
	"context"
	"log"
	"time"

	"github.com/forgen-team/atlas/internal/flow"
	httpapi "github.com/forgen-team/atlas/internal/http"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/terms"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	// A closed workspace database (a replaced copy, a deleted workspace)
	// takes the indexes built from it along.
	workspace.OnClose(flow.Forget)
	workspace.OnClose(terms.Forget)
}

// warmFeatures builds each workspace's feature list (and the call-graph index
// under it) once in the background at start, so the first screen — the
// feature list — does not wait seconds for it. Features found since the
// groups were made are then handed out to them (a job, when the model may be called).
func warmFeatures(ctx context.Context, m *workspace.Manager) {
	go func() {
		list, err := m.List(ctx)
		if err != nil {
			log.Printf("warm features: %v", err)
			return
		}
		for _, info := range list {
			if ctx.Err() != nil {
				return
			}
			warmWorkspace(ctx, m, info.ID)
		}
	}()
}

// warmWorkspace builds the feature list — the features over the call-graph
// index and the term index — and keeps it, so the first request finds it. It runs at start and again after a full copy is swapped in.
func warmWorkspace(ctx context.Context, m *workspace.Manager, wsID string) {
	start := time.Now()
	ws, err := m.Open(ctx, wsID)
	if err != nil {
		log.Printf("warm features %s: %v", wsID, err)
		return
	}
	// Built and kept as the list answers: a request meanwhile gets the list
	// kept before at once instead of waiting for this build.
	if err := httpapi.BuildFeatureList(ctx, m, ws); err != nil {
		return
	}
	log.Printf("warm features %s: %s", ws.Name, time.Since(start).Round(time.Millisecond))
	if err := narrate.QueueFeatureGroups(ctx, ws.DB(), wsID); err != nil {
		log.Printf("feature groups %s: %v", ws.Name, err)
	}
}
