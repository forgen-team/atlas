package ask

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// The code's own Korean (screen texts, comments, messages) ranked against
// the question's: a question says what people see, which the concepts' code
// words (a dictionary, a spelling) reach only in part. BM25 over the two
// letter pieces of the Korean words, so an ending (알림을, 알림이) hides no
// word; k1 and b are the textbook values, tuned to no question set.
const (
	textK1 = 1.2
	textB  = 0.75
)

type textFile struct {
	snapshot, path string
	size           float64 // pieces in the file
	names          float64 // names in the file
}

type textPosting struct {
	file int32
	n    int32
}

// textIndex is the Korean pieces and the code's own names of the code files
// of a snapshot group.
type textIndex struct {
	key    string
	files  []textFile
	pieces textField
	names  textField // the names held by 2..textNameFiles files
}

// textField is one kind of word of the files.
type textField struct {
	files float64 // how many files hold any
	avg   float64 // how many of them a file holds
	posts map[string][]textPosting
}

// add scores the files holding word for a question weighing it w (BM25).
func (f textField) add(score map[int32]float64, word string, w float64, size func(int32) float64) {
	list := f.posts[word]
	w *= f.idf(word)
	for _, po := range list {
		c := float64(po.n)
		score[po.file] += w * c * (textK1 + 1) / (c + textK1*(1-textB+textB*size(po.file)/f.avg))
	}
}

func (f textField) idf(word string) float64 {
	df := float64(len(f.posts[word]))
	return math.Log(1 + (f.files-df+0.5)/(df+0.5))
}

const (
	// textSeeds, textNames, textNameLead: the question's Korean leads to the
	// textSeeds files saying most of it, and the textNames code names those
	// share lead on (weighed textNameLead of the Korean) to the files with
	// little Korean of their own — a server's query, a type (relevance
	// feedback). Chosen on wide/dev, held on the questions set apart: files
	// found with 20 listed 46.7→47.6% and 45→49% (features), 52.3→53.2% and
	// 43→43% (changes) [실측 — 2026-12-21]
	textSeeds    = 5
	textNames    = 30
	textNameLead = 0.3
	// textNameFiles: a name in more files than this tells none apart.
	textNameFiles = 400
)

// textName is a code name long enough to mean one thing.
var textName = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]{3,}`)

// textCache keeps the last group's index: reading every file takes seconds,
// and a group changes only when a repository is collected again.
var textCache struct {
	sync.Mutex
	ix *textIndex
}

// textPieces are the two letter pieces of the Korean words of text.
func textPieces(text string, add func(string)) {
	var last rune
	at := 0
	for i, r := range text {
		if !unicode.Is(unicode.Hangul, r) {
			last = 0
			continue
		}
		if last != 0 {
			add(text[at : i+len(string(r))])
		}
		last, at = r, i
	}
}

func (s searcher) textIndex(ctx context.Context) (*textIndex, error) {
	key := strings.Join(s.snapshots, ",")
	textCache.Lock()
	defer textCache.Unlock()
	if textCache.ix != nil && textCache.ix.key == key {
		return textCache.ix, nil
	}
	ix := &textIndex{key: key, pieces: textField{posts: map[string][]textPosting{}}, names: textField{posts: map[string][]textPosting{}}}
	if len(s.snapshots) > 0 {
		in, args := s.inSnapshots()
		rows, err := s.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
			WHERE `+in+` AND f.excluded_reason IS NULL ORDER BY f.id`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var f textFile
			var content string
			if err := rows.Scan(&f.snapshot, &f.path, &content); err != nil {
				return nil, err
			}
			if !codeExts[strings.ToLower(filepath.Ext(f.path))] || filerole.Noise(filerole.Of(f.path)) {
				continue
			}
			at := int32(len(ix.files))
			n := map[string]int32{}
			textPieces(content, func(p string) { n[p]++; f.size++ })
			ix.pieces.hold(at, n, f.size, 0)
			n = map[string]int32{}
			for _, w := range textName.FindAllString(content, -1) {
				n[strings.ToLower(w)]++
				f.names++
			}
			ix.names.hold(at, n, f.names, textNameFiles+1)
			ix.files = append(ix.files, f)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for w, list := range ix.names.posts {
			if len(list) < 2 || len(list) > textNameFiles {
				delete(ix.names.posts, w)
			}
		}
		ix.pieces.avg /= max(ix.pieces.files, 1)
		ix.names.avg /= max(ix.names.files, 1)
	}
	textCache.ix = ix
	return ix, nil
}

