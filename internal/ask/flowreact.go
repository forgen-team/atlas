package ask

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// Places around a feature's chain the pack lists by name and location only
// (no code): the model reads them as "where else" and "what happens next".
const (
	maxMakers    = 16 // other ways the chain's rows are made
	maxConsumers = 4  // handlers of the messages the chain sends
	maxReactors  = 10 // code reacting to the chain's event after the write
	reactorHops  = 2  // calls followed from a reacting entry into its module
	reactorFan   = 2  // files of its module one reacting file hands on to
	reactorFiles = 6  // files reached that way, past maxReactors
	maxEventKeys = 4  // event keys of one main function looked up
	maxReceivers = 4  // files of other repositories receiving the chain's message
	maxUpdaters  = 2  // declared handlers updating the chain's rows later
	maxOrigins   = 6  // where values the chain reads are computed, and the saves calling them
	maxUpstream  = 12 // where the request comes from when another repository's server code sends it
)

// eventKey is a quoted kebab-case literal ("waiting-created"): the shape of
// the event names code publishes and trigger definitions subscribe to.
var eventKey = regexp.MustCompile("['\"`]([a-z][a-z0-9]*(?:-[a-z0-9]+)+)['\"`]")

// flowAround finds the places around the chain of a feature question: the
// other makers of its rows (flow.Makers) and the code reacting to the events
// its main function publishes. An event key is a literal of the main
// function that a trigger definition (a yaml file of any repository) names;
// the reacting code is the files quoting it, and the files their entries
// hand it on to.
func (s searcher) flowAround(ctx context.Context, tr flow.Trace, snaps map[string]string) ([]flow.Place, []flow.Place, []flow.Place, error) {
	// one-off scripts and data migrations are not ways the app makes it
	makers, err := flow.Makers(ctx, s.db, tr, maxMakers, oneOff)
	if err != nil {
		return nil, nil, nil, err
	}
	reactors, err := s.reactors(ctx, tr, snaps)
	if err != nil {
		return nil, nil, nil, err
	}
	// the handlers receiving the messages the chain puts on a queue first
	consumers, err := flow.Consumers(ctx, s.db, tr, maxConsumers*16)
	if err != nil {
		return nil, nil, nil, err
	}
	consumers = s.namedFirst(consumers, maxConsumers)
	// then the other apps receiving the realtime message it sends
	receivers, err := s.receivers(ctx, tr, snaps)
	if err != nil {
		return nil, nil, nil, err
	}
	// a maker the event leads to is listed once, as a maker
	have := map[string]bool{}
	for _, p := range makers {
		have[p.Source+":"+p.Path] = true
	}
	// then the handlers changing the rows later (a delivery result callback)
	updaters, err := flow.Updaters(ctx, s.db, tr, maxUpdaters, have)
	if err != nil {
		return nil, nil, nil, err
	}
	reactors = append(append(append(consumers, receivers...), updaters...), reactors...)
	out := reactors[:0]
	for _, p := range reactors {
		if !have[p.Source+":"+p.Path] {
			out = append(out, p)
		}
	}
	// where the values the chain reads are computed (not the chain's own
	// files nor tests or one-off scripts), each listed once
	origins, err := flow.Origins(ctx, s.db, tr, maxOrigins, func(p string) bool { return oneOff(p) || filerole.Noise(filerole.Of(p)) })
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range append(append([]flow.Place{}, makers...), out...) {
		have[p.Source+":"+p.Path+":"+p.Label] = true
	}
	kept := origins[:0]
	for _, p := range origins {
		if !have[p.Source+":"+p.Path+":"+p.Label] {
			kept = append(kept, p)
		}
	}
	return makers, out, kept, nil
}

