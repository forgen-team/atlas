package mcpserver

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/crossrepo"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/redact"
)

// search_code and read_code let an agent look into indexed repositories it
// does not have open: the text comes from the index (the commit atlas read),
// never from a checkout. Files atlas excludes (secrets, binaries, …) are not
// in the index, anything that looks like a secret is masked, and the paths of
// the workspace's do-not-send list are held back: what a tool returns goes to
// the agent's AI.

const (
	readLines   = 200 // lines of one read_code answer
	searchLines = 3   // matching lines shown per file
	searchFiles = 400 // files scanned for one search
	minTrigram  = 3   // the text index finds words of three letters or more
)

type readInput struct {
	File  string `json:"file" jsonschema:"\"repo:path\" (as other tools return it), optionally with lines: \"repo:path:120\" or \"repo:path:120-180\""`
	Start int    `json:"start,omitempty" jsonschema:"First line (default 1, or the lines given in file)"`
	End   int    `json:"end,omitempty" jsonschema:"Last line (at most 200 lines are returned)"`
	common
}

type searchInput struct {
	Text  string `json:"text" jsonschema:"Exact text to find in the code (a field, function, route, table or enum value), 3 letters or more. Case matters"`
	Repo  string `json:"repo,omitempty" jsonschema:"Search only this repository (name)"`
	Path  string `json:"path,omitempty" jsonschema:"Search only files whose path contains this text"`
	Tests bool   `json:"tests,omitempty" jsonschema:"Also search test and generated files"`
	common
}

type searchHit struct {
	File  string           `json:"file"`
	Count int              `json:"count"`
	Lines []crossrepo.Line `json:"lines"`
}

type searchOutput struct {
	header
	Files   list[searchHit] `json:"files"`
	Partial bool            `json:"partial,omitempty"` // more files match the index than were scanned
}

func (s *Server) addCode() {
	mcp.AddTool(s.mcp, readOnlyTool("search_code", "Search code",
		"Finds exact text in the code of every indexed repository, also those that are not open here, and returns repo:path with the matching lines. Use it to find who reads a field, calls a route or uses a table in another repository. No AI is used."),
		func(ctx context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
			res, err := s.searchCode(ctx, in)
			if err != nil {
				return failure(err), nil, nil
			}
			return res, nil, nil
		})
	mcp.AddTool(s.mcp, readOnlyTool("read_code", "Read code",
		"Reads lines of a file of an indexed repository, also one that is not open here (repo:path or repo:path:120-180). The text is the commit atlas indexed. No AI is used."),
		func(ctx context.Context, _ *mcp.CallToolRequest, in readInput) (*mcp.CallToolResult, any, error) {
			res, err := s.readCode(ctx, in)
			if err != nil {
				return failure(err), nil, nil
			}
			return res, nil, nil
		})
}

// heldBack says whether a place ("repo:path", with or without lines) is on the
// workspace's do-not-send list, the one that holds for what atlas itself sends.
func heldBack(ctx context.Context, db *sql.DB) (func(loc string) bool, error) {
	st, err := egress.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	deny := redact.Denylist{Paths: st.Denylist().Paths}
	return func(loc string) bool {
		loc, _, _ = crossrepo.CutRange(loc)
		repo, path, _ := strings.Cut(loc, ":")
		_, _, err := redact.Outbound(path+"\n"+repo+"/"+path, deny)
		return err != nil
	}, nil
}

