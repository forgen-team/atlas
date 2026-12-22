package narrate

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/secrets"
)

// Automatic journey narration (atlas.md §3-7-5 "맥(S)에서 수집 뒤 바뀐
// 여정만 다시 생성"): after a collection the standalone app narrates the
// journeys that have no narration, whose input changed or whose last try
// failed, up to egress.Settings.JourneyAuto() per run, the journeys that
// pass through more APIs and tables first. A journey that failed
// egress.Settings.JourneyRetry() times in a row at the same input is left
// out until that input changes ([설명 만들기] still sends it). A screen-logic
// journey (flow.JourneyStart.Host, no API) is narrated only by [설명 만들기];
// once it has a narration it is kept up to date like the others. It runs as a job chained after
// the extract jobs like the policy job, and never on a copy received from
// the Mac (Witems).

// JourneyJobKind is the jobs.kind of an automatic journey narration run.
const JourneyJobKind = "journey-narrate"

// JourneyJobInput is the input of a journey narration job.
type JourneyJobInput struct {
	WorkspaceID string `json:"workspaceId"`
	// Limit caps the run: 0 is egress.Settings.JourneyAuto() (after a
	// collection), LimitAll every pending journey (atlas narrate --journeys).
	Limit int `json:"limit,omitempty"`
}

// LimitAll as JourneyJobInput.Limit narrates every pending journey.
const LimitAll = -1

// Reasons an automatic run sends nothing.
const (
	AutoSkipCopy    = "copy"     // a copy received from the Mac (Witems)
	AutoSkipOff     = "disabled" // provider none or the L9 point off
	AutoSkipConsent = "consent"  // no valid consent for the provider
)

// JourneyAutoResult is what one automatic run did.
type JourneyAutoResult struct {
	Skipped  string   `json:"skipped,omitempty"` // AutoSkip*: nothing was sent
	Journeys int      `json:"journeys"`
	Pending  int      `json:"pending"` // without a narration, stale or failed
	Limit    int      `json:"limit"`
	Blocked  int      `json:"blocked"` // failed JourneyRetry() times at the same input: skipped
	Tried    int      `json:"tried"`
	Done     int      `json:"done"`
	Failed   int      `json:"failed"`
	Stopped  string   `json:"stopped,omitempty"` // provider refusal that ended the run (budget, consent …)
	Errors   []string `json:"errors,omitempty"`
}

// autoSkip is why automatic journey narration must not run here ("" = it may).
func autoSkip(ctx context.Context, db *sql.DB) (string, error) {
	return autoSkipAt(ctx, db, JourneyLLMPoint)
}

// AutoSkipAt is why an automatic run of point p must not send here ("" = it
// may): a copy received from the Mac, the point off (or provider none), or no
// valid consent. Other packages' background narration asks it before queueing.
func AutoSkipAt(ctx context.Context, db *sql.DB, p llm.Point) (string, error) {
	return autoSkipAt(ctx, db, p)
}

// autoSkipAt is why an automatic run of the point must not send here ("" = it may).
func autoSkipAt(ctx context.Context, db *sql.DB, p llm.Point) (string, error) {
	full, err := fullcopy.IsFull(ctx, db)
	if err != nil || full {
		return AutoSkipCopy, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return "", err
	}
	if !s.Enabled(p) {
		return AutoSkipOff, nil
	}
	c, err := egress.LoadConsent(ctx, db)
	if err != nil {
		return "", err
	}
	if !c.Valid(s) {
		return AutoSkipConsent, nil
	}
	return "", nil
}

// AutoNarrate reports whether journeys without a narration will get one in
// the background: on the standalone app when the L9 point is on with a valid
// consent; on a copy when the Mac had a consent and the copy's L9 switch (the
// Mac's) is on. The list shows "설명 준비 중" only then.
func AutoNarrate(ctx context.Context, db *sql.DB) (bool, error) {
	full, err := fullcopy.IsFull(ctx, db)
	if err != nil {
		return false, err
	}
	if !full {
		why, err := autoSkip(ctx, db)
		return why == "", err
	}
	mac, err := fullcopy.MacConsent(ctx, db)
	if err != nil || !mac {
		return false, err
	}
	s, err := egress.Load(ctx, db)
	return s.Points[JourneyLLMPoint].Enabled && !s.EnvOff(JourneyLLMPoint), err
}

// autoCandidate is a journey automatic narration may send.
type autoCandidate struct {
	flow  flow.JourneyFlow
	in    *journeyInput
	hash  string
	row   *journeyRow
	retry bool // its last try at this very input failed: after the others
	reach int  // route and table steps of its trace
}

// reach counts the API and table steps of a trace (repeats not counted).
func reach(tr flow.Trace) int {
	n := 0
	for _, s := range tr.Steps {
		if !s.Repeat && (s.Kind == "route" || s.Kind == "table") {
			n++
		}
	}
	return n
}

