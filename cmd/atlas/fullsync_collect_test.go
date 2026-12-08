package main

import (
	"context"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/audit"
	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/workspace"
)

// The daily collection ends with a finished audit run, so the copy sent to
// the server carries today's measurements.
func TestCollectRunsAudit(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	m := workspace.NewManager(cfg.DataDir, app, jobHandlers(cfg.DataDir), 2)
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := auditPoll
	auditPoll = 20 * time.Millisecond
	t.Cleanup(func() { auditPoll = old })
	if err := collect(ctx, ws); err != nil {
		t.Fatalf("collect: %v", err)
	}
	runs, err := audit.List(ctx, ws.DB(), ws.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].State != audit.StateDone || runs[0].Trigger != audit.TriggerDaily {
		t.Fatalf("runs = %+v", runs)
	}
}
