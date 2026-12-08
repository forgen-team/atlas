package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("ask", "usage.ask", askCLI)
}

func askCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) < 2 {
		return errUsage
	}
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	noLLM := fs.Bool("no-llm", false, "evidence pack only, no LLM")
	asJSON := fs.Bool("json", false, "print JSON")
	prediction := fs.String("prediction", "", "your guess before seeing the answer")
	thread := fs.String("thread", "", "thread id to continue")
	noSave := fs.Bool("no-save", false, "do not save the thread")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	engine := ask.Engine{DB: ws.DB(), WorkspaceID: ws.ID}
	if !*noLLM {
		dir, err := dataDirOf(ws.DB())
		if err != nil {
			return err
		}
		engine.LLM = egress.New(ws.DB(), secrets.New(dir))
	}
	turn, err := engine.Ask(ctx, ask.Input{ThreadID: *thread, Question: args[1], Prediction: *prediction, NoLLM: *noLLM, NoSave: *noSave},
		func(ask.Event) {})
	if turn.ID == "" {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return joinErr(enc.Encode(turn), err)
	}
	printTurn(out, turn)
	return err
}

func joinErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// dataDirOf finds the data folder from the workspace database file (<dir>/workspaces/<id>.db).
func dataDirOf(db *sql.DB) (string, error) {
	var file string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil || file == "" {
		return "", fmt.Errorf("cannot locate the workspace database file: %v", err)
	}
	return filepath.Dir(filepath.Dir(file)), nil
}

var gradeMarks = map[string]string{"code": "●", "doc": "◐", "inferred": "○", "unknown": "?"}

func printTurn(out io.Writer, t ask.Turn) {
	fmt.Fprintln(out, i18n.T("ask.header", t.Question, t.ThreadID, t.ID, len(t.Pack.Items), t.Pack.Hash, t.Pack.SnapshotGroup))
	keys := make([]string, len(t.Pack.Concepts))
	for i, c := range t.Pack.Concepts {
		keys[i] = conceptLabel(c.Key, c.Terms)
	}
	fmt.Fprintln(out, i18n.T("ask.concepts", strings.Join(keys, " ")))
	if a := t.Answer; a != nil && a.Mode == ask.ModeLLM {
		for _, c := range a.Claims {
			refs := make([]string, len(c.Evidence))
			for i, ce := range c.Evidence {
				refs[i] = ce.Ref
			}
			fmt.Fprintf(out, "%s %s [%s]\n", gradeMarks[c.Grade], c.Text, strings.Join(refs, ","))
		}
		for _, u := range a.Unknowns {
			fmt.Fprintln(out, i18n.T("ask.unknown", u.Question, u.Why))
		}
		fmt.Fprintln(out, i18n.T("ask.removed", a.RemovedEvidence, a.RemovedClaims))
	} else if a != nil {
		fmt.Fprintln(out, i18n.T("ask.no_answer", a.Reason))
	}
	for _, it := range t.Pack.Items {
		fmt.Fprintf(out, "%-4s %-6s %-12s %4d  %s  [%s]\n", it.Ref, it.Source, it.Evidence.Kind, it.Score, it.Label, strings.Join(it.Matched, ","))
	}
	if d := t.Answer; d != nil && d.Prediction != nil {
		p := d.Prediction
		fmt.Fprintln(out, i18n.T("ask.prediction", len(p.Matched), len(p.Missed), len(p.Wrong)))
	}
}

// conceptLabel shows a found concept and the words it was searched by:
// key(term|term). In English the key is not repeated among its terms and the
// Korean synonyms (still searched) are counted, not spelled out, and not called
// Korean — "delete(+1 related term)" (oss-r4 S4, oss-r5 S5).
func conceptLabel(key string, terms []string) string {
	if i18n.Current() != i18n.English {
		return key + "(" + strings.Join(terms, "|") + ")"
	}
	var shown []string
	hidden := 0
	for _, t := range terms {
		switch {
		case strings.IndexFunc(t, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0:
			hidden++
		case !strings.EqualFold(t, key):
			shown = append(shown, t)
		}
	}
	if hidden > 0 {
		k := "ask.korean_terms"
		if hidden == 1 {
			k = "ask.korean_term"
		}
		shown = append(shown, i18n.T(k, hidden))
	}
	if len(shown) == 0 {
		return key
	}
	return key + "(" + strings.Join(shown, ", ") + ")"
}