// hold keeps the words of a file (at most limit files a word, 0 all); avg
// sums the sizes until every file is in.
func (f *textField) hold(file int32, words map[string]int32, size float64, limit int) {
	if len(words) == 0 {
		return
	}
	f.files++
	f.avg += size
	for w, c := range words {
		list, ok := f.posts[w]
		if !ok {
			w = strings.Clone(w) // not the whole file's text
		}
		if limit == 0 || len(list) < limit {
			f.posts[w] = append(list, textPosting{file, c})
		}
	}
}

// textHit is a file and how much it says of the question.
type textHit struct {
	file  int32
	score float64
}

// hits orders the scored files keep takes, best first.
func (ix *textIndex) hits(score map[int32]float64, keep func(int32) bool) []textHit {
	out := make([]textHit, 0, len(score))
	for i, v := range score {
		if keep(i) {
			out = append(out, textHit{i, v})
		}
	}
	slices.SortFunc(out, func(a, b textHit) int {
		x, y := ix.files[a.file], ix.files[b.file]
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(x.path, y.path), cmp.Compare(x.snapshot, y.snapshot))
	})
	return out
}

// asked are the question's pieces, once each.
func asked(question string) []string {
	var pieces []string
	seen := map[string]bool{}
	textPieces(question, func(p string) {
		if !seen[p] {
			seen[p] = true
			pieces = append(pieces, p)
		}
	})
	return pieces
}

// rank scores the files saying any of the question's words.
func (ix *textIndex) rank(question string) map[int32]float64 {
	score := map[int32]float64{}
	for _, p := range asked(question) {
		ix.pieces.add(score, p, 1, func(f int32) float64 { return ix.files[f].size })
	}
	return score
}

// named scores the files by the code names the best files share.
func (ix *textIndex) named(best []textHit) map[int32]float64 {
	say := map[int32]float64{}
	for _, h := range best[:min(len(best), textSeeds)] {
		say[h.file] = h.score
	}
	type name struct {
		word string
		w    float64
	}
	var list []name
	for w, posts := range ix.names.posts {
		n, sum := 0, 0.0
		for _, po := range posts {
			if v, ok := say[po.file]; ok {
				n++
				c := float64(po.n)
				sum += v * c / (c + textK1)
			}
		}
		if n > 1 {
			list = append(list, name{w, sum * ix.names.idf(w)})
		}
	}
	slices.SortFunc(list, func(a, b name) int { return cmp.Or(cmp.Compare(b.w, a.w), cmp.Compare(a.word, b.word)) })
	score := map[int32]float64{}
	for _, n := range list[:min(len(list), textNames)] {
		ix.names.add(score, n.word, n.w/list[0].w, func(f int32) float64 { return ix.files[f].names })
	}
	return score
}

// textRank is the files saying the question's words, and those its best
// files' names lead to, as file keys ("<source>:<path>"), best first; score
// is what each says of the question itself (none for a file only led to).
func (s searcher) textRank(ctx context.Context) ([]string, map[string]float64, error) {
	ix, err := s.textIndex(ctx)
	if err != nil {
		return nil, nil, err
	}
	nf, err := filerole.ForContext(ctx, s.db)
	if err != nil {
		return nil, nil, err
	}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, nil, err
	}
	source := map[string]string{}
	for name, id := range snaps {
		source[id] = name
	}
	keep := func(i int32) bool {
		f := ix.files[i]
		return source[f.snapshot] != "" && (nf == nil || nf.Evidence(nf.SnapshotSource(f.snapshot), f.path) == "")
	}
	key := func(i int32) string { return source[ix.files[i].snapshot] + ":" + ix.files[i].path }
	said := ix.hits(ix.rank(s.question), keep)
	if len(said) == 0 {
		return nil, nil, nil
	}
	score := map[string]float64{}
	both := map[int32]float64{}
	for _, h := range said {
		score[key(h.file)] = h.score
		both[h.file] = h.score / said[0].score
	}
	if led := ix.hits(ix.named(said), keep); len(led) > 0 {
		for _, h := range led {
			both[h.file] += textNameLead * h.score / led[0].score
		}
	}
	list := ix.hits(both, keep)
	order := make([]string, len(list))
	for i, h := range list {
		order[i] = key(h.file)
	}
	return order, score, nil
}