// namedFirst keeps limit places, those saying more words of the question
// first (in their event, path, or the functions they hand on to: 수리 →
// 수리이력생성), the rest in their order.
func (s searcher) namedFirst(places []flow.Place, limit int) []flow.Place {
	var words []string
	for _, t := range s.allTerms() {
		if t = strings.ToLower(t); utf8.RuneCountInString(t) >= 2 && (asciiLower(t) == "" || len(t) >= 4) {
			words = append(words, t)
		}
	}
	says := func(p flow.Place) int {
		text := strings.ToLower(p.Via + " " + p.Path)
		for _, h := range p.Through {
			text += " " + strings.ToLower(h.Label+" "+h.Path)
		}
		n := 0
		for _, w := range words {
			if strings.Contains(text, w) {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(places, func(a, b flow.Place) int { return says(b) - says(a) })
	return places[:min(len(places), limit)]
}

func (s searcher) reactors(ctx context.Context, tr flow.Trace, snaps map[string]string) ([]flow.Place, error) {
	main := chainMainStep(tr)
	if main == nil {
		return nil, nil
	}
	snap := snaps[main.Source]
	path, lineText, _ := strings.Cut(main.Sub, ":")
	line, _ := strconv.Atoi(lineText)
	if snap == "" || line == 0 {
		return nil, nil
	}
	keys, err := s.eventKeys(ctx, snap, path, line)
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	keys = ownEvents(keys, tr.Key)
	nf, err := filerole.LoadFilter(ctx, s.db)
	if err != nil {
		return nil, err
	}
	onChain := map[string]bool{}
	for _, st := range append(append([]flow.Step{}, tr.Callers...), tr.Steps...) {
		if st.Impact != "" {
			onChain[st.Impact] = true
		}
	}
	sourceOf := map[string]string{}
	for name, id := range snaps {
		sourceOf[id] = name
	}
	type hit struct {
		p    flow.Place
		yaml bool
		rank int // 0 another repository, 1 the chain's
	}
	var hits []hit
	seen := map[string]bool{}
	for _, key := range keys {
		found, err := s.quoting(ctx, key, sourceOf, nf)
		if err != nil {
			return nil, err
		}
		subscribed := false
		for _, f := range found {
			if f.yaml {
				subscribed = true
			}
		}
		if !subscribed {
			continue // a literal no trigger definition names is not an event
		}
		for _, f := range found {
			k := f.source + ":" + f.path
			if seen[k] || onChain[k] {
				continue
			}
			seen[k] = true
			rank := 0
			if f.source == main.Source {
				rank = 1
			}
			hits = append(hits, hit{p: flow.Place{Label: fileBase(f.path), Source: f.source, Path: f.path, Line: f.line, Via: key}, yaml: f.yaml, rank: rank})
		}
	}
	// trigger definitions first, then the code of other repositories
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].yaml != hits[j].yaml {
			return hits[i].yaml
		}
		return hits[i].rank < hits[j].rank
	})
	var out []flow.Place
	for _, h := range hits {
		if len(out) >= maxReactors {
			break
		}
		out = append(out, h.p)
	}
	// where the reacting entries hand the event on, inside their own module
	// (index.ts → appointmentService.ts → contactService.ts)
	for _, h := range hits {
		if h.yaml || len(out) >= maxReactors+reactorFiles {
			continue
		}
		level := []flow.Place{h.p}
		for hop := 0; hop < reactorHops && len(level) > 0; hop++ {
			var next []flow.Place
			for _, from := range level {
				callees, err := flow.FileCallees(ctx, s.db, from.Source+":"+from.Path, reactorFan)
				if err != nil {
					return nil, err
				}
				for _, p := range callees {
					k := p.Source + ":" + p.Path
					if seen[k] || onChain[k] || nf.Code(nf.SourceID(p.Source), p.Path) != "" || len(out) >= maxReactors+reactorFiles {
						continue
					}
					seen[k] = true
					p.Via = h.p.Via
					out = append(out, p)
					next = append(next, p)
				}
			}
			level = next
		}
	}
	return out, nil
}

