package policy

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
)

// docRef is where a document text lives: a markdown file of a code snapshot
// (product-specs and the like) or a raw item (PR, issue, document, Slack).
type docRef struct {
	itemID, itemKind                   string // raw item
	snapshotID, sourceID, source, path string // markdown file
	commit                             string
	fileID                             int64
}

func (r docRef) where() string {
	if r.itemID != "" {
		return r.itemKind + ":" + r.itemID
	}
	return r.source + ":" + r.path
}

// section is one heading section of a markdown file, or one raw item.
type section struct {
	ref     docRef
	heading string
	start   int      // first line number of lines[0] (markdown), 1 for items
	lines   []string // the section's lines
}

var reHeading = regexp.MustCompile(`^#{1,6}\s+(.*)$`)

// splitSections cuts markdown into heading sections.
func splitSections(ref docRef, content string) []section {
	var out []section
	cur := section{ref: ref, start: 1}
	for i, l := range strings.Split(content, "\n") {
		if m := reHeading.FindStringSubmatch(l); m != nil {
			if len(cur.lines) > 0 {
				out = append(out, cur)
			}
			cur = section{ref: ref, heading: strings.TrimSpace(m[1]), start: i + 1}
		}
		cur.lines = append(cur.lines, l)
	}
	if len(cur.lines) > 0 {
		out = append(out, cur)
	}
	return out
}

// corpus walks every document section once.
type corpus struct {
	db     *sql.DB
	snaps  []snap
	byFile map[int64]docRef // markdown files of the latest snapshots (code_fts rowid = files.id)
	texts  map[int64]string // contents read for matches (cache)
	// files / items: every markdown text and raw item walked by each, so a
	// search skips its FTS query for a term in none of them.
	files, items *textIndex
}

func newCorpus(db *sql.DB, snaps []snap) *corpus {
	return &corpus{db: db, snaps: snaps, byFile: map[int64]docRef{}, texts: map[int64]string{}}
}

// each calls fn for every section of every document; markdown files are
// read in batches and dropped after.
func (c *corpus) each(ctx context.Context, docsBySnap map[string][]fileRow, fn func(section)) error {
	if c.files == nil {
		c.files, c.items = newTextIndex(), newTextIndex()
	}
	for _, s := range c.snaps {
		files := docsBySnap[s.id]
		for i := 0; i < len(files); i += 256 {
			part := files[i:min(i+256, len(files))]
			contents, err := readContents(ctx, c.db, part)
			if err != nil {
				return err
			}
			for _, f := range part {
				ref := docRef{snapshotID: s.id, sourceID: s.sourceID, source: s.source, path: f.path, commit: s.commit, fileID: f.id}
				c.byFile[f.id] = ref
				content, ok := contents[f.hash]
				c.files.add(content)
				c.files.exact = c.files.exact && ok
				for _, sec := range splitSections(ref, content) {
					fn(sec)
				}
			}
		}
	}
	c.files.build()
	if err := c.eachItem(ctx, fn); err != nil {
		return err
	}
	c.items.build()
	return nil
}