// autoCandidates hashes every journey and keeps those to narrate, in order:
// new or changed input first, then a failed try at the same input (fewer
// than retries in a row; the others are counted as blocked); within each,
// more route and table steps first, then list order.
func autoCandidates(ctx context.Context, db *sql.DB, model string, retries int) (all, blocked int, out []autoCandidate, err error) {
	flows, err := flow.JourneyFlows(ctx, db)
	if err != nil {
		return 0, 0, nil, err
	}
	rows, err := loadJourneyRows(ctx, db, "")
	if err != nil {
		return 0, 0, nil, err
	}
	for _, jf := range flows {
		if jf.Start.Host != "" && !rows[jf.Start.ID].shown() {
			continue // screen logic without an API: narrated only when asked
		}
		in, err := buildJourneyInput(ctx, db, jf)
		if err != nil {
			return 0, 0, nil, err
		}
		c := autoCandidate{flow: jf, in: in, hash: in.hash(model), row: rows[jf.Start.ID], reach: reach(jf.Trace)}
		if c.row != nil && c.row.Hash == c.hash {
			if !c.row.Failed {
				continue // same input, narrated
			}
			if c.row.Fails >= retries {
				blocked++
				continue // same input failed too often: wait for it to change
			}
			c.retry = true
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b autoCandidate) int {
		return cmp.Or(cmp.Compare(boolInt(a.retry), boolInt(b.retry)), cmp.Compare(b.reach, a.reach))
	})
	return len(flows), blocked, out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// stopsRun: provider refusals that would refuse every other journey too.
// The run ends without an error (no job retry); the next collection tries again.
func stopsRun(err error) bool {
	return errors.Is(err, llm.ErrDisabled) || errors.Is(err, egress.ErrConsentRequired) || errors.Is(err, llm.ErrBudget)
}

// AutoNarrateJourneys runs one automatic narration over the workspace. A
// journey whose answer fails the check is stored as a failed try and tried
// again next run, after the others; a provider failure (unavailable …)
// returns the error so the job is retried (journeys done stay done).
// limit is JourneyJobInput.Limit.
func AutoNarrateJourneys(ctx context.Context, db *sql.DB, client *egress.Client, limit int) (JourneyAutoResult, error) {
	res := JourneyAutoResult{Errors: []string{}}
	why, err := autoSkip(ctx, db)
	if err != nil || why != "" {
		res.Skipped = why
		return res, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return res, err
	}
	model := s.Model(JourneyLLMPoint)
	all, blocked, cands, err := autoCandidates(ctx, db, model, s.JourneyRetry())
	if err != nil {
		return res, err
	}
	res.Journeys, res.Pending, res.Limit, res.Blocked = all, len(cands), s.JourneyAuto(), blocked
	switch {
	case limit == LimitAll:
		res.Limit = len(cands)
	case limit > 0:
		res.Limit = limit
	}
	// journeyWorkers journeys are narrated at once; a stopping refusal or a
	// provider failure ends the run after the ones in flight.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		failErr error
	)
	sem := make(chan struct{}, journeyWorkers)
	for _, c := range cands[:min(len(cands), res.Limit)] {
		mu.Lock()
		over := res.Stopped != "" || failErr != nil
		mu.Unlock()
		if over {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			_, err := c.in.narrate(ctx, db, client, c.flow.Start.ID, model, c.hash, c.row)
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() != nil && err != nil {
				return // cancelled after another journey ended the run
			}
			res.Tried++
			switch {
			case err == nil:
				res.Done++
			case errors.Is(err, ErrNoSteps) || errors.Is(err, errSchema):
				res.Failed++
				if len(res.Errors) < 10 {
					res.Errors = append(res.Errors, c.flow.Start.ID+": "+err.Error())
				}
			case stopsRun(err):
				res.Stopped = err.Error()
				cancel()
			default:
				failErr = fmt.Errorf("journey %s: %w", c.flow.Start.ID, err)
				cancel()
			}
		}()
	}
	wg.Wait()
	if failErr != nil {
		return res, failErr
	}
	return res, nil
}

// journeyWorkers is how many journeys one run narrates at once [추정 — 한 개 약 20초, 1,200개 대기를 몇 시간 안에].
const journeyWorkers = 4

// JourneyJobHandler runs journey narration jobs; the jobs.Follow rules start
// them only once no extract, graph or policy job of the workspace is queued
// or running (the journeys and their cards are then current). store
// resolves stored API keys (nil = env only).
func JourneyJobHandler(store *secrets.Store) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in JourneyJobInput
		if len(job.Input) > 0 {
			if err := json.Unmarshal(job.Input, &in); err != nil {
				return nil, fmt.Errorf("journey job input: %w", err)
			}
		}
		res, err := AutoNarrateJourneys(ctx, db, egress.New(db, store), in.Limit)
		if err == nil {
			logAuto(job.WorkspaceID, res)
		}
		return res, err
	}
}

func logAuto(ws string, r JourneyAutoResult) {
	switch {
	case r.Skipped != "":
		log.Printf("narrate: journeys of %s not narrated (%s)", ws, r.Skipped)
	case r.Stopped != "":
		log.Printf("narrate: journeys of %s stopped after %d of %d: %s", ws, r.Done, r.Pending, r.Stopped)
	default:
		log.Printf("narrate: journeys of %s — %d done, %d failed, %d pending (limit %d), %d skipped after repeated failures", ws, r.Done, r.Failed, r.Pending, r.Limit, r.Blocked)
	}
}

// QueueJourneys adds a journey narration job for the workspace unless one
// is already queued there or narration would not run (a copy, AI off, no
// consent: logged, nothing queued). It writes the jobs row directly so the
// extract job can chain it without a jobs.Runner.
func QueueJourneys(ctx context.Context, db *sql.DB, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	why, err := autoSkip(ctx, db)
	if err != nil {
		return err
	}
	if why != "" {
		// a copy and "AI is off" are the normal states: no line on every collection (oss-r5 S5)
		if why != AutoSkipCopy && why != AutoSkipOff {
			log.Printf("narrate: journeys of %s are not narrated after collection (%s)", workspaceID, why)
		}
		return nil
	}
	_, err = jobs.Queue(ctx, db, JourneyJobKind, workspaceID, JourneyJobInput{WorkspaceID: workspaceID})
	return err
}

// The journey job follows the extract jobs of the workspace (one queued job
// at a time, run after them and the graph and policy jobs they queued).
func init() {
	jobs.Follow(JourneyJobKind, extract.JobKind, graphjob.Kind, policy.JobKind)
	extract.OnDone(QueueJourneys)
}
