package main

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/prreview"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("review-pr", "usage.review-pr", reviewPRCLI)
}

type reviewPROptions struct {
	source, base, head string
	pr                 int
	format, lang       string
	hideTitles         bool
	summary            bool
	depth, max         int
}

// parseReviewPRArgs reads the flags. ATLAS_REVIEW_HIDE_CARD_TITLES=1 hides
// card titles without changing the command line (e.g. a shared CI template).
// The comment language follows the CLI language unless --lang says otherwise.
func parseReviewPRArgs(args []string) (reviewPROptions, error) {
	lang := prreview.LangEN
	if i18n.Current() == i18n.Korean {
		lang = prreview.LangKO
	}
	o := reviewPROptions{format: "md", lang: lang, hideTitles: envTrue("ATLAS_REVIEW_HIDE_CARD_TITLES")}
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", errUsage
			}
			i++
			return args[i], nil
		}
		var err error
		var v string
		switch args[i] {
		case "--source":
			o.source, err = next()
		case "--base":
			o.base, err = next()
		case "--head":
			o.head, err = next()
		case "--pr":
			if v, err = next(); err == nil {
				o.pr, err = strconv.Atoi(strings.TrimPrefix(v, "#"))
			}
		case "--format":
			o.format, err = next()
		case "--lang":
			o.lang, err = next()
		case "--hide-card-titles":
			o.hideTitles = true
		case "--summary":
			o.summary = true
		case "--depth":
			if v, err = next(); err == nil {
				o.depth, err = strconv.Atoi(v)
			}
		case "--max":
			if v, err = next(); err == nil {
				o.max, err = strconv.Atoi(v)
			}
		default:
			return o, errUsage
		}
		if err != nil {
			return o, errUsage
		}
	}
	refs := o.base != "" && o.head != ""
	if refs == (o.pr > 0) || (o.base != "") != (o.head != "") {
		return o, errUsage // exactly one of --base/--head or --pr
	}
	if (o.format != "md" && o.format != "json") || (o.lang != prreview.LangKO && o.lang != prreview.LangEN) || o.max < 0 {
		return o, errUsage
	}
	return o, nil
}

func envTrue(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func reviewPRCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) < 1 {
		return errUsage
	}
	o, err := parseReviewPRArgs(args[1:])
	if err != nil {
		return err
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	src, err := pickSource(ctx, ws.DB(), o.source)
	if err != nil {
		return err
	}
	if o.pr > 0 {
		if o.base, o.head, err = prRefs(ctx, src.Path, o.pr); err != nil {
			return err
		}
	}
	if gitNoChanges(ctx, src.Path, o.base, o.head) {
		fmt.Fprintln(noticeOut, i18n.T("reviewpr.no_changes", o.base, o.head))
		return nil
	}
	run, err := impact.Start(ctx, ws.DB(), ws.Jobs, ws.ID, impact.Input{Kind: impact.KindDiff, Source: src.Name, Base: o.base, Head: o.head, Depth: o.depth, NoLLM: !o.summary})
	if err != nil {
		return err
	}
	if run, err = waitImpact(ctx, ws.DB(), run); err != nil {
		return err
	}
	if run.State == impact.StateFailed {
		return i18n.Errorf("reviewpr.impact_failed", run.Error)
	}
	rep, err := buildReview(ctx, ws.DB(), src, run, o)
	if err != nil {
		return err
	}
	if o.format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	_, err = io.WriteString(out, prreview.Markdown(rep, prreview.RenderOptions{Lang: o.lang, Version: version, MaxItems: o.max}))
	return err
}

func buildReview(ctx context.Context, db *sql.DB, src git.Source, run impact.Run, o reviewPROptions) (prreview.Report, error) {
	var changed []string
	mergeBase := ""
	if d := run.Graph.Diff; d != nil {
		mergeBase = d.MergeBase
		for _, f := range d.Files {
			changed = append(changed, f.Path)
		}
	}
	x, err := prreview.ReadGit(ctx, src.Path, mergeBase, o.head, changed)
	if err != nil {
		return prreview.Report{}, err
	}
	var snapshotID string
	err = db.QueryRowContext(ctx, `SELECT id, commit_sha FROM snapshots WHERE source_id = ? AND status = 'done' ORDER BY taken_at DESC, id DESC LIMIT 1`, src.ID).Scan(&snapshotID, &x.SnapshotCommit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return prreview.Report{}, err
	}
	if x.PlainTitles, err = plainTitles(ctx, db, run.Graph.Policies); err != nil {
		return prreview.Report{}, err
	}
	if err := lineFacts(ctx, db, src, snapshotID, run.Graph, &x); err != nil {
		return prreview.Report{}, err
	}
	return prreview.Build(run, x, prreview.Options{HideCardTitles: o.hideTitles}), nil
}

