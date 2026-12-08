package main

import (
	"context"
	"log"

	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/workspace"
)

// warmFeatures builds each workspace's feature list (and the call-graph index
// under it) once in the background at start, so the first screen — the
// feature list — does not wait seconds for it.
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
			ws, err := m.Open(ctx, info.ID)
			if err != nil {
				log.Printf("warm features %s: %v", info.Name, err)
				continue
			}
			if _, _, err := narrate.Features(ctx, ws.DB()); err != nil {
				log.Printf("warm features %s: %v", info.Name, err)
			}
		}
	}()
}
