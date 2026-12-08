package httpapi

// today.go: GET /v1/today-cards — the summary cards of the 오늘 screen, in
// the shell contract's shape (rss.md §8-3; atlas.md §1-4, §2-4, §4). Two
// depths of the same data:
//
//	(no query)          the Witems 오늘 home: every workspace summed, at most
//	                    2 cards, counts and workspace names only (no card
//	                    titles or question text — atlas.md §4-3)
//	?detail=1&ws=<id>   the app's own 오늘 screen: setup | [witems-link],
//	                    review, collect, ask, resume, changes (규칙 바뀜), with the top rows of each
//	                    (witems-link: the standalone app's closable one-line
//	                    hint, only after first use and while not linked)
//
// It only reads. A workspace that fails to load is skipped and logged.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

// TodayCard is one card of the shell contract (rss.md §8-3).
type TodayCard struct {
	ID         string           `json:"id"`
	Kind       string           `json:"kind"` // todo | read | study
	Title      string           `json:"title"`
	Count      *int             `json:"count,omitempty"`
	Rows       []TodayRow       `json:"rows"`
	More       TodayLink        `json:"more"`
	Onboarding *TodayOnboarding `json:"onboarding,omitempty"`
	// Reason is the read-only line under the card (app detail only; the
	// shell carries it at the end of the row meta instead).
	Reason string `json:"reason,omitempty"`
	AsOf   string `json:"asOf"`
	// Groups and Auto: 맞는지 볼 것 of the app's 오늘 (detail only, atlas.md §9-4).
	Groups []TodayGroup `json:"groups,omitempty"`
	Auto   *TodayAuto   `json:"auto,omitempty"`
}

// TodayGroup is one section of 맞는지 볼 것 on 오늘: its head (title · one
// line · count · 모두 보기), its rows (judge rows, or one summary row), a
// "더" link and the line shown when it is empty.
type TodayGroup struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Desc  string     `json:"desc"`
	Count int        `json:"count"`
	Href  string     `json:"href"`
	Rows  []TodayRow `json:"rows"`
	More  *TodayLink `json:"more,omitempty"`
	Empty string     `json:"empty,omitempty"`
}

// TodayAuto is the "자동으로 확인한 문장 n개는 뺐어요 · 무엇을 뺐나" line.
type TodayAuto struct {
	Count int    `json:"count"`
	Href  string `json:"href"`
}

// TodayRow is one line of a card: a title and one meta line. Why and
// Action are extra fields of the app's review rows (detail only; the shell
// contract stops at badge): why the row matters and which verdict to pick.
type TodayRow struct {
	Title  string `json:"title"`
	Meta   string `json:"meta,omitempty"`
	Href   string `json:"href"`
	Tone   string `json:"tone,omitempty"`  // danger | warning
	Badge  string `json:"badge,omitempty"` // ≤ 4 characters
	Why    string `json:"why,omitempty"`
	Action string `json:"action,omitempty"`
	// Judge is the 판단 행 of a 맞는지 볼 것 row (app detail only, atlas.md §9-3).
	Judge *review.JudgeItem `json:"judge,omitempty"`
}

// TodayLink is the "모두 보기" link of a card.
type TodayLink struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

// TodayOnboarding is the first-use line. Step…StepHref are extra fields for
// the app's 3-step card (the shell ignores fields it does not know).
type TodayOnboarding struct {
	Text            string `json:"text"`
	ActionLabel     string `json:"actionLabel"`
	Href            string `json:"href"`
	Step            int    `json:"step,omitempty"`
	Of              int    `json:"of,omitempty"`
	StepTitle       string `json:"stepTitle,omitempty"`
	StepText        string `json:"stepText,omitempty"`
	StepActionLabel string `json:"stepActionLabel,omitempty"`
	StepHref        string `json:"stepHref,omitempty"`
}

// CollectionSetup is what the Witems app knows about first use ① and ②: has
// the Mac reported its folders, and how many workspaces the collection plan
// has. The Witems Import handler implements it.
type CollectionSetup interface {
	SetupState(ctx context.Context) (macReported bool, planWorkspaces int, err error)
}

// WitemsBasePath is where the shell serves the app (rss.md §8-3: hrefs are
// full paths). The server is not told its basePath, so it is fixed here.
const WitemsBasePath = "/apps/atlas"

