package snapshot

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"path"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/redact"
)

// batchSize is how many files are written per transaction (the database has
// one connection, so short transactions let other jobs interleave).
const batchSize = 500

// build takes a new snapshot: the tree, submodules, then file rows in batches.
// The row stays status=running until the last batch, so a crash leaves an
// unfinished snapshot that the next run deletes and redoes.
func build(ctx context.Context, db *sql.DB, src git.Source, commit, committedAt string, res *Result) error {
	entries, err := git.Tree(ctx, src.Path, commit)
	if err != nil {
		return err
	}
	subs, err := git.Submodules(ctx, src.Path, commit, entries)
	if err != nil {
		return err
	}
	sources, err := git.List(ctx, db)
	if err != nil {
		return err
	}
	git.Link(subs, src.ID, sources)
	embeds := embeddable(ctx, src.Path, subs)
	res.Submodules = subs
	subsJSON, err := json.Marshal(subs)
	if err != nil {
		return err
	}
	res.SnapshotID = id.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO snapshots (id, source_id, commit_sha, committed_at, taken_at, analyzer_version, submodules_json, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, res.SnapshotID, src.ID, commit, committedAt, id.Now(), AnalyzerVersion, string(subsJSON), StatusRunning); err != nil {
		return fmt.Errorf("insert snapshot: %w", err)
	}
	w := &writer{db: db, snapshotID: res.SnapshotID, res: res}
	res.ExcludedByReason, res.FilesByRedactionKind = map[string]int{}, map[string]int{}
	byOID, order := w.classify(entries)
	err = git.ReadBlobs(ctx, src.Path, order, func(oid string, data []byte) error {
		return w.addContent(ctx, byOID[oid], data)
	})
	if err != nil {
		return err
	}
	for _, e := range embeds {
		if err := w.embed(ctx, e); err != nil {
			return err
		}
	}
	if err := w.flush(ctx); err != nil {
		return err
	}
	return finish(ctx, db, src.ID, res.SnapshotID)
}

// embedded is a submodule whose files go into the parent's snapshot.
type embedded struct {
	dir     string // where git reads its objects
	sub     git.Submodule
	entries []git.Entry
}

// embeddable picks the submodules no registered source holds and whose
// pointer commit the parent clone has (fetching once when it does not), and
// marks them Embedded. ERP, 2026-12-10: the request schemas of every desk
// API live in the internal-erp-utilities submodule, which no source held, so
// "what does 수금 take" had no schema to answer from. A submodule that
// cannot be read stays as it was (not linked, not embedded): the answer
// screen lists it as not seen.
func embeddable(ctx context.Context, parent string, subs []git.Submodule) []embedded {
	var out []embedded
	for i := range subs {
		subs[i].Embedded = false
		if subs[i].LinkedSourceID != "" {
			continue
		}
		dir := git.LocalDir(ctx, parent, subs[i])
		if dir == "" {
			continue
		}
		if !git.HasCommit(ctx, dir, subs[i].Commit) {
			if err := git.Fetch(ctx, dir); err != nil {
				log.Printf("snapshot: submodule %s: %v", subs[i].Path, err)
			}
			if !git.HasCommit(ctx, dir, subs[i].Commit) {
				continue
			}
		}
		entries, err := git.Tree(ctx, dir, subs[i].Commit)
		if err != nil {
			log.Printf("snapshot: submodule %s tree: %v", subs[i].Path, err)
			continue
		}
		for j := range entries {
			entries[j].Path = subs[i].Path + "/" + entries[j].Path
		}
		subs[i].Embedded = true
		out = append(out, embedded{dir: dir, sub: subs[i], entries: entries})
	}
	return out
}

// embed stores an embedded submodule's files like the parent's own.
func (w *writer) embed(ctx context.Context, e embedded) error {
	byOID, order := w.classify(e.entries)
	return git.ReadBlobs(ctx, e.dir, order, func(oid string, data []byte) error {
		return w.addContent(ctx, byOID[oid], data)
	})
}

// fileRow is one files row; content is set for stored (not excluded) files.
type fileRow struct {
	path, lang, hash, reason string
	lines                    int
	content                  *string
}

type writer struct {
	db         *sql.DB
	snapshotID string
	res        *Result
	pending    []fileRow
}

// classify records excluded entries right away and returns the entries
// whose content must be read, grouped by blob id, plus the read order.
func (w *writer) classify(entries []git.Entry) (map[string][]git.Entry, []string) {
	byOID := map[string][]git.Entry{}
	var order []string
	for _, e := range entries {
		if e.Gitlink() {
			continue // its files belong to the submodule repository's own snapshot
		}
		if reason := pathReason(e); reason != "" {
			w.exclude(e, reason)
			continue
		}
		if _, seen := byOID[e.OID]; !seen {
			order = append(order, e.OID)
		}
		byOID[e.OID] = append(byOID[e.OID], e)
	}
	return byOID, order
}

