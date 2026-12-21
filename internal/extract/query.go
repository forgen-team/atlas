package extract

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// The read functions below cover the latest extracted snapshot of each source.

// FileRef identifies a file in API results.
type FileRef struct {
	ID     int64  `json:"id"`
	Path   string `json:"path"`
	Source string `json:"source"`
}

// SymbolInfo is one symbols row.
type SymbolInfo struct {
	ID         int64   `json:"id"`
	Kind       string  `json:"kind"`
	Name       string  `json:"name"`
	SymbolPath string  `json:"symbolPath"`
	StartLine  int     `json:"startLine"`
	EndLine    int     `json:"endLine"`
	Exported   bool    `json:"exported"`
	SpanHash   string  `json:"spanHash"`
	Complexity *int    `json:"complexity,omitempty"`
	File       FileRef `json:"file"`
}

// ErrFileNotFound is returned by Outline for an unknown or non-latest file.
var ErrFileNotFound = errors.New("file not found")

const fileJoin = ` JOIN files f ON f.id = %s JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id`

func clampLimit(n int) int {
	if n < 1 {
		return 200
	}
	return min(n, 1000)
}

// Symbols searches symbols by name substring (q) and path prefix.
func Symbols(ctx context.Context, db *sql.DB, q, pathPrefix string, limit int) ([]SymbolInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.kind, s.name, s.symbol_path, s.start_line, s.end_line, s.exported, s.span_hash, s.complexity,
		f.id, f.path, src.name FROM symbols s`+fmt.Sprintf(fileJoin, "s.file_id")+`
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND (? = '' OR instr(lower(s.name), lower(?)) > 0) AND (? = '' OR substr(f.path, 1, length(?)) = ?)
		ORDER BY length(s.name), s.name, f.path LIMIT ?`, q, q, pathPrefix, pathPrefix, pathPrefix, clampLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("search symbols: %w", err)
	}
	return scanSymbols(rows)
}

func scanSymbols(rows *sql.Rows) ([]SymbolInfo, error) {
	defer rows.Close()
	out := []SymbolInfo{}
	for rows.Next() {
		var s SymbolInfo
		var cx sql.NullInt64
		if err := rows.Scan(&s.ID, &s.Kind, &s.Name, &s.SymbolPath, &s.StartLine, &s.EndLine, &s.Exported, &s.SpanHash, &cx,
			&s.File.ID, &s.File.Path, &s.File.Source); err != nil {
			return nil, err
		}
		if cx.Valid {
			v := int(cx.Int64)
			s.Complexity = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ImportInfo is one import/submodule edge of a file.
type ImportInfo struct {
	Kind   string          `json:"kind"`
	Line   *int            `json:"line,omitempty"`
	Target *FileRef        `json:"target,omitempty"`
	Detail json.RawMessage `json:"detail"`
}

// Outline is a file's symbols and imports.
type Outline struct {
	File    FileRef      `json:"file"`
	Symbols []SymbolInfo `json:"symbols"`
	Imports []ImportInfo `json:"imports"`
}

// FileOutline returns the outline of a file of a latest extracted snapshot.
func FileOutline(ctx context.Context, db *sql.DB, fileID int64) (Outline, error) {
	var o Outline
	err := db.QueryRowContext(ctx, `SELECT f.id, f.path, src.name FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id
		JOIN sources src ON src.id = sn.source_id WHERE f.id = ? AND f.snapshot_id IN (`+latestExtracted+`)`, fileID).
		Scan(&o.File.ID, &o.File.Path, &o.File.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrFileNotFound
	}
	if err != nil {
		return o, err
	}
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.kind, s.name, s.symbol_path, s.start_line, s.end_line, s.exported, s.span_hash, s.complexity,
		f.id, f.path, src.name FROM symbols s`+fmt.Sprintf(fileJoin, "s.file_id")+` WHERE s.file_id = ? ORDER BY s.start_line, s.id`, fileID)
	if err != nil {
		return o, err
	}
	if o.Symbols, err = scanSymbols(rows); err != nil {
		return o, err
	}
	o.Imports, err = fileImports(ctx, db, fileID)
	return o, err
}

