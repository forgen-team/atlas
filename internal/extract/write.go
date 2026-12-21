package extract

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
)

// snapshotFiles selects the file ids of a snapshot (one bound parameter).
const snapshotFiles = `(SELECT id FROM files WHERE snapshot_id = ?)`

// write replaces the snapshot's extraction results in one transaction.
func write(ctx context.Context, db *sql.DB, snap snapInfo, files []fileRef, fa []*facts, out *linkOutput, res *Result) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM edges WHERE from_file IN ` + snapshotFiles,
		`DELETE FROM test_http_links WHERE route_id IN (SELECT id FROM routes WHERE file_id IN ` + snapshotFiles + `)`,
		`DELETE FROM test_http_links WHERE call_id IN (SELECT id FROM http_calls WHERE file_id IN ` + snapshotFiles + `)`,
		`DELETE FROM routes WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM http_calls WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM external_targets WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM db_tables WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM ui_labels WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM ui_actions WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM branch_points WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM symbols WHERE file_id IN ` + snapshotFiles,
		`DELETE FROM unseen WHERE snapshot_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, snap.id); err != nil {
			return fmt.Errorf("clear previous results: %w", err)
		}
	}
	w := &rowWriter{ctx: ctx, tx: tx, files: files}
	if err := w.symbols(fa); err != nil {
		return err
	}
	if err := w.facts(out); err != nil {
		return err
	}
	if err := w.journeyFacts(fa); err != nil {
		return err
	}
	if err := w.edges(snap.id, out.edges); err != nil {
		return err
	}
	if err := w.unseen(snap.id, out.unseen); err != nil {
		return err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, ?, ?)
		ON CONFLICT (snapshot_id) DO UPDATE SET version = excluded.version, finished_at = excluded.finished_at, result_json = excluded.result_json`,
		snap.id, Version, id.Now(), string(raw)); err != nil {
		return fmt.Errorf("record extract run: %w", err)
	}
	return tx.Commit()
}

type rowWriter struct {
	ctx    context.Context
	tx     *sql.Tx
	files  []fileRef
	symIDs [][]int64
}

func (w *rowWriter) symbols(fa []*facts) error {
	st, err := w.tx.PrepareContext(w.ctx, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash, complexity)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	w.symIDs = make([][]int64, len(fa))
	for i, f := range fa {
		w.symIDs[i] = make([]int64, len(f.symbols))
		for j, s := range f.symbols {
			var cx any
			if s.complexity >= 0 {
				cx = s.complexity
			}
			r, err := st.ExecContext(w.ctx, w.files[i].id, s.kind, s.name, f.path+"#"+s.qual, s.start, s.end, s.exported, s.hash, cx)
			if err != nil {
				return fmt.Errorf("insert symbol %s#%s: %w", f.path, s.qual, err)
			}
			if w.symIDs[i][j], err = r.LastInsertId(); err != nil {
				return err
			}
		}
	}
	return nil
}

// symID maps a symRef to a symbols.id (nil when none).
func (w *rowWriter) symID(r symRef) any {
	switch {
	case r.db > 0:
		return r.db
	case r.file >= 0 && r.sym >= 0:
		return w.symIDs[r.file][r.sym]
	}
	return nil
}

func (w *rowWriter) local(file int, sym int32) any {
	if sym < 0 {
		return nil
	}
	return w.symIDs[file][sym]
}

func (w *rowWriter) facts(out *linkOutput) error {
	for _, r := range out.routes {
		if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO routes (file_id, method, path_pattern, handler_symbol, framework, title) VALUES (?, ?, ?, ?, ?, ?)`,
			w.files[r.file].id, r.method, r.path, w.symID(r.handler), r.framework, nullText(r.title)); err != nil {
			return fmt.Errorf("insert route: %w", err)
		}
	}
	for _, h := range out.http {
		var client any
		if h.client != "" {
			client = h.client
		}
		if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO http_calls (file_id, method, url_pattern, symbol, line, client, test) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			w.files[h.file].id, h.method, h.url, w.local(h.file, h.sym), h.line, client, h.test); err != nil {
			return fmt.Errorf("insert http call: %w", err)
		}
	}
	for _, t := range out.targets {
		if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO external_targets (file_id, symbol, line, key, via) VALUES (?, ?, ?, ?, ?)`,
			w.files[t.file].id, w.local(t.file, t.sym), t.line, t.key, t.via); err != nil {
			return fmt.Errorf("insert external target: %w", err)
		}
	}
	for _, t := range out.tables {
		cols, err := json.Marshal(nonNil(t.columns))
		if err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, ?, ?, ?)`,
			w.files[t.file].id, t.name, string(cols), t.line); err != nil {
			return fmt.Errorf("insert table: %w", err)
		}
	}
	return nil
}

func nonNil(c []column) []column {
	if c == nil {
		return []column{}
	}
	return c
}

func (w *rowWriter) edges(snapshotID string, edges []edgeRow) error {
	st, err := w.tx.PrepareContext(w.ctx, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, e := range edges {
		detail, err := json.Marshal(e.detail)
		if err != nil {
			return err
		}
		var line any
		if e.line > 0 {
			line = e.line
		}
		if _, err := st.ExecContext(w.ctx, snapshotID, w.local(e.fromFile, e.fromSym), w.files[e.fromFile].id,
			w.symID(e.to), nullID(e.toFileID), e.kind, e.certainty, line, string(detail)); err != nil {
			return fmt.Errorf("insert edge: %w", err)
		}
	}
	return nil
}

func nullID(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func (w *rowWriter) unseen(snapshotID string, rows []unseenRow) error {
	st, err := w.tx.PrepareContext(w.ctx, `INSERT INTO unseen (snapshot_id, file_id, line, kind, note) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, u := range rows {
		if _, err := st.ExecContext(w.ctx, snapshotID, w.files[u.file].id, u.line, u.kind, u.note); err != nil {
			return fmt.Errorf("insert unseen: %w", err)
		}
	}
	return nil
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// journeyFacts writes the screen labels, screen actions and branch
// conditions of every file.
func (w *rowWriter) journeyFacts(fa []*facts) error {
	for i, f := range fa {
		fid := w.files[i].id
		for _, l := range f.labels {
			if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO ui_labels (file_id, kind, path, label, grp, line) VALUES (?, ?, ?, ?, ?, ?)`,
				fid, l.kind, nullText(l.path), l.label, nullText(l.grp), l.line); err != nil {
				return fmt.Errorf("insert ui label: %w", err)
			}
		}
		for _, a := range f.actions {
			if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO ui_actions (file_id, line, event, handler, symbol, bound, label) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				fid, a.line, a.event, nullText(a.handler), w.local(i, a.sym), nullText(a.bound), nullText(a.label)); err != nil {
				return fmt.Errorf("insert ui action: %w", err)
			}
		}
		for _, b := range f.branches {
			if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO branch_points (file_id, symbol, line, kind, cond) VALUES (?, ?, ?, ?, ?)`,
				fid, w.local(i, b.sym), b.line, b.kind, b.cond); err != nil {
				return fmt.Errorf("insert branch: %w", err)
			}
		}
	}
	return nil
}
