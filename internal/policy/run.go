package policy

import (
	"context"
	"database/sql"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/parse"
)

// Options bound how many cards one run makes.
type Options struct {
	CardLimit        int // policy cards for the top candidates (default 200)
	TermLimit        int // term cards (default 50)
	QuestionLimit    int // comment question cards (default 100)
	DocQuestionLimit int // "구현 확인 안 됨" question cards (default 30)
	DocCheckLimit    int // policy candidates checked against documents every run (default 500)
}

func (o Options) withDefaults() Options {
	def := func(v, d int) int {
		if v <= 0 {
			return d
		}
		return v
	}
	return Options{CardLimit: def(o.CardLimit, 200), TermLimit: def(o.TermLimit, 50), QuestionLimit: def(o.QuestionLimit, 100),
		DocQuestionLimit: def(o.DocQuestionLimit, 30), DocCheckLimit: def(o.DocCheckLimit, 500)}
}

// Result is what a policy run reports.
type Result struct {
	Snapshots  int            `json:"snapshots"`
	Files      int            `json:"files"`
	Signals    map[string]int `json:"signals"` // kept, by kind
	Noise      map[string]int `json:"noise"`   // dropped, by rule id
	Comments   int            `json:"comments"`
	ParseFails int            `json:"parseFails"` // files the parser could not read (skipped)
	Candidates int            `json:"candidates"`
	Changes    Changes        `json:"changes"`
	Terms      int            `json:"terms"`
	DocRules   int            `json:"docRules"` // document rule questions (value not seen with its topic in code)
	// DocRuleGrades: document rules by code match (strong · weak · none).
	DocRuleGrades map[string]int `json:"docRuleGrades"`
	Cards         CardCounts     `json:"cards"`
	// RuleAreas: policy cards given the area of their code evidence (cards.LinkAreas).
	RuleAreas cards.AreaLinks `json:"ruleAreas"`
	Docs      struct {
		Matches   int `json:"matches"`
		Conflicts int `json:"conflicts"`
		// WordOnly: document lines that shared a term only (not counted as conflicts).
		WordOnly int `json:"wordOnly"`
	} `json:"docs"`
	ParseMS    int64 `json:"parseMs"`
	DurationMS int64 `json:"durationMs"`
}

// CardCounts are the cards a run made, by kind and by grade.
type CardCounts struct {
	ByKind  map[string]int `json:"byKind"`
	ByGrade map[string]int `json:"byGrade"`
	Skipped int            `json:"skipped"` // no template sentence verified
	// NotRule: candidates that state no rule (a value alone, a label branch) — no card (ruleShaped).
	NotRule int `json:"notRule"`
	// Retired: untouched cards of such candidates made by an earlier run, archived this run.
	Retired int `json:"retired"`
	// Components: cards linked to (or moved to) their component this run.
	Components int `json:"components"`
	// RuleLinks: document rules linked to the policy card stating them this run.
	RuleLinks int `json:"ruleLinks"`
	// WordOnly: value claims of earlier cards taken off this run because their
	// document line shares the term only (not a conflict, dropWordOnlyClaims).
	WordOnly int `json:"wordOnly"`
}

var (
	poolOnce sync.Once
	pool     *parse.Pool
	poolErr  error
)

// maxWorkers caps the parallel parses: each worker holds a wasm instance
// grown to the largest file it parsed and the trees and tokens of the file
// in hand, so memory grows with the worker count — on a many-core host the
// job ran out of a 512MB container while more workers barely shortened it.
const maxWorkers = 4

// workers is half the CPUs the process may use (GOMAXPROCS follows the
// container's CPU limit), 2 to maxWorkers.
func workers() int { return min(maxWorkers, max(2, runtime.GOMAXPROCS(0)/2)) }

func sharedPool() (*parse.Pool, error) {
	poolOnce.Do(func() { pool, poolErr = parse.NewPool(workers()) })
	return pool, poolErr
}