func (c *corpus) eachItem(ctx context.Context, fn func(section)) error {
	rows, err := c.db.QueryContext(ctx, `SELECT id, kind, COALESCE(title,''), body FROM raw_items ORDER BY id`)
	if err != nil {
		return fmt.Errorf("raw items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, title, body string
		if err := rows.Scan(&id, &kind, &title, &body); err != nil {
			return err
		}
		if c.items != nil {
			c.items.add(title + "\n" + body) // what searchItems reads
		}
		lines := strings.Split(body, "\n")
		if title != "" {
			lines = append([]string{title}, lines...)
		}
		fn(section{ref: docRef{itemID: id, itemKind: kind}, heading: title, start: 1, lines: lines})
	}
	return rows.Err()
}

// hit is one document line that contains a probe.
type hit struct {
	ref     docRef
	line    int // markdown file line (0 for items)
	heading string
	text    string // the line
}

// search finds up to limit lines containing term in the indexed documents
// (FTS5 trigram, so term needs at least 3 characters).
func (c *corpus) search(ctx context.Context, term string, limit int) ([]hit, error) {
	if utf8.RuneCountInString(term) < 3 {
		return nil, nil
	}
	q := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	var out []hit
	if err := c.searchFiles(ctx, q, term, limit, &out); err != nil {
		return nil, err
	}
	if len(out) < limit {
		if err := c.searchItems(ctx, q, term, limit, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *corpus) searchFiles(ctx context.Context, q, term string, limit int, out *[]hit) error {
	if !c.files.mayContain(term) {
		return nil
	}
	ids, err := queryIDs(ctx, c.db, `SELECT rowid FROM code_fts WHERE code_fts MATCH ? LIMIT 200`, q)
	if err != nil {
		return err
	}
	for _, id := range ids {
		ref, ok := c.byFile[id]
		if !ok {
			continue
		}
		text, err := c.fileText(ctx, ref)
		if err != nil {
			return err
		}
		heading := ""
		for i, l := range strings.Split(text, "\n") {
			if m := reHeading.FindStringSubmatch(l); m != nil {
				heading = strings.TrimSpace(m[1])
			}
			if strings.Contains(l, term) {
				*out = append(*out, hit{ref: ref, line: i + 1, heading: heading, text: l})
				if len(*out) >= limit {
					return nil
				}
			}
		}
	}
	return nil
}

func (c *corpus) fileText(ctx context.Context, ref docRef) (string, error) {
	if t, ok := c.texts[ref.fileID]; ok {
		return t, nil
	}
	t, err := evidence.FileContent(ctx, c.db, ref.snapshotID, ref.path)
	if err != nil {
		return "", err
	}
	if len(c.texts) > 2000 {
		c.texts = map[int64]string{}
	}
	c.texts[ref.fileID] = t
	return t, nil
}

func (c *corpus) searchItems(ctx context.Context, q, term string, limit int, out *[]hit) error {
	if !c.items.mayContain(term) {
		return nil
	}
	rows, err := c.db.QueryContext(ctx, `SELECT r.id, r.kind, COALESCE(r.title,''), r.body FROM raw_items r
		WHERE r.rowid IN (SELECT rowid FROM raw_items_fts WHERE raw_items_fts MATCH ? LIMIT 200)`, q)
	if err != nil {
		return fmt.Errorf("search raw items: %w", err)
	}
	defer rows.Close()
	for rows.Next() && len(*out) < limit {
		var id, kind, title, body string
		if err := rows.Scan(&id, &kind, &title, &body); err != nil {
			return err
		}
		for _, l := range strings.Split(title+"\n"+body, "\n") {
			if strings.Contains(l, term) {
				*out = append(*out, hit{ref: docRef{itemID: id, itemKind: kind}, heading: title, text: l})
				break
			}
		}
	}
	return rows.Err()
}

func queryIDs(ctx context.Context, db *sql.DB, q string, args ...any) ([]int64, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("fts: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// docEvidence builds (does not save) doc evidence quoting quote at a hit.
func docEvidence(ctx context.Context, db *sql.DB, c *corpus, workspaceID string, h hit, quote string) (evidence.Evidence, error) {
	if h.ref.itemID != "" {
		return evidence.ItemQuote(ctx, db, workspaceID, h.ref.itemID, itemEvidenceKind(h.ref.itemKind), quote)
	}
	text, err := c.fileText(ctx, h.ref)
	if err != nil {
		return evidence.Evidence{}, err
	}
	return evidence.Evidence{
		WorkspaceID: workspaceID, Kind: evidence.KindDocSection, SourceID: h.ref.sourceID,
		Locator: evidence.Locator{Repo: h.ref.source, Path: h.ref.path, StartLine: h.line, EndLine: h.line, Commit: h.ref.commit,
			SnapshotID: h.ref.snapshotID, Heading: h.heading},
		Quote:       h.text,
		Anchor:      evidence.Anchor{SpanHash: evidence.SpanHash(text, h.line, h.line), ContentVersion: h.ref.commit},
		DerivedFrom: "text", State: evidence.StateLive,
	}, nil
}

func itemEvidenceKind(kind string) string {
	switch kind {
	case "pr":
		return evidence.KindPR
	case "pr_comment":
		return evidence.KindPRComment
	case "issue":
		return evidence.KindIssue
	case "issue_comment":
		return evidence.KindIssueComment
	case "slack_msg", "slack_thread":
		return evidence.KindSlackThread
	}
	return evidence.KindDocSection
}

// particles are trailing Korean particles / endings stripped from a word.
var particles = []string{"에서는", "으로는", "에서", "으로", "에게", "까지", "부터", "보다", "처럼", "이며", "이고", "입니다", "합니다", "하는", "하여", "해서", "한다",
	"된다", "되는", "은", "는", "이", "가", "을", "를", "의", "에", "로", "와", "과", "도", "만", "인", "한", "할", "된"}

// hangulWords are the Korean words of text (Hangul runs, particles stripped, 2..10 runes).
func hangulWords(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.Is(unicode.Hangul, r) }) {
		for _, p := range particles {
			if utf8.RuneCountInString(w) > utf8.RuneCountInString(p)+1 && strings.HasSuffix(w, p) {
				w = strings.TrimSuffix(w, p)
				break
			}
		}
		if n := utf8.RuneCountInString(w); n >= 2 && n <= 10 {
			out = append(out, strings.Clone(w)) // a copy: a slice of text kept as an index key would pin the whole file
		}
	}
	return out
}