func fileImports(ctx context.Context, db *sql.DB, fileID int64) ([]ImportInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.kind, e.site_line, e.detail_json, f.id, f.path, src.name FROM edges e`+fmt.Sprintf(fileJoin, "e.to_file")+`
		WHERE e.from_file = ? AND e.kind IN ('import','submodule') ORDER BY e.site_line, e.id`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportInfo{}
	for rows.Next() {
		var im ImportInfo
		var line sql.NullInt64
		var detail string
		var t FileRef
		if err := rows.Scan(&im.Kind, &line, &detail, &t.ID, &t.Path, &t.Source); err != nil {
			return nil, err
		}
		if line.Valid {
			v := int(line.Int64)
			im.Line = &v
		}
		im.Target, im.Detail = &t, json.RawMessage(detail)
		out = append(out, im)
	}
	return out, rows.Err()
}

// RouteInfo is one routes row.
type RouteInfo struct {
	ID        int64   `json:"id"`
	Framework string  `json:"framework"`
	Method    string  `json:"method"`
	Path      string  `json:"path"`
	Handler   string  `json:"handler,omitempty"`
	File      FileRef `json:"file"`
	// Callers counts the http edges into this route.
	Callers int `json:"callers"`
}

// Routes lists routes (server and client routers).
func Routes(ctx context.Context, db *sql.DB) ([]RouteInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id, COALESCE(r.framework,''), COALESCE(r.method,''), r.path_pattern, COALESCE(s.symbol_path,''),
		f.id, f.path, src.name, (SELECT COUNT(*) FROM edges e WHERE e.kind = 'http' AND json_extract(e.detail_json, '$.route') = r.id)
		FROM routes r`+fmt.Sprintf(fileJoin, "r.file_id")+` LEFT JOIN symbols s ON s.id = r.handler_symbol
		WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY src.name, r.path_pattern, r.method`)
	if err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	defer rows.Close()
	out := []RouteInfo{}
	for rows.Next() {
		var r RouteInfo
		if err := rows.Scan(&r.ID, &r.Framework, &r.Method, &r.Path, &r.Handler, &r.File.ID, &r.File.Path, &r.File.Source, &r.Callers); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HTTPCallInfo is one http_calls row with the routes it matched.
type HTTPCallInfo struct {
	ID     int64   `json:"id"`
	Method string  `json:"method"`
	URL    string  `json:"url"`
	Line   int     `json:"line"`
	Symbol string  `json:"symbol,omitempty"`
	File   FileRef `json:"file"`
	Routes []int64 `json:"routes"`
}

// HTTPCalls lists the app's HTTP calls (not the tests' requests to the app
// under test); unmatched limits it to calls no route matched.
func HTTPCalls(ctx context.Context, db *sql.DB, unmatched bool) ([]HTTPCallInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT h.id, COALESCE(h.method,''), h.url_pattern, COALESCE(h.line,0), COALESCE(s.symbol_path,''),
		f.id, f.path, src.name, COALESCE((SELECT json_group_array(json_extract(e.detail_json, '$.route')) FROM edges e
			WHERE e.kind = 'http' AND e.from_file = h.file_id AND json_extract(e.detail_json, '$.httpCall') = h.id), '[]')
		FROM http_calls h`+fmt.Sprintf(fileJoin, "h.file_id")+` LEFT JOIN symbols s ON s.id = h.symbol
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND h.test = 0 ORDER BY src.name, f.path, h.line`)
	if err != nil {
		return nil, fmt.Errorf("list http calls: %w", err)
	}
	defer rows.Close()
	out := []HTTPCallInfo{}
	for rows.Next() {
		var h HTTPCallInfo
		var routes string
		if err := rows.Scan(&h.ID, &h.Method, &h.URL, &h.Line, &h.Symbol, &h.File.ID, &h.File.Path, &h.File.Source, &routes); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(routes), &h.Routes); err != nil {
			return nil, err
		}
		if unmatched && len(h.Routes) > 0 {
			continue
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// TableInfo is one db_tables row.
type TableInfo struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Columns json.RawMessage `json:"columns"`
	Line    int             `json:"line"`
	File    FileRef         `json:"file"`
	// Users counts the db edges into the table's symbol.
	Users int `json:"users"`
}

// Tables lists drizzle tables.
func Tables(ctx context.Context, db *sql.DB) ([]TableInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.id, t.name, t.columns_json, COALESCE(t.line,0), f.id, f.path, src.name,
		(SELECT COUNT(*) FROM edges e WHERE e.kind = 'db' AND e.to_file = t.file_id AND json_extract(e.detail_json, '$.table') = t.name)
		FROM db_tables t`+fmt.Sprintf(fileJoin, "t.file_id")+` WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY src.name, t.name`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	defer rows.Close()
	out := []TableInfo{}
	for rows.Next() {
		var t TableInfo
		var cols string
		if err := rows.Scan(&t.ID, &t.Name, &cols, &t.Line, &t.File.ID, &t.File.Path, &t.File.Source, &t.Users); err != nil {
			return nil, err
		}
		t.Columns = json.RawMessage(cols)
		out = append(out, t)
	}
	return out, rows.Err()
}

// UnseenItem is one unseen row.
type UnseenItem struct {
	Kind string   `json:"kind"`
	Line *int     `json:"line,omitempty"`
	Note string   `json:"note,omitempty"`
	File *FileRef `json:"file,omitempty"`
}

// UnseenList is the analysis-limit list: counts by kind and the items.
type UnseenList struct {
	Counts map[string]int `json:"counts"`
	Items  []UnseenItem   `json:"items"`
}

// Unseen lists what the extractor could not see (kind "" = all kinds).
func Unseen(ctx context.Context, db *sql.DB, kind string, limit int) (UnseenList, error) {
	out := UnseenList{Counts: map[string]int{}, Items: []UnseenItem{}}
	counts, err := db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM unseen WHERE snapshot_id IN (`+latestExtracted+`) GROUP BY kind`)
	if err != nil {
		return out, fmt.Errorf("count unseen: %w", err)
	}
	for counts.Next() {
		var k string
		var n int
		if err := counts.Scan(&k, &n); err != nil {
			counts.Close()
			return out, err
		}
		out.Counts[k] = n
	}
	counts.Close()
	if err := counts.Err(); err != nil {
		return out, err
	}
	rows, err := db.QueryContext(ctx, `SELECT u.kind, u.line, COALESCE(u.note,''), f.id, f.path, src.name FROM unseen u`+fmt.Sprintf(fileJoin, "u.file_id")+`
		WHERE u.snapshot_id IN (`+latestExtracted+`) AND (? = '' OR u.kind = ?) ORDER BY src.name, f.path, u.line LIMIT ?`, kind, kind, clampLimit(limit))
	if err != nil {
		return out, fmt.Errorf("list unseen: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it UnseenItem
		var line sql.NullInt64
		var f FileRef
		if err := rows.Scan(&it.Kind, &line, &it.Note, &f.ID, &f.Path, &f.Source); err != nil {
			return out, err
		}
		if line.Valid {
			v := int(line.Int64)
			it.Line = &v
		}
		it.File = &f
		out.Items = append(out.Items, it)
	}
	return out, rows.Err()
}
