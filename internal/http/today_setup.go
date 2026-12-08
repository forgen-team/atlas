package httpapi

import (
	"context"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

// wsState is what the cards read of one workspace.
type wsState struct {
	info    workspace.Info
	ws      *workspace.Workspace
	sources []connector.Listed
	full    bool      // a full copy from the Mac was received (Witems app)
	lastAt  time.Time // newest successful collection of any source (zero: none)
	gitSrcs int
}

// hasData: the Mac's data has arrived here — a full copy, or a source with a
// successful collection (summary publish).
func (s wsState) hasData() bool {
	return s.full || !s.lastAt.IsZero()
}

// failed are the enabled sources whose last collection failed.
func (s wsState) failed() []connector.Listed {
	var out []connector.Listed
	for _, src := range s.sources {
		if src.Enabled && src.LastError != nil && strings.TrimSpace(*src.LastError) != "" {
			out = append(out, src)
		}
	}
	return out
}

// load reads every workspace; one that fails is skipped and logged.
func (t *todayAPI) load(ctx context.Context) ([]wsState, error) {
	list, err := t.m.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []wsState{}
	for _, info := range list {
		st, err := t.loadOne(ctx, info)
		if err != nil {
			logSkip("load workspace", info, err)
			continue
		}
		out = append(out, st)
	}
	return out, nil
}

func (t *todayAPI) loadOne(ctx context.Context, info workspace.Info) (wsState, error) {
	st := wsState{info: info}
	ws, err := t.m.Open(ctx, info.ID)
	if err != nil {
		return st, err
	}
	st.ws = ws
	if st.sources, err = connector.ListAll(ctx, ws.DB()); err != nil {
		return st, err
	}
	for _, src := range st.sources {
		if src.Kind == "git" {
			st.gitSrcs++
		}
		if at, ok := parseTime(src.LastOkAt); ok && at.After(st.lastAt) {
			st.lastAt = at
		}
	}
	if t.witems {
		if st.full, err = fullcopy.IsFull(ctx, ws.DB()); err != nil {
			return st, err
		}
	}
	return st, nil
}

// appSetupStep is the Witems app's first-use step (today_witems.go, witems
// tag); nil in a build without it.
var appSetupStep func(t *todayAPI, ctx context.Context, states []wsState) (*setupStepInfo, error)

// setupStepInfo is one first-use step (atlas.md §1-4).
type setupStepInfo struct {
	n                         int
	title, text, action, href string
}

// setupStep is the current first-use step, or nil when first use is over.
// Witems app: ① the Mac has not reported its folders, ② the plan has no
// workspace, ③ no full copy received. Standalone: ① no workspace, ② no git
// source, ③ no finished collection.
func (t *todayAPI) setupStep(ctx context.Context, states []wsState, wsID string) (*setupStepInfo, error) {
	if t.witems {
		if appSetupStep == nil {
			return nil, nil
		}
		return appSetupStep(t, ctx, states)
	}
	if len(states) == 0 {
		return &setupStepInfo{1, i18n.T("srv.today.step.ws"), i18n.T("srv.today.step.ws_text"), i18n.T("srv.today.step.ws"), "/settings/collect?new=1"}, nil
	}
	target := states[0].info.ID
	if wsID != "" {
		target = wsID
	}
	git, collected := "", false
	for _, s := range states {
		if s.gitSrcs > 0 && git == "" {
			git = s.info.ID
		}
		collected = collected || !s.lastAt.IsZero()
	}
	switch {
	case git == "":
		return &setupStepInfo{2, i18n.T("srv.today.step.repo"), i18n.T("srv.today.step.repo_text"), i18n.T("srv.today.step.repo_action"), "/settings/collect/" + target}, nil
	case !collected:
		return &setupStepInfo{3, i18n.T("srv.today.step.first"), i18n.T("srv.today.step.first_text"), i18n.T("srv.today.step.first_action"), "/settings/collect/" + git}, nil
	}
	return nil, nil
}

// setupCard is the only card while first use is on. The shell's row and
// onboarding lead to 오늘 (the app's step card); the app's row goes to the
// step's main button.
func (t *todayAPI) setupCard(s *setupStepInfo, detail bool, now time.Time) TodayCard {
	label := i18n.T("srv.today.setup_label", s.n, s.title)
	today := t.href("/")
	row := TodayRow{Title: label, Meta: s.text, Href: today}
	ob := &TodayOnboarding{Text: "atlas " + label, ActionLabel: i18n.T("srv.today.continue"), Href: today}
	if detail {
		row.Href = t.href(s.href)
		ob.Step, ob.Of, ob.StepTitle, ob.StepText = s.n, 3, s.title, s.text
		ob.StepActionLabel, ob.StepHref = s.action, t.href(s.href)
	}
	return TodayCard{ID: "setup", Kind: "todo", Title: i18n.T("srv.today.setup"), Rows: []TodayRow{row},
		More: TodayLink{Label: i18n.T("srv.today.continue"), Href: today}, Onboarding: ob, AsOf: isoTime(now)}
}
