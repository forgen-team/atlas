package httpapi

// rule_changes.go: 규칙 바뀜 — the weekly digest of checked cards whose
// evidence changed (review.BuildDigest): GET …/rule-changes?week=YYYY-MM-DD
// for the 지식 › 규칙 바뀜 tab, the app 오늘's bundle (this week, top 3) and
// the Witems home's count-only card. It only reads (a Witems copy too).

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

const ruleChangesHref = "/knowledge?tab=changes"

func ruleChangesRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/rule-changes", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		now := time.Now()
		start, err := review.ParseWeek(req.URL.Query().Get("week"), now, review.WorkspaceLocation(req.Context(), ws.DB()))
		if errors.Is(err, cards.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		d, err := review.BuildDigest(req.Context(), ws.DB(), start, now)
		respond(w, http.StatusOK, d, err)
	}))
}

// changesCard: 규칙 바뀜 of the app's 오늘 — this week's count and the top 3
// cards (title · area · what changed · now), 모두 보기 → the digest. Kept
// with no rows at 0 so the place stays (atlas.md §2-4).
func (t *todayAPI) changesCard(ctx context.Context, ws *workspace.Workspace, asOf string, now time.Time) (TodayCard, error) {
	start := review.WeekStart(now, review.WorkspaceLocation(ctx, ws.DB()))
	d, err := review.BuildDigest(ctx, ws.DB(), start, now)
	if err != nil {
		return TodayCard{}, err
	}
	rows := []TodayRow{}
	for _, it := range d.Items[:min(maxRows, len(d.Items))] {
		row := TodayRow{Title: it.Title, Href: t.href(ruleChangesHref + "&card=" + url.QueryEscape(it.CardID))}
		what := ""
		if len(it.Changes) > 0 {
			what = it.Changes[0].What
		}
		row.Meta = joinMeta(it.Area, what, it.StateLabel)
		if it.State == review.StateRecheck {
			row.Tone = "warning"
		}
		rows = append(rows, row)
	}
	return TodayCard{ID: "changes", Kind: "read", Title: i18n.T("srv.today.changes"), Count: intp(d.Count), Rows: rows,
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href(ruleChangesHref)}, AsOf: asOf}, nil
}

// shellChanges: the Witems home's 규칙 바뀜 — this week's count and the
// workspace names only (no card titles, atlas.md §4-3). ok=false at 0.
func (t *todayAPI) shellChanges(ctx context.Context, states []wsState, now time.Time) (TodayCard, bool) {
	total := 0
	var in []string
	for _, s := range states {
		n, err := review.WeekCount(ctx, s.ws.DB(), review.WeekStart(now, review.WorkspaceLocation(ctx, s.ws.DB())))
		if err != nil {
			logSkip("rule changes", s.info, err)
			continue
		}
		if n > 0 {
			total += n
			in = append(in, s.info.Name)
		}
	}
	if total == 0 {
		return TodayCard{}, false
	}
	row := TodayRow{Title: i18n.T("srv.today.changes_n", total), Meta: strings.Join(in, " · "), Href: t.href(ruleChangesHref)}
	return TodayCard{ID: "changes", Kind: "read", Title: i18n.T("srv.today.changes"), Count: intp(total), Rows: []TodayRow{row},
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href(ruleChangesHref)}, AsOf: asOfText(states, now)}, true
}
