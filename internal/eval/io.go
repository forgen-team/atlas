package eval

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
)

// File formats of import/export (docs/EVAL.md).
const (
	FormatJSON = "json"
	FormatCSV  = "csv"
)

// csvHeader is the CSV column order; lists are joined with " | ".
var csvHeader = []string{"type", "question", "expected", "refs", "answerable", "change", "breaks", "note"}

const listSep = "|"

// FileItem is one item as written in an import/export file (no ids or times).
type FileItem struct {
	Type       string   `json:"type"`
	Question   string   `json:"question"`
	Expected   string   `json:"expected"`
	Refs       []string `json:"refs,omitempty"`
	Answerable *bool    `json:"answerable,omitempty"` // missing = true (trap: always false)
	Change     []string `json:"change,omitempty"`
	Breaks     []string `json:"breaks,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// File is the JSON document; a bare array of items is accepted too.
type File struct {
	Version int        `json:"version"`
	Items   []FileItem `json:"items"`
}

func (f FileItem) item() Item {
	it := Item{Type: f.Type, Question: f.Question, Expected: f.Expected, Refs: f.Refs, Answerable: true,
		Change: f.Change, Breaks: f.Breaks, Note: f.Note}
	if f.Answerable != nil {
		it.Answerable = *f.Answerable
	}
	return it
}

func fileItem(it Item) FileItem {
	a := it.Answerable
	return FileItem{Type: it.Type, Question: it.Question, Expected: it.Expected, Refs: it.Refs, Answerable: &a,
		Change: it.Change, Breaks: it.Breaks, Note: it.Note}
}

// LineError is one rejected entry of an import file (Line: CSV line or JSON item number, from 1).
type LineError struct {
	Line  int    `json:"line"`
	Error string `json:"error"`
}

// ImportError lists every rejected entry; nothing was stored.
type ImportError struct{ Lines []LineError }

func (e *ImportError) Error() string {
	parts := make([]string, len(e.Lines))
	for i, l := range e.Lines {
		parts[i] = fmt.Sprintf("%d: %s", l.Line, l.Error)
	}
	return "eval: import rejected: " + strings.Join(parts, "; ")
}

func (e *ImportError) Unwrap() error { return ErrInvalid }

// ImportResult counts what an import stored.
type ImportResult struct {
	Created int `json:"created"`
	Skipped int `json:"skipped"` // same type and question already there (or twice in the file)
}

// Import reads a JSON or CSV file (format "" = guess from the first byte)
// and stores its items in one transaction: any invalid entry rejects the
// whole file (ImportError). Existing items with the same type and question
// are skipped, so importing the same file twice adds nothing.
func Import(ctx context.Context, db *sql.DB, workspaceID, format string, data []byte) (ImportResult, error) {
	entries, err := parseFile(format, data)
	if err != nil {
		return ImportResult{}, err
	}
	items, err := validateAll(entries)
	if err != nil {
		return ImportResult{}, err
	}
	existing, err := ListItems(ctx, db, workspaceID)
	if err != nil {
		return ImportResult{}, err
	}
	seen := map[string]bool{}
	for _, it := range existing {
		seen[it.Type+"\x00"+it.Question] = true
	}
	return storeNew(ctx, db, workspaceID, items, seen)
}

func storeNew(ctx context.Context, db *sql.DB, workspaceID string, items []Item, seen map[string]bool) (ImportResult, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ImportResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var res ImportResult
	for _, it := range items {
		key := it.Type + "\x00" + it.Question
		if seen[key] {
			res.Skipped++
			continue
		}
		seen[key] = true
		it.ID, it.CreatedAt = id.New(), id.Now()
		it.UpdatedAt = it.CreatedAt
		if err := insertItem(ctx, tx, workspaceID, it); err != nil {
			return ImportResult{}, err
		}
		res.Created++
	}
	return res, tx.Commit()
}

func validateAll(entries []FileItem) ([]Item, error) {
	var bad []LineError
	items := make([]Item, 0, len(entries))
	for i, e := range entries {
		it := e.item()
		if err := it.Normalize(); err != nil {
			bad = append(bad, LineError{Line: i + 1, Error: strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")})
			continue
		}
		items = append(items, it)
	}
	if len(bad) > 0 {
		return nil, &ImportError{Lines: bad}
	}
	if len(items) == 0 {
		return nil, invalid("srv.eval.err.empty_file")
	}
	return items, nil
}

func parseFile(format string, data []byte) ([]FileItem, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // spreadsheet BOM
	if format == "" {
		format = FormatCSV
		if t := bytes.TrimSpace(data); len(t) > 0 && (t[0] == '{' || t[0] == '[') {
			format = FormatJSON
		}
	}
	switch format {
	case FormatJSON:
		return parseJSON(data)
	case FormatCSV:
		return parseCSV(data)
	}
	return nil, invalid("srv.eval.err.format")
}

func parseJSON(data []byte) ([]FileItem, error) {
	var f File
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '[' {
		if err := json.Unmarshal(t, &f.Items); err != nil {
			return nil, invalid("srv.eval.err.json", err)
		}
		return f.Items, nil
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, invalid("srv.eval.err.json", err)
	}
	return f.Items, nil
}

func parseCSV(data []byte) ([]FileItem, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil, invalid("srv.eval.err.csv_header", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := col["type"]; !ok {
		return nil, invalid("srv.eval.err.csv_columns", strings.Join(csvHeader, ","))
	}
	if _, ok := col["question"]; !ok {
		return nil, invalid("srv.eval.err.csv_columns", strings.Join(csvHeader, ","))
	}
	var out []FileItem
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, invalid("srv.eval.err.csv", err)
		}
		out = append(out, csvItem(rec, col))
	}
}

func csvItem(rec []string, col map[string]int) FileItem {
	get := func(name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	f := FileItem{Type: get("type"), Question: get("question"), Expected: get("expected"), Note: get("note"),
		Refs: splitList(get("refs")), Change: splitList(get("change")), Breaks: splitList(get("breaks"))}
	if v := strings.ToLower(get("answerable")); v != "" {
		a := !(v == "false" || v == "0" || v == "no" || v == "n" || v == "아니오" || v == "아니요")
		f.Answerable = &a
	}
	return f
}

func splitList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, listSep)
}

// Export writes the workspace's items as JSON (File) or CSV.
func Export(ctx context.Context, db *sql.DB, workspaceID, format string, w io.Writer) error {
	items, err := ListItems(ctx, db, workspaceID)
	if err != nil {
		return err
	}
	switch format {
	case "", FormatJSON:
		f := File{Version: 1, Items: make([]FileItem, len(items))}
		for i, it := range items {
			f.Items[i] = fileItem(it)
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(f)
	case FormatCSV:
		return exportCSV(items, w)
	}
	return invalid("srv.eval.err.format")
}

func exportCSV(items []Item, w io.Writer) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader); err != nil {
		return err
	}
	join := func(l []string) string { return strings.Join(l, " "+listSep+" ") }
	for _, it := range items {
		rec := []string{it.Type, it.Question, it.Expected, join(it.Refs), fmt.Sprint(it.Answerable), join(it.Change), join(it.Breaks), it.Note}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
