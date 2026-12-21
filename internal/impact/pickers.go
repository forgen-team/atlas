package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// Branches lists the local and origin branches of a git source (newest
// commit first, at most limit) for the branch-compare picker, with the
// repository's default branch (git.DefaultBranch: the base when none is given).
func Branches(ctx context.Context, db *sql.DB, source string, limit int) (list []string, def string, err error) {
	src, err := findSource(ctx, db, source)
	if err != nil {
		return nil, "", err
	}
	out, err := gitRun(ctx, src.Path, "for-each-ref", "--sort=-committerdate", "--format=%(refname:short)", "refs/heads", "refs/remotes/origin")
	if err != nil {
		return nil, "", err
	}
	list = []string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" || line == "origin/HEAD" || line == "origin" {
			continue
		}
		list = append(list, line)
		if limit > 0 && len(list) >= limit {
			break
		}
	}
	return list, git.DefaultBranch(ctx, src.Path), nil
}

// PRItem is a collected pull request for the PR picker.
type PRItem struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Source string `json:"sourceBranch"`
	Dest   string `json:"destinationBranch"`
}

// PRs lists collected PRs, newest first, filtered by title or number (q).
func PRs(ctx context.Context, db *sql.DB, q string, limit int) ([]PRItem, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(title,''), meta_json FROM raw_items WHERE kind = 'pr'
		AND (? = '' OR instr(lower(COALESCE(title,'')), lower(?)) > 0 OR CAST(json_extract(meta_json, '$.id') AS TEXT) = ?)
		ORDER BY COALESCE(updated_at, created_at) DESC LIMIT ?`, q, q, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list PRs: %w", err)
	}
	defer rows.Close()
	out := []PRItem{}
	for rows.Next() {
		var p PRItem
		var meta string
		if err := rows.Scan(&p.Title, &meta); err != nil {
			return nil, err
		}
		var m struct {
			Repo  string `json:"repo"`
			ID    int    `json:"id"`
			State string `json:"state"`
			Src   string `json:"source_branch"`
			Dst   string `json:"destination_branch"`
		}
		if err := json.Unmarshal([]byte(meta), &m); err != nil {
			return nil, fmt.Errorf("PR meta: %w", err)
		}
		p.Repo, p.Number, p.State, p.Source, p.Dest = m.Repo, m.ID, m.State, m.Src, m.Dst
		out = append(out, p)
	}
	return out, rows.Err()
}