// Run extracts the policy candidates of the workspace's latest snapshots,
// stores them (idempotent) and makes the cards of the top ones.
func Run(ctx context.Context, db *sql.DB, workspaceID string, opt Options) (Result, error) {
	started := time.Now()
	opt = opt.withDefaults()
	res := Result{Signals: map[string]int{}, Noise: map[string]int{}}
	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		return res, err
	}
	res.Snapshots = len(snaps)
	sc, err := scanAll(ctx, db, snaps, &res)
	if err != nil {
		return res, err
	}
	if sc.lang, err = outlang.Load(ctx, db); err != nil {
		return res, err
	}
	res.ParseMS = time.Since(started).Milliseconds()
	group, err := cards.CurrentSnapshotGroup(ctx, db)
	if err != nil {
		return res, err
	}
	policies := sc.candidates()
	res.Candidates = len(policies)
	if n := looseTests(sc.signals, policies); n > 0 {
		res.Noise["test_only"] = n
	}
	doc := newCorpus(db, snaps)
	terms, rules, err := sc.readDocs(ctx, db, doc, opt)
	if err != nil {
		return res, err
	}
	sd := buildSide(sc, policies, terms, rules)
	if err := checkDocs(ctx, doc, policies, sd.ruleHits, opt); err != nil {
		return res, err
	}
	if res.Changes, err = persist(ctx, db, workspaceID, group, KindPolicy, policies); err != nil {
		return res, err
	}
	res.Terms = len(terms)
	if err := makeCards(ctx, db, workspaceID, group, doc, sc, policies, sd, opt, &res); err != nil {
		return res, err
	}
	if res.RuleAreas, err = cards.LinkAreas(ctx, db); err != nil {
		return res, err
	}
	res.DurationMS = time.Since(started).Milliseconds()
	return res, nil
}

// scanned is everything the code pass found.
type scanned struct {
	signals  []Signal
	comments []Comment
	tested   map[string]bool // source|codeStem of test files
	churn    map[string]int  // sourceID:path
	sourceID map[string]string
	written  map[string]bool  // source|store key named outside reads (scan_store.go)
	symIDs   map[string]int64 // source|symbol_path
	docs     map[string][]fileRow
	texts    []*snapText  // word index of each snapshot's code text (docmatch_text.go)
	lang     outlang.Lang // output language of titles and claims (Run reads the workspace's)
}

// scanAll parses every code file of the snapshots and keeps the non-noise signals.
func scanAll(ctx context.Context, db *sql.DB, snaps []snap, res *Result) (*scanned, error) {
	p, err := sharedPool()
	if err != nil {
		return nil, err
	}
	churn, err := loadChurn(ctx, db)
	if err != nil {
		return nil, err
	}
	sc := &scanned{tested: map[string]bool{}, churn: churn, sourceID: map[string]string{}, written: map[string]bool{}, symIDs: map[string]int64{}, docs: map[string][]fileRow{}}
	kept := map[string]*snapText{}
	for _, s := range snaps {
		if err := sc.scanSnapshot(ctx, db, p, s, res); err != nil {
			return nil, err
		}
		kept[s.id] = sc.texts[len(sc.texts)-1]
	}
	if err := p.Release(); err != nil {
		return nil, err
	}
	keepTexts(kept)
	markUnwritten(sc.signals, sc.written)
	return sc, nil
}

func (sc *scanned) scanSnapshot(ctx context.Context, db *sql.DB, p *parse.Pool, s snap, res *Result) error {
	code, docs, err := listFiles(ctx, db, s.id)
	if err != nil {
		return err
	}
	sc.docs[s.id], sc.sourceID[s.source] = docs, s.sourceID
	syms, err := loadSymbols(ctx, db, s.id)
	if err != nil {
		return err
	}
	for _, f := range code {
		if filerole.IsTest(f.path) {
			sc.tested[s.source+"|"+testStem(f.path)] = true
		}
	}
	res.Files += len(code)
	text := cachedText(s.id)
	var tb *textBuilder
	if text == nil {
		tb = newTextBuilder()
	}
	for i := 0; i < len(code); i += 256 {
		part := code[i:min(i+256, len(code))]
		contents, err := readContents(ctx, db, part)
		if err != nil {
			return err
		}
		scans, failed, err := scanBatch(ctx, p, part, contents)
		if err != nil {
			return err
		}
		res.ParseFails += failed
		for _, fs := range scans {
			sc.keep(s, syms, fs, res)
		}
		if tb != nil {
			tb.addBatch(s.source, part, contents)
		}
	}
	if tb != nil {
		text = tb.done()
	}
	sc.texts = append(sc.texts, text)
	return nil
}

