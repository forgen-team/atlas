package changes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// ReleasesKept bounds the releases stored on one row (MoreReleases: the rest).
const ReleasesKept = 20

// releasesOf are the releases of prev..commit in the repository at dir; ok
// is false when they cannot be worked out there (no folder, or a commit is
// missing — a copy of the workspace without the repositories).
func releasesOf(ctx context.Context, dir, prev, commit string) ([]git.Release, int, bool) {
	if dir == "" || prev == "" || !git.HasCommit(ctx, dir, prev) || !git.HasCommit(ctx, dir, commit) {
		return nil, 0, false
	}
	list, err := git.Releases(ctx, dir, prev, commit)
	if err != nil {
		return nil, 0, false
	}
	if len(list) > ReleasesKept {
		return list[:ReleasesKept], len(list) - ReleasesKept, true
	}
	return list, 0, true
}

// storeReleases gives the source's rows recorded without releases theirs,
// when its repository has the commits (Record: the Mac that has it).
func storeReleases(ctx context.Context, db *sql.DB, src git.Source) error {
	rows, err := db.QueryContext(ctx, `SELECT id, prev_commit, commit_sha FROM base_changes WHERE source_id = ? AND kind = 'change'
		AND prev_commit IS NOT NULL AND json_extract(diff_json, '$.releasesRead') IS NULL`, src.ID)
	if err != nil {
		return fmt.Errorf("rows without releases: %w", err)
	}
	type row struct{ id, prev, commit string }
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.prev, &r.commit); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range todo {
		list, more, ok := releasesOf(ctx, src.Path, r.prev, r.commit)
		if !ok {
			continue
		}
		raw, _ := json.Marshal(list)
		if _, err := db.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_set(diff_json, '$.releases', json(?), '$.moreReleases', ?, '$.releasesRead', json('true')) WHERE id = ?`,
			string(raw), more, r.id); err != nil {
			return fmt.Errorf("store releases: %w", err)
		}
	}
	return nil
}

type releaseSet struct {
	list []git.Release
	more int
	ok   bool
}

// readReleases keeps, per row, the releases worked out when it was read.
var readReleases = struct {
	sync.Mutex
	m map[string]releaseSet
}{m: map[string]releaseSet{}}

// withReleases gives the rows recorded without releases theirs from their
// repository when it is here (each row once per process). Only the one row
// that is opened: the list reads what Record stored (a git run per row of
// the list made the first list seconds slow).
func withReleases(ctx context.Context, db *sql.DB, list []Change) error {
	var paths map[string]string
	for i := range list {
		c := &list[i]
		if c.Kind != "change" || c.Features.ReleasesRead {
			continue
		}
		readReleases.Lock()
		r, ok := readReleases.m[c.ID]
		readReleases.Unlock()
		if !ok {
			if paths == nil {
				sources, err := git.List(ctx, db)
				if err != nil {
					return err
				}
				paths = map[string]string{}
				for _, s := range sources {
					paths[s.ID] = s.Path
				}
			}
			r.list, r.more, r.ok = releasesOf(ctx, paths[c.SourceID], c.PrevCommit, c.Commit)
			readReleases.Lock()
			if len(readReleases.m) >= 2*Listed {
				readReleases.m = map[string]releaseSet{}
			}
			readReleases.m[c.ID] = r
			readReleases.Unlock()
		}
		if r.ok {
			c.Features.Releases, c.Features.MoreReleases, c.Features.ReleasesRead = r.list, r.more, true
			c.count()
		}
	}
	return nil
}