const (
	// textFeatureFiles: how many of its files speak for a feature. One file
	// may say the question's words in passing; a feature about them says them
	// in its screen, its form and its server code.
	textFeatureFiles = 3
	// textLead: how much more (BM25 a file) the files of another feature say
	// of the question than the picked start's before that feature leads. A
	// short question ("예약 잡을 때 어떤 값들을 입력해?") says too little for its
	// text to tell features apart, and the names and paths know better: every
	// start the rules had right was within 11; past it none was
	// [실측 — eval/golden 기능 10문항·wide/dev 기능 40문항, 2026-12-21]
	textLead = 12
	// textPlaces: the files listed by name for saying the question's words.
	textPlaces = 20
)

// textOf is the mean score of the textFeatureFiles files saying most.
func textOf(score map[string]float64, files []string) float64 {
	var v []float64
	seen := map[string]bool{}
	for _, f := range files {
		if !seen[f] && score[f] > 0 {
			v = append(v, score[f])
		}
		seen[f] = true
	}
	slices.SortFunc(v, func(a, b float64) int { return cmp.Compare(b, a) })
	sum := 0.0
	for _, x := range v[:min(len(v), textFeatureFiles)] {
		sum += x
	}
	return sum / textFeatureFiles
}

func featureTextFiles(f flow.Feature) []string {
	files := slices.Clone(f.Files)
	for _, j := range f.Journeys {
		files = append(files, j.File)
	}
	for _, j := range f.Logic {
		files = append(files, j.File)
	}
	return files
}

// textLeader is the feature whose files say most of the question, when they
// say textLead more of it than those of the picked start (its feature's or its
// chain's; best nil says nothing).
func textLeader(features []flow.Feature, score map[string]float64, best *traced) (flow.Feature, bool) {
	picked := 0.0
	if best != nil {
		var files []string
		for _, st := range append(append([]flow.Step{}, best.tr.Callers...), best.tr.Steps...) {
			files = append(files, st.Impact)
		}
		picked = textOf(score, files)
	}
	var top flow.Feature
	most := 0.0
	for _, f := range features {
		v := textOf(score, featureTextFiles(f))
		if v > most {
			top, most = f, v
		}
		if best != nil && slices.ContainsFunc(f.Routes, func(r flow.FeatureRoute) bool { return r.Key == best.key }) {
			picked = max(picked, v)
		}
	}
	return top, most-picked >= textLead
}

// textRoutes orders the feature's APIs by what their own files (the
// handler's, the screens') say of the question, then by doing what it asks.
func textRoutes(f flow.Feature, score map[string]float64, want intent) []flow.FeatureRoute {
	own := map[string]float64{}
	for _, r := range f.Routes {
		source, _, _ := strings.Cut(r.Key, ":")
		file, _, _ := strings.Cut(strings.TrimPrefix(r.Target, source+":"), "#")
		files := []string{source + ":" + file}
		for _, j := range f.Journeys {
			if slices.Contains(j.Routes, r.Key) {
				files = append(files, j.File)
			}
		}
		own[r.Key] = max(own[r.Key], textOf(score, files))
	}
	out := slices.Clone(f.Routes)
	slices.SortStableFunc(out, func(a, b flow.FeatureRoute) int {
		return cmp.Or(cmp.Compare(own[b.Key], own[a.Key]), cmp.Compare(want.score(b.Label), want.score(a.Label)))
	})
	return out
}

