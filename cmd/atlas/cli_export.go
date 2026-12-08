//go:build punisher

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/export"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("export-cards", "usage.export", func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
		if len(args) < 1 {
			return errUsage
		}
		return exportCardsCLI(ctx, m, args[0], args[1:], out)
	})
	registerJob(export.StaleJobKind, staticJob(export.StaleJob))
}

// exportCardsCLI handles "export-cards <ws> [--to punisher|json|csv] [--punisher-url URL]".
func exportCardsCLI(ctx context.Context, m *workspace.Manager, wsRef string, flags []string, out io.Writer) error {
	fs := flag.NewFlagSet("export-cards", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	to := fs.String("to", "punisher", "punisher | json | csv")
	punisherURL := fs.String("punisher-url", "", "punisher address (saved to the settings)")
	if err := fs.Parse(flags); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	if *punisherURL != "" {
		if err := export.SetSetting(ctx, ws.DB(), export.SettingPunisherURL, *punisherURL); err != nil {
			return err
		}
	}
	switch *to {
	case export.FormatJSON, export.FormatCSV:
		return export.WriteCopy(ctx, ws.DB(), *to, out)
	case "punisher":
	default:
		return errUsage
	}
	t, err := export.ResolveTarget(ctx, ws.DB())
	if err != nil {
		return err
	}
	res, err := export.ExportAll(ctx, ws.DB(), t)
	if err != nil {
		return err
	}
	fmt.Fprint(out, i18n.T("export.result", res.Sent, res.Unchanged, res.StaleSynced, len(res.Failed)))
	for _, f := range res.Failed {
		fmt.Fprint(out, i18n.T("export.failed", f.CardID, f.Error))
	}
	if len(res.Failed) > 0 {
		return errors.New(i18n.T("export.err", len(res.Failed)))
	}
	return nil
}