// plainTitles marks the policy cards whose title is prose rather than the
// code expression an extracted candidate is named after: cards a person or
// a model wrote, and extracted cards whose title narration replaced. A card
// a person renamed by hand is not told apart and stays hidden (safe side).
func plainTitles(ctx context.Context, db *sql.DB, ps []impact.Policy) (map[string]bool, error) {
	out := map[string]bool{}
	for _, p := range ps {
		var plain bool
		err := db.QueryRowContext(ctx, `SELECT origin <> 'extracted' OR COALESCE(json_extract(body_json, '$.narrated.title') = title, 0) FROM cards WHERE id = ?`, p.CardID).Scan(&plain)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("card %s: %w", p.CardID, err)
		}
		out[p.CardID] = plain
	}
	return out, nil
}

// lineFacts reads what lets the report hold code-map lines against the
// changed lines: the workspace's policy card count, and for each changed
// file whose code-map content is the head's (else the line numbers would not
// match) the linked cards' evidence lines, the conditions that read like a
// rule and the rule candidates no card was made of yet. Condition text stays
// here: only its kind reaches the report.
func lineFacts(ctx context.Context, db *sql.DB, src git.Source, snapshotID string, g *impact.Graph, x *prreview.Extra) error {
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cards WHERE kind = 'policy' AND archived_at IS NULL AND status NOT IN ('rejected','orphaned')`).Scan(&x.PolicyCards)
	if err != nil {
		return fmt.Errorf("policy cards: %w", err)
	}
	if g.Diff == nil || snapshotID == "" {
		return nil
	}
	same := map[string]int64{} // path → files.id
	for _, f := range g.Diff.Files {
		blob := x.HeadBlobs[f.Path]
		if f.Status == "D" || !f.InIndex || blob == "" {
			continue
		}
		var id int64
		var hash string
		err := db.QueryRowContext(ctx, `SELECT id, content_hash FROM files WHERE snapshot_id = ? AND path = ?`, snapshotID, f.Path).Scan(&id, &hash)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("file %s: %w", f.Path, err)
		}
		if hash == blob {
			same[f.Path] = id
		}
	}
	if len(same) == 0 {
		return nil
	}
	x.CardSpans = map[string][]prreview.Span{}
	for _, p := range g.Policies {
		rows, err := db.QueryContext(ctx, `SELECT COALESCE(json_extract(e.locator_json, '$.path'), ''), COALESCE(json_extract(e.locator_json, '$.startLine'), 0), COALESCE(json_extract(e.locator_json, '$.endLine'), 0)
			FROM evidence e JOIN claim_evidence ce ON ce.evidence_id = e.id JOIN claims cl ON cl.id = ce.claim_id
			WHERE cl.card_id = ? AND e.source_id = ? AND json_extract(e.locator_json, '$.snapshotId') = ?`, p.CardID, src.ID, snapshotID)
		if err != nil {
			return fmt.Errorf("evidence of %s: %w", p.CardID, err)
		}
		for rows.Next() {
			var sp prreview.Span
			if err := rows.Scan(&sp.Path, &sp.Start, &sp.End); err != nil {
				rows.Close()
				return err
			}
			if _, ok := same[sp.Path]; ok && sp.Start > 0 {
				x.CardSpans[p.CardID] = append(x.CardSpans[p.CardID], sp)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for path, fileID := range same {
		if err := fileChecks(ctx, db, src.Name, path, fileID, x); err != nil {
			return err
		}
	}
	return nil
}

// fileChecks adds the rule-like conditions and card-less rule candidates of
// one changed file.
func fileChecks(ctx context.Context, db *sql.DB, source, path string, fileID int64, x *prreview.Extra) error {
	rows, err := db.QueryContext(ctx, `SELECT b.line, b.kind, b.cond, COALESCE(s.symbol_path, '') FROM branch_points b LEFT JOIN symbols s ON s.id = b.symbol WHERE b.file_id = ?`, fileID)
	if err != nil {
		return fmt.Errorf("conditions of %s: %w", path, err)
	}
	for rows.Next() {
		var line int
		var kind, cond, sym string
		if err := rows.Scan(&line, &kind, &cond, &sym); err != nil {
			rows.Close()
			return err
		}
		if k := prreview.ClassifyCondition(kind, cond); k != "" {
			x.Checks = append(x.Checks, prreview.Check{Path: path, At: cmp.Or(sym, path), Start: line, End: line, Kind: k})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT COALESCE(symbol_path, ''), signals_json FROM policy_candidates
		WHERE kind = 'policy' AND state = 'live' AND COALESCE(card_id, '') = '' AND path = ? AND (source = ? OR source IS NULL)`, path, source)
	if err != nil {
		return fmt.Errorf("candidates of %s: %w", path, err)
	}
	defer rows.Close()
	for rows.Next() {
		var sym, raw string
		if err := rows.Scan(&sym, &raw); err != nil {
			return err
		}
		var sigs []struct {
			Path      string `json:"path"`
			StartLine int    `json:"startLine"`
			EndLine   int    `json:"endLine"`
		}
		if json.Unmarshal([]byte(raw), &sigs) != nil {
			continue // an unreadable candidate is left out, not fatal
		}
		for _, s := range sigs {
			if s.Path == path && s.StartLine > 0 {
				x.Checks = append(x.Checks, prreview.Check{Path: path, At: cmp.Or(sym, path), Start: s.StartLine, End: s.EndLine, Kind: prreview.CheckCandidate})
			}
		}
	}
	return rows.Err()
}