// textStart is the start point the text leads to (textLeader): the first of
// its feature's APIs (textRoutes) with a chain. nil keeps the picked one.
func (s searcher) textStart(ctx context.Context, features []flow.Feature, score map[string]float64, want intent, best *traced) (*traced, error) {
	top, ok := textLeader(features, score, best)
	if !ok {
		return nil, nil
	}
	mounts, err := flow.RouteMounts(ctx, s.db)
	if err != nil {
		return nil, err
	}
	for _, r := range textRoutes(top, score, want) {
		tr, err := flow.TraceFeature(ctx, s.db, "", r.Key, flowDepth)
		if errors.Is(err, flow.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(tr.Steps) < 2 {
			continue
		}
		source, _, _ := strings.Cut(r.Key, ":")
		out := &traced{key: r.Key, tr: tr, path: mounted(r.Label, mounts[r.Key]), overlap: 1, // it runs through files saying the question's words
			seed: flow.Seed{Kind: flow.SeedAPI, Target: source + ":" + strings.TrimPrefix(r.Target, source+":"), Label: r.Label}}
		if best != nil {
			out.stores, out.bare = best.stores, best.bare // ranked with it (rerankFlow)
		}
		return out, nil
	}
	return nil, nil
}

// textAround lists the files saying most of the question's words the pack
// does not show yet.
func textAround(order []string, snaps map[string]string, known map[string]bool) []FlowPlace {
	var out []FlowPlace
	for _, k := range order[:min(len(order), textPlaces)] {
		source, path, _ := strings.Cut(k, ":")
		if at := snaps[source] + ":" + path; !known[at] {
			known[at] = true
			out = append(out, FlowPlace{Kind: "text", Label: filepath.Base(path), Source: source, Path: path})
		}
	}
	return out
}

// Said is the code of the files saying the question's words (textRank), best
// first, at most textPlaces, skipping those skip names: where a change may
// belong though no import, call or value leads there from its start.
func Said(ctx context.Context, db *sql.DB, workspaceID, question string, skip func(source, path string) bool) ([]evidence.Evidence, error) {
	group, err := cards.CurrentSnapshotGroup(ctx, db)
	if err != nil {
		return nil, err
	}
	concepts, err := ConceptsFor(ctx, db, question)
	if err != nil {
		return nil, err
	}
	s := searcher{db: db, ws: workspaceID, concepts: concepts, snapshots: splitGroup(group), question: question, impact: true}
	order, _, err := s.textRank(ctx)
	if err != nil {
		return nil, err
	}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, err
	}
	ix, err := s.textIndex(ctx)
	if err != nil {
		return nil, err
	}
	weight := map[string]float64{}
	for _, p := range asked(question) {
		weight[p] = ix.pieces.idf(p)
	}
	var out []evidence.Evidence
	for _, k := range order {
		if len(out) >= textPlaces {
			break
		}
		source, path, _ := strings.Cut(k, ":")
		if skip(source, path) {
			continue
		}
		body, err := evidence.FileContent(ctx, db, snaps[source], path)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		start := textWindow(body, weight)
		if start == 0 { // only its names lead here
			start = densestWindow(concepts, body, 1, lineCount(body), textLines)
		}
		ev, ok, err := s.codeSpan(ctx, snaps[source], path, start, start+textLines-1, "")
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, ev)
		}
	}
	return out, nil
}

// textLines is the lines shown of a file saying the question's words.
const textLines = 15

// textWindow is the first line of the textLines lines saying most of the
// weighed pieces, 0 when none says any.
func textWindow(body string, weight map[string]float64) int {
	lines := strings.Split(body, "\n")
	held := map[string]int{}
	sum, most, at := 0.0, 0.0, 0
	for i := range lines {
		textPieces(lines[i], func(p string) {
			if held[p]++; held[p] == 1 {
				sum += weight[p]
			}
		})
		if i >= textLines {
			textPieces(lines[i-textLines], func(p string) {
				if held[p]--; held[p] == 0 {
					sum -= weight[p]
				}
			})
		}
		if sum > most+1e-9 {
			most, at = sum, max(i-textLines+2, 1)
		}
	}
	return at
}
