package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("init", "usage.init", initCLI)
}

// afterCLI runs once the CLI has closed its workspaces (init opens the UI
// with the same data folder, which needs them closed).
var afterCLI func(cfg config.Config) error

type initOptions struct {
	roots    []string
	name     string
	excludes []string
	noOpen   bool
}

// initRun is the state the steps share.
type initRun struct {
	m     *workspace.Manager
	opts  initOptions
	repos []collector.Repo
	ws    *workspace.Workspace
	warns []string // per-repository failures: reported, the other repositories go on
	notes []string // lines printed under the current step's result
}

type initStep struct {
	title string                                                // i18n key
	run   func(ctx context.Context, r *initRun) (string, error) // returns the one-line result
}

// initSteps run in order; each is safe to run again (sources are matched by
// path, unchanged HEADs and snapshots reuse their earlier jobs), so a second
// `atlas init` picks up where the first stopped. Replaced in tests.
var initSteps = []initStep{
	{"init.step.find", findRepos},
	{"init.step.workspace", ensureWorkspace},
	{"init.step.add", addRepos},
	{"init.step.sync", syncRepos},
	{"init.step.extract", extractRepos},
	{"init.step.graph", buildGraph},
	{"init.step.policy", findPolicies},
}

func initCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	opts, err := parseInit(args)
	if err != nil {
		return err
	}
	r := &initRun{m: m, opts: opts}
	defer quietMigrations()()
	started := time.Now()
	for i, s := range initSteps {
		fmt.Fprintf(out, "[%d/%d] %s … ", i+1, len(initSteps), i18n.T(s.title))
		t := time.Now()
		line, err := s.run(ctx, r)
		if err != nil {
			fmt.Fprintf(out, "%s\n      %v\n", i18n.T("init.step_failed"), err)
			fmt.Fprintln(out, i18n.T("init.rerun_resumes"))
			return fmt.Errorf("%s: %w", i18n.T(s.title), err)
		}
		fmt.Fprintln(out, i18n.T("init.step_done", line, time.Since(t).Seconds()))
		for _, n := range r.notes {
			fmt.Fprintf(out, "      %s\n", n)
		}
		r.notes = nil
	}
	fmt.Fprintln(out, i18n.T("init.finished", time.Since(started).Seconds()))
	if len(r.warns) > 0 {
		fmt.Fprintln(out, i18n.T("init.repos_failed", len(r.warns)))
		for _, w := range r.warns {
			fmt.Fprintf(out, "  - %s\n", w)
		}
		fmt.Fprintln(out, i18n.T("init.rerun_repos"))
	}
	if r.ws == nil {
		return nil // a test replaced the steps
	}
	path := "/?ws=" + r.ws.ID
	if opts.noOpen || len(r.warns) > 0 {
		fmt.Fprintln(out, i18n.T("init.open_hint", serveCommand(m.DataDir()), config.DefaultPort, path))
	} else {
		afterCLI = func(cfg config.Config) error {
			openPath = path
			return run(cfg)
		}
	}
	if len(r.warns) > 0 {
		return i18n.Errorf("init.failed_count", len(r.warns))
	}
	return nil
}

// serveCommand is the command that serves this data folder's UI: `atlas`,
// with --data-dir when the folder is not the default one.
func serveCommand(dataDir string) string {
	if dataDir == "" || dataDir == config.DefaultDataDir() {
		return "atlas"
	}
	if strings.ContainsAny(dataDir, " '\"") {
		dataDir = strconv.Quote(dataDir)
	}
	return "atlas --data-dir " + dataDir
}

// quietLines are routine log lines that would break the progress lines: a
// new workspace's migrations, and the per-extraction note that narration is off.
var quietLines = [][]byte{[]byte("applied migration"), []byte("not narrated after collection (disabled)")}

// quietMigrations drops quietLines while init runs; other log lines still show.
func quietMigrations() (restore func()) {
	w := log.Writer()
	log.SetOutput(dropLines{w: w})
	return func() { log.SetOutput(w) }
}

