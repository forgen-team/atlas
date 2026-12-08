package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("rules", "usage.rules", listRules)
}

// listRules prints the rule packs an extract job of the workspace would use
// and fails with every problem of a broken user pack.
func listRules(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) > 1 {
		return errUsage
	}
	wsID := ""
	if len(args) == 1 {
		ws, err := m.Open(ctx, args[0])
		if err != nil {
			return err
		}
		wsID = ws.ID
	}
	dirs := rulepack.Dirs(m.DataDir(), wsID)
	for _, d := range dirs {
		state := i18n.T("rules.dir_missing")
		if _, err := os.Stat(d); err == nil {
			state = i18n.T("rules.dir_present")
		}
		fmt.Fprint(out, i18n.T("rules.user_dir", state, d))
	}
	s, err := rulepack.Load(dirs...)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("rules.header"))
	for _, p := range s.Packs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, p.Version, p.Language, p.Origin)
	}
	return tw.Flush()
}
