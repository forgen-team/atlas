package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	_ "github.com/forgen-team/atlas/internal/connector/bitbucket" // registers kind bitbucket
	httpapi "github.com/forgen-team/atlas/internal/http"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("source", "usage.source",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) >= 3 && args[0] == "add-git" {
				return addGit(ctx, m, args[1], args[2:], out)
			}
			return sourceCLI(ctx, m, append([]string{"source"}, args...), out)
		})
	registerCLI("pull", "", func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
		return sourceCLI(ctx, m, append([]string{"pull"}, args...), out)
	})
}

// runSourceCLI handles "source add|test" and "pull" (external sources).
// sourceCLI turns "not one of mine" into the usage error.
func sourceCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	handled, err := runSourceCLI(ctx, m, args, out)
	if !handled {
		return errUsage
	}
	return err
}

func runSourceCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) (handled bool, err error) {
	switch {
	case len(args) >= 4 && args[0] == "source" && args[1] == "add":
		return true, addExternal(ctx, m, args[2], args[3], args[4:], out)
	case len(args) == 4 && args[0] == "source" && args[1] == "test":
		return true, testExternal(ctx, m, args[2], args[3], out)
	case (len(args) == 2 || len(args) == 3) && args[0] == "pull":
		ref := ""
		if len(args) == 3 {
			ref = args[2]
		}
		return true, pullExternal(ctx, m, args[1], ref, out)
	}
	return false, nil
}

func addExternal(ctx context.Context, m *workspace.Manager, wsRef, kind string, flags []string, out io.Writer) error {
	fs := flag.NewFlagSet("source add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("name", "", "source name")
	config := fs.String("config", "{}", "config JSON")
	tokenEnv := fs.String("token-env", "", "name of the environment variable that holds the token")
	if err := fs.Parse(flags); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	if *tokenEnv == "" && httpapi.NeedsToken(kind) {
		return i18n.Errorf("source.token_env_needed")
	}
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	src, err := httpapi.AddExternalSource(ctx, ws.DB(), ws.ID, httpapi.NewExternalSource{
		Kind: kind, Name: *name, Config: json.RawMessage(*config), EnvVar: *tokenEnv})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, i18n.T("source.added"), src.Name, src.ID, src.Kind, src.Config)
	return nil
}

func testExternal(ctx context.Context, m *workspace.Manager, wsRef, srcRef string, out io.Writer) error {
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	id, _, err := findSource(ctx, ws.DB(), srcRef)
	if err != nil {
		return err
	}
	scope, err := httpapi.TestSource(ctx, ws.DB(), id)
	if err != nil {
		return i18n.Errorf("source.test_failed", err)
	}
	fmt.Fprintf(out, i18n.T("source.test_ok"), scope.Account, scope.Items)
	if len(scope.Granted) > 0 {
		fmt.Fprintf(out, i18n.T("source.token_scope"), strings.Join(scope.Granted, ", "))
	}
	for _, w := range scope.Warnings {
		fmt.Fprintf(out, i18n.T("source.warning"), w)
	}
	return nil
}

type extSource struct{ id, name string }

// findSource resolves an id or a name among the non-git sources.
func findSource(ctx context.Context, db *sql.DB, ref string) (string, string, error) {
	var id, name string
	err := db.QueryRowContext(ctx, `SELECT id, name FROM sources WHERE kind != 'git' AND (id = ? OR name = ?) LIMIT 1`, ref, ref).Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", i18n.Errorf("source.not_found", ref)
	}
	return id, name, err
}