type dropLines struct{ w io.Writer }

func (d dropLines) Write(p []byte) (int, error) {
	for _, q := range quietLines {
		if bytes.Contains(p, q) {
			return len(p), nil
		}
	}
	return d.w.Write(p)
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// parseInit reads folders and flags in any order (`init ~/repo --no-open`).
func parseInit(args []string) (initOptions, error) {
	var o initOptions
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.name, "name", "", "")
	fs.BoolVar(&o.noOpen, "no-open", false, "")
	var ex stringList
	fs.Var(&ex, "exclude", "")
	for {
		if err := fs.Parse(args); err != nil {
			return o, errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		o.roots = append(o.roots, fs.Arg(0))
		args = fs.Args()[1:]
	}
	o.excludes = ex
	if len(o.roots) == 0 {
		return o, errUsage
	}
	for _, p := range o.excludes {
		if _, err := filepath.Match(p, ""); err != nil {
			return o, fmt.Errorf("--exclude %q: %w", p, err)
		}
	}
	return o, nil
}

// findRepos lists the git repositories in (or under) the folders, minus --exclude.
func findRepos(ctx context.Context, r *initRun) (string, error) {
	var roots, scan []string
	seen := map[string]bool{}
	for _, raw := range r.opts.roots {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return "", i18n.Errorf("init.not_folder", raw)
		}
		roots = append(roots, abs)
		if st, err := os.Stat(filepath.Join(abs, ".git")); err == nil && st.IsDir() {
			if !seen[abs] { // the folder itself is a repository (its subfolders belong to it)
				seen[abs] = true
				r.repos = append(r.repos, collector.Repo{Name: filepath.Base(abs), Path: abs})
			}
			continue
		}
		scan = append(scan, abs)
	}
	for _, repo := range collector.Scan(ctx, scan) {
		if !seen[repo.Path] {
			seen[repo.Path] = true
			r.repos = append(r.repos, repo)
		}
	}
	r.notes = skippedFolders(scan, r.repos)
	kept, dropped, empty := r.repos[:0], 0, []string{}
	for _, repo := range r.repos {
		if excluded(repo, roots, r.opts.excludes) {
			dropped++
			continue
		}
		if !hasCommit(ctx, repo.Path) {
			empty = append(empty, repo.Name) // nothing to snapshot yet: not a failure
			continue
		}
		kept = append(kept, repo)
	}
	r.repos = kept
	if len(r.repos) == 0 {
		return "", i18n.Errorf("init.no_repos", collector.ScanDepth, strings.Join(r.opts.roots, ", "))
	}
	line := i18n.T("init.found", len(r.repos))
	if dropped > 0 {
		line += i18n.T("init.found_excluded", dropped)
	}
	if len(empty) > 0 {
		line += i18n.T("init.found_empty", strings.Join(empty, ", "))
	}
	return line, nil
}

// skippedFolders names, with the reason, each folder right under a scanned
// root that yielded no repository (hidden folders are left out, as Scan
// does): without it a folder init passed over is only a smaller count.
func skippedFolders(roots []string, repos []collector.Repo) []string {
	var notes []string
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if holdsRepo(dir, repos) {
				continue
			}
			reason := i18n.T("init.skipped_no_git", collector.ScanDepth)
			if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && !st.IsDir() {
				reason = i18n.T("init.skipped_git_file")
			}
			notes = append(notes, i18n.T("init.skipped", e.Name(), reason))
		}
	}
	return notes
}

