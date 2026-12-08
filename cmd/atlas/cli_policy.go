package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("policy", "usage.policy",
		func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
			if len(args) < 1 {
				return errUsage
			}
			return policyCLI(ctx, m, args[0], args[1:], out)
		})
	registerJob(policy.JobKind, staticJob(policy.JobHandler))
}

type policyFlags struct {
	top, cards int
	kind       string
	list, all  bool
}

// policyCLI runs `atlas policy <ws> …`: the extraction job (unless --list), then the top candidates.
func policyCLI(ctx context.Context, m *workspace.Manager, ref string, args []string, out io.Writer) error {
	var f policyFlags
	fs := flag.NewFlagSet("policy", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprintln(out, i18n.T("policy.help")) }
	fs.IntVar(&f.top, "top", 20, "number of top candidates to show")
	fs.IntVar(&f.cards, "cards", 0, "number of top candidates to make policy cards for")
	fs.StringVar(&f.kind, "kind", policy.KindPolicy, "candidate kind")
	fs.BoolVar(&f.list, "list", false, "show only, do not run")
	fs.BoolVar(&f.all, "all", false, "also show candidates without a card")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	if !f.list {
		if err := runPolicyJob(ctx, ws, f, out); err != nil {
			return err
		}
	}
	// the policy list shows what the card list shows: candidates with a card (B4: rank 18 had none)
	carded := f.kind == policy.KindPolicy && !f.all
	list, err := policy.List(ctx, ws.DB(), ws.ID, policy.Filter{Kind: f.kind, Limit: f.top, Carded: carded})
	if err != nil {
		return err
	}
	lang, err := outlang.Load(ctx, ws.DB())
	if err != nil {
		return err
	}
	heads, err := cardSummaries(ctx, ws.DB(), list)
	if err != nil {
		return err
	}
	printCandidates(out, list, lang, heads)
	return nil
}

// cardSummaries: card id → the card's summary, the headline the card list shows.
func cardSummaries(ctx context.Context, db *sql.DB, list []policy.Candidate) (map[string]string, error) {
	out := map[string]string{}
	for _, c := range list {
		if c.CardID == "" {
			continue
		}
		var s string
		err := db.QueryRowContext(ctx, `SELECT summary FROM cards WHERE id = ?`, c.CardID).Scan(&s)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("card %s: %w", c.CardID, err)
		}
		out[c.CardID] = s
	}
	return out, nil
}

func runPolicyJob(ctx context.Context, ws *workspace.Workspace, f policyFlags, out io.Writer) error {
	in := policy.JobInput{WorkspaceID: ws.ID, Options: policy.Options{CardLimit: f.cards}}
	j, _, err := ws.Jobs.Enqueue(ctx, policy.JobKind, ws.ID, in, "cli:"+id.New())
	if err != nil {
		return err
	}
	done, err := ws.Jobs.Wait(ctx, []string{j.ID})
	if err != nil {
		return err
	}
	if done[0].State != jobs.Done {
		return i18n.Errorf("policy.failed", done[0].LastError)
	}
	var r policy.Result
	if err := json.Unmarshal(done[0].Result, &r); err != nil {
		return fmt.Errorf("job %s result: %w", j.ID, err)
	}
	printPolicyResult(out, r)
	return nil
}

func printPolicyResult(out io.Writer, r policy.Result) {
	fmt.Fprintln(out, i18n.T("policy.summary", r.Snapshots, r.Files, r.ParseFails,
		float64(r.DurationMS)/1000, float64(r.ParseMS)/1000))
	var sig []string
	for _, k := range policy.SignalKinds {
		sig = append(sig, fmt.Sprintf("%s %d", k, r.Signals[k]))
	}
	fmt.Fprintln(out, i18n.T("policy.signals", strings.Join(sig, " · ")))
	fmt.Fprintln(out, i18n.T("policy.noise", countList(r.Noise)))
	fmt.Fprintln(out, i18n.T("policy.candidates", r.Candidates, r.Changes.New,
		r.Changes.Changed, r.Changes.Same, r.Changes.Gone, r.Changes.Returned, r.Changes.Events))
	fmt.Fprintln(out, i18n.T("policy.terms", r.Terms, r.Comments, r.DocRules))
	fmt.Fprintln(out, i18n.T("policy.rule_grades", r.DocRuleGrades[policy.RuleStrong],
		r.DocRuleGrades[policy.RuleWeak], r.DocRuleGrades[policy.RuleNone], r.Cards.RuleLinks))
	fmt.Fprintln(out, i18n.T("policy.cards", countList(r.Cards.ByKind), countList(r.Cards.ByGrade), r.Cards.Skipped))
	fmt.Fprintln(out, i18n.T("policy.docs", r.Docs.Matches, r.Docs.Conflicts, r.Cards.Components))
}

func countList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " · ")
}

// printCandidates shows each candidate with its signals and locations (for
// the S9 judgement: is it a business rule?).
func printCandidates(out io.Writer, list []policy.Candidate, lang outlang.Lang, heads map[string]string) {
	for i, c := range list {
		card := ""
		if c.CardID != "" {
			card = i18n.T("policy.card_suffix", c.CardID)
		}
		// English: the rule in plain words first (the card's headline), the code title under it
		plain := heads[c.CardID] // the card's headline, as the card list shows it
		if plain == "" {
			plain = policy.PlainEn(&c)
		}
		if lang == outlang.EN && plain != "" && plain != c.Title {
			fmt.Fprintf(out, "%3d. [%.2f] %s%s\n", i+1, c.Score, plain, card)
			fmt.Fprintf(out, "     code: %s\n", c.Title)
		} else {
			fmt.Fprintf(out, "%3d. [%.2f] %s%s\n", i+1, c.Score, c.Title, card)
		}
		fmt.Fprintf(out, "     %s %s  %s\n", c.Source, c.Path, c.Symbol)
		for j, s := range c.Signals {
			if j == 6 {
				fmt.Fprintln(out, i18n.T("policy.more_signals", len(c.Signals)-j))
				break
			}
			fmt.Fprintf(out, "       - %-10s %s:%d-%d  %s\n", s.Kind, s.Path, s.Start, s.End, signalSummary(s))
		}
		if n, k := len(c.Docs.Matches), len(c.Docs.Conflicts); n+k > 0 {
			fmt.Fprintln(out, i18n.T("policy.doc_counts", n, k))
		}
	}
}

func signalSummary(s policy.Signal) string {
	parts := []string{s.Text}
	for _, x := range []string{s.EffectText, s.Message, s.Note} {
		if x != "" && x != s.Text {
			parts = append(parts, x)
		}
	}
	t := strings.Join(parts, " | ")
	if r := []rune(t); len(r) > 140 {
		t = string(r[:140]) + "…"
	}
	return t
}
