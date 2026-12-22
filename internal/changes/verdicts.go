package changes

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

// verdicts are a row's breaking changes judged as the detail judges them:
// fix — users still use it; checked — their users were looked for (both
// snapshots were there). The list shows them without reading every row.
func verdicts(ctx context.Context, db *sql.DB, sourceID, repo, prev, now string, breaks []Break) (fix, checked int, err error) {
	if prev == "" || now == "" || len(breaks) == 0 {
		return 0, 0, nil
	}
	u, err := newUsage(ctx, db, newTexts(db), sourceID, repo, prev, now)
	if err != nil {
		return 0, 0, err
	}
	list := slices.Clone(breaks)
	if err := u.fill(ctx, list); err != nil {
		return 0, 0, err
	}
	for _, b := range list {
		if !b.Checked {
			continue
		}
		checked++
		if b.Still > 0 {
			fix++
		}
	}
	return fix, checked, nil
}

// storeVerdicts gives the source's rows recorded without verdicts theirs
// (Record: the Mac, before the copy is sent).
func storeVerdicts(ctx context.Context, db *sql.DB, sourceID string) error {
	rows, err := db.QueryContext(ctx, `SELECT `+columns+` FROM base_changes WHERE source_id = ? AND kind = 'change'
		AND json_extract(diff_json, '$.verdictsRead') IS NULL`, sourceID)
	if err != nil {
		return fmt.Errorf("rows without verdicts: %w", err)
	}
	var todo []Change
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range todo {
		c := &todo[i]
		if err := complete(ctx, db, c, structures{}); err != nil {
			return err
		}
		prev, err := snapshotAt(ctx, db, c.SourceID, c.PrevCommit)
		if err != nil {
			return err
		}
		fix, checked, err := verdicts(ctx, db, c.SourceID, c.Repo, prev, c.snapshotID, c.Features.Breaking)
		if err != nil {
			return fmt.Errorf("verdicts %s: %w", c.ID, err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_set(diff_json, '$.breaksFix', ?, '$.breaksChecked', ?, '$.verdictsRead', json('true')) WHERE id = ?`,
			fix, checked, c.ID); err != nil {
			return fmt.Errorf("store verdicts: %w", err)
		}
	}
	return nil
}
