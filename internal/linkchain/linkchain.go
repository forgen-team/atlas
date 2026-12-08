// Package linkchain builds the deterministic link chain of DESIGN §5.6 from
// what the connectors and the history pass stored:
//
//	PR ──references──▶ issue key        (title, branches, description; text_ref;
//	                                     plus meta.linked_issues, e.g. GitHub "Closes #12")
//	PR ──merged_as───▶ commit           (merge_commit found in a git source; static)
//	commit ─references─▶ PR / issue key (PR number or key in the message; text_ref)
//
// Ids in links: a PR is its raw_items.id, an issue key is the key text
// ("ERP-123", to_kind issue_key), a commit is "<git source id>:<full sha>".
// evidence_id is the raw_items.id (PR) or commit id that contains the
// reference. Run is idempotent: rows already present are not added again.
package linkchain

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/jobs"
)

// Link methods and relations written by this package.
const (
	MethodStatic  = "static"
	MethodTextRef = "text_ref"

	RelReferences = "references"
	RelMergedAs   = "merged_as"
)

// Result counts what a run found; New is the number of rows it inserted.
type Result struct {
	PRs              int `json:"prs"`
	IssueLinks       int `json:"issueLinks"`       // PR → issue key, all present after the run
	MergeCommits     int `json:"mergeCommits"`     // PRs that name a merge commit
	MergeLinked      int `json:"mergeLinked"`      // … found, PR → commit link present
	MergeFromHistory int `json:"mergeFromHistory"` // … found in the commits table
	MergeFromGit     int `json:"mergeFromGit"`     // … found with git cat-file
	MergeMissing     int `json:"mergeMissing"`     // … not in the local clone
	MergeNoSource    int `json:"mergeNoSource"`    // … no git source for the repository
	CommitLinks      int `json:"commitLinks"`      // commit → PR / issue key from messages
	New              int `json:"new"`
}

// AfterPull wraps the pull job handler: when the pull succeeds the link
// chain runs over the whole workspace.
func AfterPull(pull jobs.Handler) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		res, err := pull(ctx, db, job)
		if err != nil {
			return nil, err
		}
		links, err := Run(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("linkchain: %w", err)
		}
		return struct {
			Pull  any    `json:"pull"`
			Links Result `json:"links"`
		}{res, links}, nil
	}
}

type pr struct {
	rawID, sourceID, workspaceID, externalID string
	title, body                              string
	repo, sourceBranch, mergeCommit          string
	linkedIssues                             []string
}

type gitSource struct{ id, path, slug string }

