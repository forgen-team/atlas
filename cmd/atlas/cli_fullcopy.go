//go:build witems

package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/fullsync"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("fullcopy", "usage.fullcopy", fullcopyCLI)
	noWorkspace["fullcopy"] = true
}

// fullcopyCLI: `atlas fullcopy keep --from <old.db> --into <current.db> [--dry-run]`
// carries the rows the Witems server wrote (questions, their LLM calls,
// impact and eval runs) from an earlier copy into the current one — the
// recovery for copies replaced before the server kept them on receive.
// Stop the app first: the current database is written directly.
func fullcopyCLI(ctx context.Context, _ *workspace.Manager, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "keep" {
		return errUsage
	}
	fs := flag.NewFlagSet("fullcopy keep", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	from := fs.String("from", "", "")
	into := fs.String("into", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 || *from == "" || *into == "" || *from == *into {
		return errUsage
	}
	kept, err := fullsync.KeepRows(ctx, *from, *into, *dryRun)
	if err != nil {
		return err
	}
	total := 0
	for _, k := range kept {
		fmt.Fprintf(out, "%-18s %d\n", k.Table, k.Rows)
		total += k.Rows
	}
	if *dryRun {
		fmt.Fprintln(out, i18n.T("fullcopy.dry_run", total))
	} else {
		fmt.Fprintln(out, i18n.T("fullcopy.kept", total))
	}
	return nil
}
