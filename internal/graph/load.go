package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/outlang"
)

// latestExtracted selects the newest done snapshot of each enabled source
// when it has been extracted (any extractor version).
const latestExtracted = `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
	WHERE src.enabled = 1 AND s.status = 'done' AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
	AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// serverFrameworks reports whether a routes.framework value is a back-end
// router (the server and decorator rules of the rule packs).
var serverFrameworks = rulepack.IsServerFramework

// codeExts are the files the extractor reads (extract.codeExts).
var codeExts = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".js": true, ".jsx": true,
	".mjs": true, ".cjs": true, ".vue": true}

// snap is one source's latest extracted snapshot.
type snap struct {
	id, sourceID, sourceName, commit, committedAt, takenAt string
	submodules                                             []string
	linked                                                 []string // linkedSourceId of its submodules
}

// fileRow is one code file of a latest snapshot.
type fileRow struct {
	srcFile
	sourceID string
}

// edgeAgg is a count of file edges of one kind and certainty.
type edgeAgg struct {
	from, to        int64
	kind, certainty string
	count           int
}

// inputs is everything Run reads before grouping.
type inputs struct {
	snaps  []snap
	files  map[string][]srcFile // source id → files
	byID   map[int64]fileRow
	routes map[int64][]routeRow // file id → routes
	edges  []edgeAgg
	lang   outlang.Lang // output language of names, rules and claim sentences (Run reads the workspace's)
}

type routeRow struct {
	method, path, framework, handler string
}

func loadInputs(ctx context.Context, db *sql.DB) (*inputs, error) {
	in := &inputs{files: map[string][]srcFile{}, byID: map[int64]fileRow{}, routes: map[int64][]routeRow{}}
	var err error
	if in.snaps, err = loadSnaps(ctx, db); err != nil {
		return nil, err
	}
	if err := in.loadFiles(ctx, db); err != nil {
		return nil, err
	}
	if err := in.loadRoutes(ctx, db); err != nil {
		return nil, err
	}
	in.edges, err = loadEdges(ctx, db)
	return in, err
}

func loadSnaps(ctx context.Context, db *sql.DB) ([]snap, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.source_id, src.name, s.commit_sha, COALESCE(s.committed_at,''), s.taken_at, s.submodules_json
		FROM snapshots s JOIN sources src ON src.id = s.source_id WHERE s.id IN (`+latestExtracted+`) ORDER BY src.name`)
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
	}
	defer rows.Close()
	var out []snap
	for rows.Next() {
		var s snap
		var subs string
		if err := rows.Scan(&s.id, &s.sourceID, &s.sourceName, &s.commit, &s.committedAt, &s.takenAt, &subs); err != nil {
			return nil, err
		}
		var list []struct {
			Path           string `json:"path"`
			LinkedSourceID string `json:"linkedSourceId"`
		}
		if err := json.Unmarshal([]byte(subs), &list); err != nil {
			return nil, fmt.Errorf("snapshot %s submodules: %w", s.id, err)
		}
		for _, sm := range list {
			s.submodules = append(s.submodules, sm.Path)
			if sm.LinkedSourceID != "" {
				s.linked = append(s.linked, sm.LinkedSourceID)
			}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (in *inputs) loadFiles(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT f.id, f.path, COALESCE(f.lines, 0), s.source_id FROM files f JOIN snapshots s ON s.id = f.snapshot_id
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND f.excluded_reason IS NULL ORDER BY f.path`)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path, &f.lines, &f.sourceID); err != nil {
			return err
		}
		if !codeExts[strings.ToLower(path.Ext(f.path))] {
			continue
		}
		in.files[f.sourceID] = append(in.files[f.sourceID], f.srcFile)
		in.byID[f.id] = f
	}
	return rows.Err()
}

func (in *inputs) loadRoutes(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT r.file_id, COALESCE(r.method,''), r.path_pattern, COALESCE(r.framework,''), COALESCE(y.symbol_path,'')
		FROM routes r JOIN files f ON f.id = r.file_id LEFT JOIN symbols y ON y.id = r.handler_symbol
		WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY r.file_id, r.path_pattern, r.method, r.id`)
	if err != nil {
		return fmt.Errorf("list routes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var r routeRow
		if err := rows.Scan(&fid, &r.method, &r.path, &r.framework, &r.handler); err != nil {
			return err
		}
		in.routes[fid] = append(in.routes[fid], r)
	}
	return rows.Err()
}

// loadEdges groups the file edges of the latest snapshots; an edge without
// a target file takes its target symbol's file.
func loadEdges(ctx context.Context, db *sql.DB) ([]edgeAgg, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.from_file, COALESCE(e.to_file, y.file_id), e.kind, e.certainty, COUNT(*)
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols y ON y.id = e.to_symbol
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND COALESCE(e.to_file, y.file_id) IS NOT NULL
		GROUP BY 1, 2, 3, 4`)
	if err != nil {
		return nil, fmt.Errorf("list edges: %w", err)
	}
	defer rows.Close()
	var out []edgeAgg
	for rows.Next() {
		var e edgeAgg
		if err := rows.Scan(&e.from, &e.to, &e.kind, &e.certainty, &e.count); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// sourceInputs builds the grouping input of each snapshot's source.
func (in *inputs) sourceInputs() []sourceInput {
	imports := map[string]map[[2]string]int{}
	for _, e := range in.edges {
		a, okA := in.byID[e.from]
		b, okB := in.byID[e.to]
		if e.kind != "import" || !okA || !okB || a.sourceID != b.sourceID {
			continue
		}
		if imports[a.sourceID] == nil {
			imports[a.sourceID] = map[[2]string]int{}
		}
		imports[a.sourceID][[2]string{a.path, b.path}] += e.count
	}
	out := make([]sourceInput, 0, len(in.snaps))
	for _, s := range in.snaps {
		si := sourceInput{id: s.sourceID, name: s.sourceName, files: in.files[s.sourceID], routes: map[string][]string{},
			submodules: s.submodules, imports: imports[s.sourceID], lang: in.lang}
		for _, f := range si.files {
			for _, r := range in.routes[f.id] {
				if serverFrameworks(r.framework) {
					si.routes[f.path] = append(si.routes[f.path], r.path)
				}
			}
		}
		out = append(out, si)
	}
	return out
}