// scanBatch parses files in parallel; a file the parser fails on is
// skipped and counted (extract already lists it under unseen).
func scanBatch(ctx context.Context, p *parse.Pool, part []fileRow, contents map[string]string) ([]fileScan, int, error) {
	out := make([]fileScan, len(part))
	errs := make([]error, len(part))
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers())
	for j, f := range part {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[j], errs[j] = scanFile(ctx, p, f.path, []byte(contents[f.hash]))
		}()
	}
	wg.Wait()
	failed := 0
	for j, err := range errs {
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		out[j] = fileScan{}
		failed++
	}
	return out, failed, nil
}

// keep fills source / symbol of a file's findings and drops noise.
func (sc *scanned) keep(s snap, syms symbolIndex, fs fileScan, res *Result) {
	for _, sig := range fs.signals {
		sig.Source, sig.SnapshotID = s.source, s.id
		if sym, ok := syms.at(sig.Path, sig.End); ok { // End: Start may be the comment above
			sig.Symbol = sym.path
			sc.symIDs[s.source+"|"+sym.path] = sym.id
		}
		if rule := noiseOf(&sig); rule != "" {
			res.Noise[rule]++
			continue
		}
		res.Signals[sig.Kind]++
		sc.signals = append(sc.signals, sig)
	}
	for _, k := range fs.keys {
		sc.written[s.source+"|"+k] = true
	}
	for _, c := range fs.comments {
		if commentNoise(c) {
			continue
		}
		c.Source, c.SnapshotID = s.source, s.id
		if sym, ok := syms.at(c.Path, c.Line); ok {
			c.Symbol = sym.path
		}
		res.Comments++
		sc.comments = append(sc.comments, c)
	}
}

// candidates groups and scores the kept signals, best first.
func (sc *scanned) candidates() []*Candidate {
	out := groupSignals(sc.signals, sc.lang)
	for _, c := range out {
		c.SymbolID = sc.symIDs[c.Source+"|"+c.Symbol]
		score(c, sc.tested[c.Source+"|"+codeStem(c.Path)], sc.churn[sc.sourceID[c.Source]+":"+c.Path])
	}
	sortByScore(out)
	scoreRepeats(out)
	sortByScore(out)
	return out
}

// looseTests counts the test names no rule took (no candidate of their own).
func looseTests(sigs []Signal, cands []*Candidate) int {
	n := 0
	for _, s := range sigs {
		if s.Kind == SigTest {
			n++
		}
	}
	for _, c := range cands {
		for _, s := range c.Signals {
			if s.Kind == SigTest {
				n--
			}
		}
	}
	return n
}

func sortByScore(list []*Candidate) {
	sort.SliceStable(list, func(a, b int) bool {
		if list[a].Score != list[b].Score {
			return list[a].Score > list[b].Score
		}
		return list[a].Key < list[b].Key
	})
}

// checkDocs runs the document check (§5.6) of the best candidates every run,
// so a ticket written after a card was made still backs it; the strong
// document rules a candidate states (ruleHits) are part of it.
func checkDocs(ctx context.Context, doc *corpus, policies []*Candidate, ruleHits map[*Candidate][]DocHit, opt Options) error {
	pool := policies[:min(max(opt.DocCheckLimit, opt.CardLimit), len(policies))]
	b := newBacker(doc, pool)
	for _, c := range pool {
		if err := matchDocs(ctx, doc, c); err != nil {
			return err
		}
		if err := b.keepSpecific(ctx, c); err != nil {
			return err
		}
		if err := b.back(ctx, c); err != nil {
			return err
		}
		c.Docs.Matches = append(c.Docs.Matches, ruleHits[c]...)
		scoreDocs(c)
	}
	sortByScore(policies)
	return nil
}
