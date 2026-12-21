package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/linkchain"
)

// pullRequest is a merged pull request linked to a local merge commit by the
// link chain (PR ─merged_as→ commit), with the files it changed.
type pullRequest struct {
	rawID, externalID, createdAt string
	title                        string
	author                       string
	approvers                    []string
	issueKeys                    []string
	sourceID, source, dir        string
	mergeSHA                     string
	parents                      []string
	files                        []FileChange
}

// prIndex is every pull request of the workspace as the checks see it.
type prIndex struct {
	total  int            // pr rows
	merged int            // state MERGED
	linked []*pullRequest // merged, linked to a local commit with a diff, newest first
	// assignees: issue key → assignee (issues collected by an issue tracker connector).
	assignees map[string]string
}

type prMeta struct {
	State     string   `json:"state"`
	Author    string   `json:"author"`
	Approvers []string `json:"approvers"`
}

func loadPRs(ctx context.Context, db *sql.DB, g Git) (*prIndex, error) {
	idx := &prIndex{assignees: map[string]string{}}
	byID := map[string]*pullRequest{}
	rows, err := db.QueryContext(ctx, `SELECT id, external_id, COALESCE(created_at,''), COALESCE(title,''), COALESCE(author,''), meta_json FROM raw_items WHERE kind = 'pr'`)
	if err != nil {
		return nil, fmt.Errorf("load PRs: %w", err)
	}
	for rows.Next() {
		var p pullRequest
		var meta string
		if err := rows.Scan(&p.rawID, &p.externalID, &p.createdAt, &p.title, &p.author, &meta); err != nil {
			rows.Close()
			return nil, err
		}
		idx.total++
		var m prMeta
		if json.Unmarshal([]byte(meta), &m) != nil || !strings.EqualFold(m.State, "merged") {
			continue
		}
		idx.merged++
		if m.Author != "" {
			p.author = m.Author
		}
		p.approvers = m.Approvers
		byID[p.rawID] = &p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(byID) == 0 {
		return idx, nil
	}
	if err := attachMerges(ctx, db, byID); err != nil {
		return nil, err
	}
	if err := attachIssues(ctx, db, byID, idx); err != nil {
		return nil, err
	}
	if err := attachChanges(ctx, db, g, byID); err != nil {
		return nil, err
	}
	for _, p := range byID {
		if p.mergeSHA != "" && len(p.parents) > 0 {
			idx.linked = append(idx.linked, p)
		}
	}
	sort.Slice(idx.linked, func(i, j int) bool {
		a, b := idx.linked[i], idx.linked[j]
		if a.createdAt != b.createdAt {
			return a.createdAt > b.createdAt
		}
		return a.rawID < b.rawID
	})
	return idx, nil
}

func attachMerges(ctx context.Context, db *sql.DB, byID map[string]*pullRequest) error {
	rows, err := db.QueryContext(ctx, `SELECT from_id, to_id FROM links WHERE from_kind = 'pr' AND to_kind = 'commit' AND rel = ? ORDER BY from_id, to_id`,
		linkchain.RelMergedAs)
	if err != nil {
		return fmt.Errorf("merge links: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var from, to string
		if err := rows.Scan(&from, &to); err != nil {
			return err
		}
		p := byID[from]
		src, sha, ok := strings.Cut(to, ":")
		if p == nil || !ok || p.mergeSHA != "" {
			continue
		}
		p.sourceID, p.mergeSHA = src, sha
	}
	return rows.Err()
}

func attachIssues(ctx context.Context, db *sql.DB, byID map[string]*pullRequest, idx *prIndex) error {
	rows, err := db.QueryContext(ctx, `SELECT from_id, to_id FROM links WHERE from_kind = 'pr' AND to_kind = 'issue_key' ORDER BY from_id, to_id`)
	if err != nil {
		return fmt.Errorf("issue links: %w", err)
	}
	for rows.Next() {
		var from, key string
		if err := rows.Scan(&from, &key); err != nil {
			rows.Close()
			return err
		}
		if p := byID[from]; p != nil {
			p.issueKeys = append(p.issueKeys, key)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT external_id, COALESCE(json_extract(meta_json, '$.assignee'), '') FROM raw_items WHERE kind = 'issue'`)
	if err != nil {
		return fmt.Errorf("issues: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, who string
		if err := rows.Scan(&key, &who); err != nil {
			return err
		}
		if who != "" {
			idx.assignees[key] = who
		}
	}
	return rows.Err()
}

// attachChanges reads each merge commit's first-parent diff, one git call per source.
func attachChanges(ctx context.Context, db *sql.DB, g Git, byID map[string]*pullRequest) error {
	srcs, err := git.List(ctx, db)
	if err != nil {
		return err
	}
	bySource := map[string][]*pullRequest{}
	for _, p := range byID {
		if p.mergeSHA != "" {
			bySource[p.sourceID] = append(bySource[p.sourceID], p)
		}
	}
	for _, s := range srcs {
		list := bySource[s.ID]
		if len(list) == 0 {
			continue
		}
		shas := make([]string, len(list))
		for i, p := range list {
			shas[i] = p.mergeSHA
		}
		sort.Strings(shas)
		changes, err := g.Changes(ctx, s.Path, shas)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		for _, p := range list {
			c, ok := changes[p.mergeSHA]
			if !ok {
				continue
			}
			p.source, p.dir, p.parents, p.files = s.Name, s.Path, c.Parents, c.Files
		}
	}
	return nil
}
