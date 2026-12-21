package extract

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
)

// snapInfo is the snapshots row being extracted.
type snapInfo struct {
	id, sourceID, sourceName, commit string
	subs                             []submodule
}

// submodule mirrors connector/git.Submodule (snapshots.submodules_json).
type submodule struct {
	Path           string `json:"path"`
	Commit         string `json:"commit"`
	LinkedSourceID string `json:"linkedSourceId,omitempty"`
	// Embedded: its files are in this snapshot under Path (snapshot embeds a
	// submodule no source holds), so imports resolve here like any folder.
	Embedded bool `json:"embedded,omitempty"`
}

// fileRef is one files row.
type fileRef struct {
	id         int64
	path, hash string
}

// codeExts are the files the TS/Vue extractor reads.
var codeExts = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".js": true, ".jsx": true,
	".mjs": true, ".cjs": true, ".vue": true, ".prisma": true} // .prisma: schemaTables rules

func isCode(p string) bool { return codeExts[strings.ToLower(path.Ext(p))] }

func loadSnapshot(ctx context.Context, db *sql.DB, snapshotID string) (snapInfo, error) {
	var s snapInfo
	var status, subs string
	err := db.QueryRowContext(ctx, `SELECT s.id, s.source_id, src.name, s.commit_sha, s.status, s.submodules_json
		FROM snapshots s JOIN sources src ON src.id = s.source_id WHERE s.id = ?`, snapshotID).
		Scan(&s.id, &s.sourceID, &s.sourceName, &s.commit, &status, &subs)
	if errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("snapshot %s not found", snapshotID)
	}
	if err != nil {
		return s, fmt.Errorf("read snapshot: %w", err)
	}
	if status != "done" {
		return s, fmt.Errorf("snapshot %s is %s, not done", snapshotID, status)
	}
	if err := json.Unmarshal([]byte(subs), &s.subs); err != nil {
		return s, fmt.Errorf("snapshot submodules: %w", err)
	}
	return s, nil
}

// loadFileSet reads the paths of a snapshot, its tsconfig/package.json
// files, and (when deep) the linked submodule snapshots. It returns the
// stored code files to analyze.
func loadFileSet(ctx context.Context, db *sql.DB, snap snapInfo, deep bool) (*fileSet, []fileRef, error) {
	fs := &fileSet{snapshotID: snap.id, sourceID: snap.sourceID, ids: map[string]int64{}}
	rows, err := db.QueryContext(ctx, `SELECT id, path, content_hash, excluded_reason IS NOT NULL FROM files WHERE snapshot_id = ? ORDER BY path`, snap.id)
	if err != nil {
		return nil, nil, fmt.Errorf("list files: %w", err)
	}
	var code, configs []fileRef
	for rows.Next() {
		var f fileRef
		var excluded bool
		if err := rows.Scan(&f.id, &f.path, &f.hash, &excluded); err != nil {
			rows.Close()
			return nil, nil, err
		}
		fs.ids[f.path] = f.id
		switch {
		case excluded:
		case isCode(f.path):
			code = append(code, f)
		case path.Base(f.path) == "package.json" || isConfigFile(f.path):
			configs = append(configs, f)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if err := fs.loadConfigs(ctx, db, configs); err != nil {
		return nil, nil, err
	}
	if deep {
		if err := fs.linkSubmodules(ctx, db, snap.subs); err != nil {
			return nil, nil, err
		}
	}
	return fs, code, nil
}

func (fs *fileSet) loadConfigs(ctx context.Context, db *sql.DB, configs []fileRef) error {
	contents, err := readContents(ctx, db, configs)
	if err != nil {
		return err
	}
	tsRaw := map[string][]byte{}
	var pkgs []*pkgInfo
	for _, f := range configs {
		b := []byte(contents[f.hash])
		if path.Base(f.path) == "package.json" {
			if p, ok := parsePkg(f.path, b); ok {
				pkgs = append(pkgs, p)
			}
			continue
		}
		tsRaw[f.path] = b
	}
	fs.configs = loadTSConfigs(tsRaw, fs.ids)
	fs.indexConfigs()
	fs.addPackages(pkgs)
	return nil
}

// linkSubmodules attaches the latest done snapshot of each linked submodule
// source, and its root package.json name as a package mounted at the submodule path.
func (fs *fileSet) linkSubmodules(ctx context.Context, db *sql.DB, subs []submodule) error {
	for _, s := range subs {
		if s.Embedded && s.LinkedSourceID == "" {
			continue // its files are ours: locate finds them without crossing
		}
		sl := subLink{path: s.Path, commit: s.Commit}
		if s.LinkedSourceID != "" {
			linked, commit, err := latestFileSet(ctx, db, s.LinkedSourceID)
			if err != nil {
				return err
			}
			sl.linked, sl.linkedCommit = linked, commit
			if linked != nil {
				if p := linked.pkgByDir[""]; p != nil && p.name != "" {
					fs.pkgs = append(fs.pkgs, &pkgInfo{name: p.name, dir: s.Path, exports: p.exports,
						entries: rebase(p.entries, s.Path), deps: p.deps})
				}
			}
		}
		fs.subs = append(fs.subs, sl)
	}
	fs.sortPkgs()
	return nil
}

func rebase(list []string, dir string) []string {
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = cleanJoin(dir, p)
	}
	return out
}

// latestFileSet loads the newest done snapshot of a source (nil if none).
func latestFileSet(ctx context.Context, db *sql.DB, sourceID string) (*fileSet, string, error) {
	var snap snapInfo
	var subs string
	err := db.QueryRowContext(ctx, `SELECT s.id, s.source_id, src.name, s.commit_sha, s.submodules_json FROM snapshots s
		JOIN sources src ON src.id = s.source_id WHERE s.source_id = ? AND s.status = 'done' ORDER BY s.taken_at DESC, s.id DESC LIMIT 1`, sourceID).
		Scan(&snap.id, &snap.sourceID, &snap.sourceName, &snap.commit, &subs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("latest snapshot of %s: %w", sourceID, err)
	}
	fs, _, err := loadFileSet(ctx, db, snap, false)
	return fs, snap.commit, err
}

// readContents returns hash → masked content for the given files.
func readContents(ctx context.Context, db *sql.DB, files []fileRef) (map[string]string, error) {
	out := map[string]string{}
	const chunk = 400
	for i := 0; i < len(files); i += chunk {
		part := files[i:min(i+chunk, len(files))]
		args := make([]any, 0, len(part))
		seen := map[string]bool{}
		for _, f := range part {
			if !seen[f.hash] {
				seen[f.hash] = true
				args = append(args, f.hash)
			}
		}
		q := `SELECT content_hash, content FROM file_blobs WHERE content_hash IN (?` + strings.Repeat(",?", len(args)-1) + `)`
		if err := scanContents(ctx, db, q, args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func scanContents(ctx context.Context, db *sql.DB, q string, args []any, out map[string]string) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("read contents: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h, c string
		if err := rows.Scan(&h, &c); err != nil {
			return err
		}
		out[h] = c
	}
	return rows.Err()
}