// chainMainStep is the main function of a route's trace (flow.MainStep),
// none without a handler.
func chainMainStep(tr flow.Trace) *flow.Step {
	if i := flow.MainStep(tr); i >= 0 && slices.ContainsFunc(tr.Steps, func(st flow.Step) bool { return st.Kind == "handler" }) {
		return &tr.Steps[i]
	}
	return nil
}

// mainLines are the code lines of the function at path:line, comments left out.
func (s searcher) mainLines(ctx context.Context, snap, path string, line int) ([]string, error) {
	sym, err := evidence.SymbolAt(ctx, s.db, snap, path, line)
	if errors.Is(err, evidence.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	content, err := evidence.FileContent(ctx, s.db, snap, path)
	if errors.Is(err, evidence.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(content, "\n")
	start, end := max(sym.StartLine, 1), min(sym.EndLine, len(lines))
	var out []string
	for _, l := range lines[min(start-1, end):end] {
		if !isComment(l) {
			out = append(out, l)
		}
	}
	return out, nil
}

// eventKeys are the event-shaped literals of the function at path:line, in
// order of first use.
func (s searcher) eventKeys(ctx context.Context, snap, path string, line int) ([]string, error) {
	lines, err := s.mainLines(ctx, snap, path, line)
	if err != nil {
		return nil, err
	}
	return literals(eventKey, lines), nil
}

// literals are re's first groups in lines, in order of first use (maxEventKeys).
func literals(re *regexp.Regexp, lines []string) []string {
	var keys []string
	seen := map[string]bool{}
	for _, l := range lines {
		for _, m := range re.FindAllStringSubmatch(l, -1) {
			if !seen[m[1]] && len(keys) < maxEventKeys {
				seen[m[1]] = true
				keys = append(keys, m[1])
			}
		}
	}
	return keys
}

// A realtime message breaks the call graph as a queue does: the main
// function sets a constant-shaped tag on the message it sends (type:
// 'ACTION_WAITING'), and the app receiving it, in another repository, tells
// the messages apart by testing that tag (=== 'ACTION_WAITING', case
// 'ACTION_WAITING':). No call or import ties them; the tag does.

// messageTag is a property set to an upper snake literal of two words or more.
var messageTag = regexp.MustCompile("[\\p{L}_$][\\p{L}\\p{N}_$]*\\??\\s*:\\s*['\"`]([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)['\"`]")

// receivers are the code files of other repositories testing a tag the
// chain's main function sets, the main function's message tags in order.
func (s searcher) receivers(ctx context.Context, tr flow.Trace, snaps map[string]string) ([]flow.Place, error) {
	main := chainMainStep(tr)
	if main == nil {
		return nil, nil
	}
	snap := snaps[main.Source]
	path, lineText, _ := strings.Cut(main.Sub, ":")
	line, _ := strconv.Atoi(lineText)
	if snap == "" || line == 0 {
		return nil, nil
	}
	lines, err := s.mainLines(ctx, snap, path, line)
	if err != nil {
		return nil, err
	}
	tags := literals(messageTag, lines)
	if len(tags) == 0 {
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
	var out []flow.Place
	seen := map[string]bool{}
	for _, tag := range tags {
		found, err := s.testing(ctx, tag, sourceOf, nf)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			k := f.source + ":" + f.path
			if f.source == main.Source || seen[k] || len(out) >= maxReceivers {
				continue
			}
			seen[k] = true
			out = append(out, flow.Place{Label: fileBase(f.path), Source: f.source, Path: f.path, Line: f.line, Via: tag})
		}
	}
	return out, nil
}

// tagTest is a line comparing a value with tag (=== 'TAG', 'TAG' != x, case 'TAG').
func tagTest(tag string) *regexp.Regexp {
	q := regexp.QuoteMeta(tag)
	return regexp.MustCompile("(?:[=!]==?|\\bcase)\\s*['\"`]" + q + "['\"`]|['\"`]" + q + "['\"`]\\s*[=!]==?")
}

// testing lists the code files of the pack's snapshots comparing a value
// with tag (=== 'TAG', 'TAG' !== x, case 'TAG':) outside comments, the line
// of the first test. Shared packages' copies (submodules), one-off scripts
// and noise (tests) are left out.
func (s searcher) testing(ctx context.Context, tag string, sourceOf map[string]string, nf *filerole.Filter) ([]quoted, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 200`,
		append([]any{ftsQuery([]string{tag})}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	test := tagTest(tag)
	var out []quoted
	for rows.Next() {
		var snapID, path, lang, content string
		if err := rows.Scan(&snapID, &path, &lang, &content); err != nil {
			return nil, err
		}
		source := sourceOf[snapID]
		if source == "" || !codeLangs[lang] || strings.Contains(path, "/submodules/") || oneOff(path) || nf.Code(nf.SnapshotSource(snapID), path) != "" {
			continue
		}
		for i, l := range strings.Split(content, "\n") {
			if !isComment(l) && test.MatchString(l) {
				out = append(out, quoted{source: source, path: path, line: i + 1})
				break
			}
		}
	}
	return out, rows.Err()
}

type quoted struct {
	source, path string
	line         int
	yaml         bool
}

// quoting lists the code and yaml files of the pack's snapshots quoting key
// exactly (in quotes, or as a yaml list item or value) outside comments.
// Copies of a shared package (submodules) and noise (tests) are left out.
func (s searcher) quoting(ctx context.Context, key string, sourceOf map[string]string, nf *filerole.Filter) ([]quoted, error) {
	snap, args := s.inSnapshots()
	rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(f.lang, ''), b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND `+snap+` AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 200`,
		append([]any{ftsQuery([]string{key})}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	exact := regexp.MustCompile("(['\"`])" + regexp.QuoteMeta(key) + "(['\"`])|^\\s*-\\s*" + regexp.QuoteMeta(key) + "\\s*$|:\\s*" + regexp.QuoteMeta(key) + "\\s*$")
	var out []quoted
	for rows.Next() {
		var snapID, path, lang, content string
		if err := rows.Scan(&snapID, &path, &lang, &content); err != nil {
			return nil, err
		}
		yaml := lang == "yaml"
		source := sourceOf[snapID]
		if source == "" || (!yaml && !codeLangs[lang]) || strings.Contains(path, "/submodules/") || oneOff(path) || nf.Code(nf.SnapshotSource(snapID), path) != "" {
			continue
		}
		for i, l := range strings.Split(content, "\n") {
			if !isComment(l) && exact.MatchString(l) && !literalUnion.MatchString(l) {
				out = append(out, quoted{source: source, path: path, line: i + 1, yaml: yaml})
				break
			}
		}
	}
	return out, rows.Err()
}

// literalUnion is a line declaring a type of literals ("| 'a-b' | 'c-d'"): naming
// the event, not reacting to it.
var literalUnion = regexp.MustCompile("\\|\\s*['\"`][a-z0-9-]+['\"`]|['\"`][a-z0-9-]+['\"`]\\s*\\|")

// ownEvents keeps the keys sharing a word with the route's path (the event
// of the thing the API makes: "waiting-created" for POST /waiting), or the
// first key when none does.
func ownEvents(keys []string, routeKey string) []string {
	_, label, _ := strings.Cut(routeKey, ":")
	_, path, _ := strings.Cut(label, " ")
	words := map[string]bool{}
	for _, seg := range strings.FieldsFunc(strings.ToLower(path), func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		if len(seg) >= 3 {
			words[seg] = true
			words[strings.TrimSuffix(seg, "s")] = true
		}
	}
	var out []string
	for _, k := range keys {
		for _, w := range strings.Split(k, "-") {
			if words[w] {
				out = append(out, k)
				break
			}
		}
	}
	if len(out) == 0 {
		return keys[:min(len(keys), 1)]
	}
	return out
}

// isComment: a line that is only a comment (//, #, *, /*).
func isComment(l string) bool {
	t := strings.TrimSpace(l)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*")
}

func fileBase(p string) string {
	return p[strings.LastIndex(p, "/")+1:]
}