func listExternal(ctx context.Context, db *sql.DB) ([]extSource, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM sources WHERE kind != 'git' AND enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []extSource
	for rows.Next() {
		var s extSource
		if err := rows.Scan(&s.id, &s.name); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func pullExternal(ctx context.Context, m *workspace.Manager, wsRef, srcRef string, out io.Writer) error {
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	var targets []extSource
	if srcRef != "" {
		id, name, err := findSource(ctx, ws.DB(), srcRef)
		if err != nil {
			return err
		}
		targets = []extSource{{id, name}}
	} else if targets, err = listExternal(ctx, ws.DB()); err != nil {
		return err
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, i18n.T("pull.no_sources"))
		return nil
	}
	started := time.Now()
	ids := make([]string, len(targets))
	for i, t := range targets {
		job, err := httpapi.PullSource(ctx, ws, t.id)
		if err != nil {
			return err
		}
		ids[i] = job.ID
	}
	stop := pullProgress(ctx, ws.DB(), targets, started)
	finished, err := ws.Jobs.Wait(ctx, ids)
	stop()
	if err != nil {
		return err
	}
	failed, err := printPull(ctx, ws.DB(), out, targets, finished)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("sync.total", time.Since(started).Seconds()))
	if failed > 0 {
		return i18n.Errorf("pull.failed", failed)
	}
	return nil
}

// noticeOut takes the lines that are not a command's result (progress,
// notices), so stdout stays the result alone. Replaced in tests.
var noticeOut io.Writer = os.Stderr

// pullProgressEvery is how often a running pull prints a progress line (a
// pull of a large repository runs for minutes). Replaced in tests.
var pullProgressEvery = 10 * time.Second

// pullProgress prints, every pullProgressEvery until stop is called, how many
// new items the targets stored so far (pages are stored as they come) and
// the time since started. The lines go to noticeOut whether or not it is a
// terminal: a log file shows the pull is alive too.
func pullProgress(ctx context.Context, db *sql.DB, targets []extSource, started time.Time) (stop func()) {
	count := func() int {
		n := 0
		for _, t := range targets {
			var c int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM raw_items WHERE source_id = ?`, t.id).Scan(&c); err == nil {
				n += c
			}
		}
		return n
	}
	before := count()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(pullProgressEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				fmt.Fprintln(noticeOut, i18n.T("pull.progress", count()-before, time.Since(started).Round(time.Second)))
			}
		}
	}()
	return func() { close(done); <-finished }
}

// pullResult is the result of a pull job wrapped by linkchain.AfterPull.
type pullResult struct {
	Pull  struct{ Inserted, Updated, Unchanged, Redactions int }
	Links map[string]int
}

func printPull(ctx context.Context, db *sql.DB, out io.Writer, targets []extSource, finished []jobs.Job) (int, error) {
	failed := 0
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("pull.header"))
	for i, j := range finished {
		if j.State != jobs.Done {
			failed++
			fmt.Fprintf(tw, "%s\t\t\t\t\t\t\t%s\n", targets[i].name, i18n.T("sync.job_failed", j.LastError))
			continue
		}
		var r pullResult
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return 0, fmt.Errorf("job %s result: %w", j.ID, err)
		}
		stored, err := storedCounts(ctx, db, targets[i].id)
		if err != nil {
			return 0, err
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\t%.1f\t"+i18n.T("pull.done")+"\n", targets[i].name, r.Pull.Inserted, r.Pull.Updated,
			r.Pull.Unchanged, r.Pull.Redactions, stored, jobSeconds(j))
		if len(r.Links) > 0 {
			fmt.Fprintf(tw, i18n.T("pull.links"), linkSummary(r.Links))
		}
	}
	return failed, tw.Flush()
}

func storedCounts(ctx context.Context, db *sql.DB, sourceID string) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind, count(*) FROM raw_items WHERE source_id = ? GROUP BY kind ORDER BY kind`, sourceID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return "", err
		}
		parts = append(parts, fmt.Sprintf("%s=%d", kind, n))
	}
	return strings.Join(parts, " "), rows.Err()
}

func linkSummary(links map[string]int) string {
	order := []string{"prs", "issueLinks", "mergeCommits", "mergeLinked", "mergeFromHistory", "mergeFromGit", "mergeMissing", "mergeNoSource", "commitLinks", "new"}
	var parts []string
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%s=%d", k, links[k]))
	}
	return strings.Join(parts, " ")
}

func jobSeconds(j jobs.Job) float64 {
	start, err1 := time.Parse("2006-01-02T15:04:05.000Z", j.StartedAt)
	end, err2 := time.Parse("2006-01-02T15:04:05.000Z", j.FinishedAt)
	if err1 != nil || err2 != nil {
		return 0
	}
	return end.Sub(start).Seconds()
}