// todayAPI answers /v1/today-cards.
type todayAPI struct {
	m        *workspace.Manager
	witems   bool // the Witems app (read-only copies, hrefs under WitemsBasePath)
	readOnly bool
	setup    CollectionSetup
	// hint is RouterDependencies.Link's 오늘 hint (nil without a Link).
	hint func(now time.Time) *TodayCard
	now  func() time.Time
}

func newTodayAPI(m *workspace.Manager, mode map[string]any, setup CollectionSetup) *todayAPI {
	witems := mode["mode"] == "witems"
	readOnly, _ := mode["readOnly"].(bool)
	return &todayAPI{m: m, witems: witems, readOnly: witems || readOnly, setup: setup, now: time.Now}
}

func (t *todayAPI) serve(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	var cards []TodayCard
	var err error
	if q.Get("detail") == "1" {
		cards, err = t.detail(req.Context(), q.Get("ws"))
	} else {
		cards, err = t.shell(req.Context())
	}
	if errors.Is(err, workspace.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	respond(w, http.StatusOK, cards, err)
}

// href makes a full path: basePath + app path.
func (t *todayAPI) href(appPath string) string {
	if t.witems {
		return WitemsBasePath + appPath
	}
	return appPath
}

// shell is the Witems home's view: the setup card, or the 처리할 것 card and
// this week's 규칙 바뀜 count (each only when it has something).
func (t *todayAPI) shell(ctx context.Context) ([]TodayCard, error) {
	states, err := t.load(ctx)
	if err != nil {
		return nil, err
	}
	now := t.now()
	step, err := t.setupStep(ctx, states, "")
	if err != nil {
		return nil, err
	}
	if step != nil {
		return []TodayCard{t.setupCard(step, false, now)}, nil
	}
	out := []TodayCard{}
	if card, ok := t.shellReview(ctx, states, now); ok {
		out = append(out, card)
	}
	if card, ok := t.shellChanges(ctx, states, now); ok {
		out = append(out, card)
	}
	return out, nil
}

// detail is the app's 오늘 screen for one workspace ("" = the first).
func (t *todayAPI) detail(ctx context.Context, wsID string) ([]TodayCard, error) {
	states, err := t.load(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := t.pick(ctx, states, wsID)
	if err != nil {
		return nil, err
	}
	now := t.now()
	step, err := t.setupStep(ctx, states, wsID)
	if err != nil || step != nil {
		if step == nil {
			return nil, err
		}
		return []TodayCard{t.setupCard(step, true, now)}, nil
	}
	return t.detailCards(ctx, ws, states, now)
}

// pick opens the asked workspace, or the first one when none is asked.
func (t *todayAPI) pick(ctx context.Context, states []wsState, wsID string) (*workspace.Workspace, error) {
	if wsID != "" {
		return t.m.Open(ctx, wsID)
	}
	if len(states) == 0 {
		return nil, nil
	}
	return states[0].ws, nil
}

func (t *todayAPI) detailCards(ctx context.Context, ws *workspace.Workspace, states []wsState, now time.Time) ([]TodayCard, error) {
	asOf := asOfText(states, now)
	out := []TodayCard{}
	if t.hint != nil && !t.witems {
		if c := t.hint(now); c != nil {
			out = append(out, *c)
		}
	}
	if ws != nil {
		review, err := t.reviewCard(ctx, ws, asOf)
		if err != nil {
			return nil, err
		}
		out = append(out, review)
	}
	out = append(out, t.collectCard(states, asOf, now))
	if ws == nil {
		return out, nil
	}
	ask, err := t.askCard(ctx, ws, asOf)
	if err != nil {
		return nil, err
	}
	out = append(out, ask)
	resume, err := t.resumeCard(ctx, ws, asOf, now)
	if err != nil {
		return nil, err
	}
	if len(resume.Rows) > 0 {
		out = append(out, resume)
	}
	changes, err := t.changesCard(ctx, ws, asOf, now)
	if err != nil {
		return nil, err
	}
	return append(out, changes), nil
}

// logSkip logs a workspace that is left out of the cards.
func logSkip(what string, ws workspace.Info, err error) {
	log.Printf("today: %s %s (%s): %v — skipped", what, ws.ID, strings.TrimSpace(ws.Name), err)
}
