package golden

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
)

// File format of an exported set of judgments. Only ids, locations and
// verdicts go out — no code, no titles, no notes. Set "workspace" marks a
// workspace's own judgments, kept apart from any public demo set.
const (
	FileFormat  = "atlas-golden-judgments"
	FileVersion = 1
	SetOwn      = "workspace"
	// MaxImport bounds the rows of one file.
	MaxImport = 10000
)

// FileJudgment is one exported judgment.
type FileJudgment struct {
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Ref      Ref    `json:"ref"`
	Verdict  string `json:"verdict"`
	JudgedAt string `json:"judgedAt,omitempty"`
}

// File is the exported document.
type File struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	Set        string         `json:"set"`
	Workspace  FileWorkspace  `json:"workspace"`
	ExportedAt string         `json:"exportedAt"`
	Judgments  []FileJudgment `json:"judgments"`
}

// FileWorkspace names the workspace the judgments belong to.
type FileWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Export returns the workspace's judgments as an indented JSON file.
func Export(ctx context.Context, db *sql.DB, workspaceID, workspaceName string) ([]byte, error) {
	list, err := List(ctx, db, workspaceID)
	if err != nil {
		return nil, err
	}
	f := File{Format: FileFormat, Version: FileVersion, Set: SetOwn, Workspace: FileWorkspace{ID: workspaceID, Name: workspaceName},
		ExportedAt: id.Now(), Judgments: make([]FileJudgment, 0, len(list))}
	for _, j := range list {
		f.Judgments = append(f.Judgments, FileJudgment{Kind: j.Kind, Key: j.Key, Ref: j.Ref, Verdict: j.Verdict, JudgedAt: j.JudgedAt})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ImportOptions: AnyWorkspace takes judgments exported from another
// workspace (by default only this workspace's own file is taken).
type ImportOptions struct {
	AnyWorkspace bool
}

// RowError is one judgment that was not taken, with the reason.
type RowError struct {
	Index  int    `json:"index"` // 0-based position in judgments
	Key    string `json:"key,omitempty"`
	Reason string `json:"reason"`
}

// ImportResult is the summary (policy 23 §7: 추가 · 건너뜀 · 실패).
type ImportResult struct {
	Added   int        `json:"added"`
	Skipped int        `json:"skipped"` // already judged here — the local judgment is kept
	Failed  []RowError `json:"failed"`
}

// Import adds the judgments of a file: rows that are wrong fail with a
// reason, the rest go in. A sample judged here already keeps its judgment.
// The whole file is refused when it is not a judgment file of this workspace.
func Import(ctx context.Context, db *sql.DB, workspaceID string, data []byte, opt ImportOptions) (ImportResult, error) {
	res := ImportResult{Failed: []RowError{}}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return res, invalid("not a JSON judgment file: %v", err)
	}
	switch {
	case f.Format != FileFormat:
		return res, invalid("format must be %q", FileFormat)
	case f.Version != FileVersion:
		return res, invalid("version %d is not supported (expected %d)", f.Version, FileVersion)
	case f.Set != SetOwn:
		return res, invalid("set %q is not a workspace's own judgments (a demo set is not mixed in)", f.Set)
	case f.Workspace.ID != workspaceID && !opt.AnyWorkspace:
		return res, invalid("the file belongs to another workspace (%s %s)", f.Workspace.ID, f.Workspace.Name)
	case len(f.Judgments) > MaxImport:
		return res, invalid("too many judgments (%d max)", MaxImport)
	}
	seen := map[string]bool{}
	for i, fj := range f.Judgments {
		j, err := check(Judgment{Kind: fj.Kind, Key: fj.Key, Ref: fj.Ref, Verdict: fj.Verdict})
		if err != nil {
			res.Failed = append(res.Failed, RowError{Index: i, Key: fj.Key, Reason: err.Error()})
			continue
		}
		k := j.Kind + "\x00" + j.Key
		if seen[k] {
			res.Failed = append(res.Failed, RowError{Index: i, Key: j.Key, Reason: "the same sample appears twice in the file"})
			continue
		}
		seen[k] = true
		_, found, err := get(ctx, db, workspaceID, j.Kind, j.Key)
		if err != nil {
			return res, err
		}
		if found {
			res.Skipped++
			continue
		}
		j.Origin, j.JudgedAt = OriginImport, fj.JudgedAt
		if j.JudgedAt == "" {
			j.JudgedAt = id.Now()
		}
		if err := save(ctx, db, workspaceID, j, false); err != nil {
			return res, fmt.Errorf("golden: import row %d: %w", i, err)
		}
		res.Added++
	}
	return res, nil
}