// waitImpact polls a run until it leaves the queue.
func waitImpact(ctx context.Context, db *sql.DB, run impact.Run) (impact.Run, error) {
	var err error
	for run.State == impact.StateQueued || run.State == impact.StateRunning {
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if run, err = impact.Get(ctx, db, run.ID); err != nil {
			return run, err
		}
	}
	return run, nil
}

// pickSource finds the git source by name, or the only one of the workspace.
func pickSource(ctx context.Context, db *sql.DB, name string) (git.Source, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return git.Source{}, err
	}
	var names []string
	for _, s := range list {
		if name != "" && (s.Name == name || s.ID == name) {
			return s, nil
		}
		names = append(names, s.Name)
	}
	if name == "" && len(list) == 1 {
		return list[0], nil
	}
	if name != "" {
		return git.Source{}, i18n.Errorf("reviewpr.no_source", name, strings.Join(names, ", "))
	}
	return git.Source{}, i18n.Errorf("reviewpr.pick_source", len(list), strings.Join(names, ", "))
}

// ghRunner runs gh in a folder (replaced in tests).
var ghRunner = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// prRefs asks gh for a PR's branches and maps them to local refs: the base
// branch (origin/<base> or <base>) and the head commit, which must already
// be fetched (atlas does not fetch into the repository).
func prRefs(ctx context.Context, dir string, n int) (base, head string, err error) {
	raw, err := ghRunner(ctx, dir, "pr", "view", strconv.Itoa(n), "--json", "baseRefName,headRefOid")
	if err != nil {
		return "", "", err
	}
	var pr struct {
		BaseRefName string `json:"baseRefName"`
		HeadRefOid  string `json:"headRefOid"`
	}
	if err := json.Unmarshal(raw, &pr); err != nil || pr.BaseRefName == "" || pr.HeadRefOid == "" {
		return "", "", i18n.Errorf("reviewpr.gh_no_branch", n, err)
	}
	for _, ref := range []string{"refs/remotes/origin/" + pr.BaseRefName, "refs/heads/" + pr.BaseRefName} {
		if gitHas(ctx, dir, ref) {
			base = ref
			break
		}
	}
	if base == "" {
		return "", "", i18n.Errorf("reviewpr.no_base", n, pr.BaseRefName, pr.BaseRefName)
	}
	if !gitHas(ctx, dir, pr.HeadRefOid+"^{commit}") {
		return "", "", i18n.Errorf("reviewpr.no_head", n, pr.HeadRefOid, n)
	}
	return base, pr.HeadRefOid, nil
}

// gitNoChanges reports whether head changes nothing since its merge base
// with base (the diff impact reads: git diff base...head) — the same commit,
// or a head already in the base. A bad ref is not "no changes": impact
// reports it.
func gitNoChanges(ctx context.Context, dir, base, head string) bool {
	if strings.HasPrefix(base, "-") || strings.HasPrefix(head, "-") {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "diff", "--quiet", "--no-ext-diff", base+"..."+head, "--")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Run() == nil
}

func gitHas(ctx context.Context, dir, rev string) bool {
	if strings.HasPrefix(rev, "-") {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--quiet", rev)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Run() == nil
}