// Run links everything in the workspace database.
func Run(ctx context.Context, db *sql.DB) (Result, error) {
	var res Result
	prs, err := loadPRs(ctx, db)
	if err != nil {
		return res, err
	}
	gits, err := loadGit(ctx, db)
	if err != nil {
		return res, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	l, err := newLinker(ctx, tx)
	if err != nil {
		return res, err
	}
	res.PRs = len(prs)
	if err := l.issueLinks(prs, &res); err != nil {
		return res, err
	}
	if err := l.mergeLinks(ctx, prs, gits, &res); err != nil {
		return res, err
	}
	if err := l.commitLinks(ctx, prs, gits, &res); err != nil {
		return res, err
	}
	res.New = l.added
	return res, tx.Commit()
}

func loadPRs(ctx context.Context, db *sql.DB) ([]pr, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.source_id, s.workspace_id, r.external_id, COALESCE(r.title,''), r.body, r.meta_json
		FROM raw_items r JOIN sources s ON s.id = r.source_id WHERE r.kind = 'pr' ORDER BY r.id`)
	if err != nil {
		return nil, fmt.Errorf("load PRs: %w", err)
	}
	defer rows.Close()
	var out []pr
	for rows.Next() {
		var p pr
		var meta string
		if err := rows.Scan(&p.rawID, &p.sourceID, &p.workspaceID, &p.externalID, &p.title, &p.body, &meta); err != nil {
			return nil, err
		}
		var m struct {
			Repo         string   `json:"repo"`
			SourceBranch string   `json:"source_branch"`
			MergeCommit  string   `json:"merge_commit"`
			LinkedIssues []string `json:"linked_issues"`
		}
		if err := json.Unmarshal([]byte(meta), &m); err != nil {
			return nil, fmt.Errorf("PR %s meta: %w", p.externalID, err)
		}
		p.repo, p.sourceBranch, p.mergeCommit = m.Repo, m.SourceBranch, strings.ToLower(m.MergeCommit)
		p.linkedIssues = m.LinkedIssues
		out = append(out, p)
	}
	return out, rows.Err()
}

func loadGit(ctx context.Context, db *sql.DB) ([]gitSource, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]gitSource, 0, len(list))
	for _, s := range list {
		out = append(out, gitSource{id: s.ID, path: s.Path, slug: repoSlug(s)})
	}
	return out, nil
}

// repoSlug is the last path element of the origin URL, else the folder name.
func repoSlug(s git.Source) string {
	o := strings.TrimRight(strings.TrimSpace(s.Origin), "/")
	if i := strings.LastIndexAny(o, "/:"); i >= 0 && i < len(o)-1 {
		return strings.TrimSuffix(o[i+1:], ".git")
	}
	return s.Name
}

func sourcesFor(gits []gitSource, repo string) []gitSource {
	var out []gitSource
	for _, g := range gits {
		if repo != "" && g.slug == repo {
			out = append(out, g)
		}
	}
	return out
}

// linker inserts links that are not there yet.
type linker struct {
	tx    *sql.Tx
	have  map[string]bool
	added int
	ctx   context.Context
}

func newLinker(ctx context.Context, tx *sql.Tx) (*linker, error) {
	rows, err := tx.QueryContext(ctx, `SELECT workspace_id, from_kind, from_id, to_kind, to_id, rel, method FROM links WHERE method IN (?, ?)`,
		MethodStatic, MethodTextRef)
	if err != nil {
		return nil, fmt.Errorf("load links: %w", err)
	}
	defer rows.Close()
	l := &linker{tx: tx, have: map[string]bool{}, ctx: ctx}
	for rows.Next() {
		var ws, fk, fid, tk, tid, rel, method string
		if err := rows.Scan(&ws, &fk, &fid, &tk, &tid, &rel, &method); err != nil {
			return nil, err
		}
		l.have[linkKey(ws, fk, fid, tk, tid, rel, method)] = true
	}
	return l, rows.Err()
}

func linkKey(parts ...string) string { return strings.Join(parts, "\x00") }

// add inserts one link unless it already exists.
func (l *linker) add(ws, fromKind, fromID, toKind, toID, rel, method, evidence string) error {
	key := linkKey(ws, fromKind, fromID, toKind, toID, rel, method)
	if l.have[key] {
		return nil
	}
	if _, err := l.tx.ExecContext(l.ctx, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method, evidence_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, ws, fromKind, fromID, toKind, toID, rel, method, evidence); err != nil {
		return fmt.Errorf("insert link: %w", err)
	}
	l.have[key] = true
	l.added++
	return nil
}

func (l *linker) issueLinks(prs []pr, res *Result) error {
	for _, p := range prs {
		keys := IssueKeys(p.title, p.sourceBranch, p.body)
		for _, k := range p.linkedIssues {
			if k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		for _, key := range keys {
			if err := l.add(p.workspaceID, "pr", p.rawID, "issue_key", key, RelReferences, MethodTextRef, p.rawID); err != nil {
				return err
			}
			res.IssueLinks++
		}
	}
	return nil
}

func (l *linker) mergeLinks(ctx context.Context, prs []pr, gits []gitSource, res *Result) error {
	bySource := map[string][]pr{}
	for _, p := range prs {
		if p.mergeCommit == "" {
			continue
		}
		res.MergeCommits++
		srcs := sourcesFor(gits, p.repo)
		if len(srcs) == 0 {
			res.MergeNoSource++
			continue
		}
		bySource[srcs[0].id] = append(bySource[srcs[0].id], p)
	}
	for _, g := range gits {
		if err := l.mergeLinksFor(ctx, g, bySource[g.id], res); err != nil {
			return err
		}
	}
	return nil
}

func (l *linker) mergeLinksFor(ctx context.Context, g gitSource, prs []pr, res *Result) error {
	if len(prs) == 0 {
		return nil
	}
	full := map[string]string{} // merge_commit as stored → full sha
	var miss []string
	for _, p := range prs {
		if _, seen := full[p.mergeCommit]; seen {
			continue
		}
		sha, err := l.inHistory(g.id, p.mergeCommit)
		if err != nil {
			return err
		}
		full[p.mergeCommit] = sha
		if sha == "" {
			miss = append(miss, p.mergeCommit)
		}
	}
	fromGit, err := existingCommits(ctx, g.path, miss)
	if err != nil {
		return fmt.Errorf("git source %s: %w", g.id, err)
	}
	for _, p := range prs {
		sha, viaGit := full[p.mergeCommit], false
		if sha == "" {
			sha, viaGit = fromGit[p.mergeCommit], true
		}
		if sha == "" {
			res.MergeMissing++
			continue
		}
		if viaGit {
			res.MergeFromGit++
		} else {
			res.MergeFromHistory++
		}
		res.MergeLinked++
		if err := l.add(p.workspaceID, "pr", p.rawID, "commit", g.id+":"+sha, RelMergedAs, MethodStatic, p.rawID); err != nil {
			return err
		}
	}
	return nil
}

// inHistory looks a (possibly abbreviated) sha up in the commits table.
func (l *linker) inHistory(sourceID, prefix string) (string, error) {
	var sha string
	// 'g' sorts after every hex digit, so [prefix, prefix+"g"] is "starts with prefix".
	err := l.tx.QueryRowContext(l.ctx, `SELECT sha FROM commits WHERE source_id = ? AND sha >= ? AND sha <= ? LIMIT 1`,
		sourceID, prefix, prefix+"g").Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return sha, err
}

// existingCommits maps each sha that names a commit in the clone at dir to
// its full sha (git cat-file --batch-check; missing ones are left out).
func existingCommits(ctx context.Context, dir string, shas []string) (map[string]string, error) {
	out := map[string]string{}
	if len(shas) == 0 {
		return out, nil
	}
	var in bytes.Buffer
	for _, s := range shas {
		in.WriteString(s + "^{commit}\n")
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch-check")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != len(shas) {
		return nil, fmt.Errorf("git cat-file: %d answers for %d objects", len(lines), len(shas))
	}
	for i, line := range lines {
		if f := strings.Fields(line); len(f) == 3 && f[1] == "commit" {
			out[shas[i]] = f[0]
		}
	}
	return out, nil
}

var (
	issueRe   = regexp.MustCompile(`[A-Z][A-Z0-9]+-\d+`)
	prNumRe   = regexp.MustCompile(`(?i)pull request #(\d+)|\(#(\d+)\)`)
	notIssues = map[string]bool{"UTF": true, "SHA": true, "ISO": true, "AES": true, "RSA": true, "MD": true, "TLS": true,
		"SSL": true, "HTTP": true, "RFC": true, "CVE": true, "PKCS": true, "X": true}
)

// IssueKeys returns the distinct issue keys ([A-Z][A-Z0-9]+-\d+) in texts in
// order of appearance. Keys glued to a longer word and well-known
// look-alikes (UTF-8, SHA-256, …) are skipped.
func IssueKeys(texts ...string) []string {
	var keys []string
	seen := map[string]bool{}
	for _, t := range texts {
		for _, loc := range issueRe.FindAllStringIndex(t, -1) {
			if loc[0] > 0 && isAlnum(t[loc[0]-1]) {
				continue
			}
			key := t[loc[0]:loc[1]]
			prefix, _, _ := strings.Cut(key, "-")
			if notIssues[prefix] || seen[key] {
				continue
			}
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// prNumbers returns the pull request numbers named in a commit message
// ("(pull request #12)", "(#12)").
func prNumbers(msg string) []string {
	var out []string
	for _, m := range prNumRe.FindAllStringSubmatch(msg, -1) {
		out = append(out, m[1]+m[2])
	}
	return out
}

type commitRef struct{ workspace, source, sha, message string }

func (l *linker) loadCommits(ctx context.Context) ([]commitRef, error) {
	rows, err := l.tx.QueryContext(ctx, `SELECT s.workspace_id, c.source_id, c.sha, c.message
		FROM commits c JOIN sources s ON s.id = c.source_id AND s.kind = 'git'`)
	if err != nil {
		return nil, fmt.Errorf("load commits: %w", err)
	}
	defer rows.Close()
	var out []commitRef
	for rows.Next() {
		var c commitRef
		if err := rows.Scan(&c.workspace, &c.source, &c.sha, &c.message); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (l *linker) commitLinks(ctx context.Context, prs []pr, gits []gitSource, res *Result) error {
	prByExt := map[string]pr{}
	for _, p := range prs {
		prByExt[p.externalID] = p
	}
	slug := map[string]string{}
	for _, g := range gits {
		slug[g.id] = g.slug
	}
	commits, err := l.loadCommits(ctx)
	if err != nil {
		return err
	}
	for _, c := range commits {
		if err := l.commitRefs(c, slug[c.source], prByExt, res); err != nil {
			return err
		}
	}
	return nil
}

func (l *linker) commitRefs(c commitRef, repo string, prByExt map[string]pr, res *Result) error {
	id := c.source + ":" + c.sha
	for _, n := range prNumbers(c.message) {
		p, ok := prByExt[repo+"#"+n]
		if !ok {
			continue
		}
		if err := l.add(c.workspace, "commit", id, "pr", p.rawID, RelReferences, MethodTextRef, id); err != nil {
			return err
		}
		res.CommitLinks++
	}
	for _, key := range IssueKeys(c.message) {
		if err := l.add(c.workspace, "commit", id, "issue_key", key, RelReferences, MethodTextRef, id); err != nil {
			return err
		}
		res.CommitLinks++
	}
	return nil
}
