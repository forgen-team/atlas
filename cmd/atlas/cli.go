package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/linkchain"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// jobWorkers is the number of job workers per opened workspace.
const jobWorkers = 4

var errUsage = errors.New("usage")

func init() {
	registerCLI("ws", "usage.ws", wsCLI)
	registerCLI("sync", "usage.sync", syncCLI)

	registerJob(snapshot.JobKind, staticJob(snapshot.JobHandler))
	registerJob(cards.ReanchorJobKind, staticJob(cards.ReanchorJob))
	// Connector tokens come from the data folder's secret store (keychain / sealed / env).
	registerJob(connector.JobKind, func(dataDir string) jobs.Handler {
		return reanchorDocsAfter(linkchain.AfterPull(connector.JobHandler(secrets.New(dataDir).Resolve)))
	})
}

// reanchorDocsAfter re-anchors document evidence of the pulled source once a
// pull succeeds (DESIGN §4.5 step 2: changed docs/tickets → needs_recheck).
func reanchorDocsAfter(pull jobs.Handler) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		res, err := pull(ctx, db, job)
		if err != nil {
			return res, err
		}
		var in connector.PullInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return res, err
		}
		if _, err := cards.ReanchorItems(ctx, db, in.SourceID); err != nil {
			return res, fmt.Errorf("reanchor documents: %w", err)
		}
		return res, nil
	}
}

// openApp opens and migrates atlas.db.
func openApp(cfg config.Config) (*store.SQLiteStore, error) {
	st, err := store.Open(filepath.Join(cfg.DataDir, "atlas.db"))
	if err != nil {
		return nil, err
	}
	if err := st.Migrate(context.Background(), migrations.Files); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}
	return st, nil
}

// runCLI runs a registered subcommand without the web server.
func runCLI(cfg config.Config, args []string, out io.Writer) error {
	if !isCLI(args) || wantsHelp(args[1:]) {
		return errUsage
	}
	// A command prints for a person: no log timestamps, and no "jobs put back in
	// the queue" line between progress lines (oss-r4 S2).
	log.SetFlags(0)
	jobs.RecoverNotice = false
	// atlas.db is opened (and migrated) only when the command first needs it:
	// help, usage errors and commands without a database leave the data folder alone.
	m := workspace.NewLazyManager(cfg.DataDir, func() (*store.SQLiteStore, error) { return openApp(cfg) }, jobHandlers(cfg.DataDir), jobWorkers)
	defer m.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return cliCommands[args[0]].run(ctx, m, args[1:], out)
}

// wantsHelp reports a help flag before "--". Most commands read their first
// argument as a workspace, so `atlas sync -h` would otherwise open atlas.db.
func wantsHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}
	return false
}

func wsCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "create":
		info, err := m.Create(ctx, args[1])
		if err != nil {
			return err
		}
		fmt.Fprintln(out, i18n.T("ws.created", info.Name, info.ID))
		return nil
	case len(args) == 1 && args[0] == "list":
		return listWorkspaces(ctx, m, out)
	}
	return errUsage
}

func listWorkspaces(ctx context.Context, m *workspace.Manager, out io.Writer) error {
	list, err := m.List(ctx)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, i18n.T("ws.none"))
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("ws.list_header"))
	for _, w := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", w.ID, w.Name, w.CreatedAt)
	}
	return tw.Flush()
}

func addGit(ctx context.Context, m *workspace.Manager, ref string, paths []string, out io.Writer) error {
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	for _, p := range paths {
		src, created, err := git.Register(ctx, ws.DB(), ws.ID, p)
		if err != nil {
			return err
		}
		state := i18n.T("source.registered")
		if !created {
			state = i18n.T("source.already_registered")
		}
		fmt.Fprintf(out, "%s: %s (%s)\n", state, src.Name, src.ID)
	}
	return nil
}

func syncCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	started := time.Now()
	queued, err := snapshot.Sync(ctx, ws.DB(), ws.Jobs, ws.ID)
	var skipped *snapshot.SkippedError
	if errors.As(err, &skipped) {
		fmt.Fprintln(out, skipped.Error())
	} else if err != nil {
		return err
	}
	if len(queued) == 0 {
		fmt.Fprintln(out, i18n.T("sync.no_sources"))
		return nil
	}
	ids := make([]string, len(queued))
	reused := map[string]bool{} // HEAD unchanged: Sync returned the earlier, finished job
	for i, j := range queued {
		ids[i] = j.ID
		reused[j.ID] = j.Terminal()
	}
	finished, err := ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return err
	}
	failed, err := printSync(out, finished, reused)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("sync.total", time.Since(started).Seconds()))
	if failed > 0 {
		return i18n.Errorf("sync.failed", failed)
	}
	return nil
}

// printSync prints one line per repository and returns the number of failed jobs.
func printSync(out io.Writer, finished []jobs.Job, reused map[string]bool) (int, error) {
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, i18n.T("sync.header"))
	failed := 0
	for _, j := range finished {
		if j.State != jobs.Done {
			failed++
			fmt.Fprintf(tw, "%s\t\t\t\t\t\t\t%s\t\n", j.Input, i18n.T("sync.job_failed", j.LastError))
			continue
		}
		var r snapshot.Result
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return 0, fmt.Errorf("job %s result: %w", j.ID, err)
		}
		linked := 0
		for _, s := range r.Submodules {
			if s.LinkedSourceID != "" {
				linked++
			}
		}
		state := i18n.T("sync.new_snapshot")
		if r.Skipped || reused[j.ID] {
			state = i18n.T("sync.unchanged")
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d(%d)\t%.1f\t%s\t\n", r.SourceName, r.Commit[:min(10, len(r.Commit))],
			r.Files, r.Excluded, r.Redactions, len(r.Submodules), linked, float64(r.DurationMS)/1000, state)
	}
	return failed, tw.Flush()
}

// realPath resolves symlinks so a path (from the Witems plan, a test) matches the top level
// git reports (/var → /private/var on macOS); the path itself when it cannot.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
