package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("eval", "usage.eval", evalCLI)
	// Asking with a model needs the data folder's secret store (API key / gateway token).
	registerJob(eval.JobKind, func(dataDir string) jobs.Handler {
		return eval.JobHandler(func(db *sql.DB) *egress.Client { return egress.New(db, secrets.New(dataDir)) })
	})
	registerJob(eval.DraftJobKind, func(dataDir string) jobs.Handler {
		return eval.DraftJobHandler(func(db *sql.DB) *egress.Client { return egress.New(db, secrets.New(dataDir)) })
	})
}

func evalCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) < 2 {
		return errUsage
	}
	switch args[1] { // check before opening: a typo must not create atlas.db
	case "import", "export", "run", "metrics", "draft":
	default:
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	rest := args[2:]
	switch args[1] {
	case "import":
		return evalImport(ctx, ws, rest, out)
	case "export":
		return evalExport(ctx, ws, rest, out)
	case "run":
		return evalRun(ctx, ws, rest, out)
	case "metrics":
		return evalMetrics(ctx, ws, rest, out)
	case "draft":
		return evalDraft(ctx, ws, rest, out)
	}
	return errUsage
}

func evalImport(ctx context.Context, ws *workspace.Workspace, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	res, err := eval.Import(ctx, ws.DB(), ws.ID, "", data)
	var ie *eval.ImportError
	if errors.As(err, &ie) {
		for _, l := range ie.Lines {
			fmt.Fprint(out, i18n.T("eval.bad_line", l.Line, l.Error))
		}
		return i18n.Errorf("eval.import_rejected")
	}
	if err != nil {
		return err
	}
	fmt.Fprint(out, i18n.T("eval.imported", res.Created, res.Skipped))
	return nil
}

func evalExport(ctx context.Context, ws *workspace.Workspace, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("eval export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	format := fs.String("format", eval.FormatJSON, "json | csv")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	return eval.Export(ctx, ws.DB(), ws.ID, *format, out)
}

func evalRun(ctx context.Context, ws *workspace.Workspace, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("eval run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pilot := fs.Bool("pilot", false, "pilot: 10 questions")
	repeat := fs.Int("repeat", 1, "repeat count (2 = measure reproducibility)")
	noLLM := fs.Bool("no-llm", false, "evidence pack only, nothing sent out")
	asJSON := fs.Bool("json", false, "print metrics as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	run, err := eval.Start(ctx, ws.DB(), ws.Jobs, ws.ID, eval.Options{Pilot: *pilot, Repeat: *repeat, NoLLM: *noLLM})
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, i18n.T("eval.run_started", run.ID, run.Total))
	for run.State == eval.StateQueued || run.State == eval.StateRunning {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if run, err = eval.Get(ctx, ws.DB(), ws.ID, run.ID); err != nil {
			return err
		}
	}
	if run.State == eval.StateFailed {
		return i18n.Errorf("eval.run_failed", run.Error)
	}
	return printEvalMetrics(ctx, ws, run.ID, *asJSON, out)
}

func evalMetrics(ctx context.Context, ws *workspace.Workspace, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	fs := flag.NewFlagSet("eval metrics", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print metrics as JSON")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	return printEvalMetrics(ctx, ws, args[0], *asJSON, out)
}

func printEvalMetrics(ctx context.Context, ws *workspace.Workspace, runID string, asJSON bool, out io.Writer) error {
	run, rows, err := eval.Rows(ctx, ws.DB(), ws.ID, runID)
	if err != nil {
		return err
	}
	m := eval.Compute(rows)
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"run": run, "metrics": m})
	}
	_, err = io.WriteString(out, eval.Markdown(run, m, rows))
	return err
}

func evalDraft(ctx context.Context, ws *workspace.Workspace, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("eval draft", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	from := fs.String("from", "", "item kinds (issue,doc,slack_msg,pr — empty for all)")
	maxN := fs.Int("max", eval.DefaultDraftMax, "number of questions to add")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	opt := eval.DraftOptions{Max: *maxN}
	if *from != "" {
		opt.From = strings.Split(*from, ",")
	}
	j, err := eval.StartDraft(ctx, ws.DB(), ws.Jobs, ws.ID, opt)
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, i18n.T("eval.draft_started", j.ID))
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	if done[0].State != jobs.Done {
		return i18n.Errorf("eval.draft_failed", done[0].LastError)
	}
	var r eval.DraftResult
	if err := json.Unmarshal(done[0].Result, &r); err != nil {
		return fmt.Errorf("job %s result: %w", j.ID, err)
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	return printDraft(out, r)
}

func printDraft(out io.Writer, r eval.DraftResult) error {
	fmt.Fprint(out, i18n.T("eval.draft_summary",
		r.Candidates, r.Sent, r.Calls, r.Failed, r.Proposed, r.Rejected, r.Created, r.InputTok, r.OutputTok, r.CostUSD))
	for reason, n := range r.Reasons {
		fmt.Fprint(out, i18n.T("eval.draft_reason", reason, n))
	}
	for _, it := range r.Items {
		fmt.Fprintf(out, "[%s] %s\n    → %s  (%s)\n", it.Type, it.Question, it.Expected, it.Ref)
	}
	for _, e := range r.Errors {
		fmt.Fprint(out, i18n.T("eval.draft_error", e))
	}
	_, err := fmt.Fprintln(out, i18n.T("eval.draft_note"))
	return err
}
