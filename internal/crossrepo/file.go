package crossrepo

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/redact"
)

const LineRunes = 220 // one shown code line

// LatestSnapshots are the latest done snapshot of each source with a current
// code index (the same set the extract queries read).
const LatestSnapshots = `SELECT s.id FROM snapshots s JOIN extract_runs r ON r.snapshot_id = s.id
	WHERE s.status = 'done' AND r.version = '` + extract.Version + `' AND s.id = (SELECT s2.id FROM snapshots s2
	WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// LookupFile finds the latest files a user path names (at most 3 when only a suffix matches).
func LookupFile(ctx context.Context, db *sql.DB, p string) ([]int64, error) {
	source := ""
	if i := strings.IndexByte(p, ':'); i > 0 && !strings.ContainsAny(p[:i], "/\\") {
		source, p = p[:i], p[i+1:]
	}
	p = strings.TrimPrefix(strings.TrimPrefix(p, "./"), "/")
	rows, err := db.QueryContext(ctx, `SELECT f.id, f.Path FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE f.snapshot_id IN (`+LatestSnapshots+`) AND (? = '' OR src.name = ? OR src.id = ?)
		AND (f.Path = ? OR substr(f.Path, -length(?) - 1) = '/' || ? OR substr(?, -length(f.Path) - 1) = '/' || f.Path)
		ORDER BY f.Path = ? DESC, length(f.Path), f.id LIMIT 4`, source, source, source, p, p, p, p, p, p)
	if err != nil {
		return nil, fmt.Errorf("find file %q: %w", p, err)
	}
	defer rows.Close()
	var ids []int64
	exact := false
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		if path == p {
			exact = true
		} else if exact {
			break
		}
		ids = append(ids, id)
	}
	return ids[:min(len(ids), 3)], rows.Err()
}

// Line is one line of code with its number.
type Line struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

var lineSuffix = regexp.MustCompile(`:(\d+)(?:-(\d+))?$`)

// MaskedLines is the content as masked lines.
func MaskedLines(content string) []string {
	out, _, _ := redact.Text(content)
	return strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
}

// CutRange takes ":12" or ":12-30" off a location.
func CutRange(loc string) (rest string, start, end int) {
	m := lineSuffix.FindStringSubmatch(loc)
	if m == nil {
		return loc, 0, 0
	}
	start, _ = strconv.Atoi(m[1])
	end = start
	if m[2] != "" {
		end, _ = strconv.Atoi(m[2])
	}
	return strings.TrimSuffix(loc, m[0]), start, end
}

func ClipLine(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// File is one indexed file with its text.
type File struct {
	id                     int64
	Source, SourceID, Path string
	snapshot, Commit       string
	content                string
	split                  []string
}

func (f *File) Lines() []string {
	if f.split == nil {
		f.split = MaskedLines(f.content)
	}
	return f.split
}

// excerpt is the code around line, numbered, blank edges kept short.
func (f *File) excerpt(line, before, after int) []Line {
	ls := f.Lines()
	if line < 1 || line > len(ls) {
		return nil
	}
	var out []Line
	for i := max(1, line-before); i <= min(len(ls), line+after); i++ {
		if strings.TrimSpace(ls[i-1]) != "" {
			out = append(out, Line{Line: i, Text: ClipLine(ls[i-1], LineRunes)})
		}
	}
	return out
}

// LinesWith are the lines that hold word as a whole name, import lines left out.
func (f *File) LinesWith(word string) []int {
	var out []int
	for i, l := range f.Lines() {
		if hasName(l, word) && !importLine(l) {
			out = append(out, i+1)
		}
	}
	return out
}

func importLine(l string) bool {
	l = strings.TrimSpace(l)
	return strings.HasPrefix(l, "import ") || strings.HasPrefix(l, "from ") || strings.HasPrefix(l, "} from ") || strings.HasPrefix(l, "#include")
}

func LoadFile(ctx context.Context, db *sql.DB, id int64) (*File, error) {
	f := &File{id: id}
	err := db.QueryRowContext(ctx, `SELECT src.name, src.id, f.Path, sn.id, sn.commit_sha, COALESCE(b.content, '') FROM files f
		JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		LEFT JOIN file_blobs b ON b.content_hash = f.content_hash AND f.excluded_reason IS NULL
		WHERE f.id = ?`, id).Scan(&f.Source, &f.SourceID, &f.Path, &f.snapshot, &f.Commit, &f.content)
	if err != nil {
		return nil, fmt.Errorf("read file %d: %w", id, err)
	}
	if f.content == "" {
		return nil, fmt.Errorf("%s is not kept in the index (excluded file)", where(f.Source, f.Path, 0))
	}
	return f, nil
}

func baseName(p string) string { return path.Base(p) }

// where is "source:path" or "source:path:line".
func where(source, path string, line int) string {
	s := path
	if source != "" {
		s = source + ":" + path
	}
	if line > 0 {
		s += fmt.Sprintf(":%d", line)
	}
	return s
}