func (s *Server) readCode(ctx context.Context, in readInput) (*mcp.CallToolResult, error) {
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	loc, start, end := crossrepo.CutRange(strings.TrimSpace(in.File))
	if start == end && start > 0 { // a single line is asked for to see around it
		start, end = max(1, start-20), end+40
	}
	if in.Start > 0 {
		start, end = in.Start, 0
	}
	if in.End > 0 {
		end = in.End
	}
	ids, err := crossrepo.LookupFile(ctx, h.db, loc)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no indexed file matches %q; find it with search_code or find_code", loc)
	}
	f, err := crossrepo.LoadFile(ctx, h.db, ids[0])
	if err != nil {
		return nil, err
	}
	if len(ids) > 1 {
		var names []string
		for _, id := range ids {
			o, err := crossrepo.LoadFile(ctx, h.db, id)
			if err != nil {
				return nil, err
			}
			names = append(names, where(o.Source, o.Path, 0))
		}
		return nil, fmt.Errorf("several files match %q, name one: %s", loc, strings.Join(names, ", "))
	}
	held, err := heldBack(ctx, h.db)
	if err != nil {
		return nil, err
	}
	if held(where(f.Source, f.Path, 0)) {
		return nil, fmt.Errorf("%s is on the do-not-send list of this workspace", where(f.Source, f.Path, 0))
	}
	lines := f.Lines()
	start = max(start, 1)
	if start > len(lines) {
		return nil, fmt.Errorf("%s has %d lines", where(f.Source, f.Path, 0), len(lines))
	}
	if end < start {
		end = start + readLines - 1
	}
	end = min(end, start+readLines-1, len(lines))
	var b strings.Builder
	fmt.Fprintf(&b, "%s:%d-%d of %d lines (commit %s)\n", where(f.Source, f.Path, 0), start, end, len(lines), short(f.Commit))
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "%d\t%s\n", i, crossrepo.ClipLine(lines[i-1], 2*crossrepo.LineRunes))
		if b.Len() > maxBytes {
			fmt.Fprintf(&b, "… cut at line %d; ask for the rest with start\n", i)
			break
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: b.String()}}}, nil
}

func short(sha string) string { return sha[:min(len(sha), 10)] }

func (s *Server) searchCode(ctx context.Context, in searchInput) (*mcp.CallToolResult, error) {
	text := strings.TrimSpace(in.Text)
	if len([]rune(text)) < minTrigram {
		return nil, errors.New("text needs 3 letters or more")
	}
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	hits, partial, err := grep(ctx, h.db, text, in.Repo, in.Path, in.Tests)
	if err != nil {
		return nil, err
	}
	held, err := heldBack(ctx, h.db)
	if err != nil {
		return nil, err
	}
	hits = slices.DeleteFunc(hits, func(x searchHit) bool { return held(x.File) })
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		out := searchOutput{header: h.header(ctx), Files: topN(hits, n), Partial: partial}
		return rendered{summary: fmt.Sprintf("'%s' is in %d files (top %d shown)", clip(text, 80), out.Files.Total, len(out.Files.Items)), body: out}, nil
	})
}

// grep finds exact text in the latest snapshots, files with the most
// matching lines first.
func grep(ctx context.Context, db *sql.DB, text, repo, inPath string, tests bool) ([]searchHit, bool, error) {
	q := `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	rows, err := db.QueryContext(ctx, `SELECT src.name, f.Path, b.content FROM files f
		JOIN file_blobs b ON b.content_hash = f.content_hash
		JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND f.excluded_reason IS NULL
		AND f.snapshot_id IN (`+crossrepo.LatestSnapshots+`) AND (? = '' OR src.name = ?) AND (? = '' OR instr(f.Path, ?) > 0)
		AND instr(b.content, ?) > 0
		ORDER BY src.name, f.Path LIMIT ?`, q, repo, repo, inPath, inPath, text, searchFiles+1)
	if err != nil {
		return nil, false, fmt.Errorf("search code: %w", err)
	}
	defer rows.Close()
	var out []searchHit
	n := 0
	for rows.Next() {
		var source, p, content string
		if err := rows.Scan(&source, &p, &content); err != nil {
			return nil, false, err
		}
		if n++; n > searchFiles {
			break
		}
		if !tests && filerole.Noise(filerole.Of(p)) {
			continue
		}
		hit := searchHit{File: where(source, p, 0)}
		for i, l := range crossrepo.MaskedLines(content) {
			if !strings.Contains(l, text) {
				continue
			}
			if hit.Count++; len(hit.Lines) < searchLines {
				hit.Lines = append(hit.Lines, crossrepo.Line{Line: i + 1, Text: crossrepo.ClipLine(strings.TrimSpace(l), crossrepo.LineRunes)})
			}
		}
		if hit.Count > 0 {
			out = append(out, hit)
		}
	}
	slices.SortStableFunc(out, func(a, b searchHit) int { return cmp.Compare(b.Count, a.Count) })
	return out, n > searchFiles, rows.Err()
}