func pathReason(e git.Entry) string {
	if e.Symlink() {
		return ReasonSymlink
	}
	if r, ok := redact.ExcludedPath(e.Path); ok {
		return r
	}
	if r, ok := redact.ExcludedSize(e.Size); ok {
		return r
	}
	return ""
}

func (w *writer) exclude(e git.Entry, reason string) {
	w.pending = append(w.pending, fileRow{path: e.Path, lang: Lang(e.Path), hash: e.OID, reason: reason})
	w.res.Files++
	w.res.Excluded++
	w.res.ExcludedByReason[reason]++
}

// addContent stores one blob for every path that has it.
func (w *writer) addContent(ctx context.Context, entries []git.Entry, data []byte) error {
	if reason, ok := redact.ExcludedContent(data); ok {
		for _, e := range entries {
			w.exclude(e, reason)
		}
		return w.maybeFlush(ctx)
	}
	masked, n, kinds := redact.Text(string(data))
	lines := countLines(data)
	for _, e := range entries {
		w.pending = append(w.pending, fileRow{path: e.Path, lang: Lang(e.Path), hash: e.OID, lines: lines, content: &masked})
		w.res.Files++
		w.res.Redactions += n
		for _, k := range kinds {
			w.res.FilesByRedactionKind[k]++
		}
	}
	return w.maybeFlush(ctx)
}

func (w *writer) maybeFlush(ctx context.Context) error {
	if len(w.pending) < batchSize {
		return nil
	}
	return w.flush(ctx)
}

// flush writes the pending rows in one transaction.
func (w *writer) flush(ctx context.Context) error {
	if len(w.pending) == 0 {
		return nil
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	insFile, err := tx.PrepareContext(ctx, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash, excluded_reason, role) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	// content_hash is the git blob id (of the unmasked content). A blob stored
	// under older redact rules is overwritten with the current masking.
	insBlob, err := tx.PrepareContext(ctx, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)
		ON CONFLICT (content_hash) DO UPDATE SET content = excluded.content WHERE content != excluded.content`)
	if err != nil {
		return err
	}
	insFTS, err := tx.PrepareContext(ctx, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, f := range w.pending {
		if err := writeFile(ctx, insFile, insBlob, insFTS, w.snapshotID, f); err != nil {
			return fmt.Errorf("write %s: %w", f.path, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.pending = w.pending[:0]
	return nil
}

func writeFile(ctx context.Context, insFile, insBlob, insFTS *sql.Stmt, snapshotID string, f fileRow) error {
	if f.content == nil {
		_, err := insFile.ExecContext(ctx, snapshotID, f.path, nullable(f.lang), nil, f.hash, f.reason, filerole.Of(f.path))
		return err
	}
	r, err := insFile.ExecContext(ctx, snapshotID, f.path, nullable(f.lang), f.lines, f.hash, nil, filerole.Of(f.path))
	if err != nil {
		return err
	}
	fileID, err := r.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := insBlob.ExecContext(ctx, f.hash, *f.content); err != nil {
		return err
	}
	_, err = insFTS.ExecContext(ctx, fileID, f.path, *f.content)
	return err
}

// finish keeps code_fts to the newest snapshot of the source and marks the snapshot done.
func finish(ctx context.Context, db *sql.DB, sourceID, snapshotID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM code_fts WHERE rowid IN (
		SELECT f.id FROM files f JOIN snapshots s ON s.id = f.snapshot_id WHERE s.source_id = ? AND s.id != ?)`, sourceID, snapshotID); err != nil {
		return fmt.Errorf("drop old fts rows: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE snapshots SET status = ? WHERE id = ?`, StatusDone, snapshotID); err != nil {
		return fmt.Errorf("finish snapshot: %w", err)
	}
	return tx.Commit()
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := bytes.Count(b, []byte{'\n'})
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

var langByExt = map[string]string{
	".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "tsx",
	".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "jsx",
	".vue": "vue", ".go": "go", ".py": "python", ".java": "java", ".kt": "kotlin", ".swift": "swift",
	".rb": "ruby", ".php": "php", ".rs": "rust", ".cs": "csharp", ".c": "c", ".h": "c", ".cpp": "cpp",
	".sql": "sql", ".json": "json", ".yaml": "yaml", ".yml": "yaml", ".toml": "toml", ".xml": "xml",
	".md": "markdown", ".mdx": "markdown", ".html": "html", ".css": "css", ".scss": "scss", ".less": "less",
	".sh": "shell", ".bash": "shell", ".zsh": "shell", ".graphql": "graphql", ".gql": "graphql", ".prisma": "prisma",
	".svg": "svg", ".txt": "text",
}

// Lang guesses a language from the file name ("" when unknown).
func Lang(p string) string {
	base := strings.ToLower(path.Base(p))
	if base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") {
		return "dockerfile"
	}
	if base == "makefile" {
		return "makefile"
	}
	return langByExt[path.Ext(base)]
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
