package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/audit"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("audit", "usage.audit", auditCLI)
	registerJob(audit.JobKind, staticJob(audit.JobHandler(audit.DefaultDeps())))
}

func auditCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) < 1 {
		return errUsage
	}
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sample := fs.Int("sample", 0, "impact recall PR sample size (default 20)")
	seed := fs.String("seed", "", "sample seed")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	run, err := audit.Start(ctx, ws.DB(), ws.Jobs, ws.ID, audit.Params{ImpactSample: *sample, Seed: *seed}, audit.TriggerManual)
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, i18n.T("audit.started", run.ID))
	for run.State == audit.StateQueued || run.State == audit.StateRunning {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if run, err = audit.Get(ctx, ws.DB(), run.ID); err != nil {
			return err
		}
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(run)
	}
	if run.State == audit.StateFailed {
		return i18n.Errorf("audit.failed", run.Error)
	}
	_, err = io.WriteString(out, auditText(run))
	return err
}

func auditText(r audit.Run) string {
	var b strings.Builder
	b.WriteString(i18n.T("audit.header", r.ID, r.StartedAt, r.FinishedAt))
	if r.Report == nil {
		return b.String()
	}
	for _, m := range r.Report.Metrics {
		fmt.Fprintf(&b, "■ %s: %s  [%dms]\n", m.Label, m.Display, r.Report.TimingsMs[m.Key])
		if m.Reason != "" {
			b.WriteString(i18n.T("audit.reason", m.Reason))
		}
		b.WriteString(i18n.T("audit.definition", m.Definition, m.Condition))
	}
	return b.String()
}

// dailyAuditCheck is how often the standalone app looks for workspaces due a daily audit.
const dailyAuditCheck = time.Hour

// startDailyAudit queues an audit run once a day in every workspace whose
// daily switch is on (설정 > 평가 > 자동 점검). Standalone app only.
func startDailyAudit(ctx context.Context, m *workspace.Manager) {
	go func() {
		t := time.NewTimer(2 * time.Minute) // let the app settle first
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			queueDailyAudits(ctx, m, time.Now())
			t.Reset(dailyAuditCheck)
		}
	}()
}

func queueDailyAudits(ctx context.Context, m *workspace.Manager, now time.Time) {
	list, err := m.List(ctx)
	if err != nil {
		log.Printf("daily audit: %v", err)
		return
	}
	for _, info := range list {
		ws, err := m.Open(ctx, info.ID)
		if err != nil {
			log.Printf("daily audit %s: %v", info.Name, err)
			continue
		}
		due, err := audit.Due(ctx, ws.DB(), ws.ID, now)
		if err != nil {
			log.Printf("daily audit %s: %v", info.Name, err)
			continue
		}
		if !due {
			continue
		}
		if _, err := audit.Start(ctx, ws.DB(), ws.Jobs, ws.ID, audit.Params{}, audit.TriggerDaily); err != nil {
			log.Printf("daily audit %s: %v", info.Name, err)
		}
	}
}
