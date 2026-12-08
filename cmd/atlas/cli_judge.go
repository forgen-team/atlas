package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/forgen-team/atlas/internal/golden"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() { registerCLI("judge", "usage.judge", judgeCLI) }

// judgeStdin is where the judging keys come from (tests replace it).
var judgeStdin io.Reader = os.Stdin

func judgeCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) < 1 {
		return errUsage
	}
	fs := flag.NewFlagSet("judge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var p golden.Params
	kind := fs.String("kind", "", "only this kind")
	fs.StringVar(&p.Seed, "seed", "", "sample seed")
	fs.IntVar(&p.Policy, "policy", 0, "policy candidate sample size")
	fs.IntVar(&p.Impact, "impact", 0, "impact result sample size")
	fs.IntVar(&p.Answer, "answer", 0, "question answer sample size")
	progress := fs.Bool("progress", false, "progress counts only")
	export := fs.String("export", "", "export judgments to this file")
	importFile := fs.String("import", "", "import judgments from this file")
	anyWS := fs.Bool("any-workspace", false, "also import judgments exported from another workspace")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	if *kind != "" && golden.KindLabels[*kind] == "" {
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	switch {
	case *export != "":
		data, err := golden.Export(ctx, ws.DB(), ws.ID, ws.Name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*export, data, 0o600); err != nil {
			return err
		}
		_, err = io.WriteString(out, i18n.T("judge.exported", *export))
		return err
	case *importFile != "":
		data, err := os.ReadFile(*importFile)
		if err != nil {
			return err
		}
		res, err := golden.Import(ctx, ws.DB(), ws.ID, data, golden.ImportOptions{AnyWorkspace: *anyWS})
		if err != nil {
			return err
		}
		fmt.Fprint(out, i18n.T("judge.imported", res.Added, res.Skipped, len(res.Failed)))
		for _, f := range res.Failed {
			fmt.Fprint(out, i18n.T("judge.import_failed", f.Index+1, f.Key, f.Reason))
		}
		return nil
	}
	q, err := golden.Draw(ctx, ws.DB(), ws.ID, p)
	if err != nil {
		return err
	}
	if *progress {
		_, err := io.WriteString(out, progressText(q))
		return err
	}
	return judgeLoop(ctx, ws, q, *kind, out)
}

func progressText(q golden.Queue) string {
	var b strings.Builder
	b.WriteString(i18n.T("judge.queue_header", q.Params.Seed))
	for _, p := range q.Progress {
		fmt.Fprintf(&b, "  %s: %d / %d", kindLabel(p.Kind), p.Judged, p.Sampled)
		if p.Empty != "" {
			fmt.Fprintf(&b, " — %s", p.Empty)
		}
		b.WriteString("\n")
	}
	b.WriteString(i18n.T("judge.summary_header"))
	for _, c := range append(q.Summary.Kinds, q.Summary.All) {
		label := i18n.T("judge.kind.all")
		if c.Kind != "" {
			label = kindLabel(c.Kind)
		}
		b.WriteString(i18n.T("judge.summary_line", label, c.Confirmed, c.Rejected, c.Unsure))
		if c.Value != nil {
			fmt.Fprintf(&b, " → %.1f%%", *c.Value*100)
		}
		b.WriteString("\n")
	}
	return b.String()
}

var judgeKeys = map[string]string{"a": golden.Confirmed, "x": golden.Rejected, "s": golden.Unsure}

// kindLabel names a sample kind in the CLI language.
func kindLabel(kind string) string { return i18n.T("judge.kind." + kind) }

// verdictWords are catalog keys.
var verdictWords = map[string]string{golden.Confirmed: "judge.verdict.confirmed", golden.Rejected: "judge.verdict.rejected", golden.Unsure: "judge.verdict.unsure"}

// judgeLoop shows the unjudged samples one by one and reads a key per line.
func judgeLoop(ctx context.Context, ws *workspace.Workspace, q golden.Queue, kind string, out io.Writer) error {
	var todo []golden.Item
	for _, it := range q.Items {
		if (kind == "" || it.Kind == kind) && it.Judgment == nil {
			todo = append(todo, it)
		}
	}
	total := len(todo)
	if total == 0 {
		_, err := io.WriteString(out, i18n.T("judge.nothing")+progressText(q))
		return err
	}
	in := bufio.NewScanner(judgeStdin)
	var done []golden.Item // judged in this session, newest last (for undo)
	for i := 0; i < len(todo); {
		if err := ctx.Err(); err != nil {
			return err
		}
		it := todo[i]
		fmt.Fprintf(out, "\n[%d/%d] %s · %s\n", i+1, total, kindLabel(it.Kind), it.Title)
		for _, l := range it.Lines {
			fmt.Fprintf(out, "  %s: %s", l.Label, l.Text)
			if l.Where != "" {
				fmt.Fprintf(out, " (%s)", l.Where)
			}
			fmt.Fprintln(out)
		}
		fmt.Fprint(out, i18n.T("judge.prompt"))
		if !in.Scan() {
			break
		}
		key, note, _ := strings.Cut(strings.TrimSpace(in.Text()), " ")
		switch key = strings.ToLower(key); {
		case key == "q":
			i = len(todo)
		case key == "":
			i++
		case key == "z":
			if len(done) == 0 {
				fmt.Fprintln(out, i18n.T("judge.nothing_undo"))
				continue
			}
			last := done[len(done)-1]
			done = done[:len(done)-1]
			if _, err := golden.Undo(ctx, ws.DB(), ws.ID, last.Kind, last.Key); err != nil && !errors.Is(err, golden.ErrNotFound) {
				return err
			}
			fmt.Fprintln(out, i18n.T("judge.undone", last.Title))
			// Back to the sample that was undone.
			for j := range todo {
				if todo[j].Key == last.Key && todo[j].Kind == last.Kind {
					i = j
				}
			}
		case judgeKeys[key] != "":
			j, err := golden.Judge(ctx, ws.DB(), ws.ID, golden.Judgment{Kind: it.Kind, Key: it.Key, Ref: it.Ref, Verdict: judgeKeys[key], Note: note})
			if err != nil {
				return err
			}
			done = append(done, it)
			fmt.Fprintln(out, i18n.T("judge.saved", i18n.T(verdictWords[j.Verdict])))
			i++
		default:
			fmt.Fprintln(out, i18n.T("judge.bad_key"))
		}
	}
	if err := in.Err(); err != nil {
		return err
	}
	q, err := golden.Draw(ctx, ws.DB(), ws.ID, q.Params)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, "\n"+progressText(q))
	return err
}