// holdsRepo reports whether dir is, or contains, one of the repositories.
func holdsRepo(dir string, repos []collector.Repo) bool {
	for _, repo := range repos {
		if repo.Path == dir || strings.HasPrefix(repo.Path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// hasCommit reports whether the repository has a HEAD commit (a fresh `git init` has none).
func hasCommit(ctx context.Context, path string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd.Run() == nil
}

// excluded matches a pattern against the repository name or its path under a root.
func excluded(repo collector.Repo, roots, patterns []string) bool {
	names := []string{repo.Name}
	for _, root := range roots {
		if rel, err := filepath.Rel(root, repo.Path); err == nil && !strings.HasPrefix(rel, "..") {
			names = append(names, filepath.ToSlash(rel))
		}
	}
	for _, p := range patterns {
		for _, n := range names {
			if ok, _ := filepath.Match(p, n); ok {
				return true
			}
		}
	}
	return false
}

// ensureWorkspace opens the workspace named after the (first) folder, making it when missing.
func ensureWorkspace(ctx context.Context, r *initRun) (string, error) {
	name := strings.TrimSpace(r.opts.name)
	if name == "" {
		abs, err := filepath.Abs(r.opts.roots[0])
		if err != nil {
			return "", err
		}
		name = filepath.Base(abs)
	}
	state := i18n.T("init.ws_exists")
	if _, err := r.m.Resolve(ctx, name); errors.Is(err, workspace.ErrNotFound) {
		if _, err := r.m.Create(ctx, name); err != nil {
			return "", err
		}
		state = i18n.T("init.ws_created")
	} else if err != nil {
		return "", err
	}
	ws, err := r.m.Open(ctx, name)
	if err != nil {
		return "", err
	}
	r.ws = ws
	return fmt.Sprintf("%s %s", name, state), nil
}

func addRepos(ctx context.Context, r *initRun) (string, error) {
	added, had := 0, 0
	for _, repo := range r.repos {
		_, created, err := git.Register(ctx, r.ws.DB(), r.ws.ID, repo.Path)
		if err != nil {
			r.warns = append(r.warns, fmt.Sprintf("%s: %v", repo.Name, err))
			continue
		}
		if created {
			added++
		} else {
			had++
		}
	}
	if added+had == 0 {
		return "", i18n.Errorf("init.none_registered")
	}
	return i18n.T("init.added", added, had), nil
}

// syncRepos snapshots every git source and waits for the history analysis that follows.
func syncRepos(ctx context.Context, r *initRun) (string, error) {
	queued, err := snapshot.Sync(ctx, r.ws.DB(), r.ws.Jobs, r.ws.ID)
	var skipped *snapshot.SkippedError
	if errors.As(err, &skipped) {
		for _, s := range skipped.Sources {
			r.warns = append(r.warns, i18n.T("init.not_git", s))
		}
	} else if err != nil {
		return "", err
	}
	reused := 0
	ids := make([]string, len(queued))
	for i, j := range queued {
		ids[i] = j.ID
		if j.Terminal() {
			reused++
		}
	}
	done, err := r.ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return "", err
	}
	ok := r.collectFailures(done)
	if ok == 0 {
		return "", i18n.Errorf("init.no_snapshot")
	}
	if _, err := waitPending(ctx, r.ws, history.JobKind); err != nil {
		return "", err
	}
	return i18n.T("init.snapshots", ok, reused), nil
}

// collectFailures records failed jobs as warnings and returns the number done.
func (r *initRun) collectFailures(done []jobs.Job) int {
	ok := 0
	for _, j := range done {
		if j.State == jobs.Done {
			ok++
			continue
		}
		r.warns = append(r.warns, fmt.Sprintf("%s %s: %s", j.Kind, j.Input, j.LastError))
	}
	return ok
}

// waitPending waits for the queued or running jobs of a kind and returns how many there were.
func waitPending(ctx context.Context, ws *workspace.Workspace, kind string) (int, error) {
	rows, err := ws.DB().QueryContext(ctx, `SELECT id FROM jobs WHERE kind = ? AND workspace_id = ? AND state IN (?, ?)`,
		kind, ws.ID, jobs.Queued, jobs.Running)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, jid)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	_, err = ws.Jobs.Wait(ctx, ids) // failures are judged by the caller (a failed history only leaves people out)
	return len(ids), err
}

func extractRepos(ctx context.Context, r *initRun) (string, error) {
	snaps, err := latestSnapshots(ctx, r.ws.DB())
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(snaps))
	for _, s := range snaps {
		j, _, err := r.ws.Jobs.Enqueue(ctx, extract.JobKind, r.ws.ID, extract.JobInput{SnapshotID: s}, extract.InputHash(s))
		if err != nil {
			return "", err
		}
		ids = append(ids, j.ID)
	}
	done, err := r.ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return "", err
	}
	files, symbols, routes := 0, 0, 0
	for _, j := range done {
		var res extract.Result
		if j.State == jobs.Done && json.Unmarshal(j.Result, &res) == nil {
			files, symbols, routes = files+res.Files, symbols+res.Symbols, routes+res.Routes
		}
	}
	if r.collectFailures(done) == 0 {
		return "", i18n.Errorf("init.no_code")
	}
	return i18n.T("init.extracted", len(done), files, symbols, routes), nil
}

