package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/forgen-team/atlas/internal/embed"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("embed", "usage.embed",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) < 1 {
				return errUsage
			}
			return embedCLI(ctx, m, args[0], args[1:], out)
		})
}

// embedCLI runs `atlas embed <ws> [--budget D]`: the embeddings the
// collection makes (embed.Index), here without the collection's time limit.
func embedCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("embed", flag.ContinueOnError)
	fs.SetOutput(out)
	budget := fs.Duration("budget", 0, "stop after this long (0 = until done)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	r, err := embed.Index(ctx, ws.DB(), embed.FromEnv(os.Getenv), *budget)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("embed.done", r.Embedded, r.Removed, r.Remaining, r.Took.Round(time.Second)))
	return nil
}
