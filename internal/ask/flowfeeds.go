package ask

import (
	"context"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// Feed limits.
const (
	maxFeeds      = 8  // places a screen's pushed data comes through
	feedImporters = 48 // files importing a module past which it is shared plumbing, not the screen's state
	feedModules   = 6  // modules of the screens looked at
)

// tagTestAny is a line comparing a value with an upper snake tag (=== 'TAG',
// case 'TAG', 'TAG' !== x): the receiving side of a realtime message
// (flowreact.go receivers is the sending side).
var tagTestAny = regexp.MustCompile("(?:[=!]==?|\\bcase)\\s*['\"`]([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)['\"`]|['\"`]([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)['\"`]\\s*[=!]==?")

// feeds are where the data a screen of the chain shows is pushed from, when
// it does not come back from a request: a module of the screen that few files
// import (its state) is filled by another importer that tells realtime
// messages apart by tag (=== 'CTI_RING'); the code of another repository
// setting that tag on the message it sends (type: 'CTI_RING') sends it, and
// when that code is a handler a deploy file runs on an event, the publishers
// of the event and the callers above them up to their entry are where it
// starts (flow.EventSources). In that order: receiver, state, sender,
// sources; each file once, the screens' own files and noise left out.
func (s searcher) feeds(ctx context.Context, snaps map[string]string, screens []*screen) ([]flow.Place, error) {
	if len(screens) == 0 {
		return nil, nil
	}
	nf, err := filerole.LoadFilter(ctx, s.db)
	if err != nil {
		return nil, err
	}
	sourceOf := map[string]string{}
	for name, id := range snaps {
		sourceOf[id] = name
	}
	own := map[int64]bool{}
	for _, sc := range screens {
		own[sc.id] = true
	}
	var out []flow.Place
	have := map[string]bool{}
	add := func(p flow.Place) {
		k := p.Source + ":" + p.Path
		if !have[k] && len(out) < maxFeeds {
			have[k] = true
			out = append(out, p)
		}
	}
	modules, err := s.screenModules(ctx, screens, own)
	if err != nil {
		return nil, err
	}
	for _, m := range modules {
		recv, err := s.tagReceivers(ctx, m.id, own, nf, sourceOf)
		if err != nil {
			return nil, err
		}
		for _, r := range recv {
			add(flow.Place{Label: fileBase(r.path), Source: r.source, Path: r.path, Line: r.line, Via: r.tag})
			add(flow.Place{Label: fileBase(m.path), Source: r.source, Path: m.path, Via: "state"})
			senders, err := s.tagSenders(ctx, r.tag, r.source, sourceOf, nf)
			if err != nil {
				return nil, err
			}
			for _, sd := range senders {
				add(flow.Place{Label: fileBase(sd.path), Source: sd.source, Path: sd.path, Line: sd.line, Via: r.tag})
				src, err := flow.EventSources(ctx, s.db, sd.source+":"+sd.path, maxFeeds, func(p string) bool { return oneOff(p) || filerole.Noise(filerole.Of(p)) })
				if err != nil {
					return nil, err
				}
				for _, p := range src {
					add(p)
				}
			}
		}
	}
	return out, nil
}

type fileRef struct {
	id   int64
	path string
}

// screenModules are the script files (no component, markup or asset: state
// lives in code) the screens import that few files of their snapshot import,
// fewest first.
func (s searcher) screenModules(ctx context.Context, screens []*screen, own map[int64]bool) ([]fileRef, error) {
	var out []fileRef
	seen := map[int64]bool{}
	for _, sc := range screens {
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT e.to_file, f.path, (SELECT COUNT(DISTINCT i.from_file) FROM edges i JOIN files g ON g.id = i.from_file WHERE i.kind = 'import' AND i.to_file = e.to_file AND g.snapshot_id = f.snapshot_id)
			FROM edges e JOIN files f ON f.id = e.to_file WHERE e.kind = 'import' AND e.from_file = ? AND f.lang IN ('typescript', 'javascript', 'python', 'go', 'java', 'kotlin', 'ruby', 'php', 'rust', 'csharp') ORDER BY 3, e.to_file`, sc.id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r fileRef
			var n int
			if err := rows.Scan(&r.id, &r.path, &n); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[r.id] && !own[r.id] && n >= 2 && n <= feedImporters && len(out) < feedModules {
				seen[r.id] = true
				out = append(out, r)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type tagRecv struct {
	quoted
	tag string
}

// tagReceivers are the other files importing module that test a message
// tag, with the tag and the line of its first test.
func (s searcher) tagReceivers(ctx context.Context, module int64, own map[int64]bool, nf *filerole.Filter, sourceOf map[string]string) ([]tagRecv, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT f.id, f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM edges e JOIN files f ON f.id = e.from_file
		JOIN file_blobs b ON b.content_hash = f.content_hash WHERE e.kind = 'import' AND e.to_file = ? AND f.excluded_reason IS NULL ORDER BY f.id`, module)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tagRecv
	for rows.Next() {
		var id int64
		var snapID, path, lang, content string
		if err := rows.Scan(&id, &snapID, &path, &lang, &content); err != nil {
			return nil, err
		}
		source := sourceOf[snapID]
		if own[id] || source == "" || !codeLangs[lang] || oneOff(path) || nf.Code(nf.SnapshotSource(snapID), path) != "" {
			continue
		}
		for i, l := range strings.Split(content, "\n") {
			if isComment(l) {
				continue
			}
			if m := tagTestAny.FindStringSubmatch(l); m != nil {
				out = append(out, tagRecv{quoted{source: source, path: path, line: i + 1}, m[1] + m[2]})
				break
			}
		}
	}
	return out, rows.Err()
}

// tagSenders are the code files of repositories other than the receiver's
// setting tag on a property (type: 'TAG'), the line of the first.
func (s searcher) tagSenders(ctx context.Context, tag, receiver string, sourceOf map[string]string, nf *filerole.Filter) ([]quoted, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 200`,
		append([]any{ftsQuery([]string{tag})}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []quoted
	for rows.Next() {
		var snapID, path, lang, content string
		if err := rows.Scan(&snapID, &path, &lang, &content); err != nil {
			return nil, err
		}
		source := sourceOf[snapID]
		if source == "" || source == receiver || !codeLangs[lang] || strings.Contains(path, "/submodules/") || oneOff(path) || nf.Code(nf.SnapshotSource(snapID), path) != "" {
			continue
		}
		for i, l := range strings.Split(content, "\n") {
			if isComment(l) || tagTestAny.MatchString(l) {
				continue
			}
			if m := messageTag.FindStringSubmatch(l); m != nil && m[1] == tag {
				out = append(out, quoted{source: source, path: path, line: i + 1})
				break
			}
		}
	}
	return out, rows.Err()
}