// runJob queues one job and waits for its result.
func runJob(ctx context.Context, ws *workspace.Workspace, kind string, in, res any) error {
	j, _, err := ws.Jobs.Enqueue(ctx, kind, ws.ID, in, "init:"+id.New())
	if err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	if done[0].State != jobs.Done {
		return errors.New(done[0].LastError)
	}
	return json.Unmarshal(done[0].Result, res)
}

// latestDone is the newest finished job of a kind in the workspace (nil when none).
func latestDone(ctx context.Context, ws *workspace.Workspace, kind string) (result []byte, finished string, err error) {
	var raw sql.NullString
	err = ws.DB().QueryRowContext(ctx, `SELECT result_json, finished_at FROM jobs WHERE kind = ? AND workspace_id = ? AND state = ?
		ORDER BY finished_at DESC LIMIT 1`, kind, ws.ID, jobs.Done).Scan(&raw, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	return []byte(raw.String), finished, err
}

// chainedResult reads the result of the graph or policy job the extract jobs
// chained (extract → graph → policy, internal/extract OnDone): it waits for
// the queued ones and runs a job itself only when the newest result is
// missing or older than what it depends on — so init never runs them twice
// and a run with nothing changed only reads. It reports whether it waited or ran.
func chainedResult(ctx context.Context, ws *workspace.Workspace, kind string, deps []string, in, res any) (bool, error) {
	pending, err := waitPending(ctx, ws, kind)
	if err != nil {
		return false, err
	}
	raw, finished, err := latestDone(ctx, ws, kind)
	if err != nil {
		return false, err
	}
	fresh := raw != nil
	for _, d := range deps {
		_, depFinished, err := latestDone(ctx, ws, d)
		if err != nil {
			return false, err
		}
		fresh = fresh && depFinished <= finished
	}
	if !fresh {
		return true, runJob(ctx, ws, kind, in, res)
	}
	return pending > 0, json.Unmarshal(raw, res)
}

func unchanged(worked bool) string {
	if worked {
		return ""
	}
	return i18n.T("init.unchanged")
}

func buildGraph(ctx context.Context, r *initRun) (string, error) {
	var res graph.Result
	worked, err := chainedResult(ctx, r.ws, graph.JobKind, []string{extract.JobKind}, map[string]string{"workspaceId": r.ws.ID}, &res)
	if err != nil {
		return "", err
	}
	return i18n.T("init.graph", res.Components, res.Areas,
		res.Cards.Created+res.Cards.Updated+res.Cards.Kept, unchanged(worked)), nil
}

// findPolicies reads the deterministic policy extraction (no LLM is called in it).
func findPolicies(ctx context.Context, r *initRun) (string, error) {
	var res policy.Result
	worked, err := chainedResult(ctx, r.ws, policy.JobKind, []string{extract.JobKind, graph.JobKind, history.JobKind}, policy.JobInput{WorkspaceID: r.ws.ID}, &res)
	if err != nil {
		return "", err
	}
	return i18n.T("init.policy", res.Candidates, res.Terms, res.Comments, unchanged(worked)), nil
}
