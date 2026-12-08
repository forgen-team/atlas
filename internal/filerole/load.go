package filerole

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// latestDone selects the newest done snapshot of each enabled source.
const latestDone = `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
	WHERE src.enabled = 1 AND s.status = 'done'
	AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// Filter decides noise for one workspace: the built-in file roles, the
// repository roles (computed, or set in Settings) and the excluded paths.
// A nil *Filter keeps everything.
type Filter struct {
	settings Settings
	exclude  []func(string) bool
	repo     map[string]string // source id → role
	auto     map[string]string // source id → computed role
	counts   map[string]map[string]int
	snapSrc  map[string]string // snapshot id → source id
	names    map[string]string // source id → name
}

// Repo is a repository's role as the settings screen shows it.
type Repo struct {
	SourceID string         `json:"sourceId"`
	Source   string         `json:"source"`
	Role     string         `json:"role"`
	Auto     string         `json:"auto"` // computed from its files
	Set      bool           `json:"set"`  // Role comes from the settings
	Files    map[string]int `json:"files"`
}

// LoadFilter reads the settings and the file roles of the latest snapshots.
func LoadFilter(ctx context.Context, db *sql.DB) (*Filter, error) {
	s, err := LoadSettings(ctx, db)
	if err != nil {
		return nil, err
	}
	f := &Filter{settings: s, repo: map[string]string{}, auto: map[string]string{}, counts: map[string]map[string]int{},
		snapSrc: map[string]string{}, names: map[string]string{}}
	for _, p := range s.ExcludePaths {
		f.exclude = append(f.exclude, compile(p))
	}
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.source_id, src.name FROM snapshots s JOIN sources src ON src.id = s.source_id`)
	if err != nil {
		return nil, fmt.Errorf("noise filter snapshots: %w", err)
	}
	for rows.Next() {
		var snap, src, name string
		if err := rows.Scan(&snap, &src, &name); err != nil {
			rows.Close()
			return nil, err
		}
		f.snapSrc[snap], f.names[src] = src, name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := f.loadCounts(ctx, db); err != nil {
		return nil, err
	}
	for src, c := range f.counts {
		f.auto[src] = RepoOf(c)
		f.repo[src] = f.auto[src]
	}
	for src, r := range s.RepoRoles {
		f.repo[src] = r
	}
	return f, nil
}

// loadCounts counts the stored files of each latest snapshot by role (files
// whose role was never stored are judged by path here).
func (f *Filter) loadCounts(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT sn.source_id, f.path, COALESCE(f.role, '') FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE f.snapshot_id IN (`+latestDone+`) AND f.excluded_reason IS NULL`)
	if err != nil {
		return fmt.Errorf("noise filter files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var src, p, role string
		if err := rows.Scan(&src, &p, &role); err != nil {
			return err
		}
		if role == "" {
			role = Of(p)
		}
		if f.counts[src] == nil {
			f.counts[src] = map[string]int{}
		}
		f.counts[src][role]++
	}
	return rows.Err()
}

// Settings returns the workspace settings the filter was built with.
func (f *Filter) Settings() Settings { return f.settings }

// Repos lists every repository with its role, by name.
func (f *Filter) Repos() []Repo {
	out := []Repo{}
	for src, c := range f.counts {
		_, set := f.settings.RepoRoles[src]
		out = append(out, Repo{SourceID: src, Source: f.names[src], Role: f.repo[src], Auto: f.auto[src], Set: set, Files: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	return out
}

// RepoRole is a source's role (code when unknown or f is nil).
func (f *Filter) RepoRole(sourceID string) string {
	if f == nil || f.repo[sourceID] == "" {
		return RepoCode
	}
	return f.repo[sourceID]
}

// Excluded reports whether p matches one of the workspace's excluded paths.
func (f *Filter) Excluded(p string) bool {
	if f == nil {
		return false
	}
	p = strings.Trim(p, "/")
	for _, m := range f.exclude {
		if m(p) {
			return true
		}
	}
	return false
}

// Code reports why a file is left out of the code views (map, flows,
// impact): "" when it is kept.
func (f *Filter) Code(sourceID, p string) string {
	if f == nil {
		return ""
	}
	if r := f.RepoRole(sourceID); r != RepoCode {
		return RepoReason(r)
	}
	return f.File(p)
}

// RepoReason is the noise reason of a repository role that is not code.
func RepoReason(role string) string {
	if role == RepoConfig {
		return ReasonConfigRepo
	}
	return ReasonDocRepo
}

// Evidence reports why a file is left out of question evidence: like Code,
// except that the documents of a doc repository stay (document evidence).
func (f *Filter) Evidence(sourceID, p string) string {
	if f == nil {
		return ""
	}
	if r := f.RepoRole(sourceID); r != RepoCode {
		if Of(p) == Doc && !f.Excluded(p) {
			return ""
		}
		return RepoReason(r)
	}
	return f.File(p)
}

// SnapshotSource is the source of a snapshot id ("" when unknown).
func (f *Filter) SnapshotSource(snapshotID string) string {
	if f == nil {
		return ""
	}
	return f.snapSrc[snapshotID]
}

// File reports why a file is left out by its own path (test, generated,
// excluded), whatever its repository: "" when it is kept.
func (f *Filter) File(p string) string {
	if role := Of(p); Noise(role) {
		return role
	}
	if f != nil && f.Excluded(p) {
		return ReasonExcluded
	}
	return ""
}

type ctxKey struct{}

// WithNoise marks ctx as asking for the noise too ("테스트·생성 파일 포함").
func WithNoise(ctx context.Context, include bool) context.Context {
	return context.WithValue(ctx, ctxKey{}, include)
}

// IncludeNoise reports whether ctx asks for the noise too.
func IncludeNoise(ctx context.Context) bool {
	on, _ := ctx.Value(ctxKey{}).(bool)
	return on
}

// ForContext loads the filter, or returns nil (keep everything) when ctx asks for the noise.
func ForContext(ctx context.Context, db *sql.DB) (*Filter, error) {
	if IncludeNoise(ctx) {
		return nil, nil
	}
	return LoadFilter(ctx, db)
}

// Key fingerprints what the filter depends on besides the snapshots (for caches).
func (f *Filter) Key() string {
	if f == nil {
		return "all"
	}
	var b strings.Builder
	b.WriteString(strings.Join(f.settings.ExcludePaths, "\x00"))
	srcs := make([]string, 0, len(f.repo))
	for s := range f.repo {
		srcs = append(srcs, s)
	}
	sort.Strings(srcs)
	for _, s := range srcs {
		b.WriteString("|" + s + "=" + f.repo[s])
	}
	return b.String()
}

// Sync stores the role of every file whose role is missing or older than
// Version (files.role); a no-op when everything is current.
func Sync(ctx context.Context, db *sql.DB) (int, error) {
	var stored string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'filerole.version'`).Scan(&stored)
	if err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("file roles: %w", err)
	}
	where := `role IS NULL`
	if stored != Version {
		where = `1 = 1`
	}
	rows, err := db.QueryContext(ctx, `SELECT id, path FROM files WHERE `+where)
	if err != nil {
		return 0, fmt.Errorf("file roles: %w", err)
	}
	type row struct {
		id   int64
		role string
	}
	var list []row
	for rows.Next() {
		var r row
		var p string
		if err := rows.Scan(&r.id, &p); err != nil {
			rows.Close()
			return 0, err
		}
		r.role = Of(p)
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	st, err := tx.PrepareContext(ctx, `UPDATE files SET role = ? WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	for _, r := range list {
		if _, err := st.ExecContext(ctx, r.role, r.id); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('filerole.version', ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, Version); err != nil {
		return 0, err
	}
	return len(list), tx.Commit()
}

// SourceID is the id of a source by name ("" when unknown).
func (f *Filter) SourceID(name string) string {
	if f == nil {
		return ""
	}
	for id, n := range f.names {
		if n == name {
			return id
		}
	}
	return ""
}
