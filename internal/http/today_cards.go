package httpapi

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/codeview"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

const maxRows = 3

func intp(n int) *int { return &n }

// shellReview is the home's one card 처리할 것: collection failures,
// 맞는지 볼 것 (review.CountAll — the same count as the app's 오늘, 지식 tab
// and badge), questions — counts, workspace names and times only. ok=false
// when every count is 0. The card count is 맞는지 볼 것 + failures (atlas.md §9-4).
func (t *todayAPI) shellReview(ctx context.Context, states []wsState, now time.Time) (TodayCard, bool) {
	var sum review.Counts
	var askIn []string
	for _, s := range states {
		c, err := review.Count(ctx, s.ws.DB()) // no 근거 정리 count on the home: it reads every verification
		if err != nil {
			logSkip("review counts", s.info, err)
			continue
		}
		sum.Conflicts, sum.Recheck, sum.Rules, sum.Terms = sum.Conflicts+c.Conflicts, sum.Recheck+c.Recheck, sum.Rules+c.Rules, sum.Terms+c.Terms
		sum.Total += c.Total
		sum.Questions += c.Questions
		if c.Questions > 0 {
			askIn = append(askIn, s.info.Name)
		}
	}
	rows, total := []TodayRow{}, 0
	if row, n := t.failureRow(states, now); n > 0 {
		rows, total = append(rows, row), total+n
	}
	if n := sum.Total; n > 0 {
		meta := sectionCounts(sum)
		if t.readOnly {
			meta += " · " + i18n.T("srv.today.verdict_short")
		}
		rows = append(rows, TodayRow{Title: i18n.T("srv.today.review_n", n), Meta: meta, Href: t.href("/knowledge?tab=review")})
		total += n
	}
	if n := sum.Questions; n > 0 {
		rows = append(rows, TodayRow{Title: i18n.T("srv.today.ask_n", n), Meta: strings.Join(askIn, " · "), Href: t.href("/knowledge?tab=ask")})
	}
	if len(rows) == 0 {
		return TodayCard{}, false
	}
	return TodayCard{ID: "review", Kind: "todo", Title: i18n.T("srv.today.todo"), Count: intp(total), Rows: rows,
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href("/")}, AsOf: asOfText(states, now)}, true
}

// sectionCounts: "근거 어긋남 n · 근거 바뀜 n · 새 규칙 n · 용어 짝 n" (sections with 0 left out).
func sectionCounts(c review.Counts) string {
	var parts []string
	for _, sec := range review.Sections {
		if n := c.Of(sec); n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", review.SectionTitleOf(sec), n))
		}
	}
	return strings.Join(parts, " · ")
}

// failureRow: "수집 실패 n곳", meta "작업 공간 · 소스 · 시각" of the first failure.
func (t *todayAPI) failureRow(states []wsState, now time.Time) (TodayRow, int) {
	var row TodayRow
	n := 0
	for _, s := range states {
		failed := s.failed()
		if len(failed) > 0 && n == 0 {
			meta := []string{s.info.Name, failed[0].Name}
			if !s.lastAt.IsZero() {
				meta = append(meta, whenText(s.lastAt, now))
			}
			row = TodayRow{Meta: strings.Join(meta, " · "), Href: t.href("/settings/collect/" + url.PathEscape(s.info.ID)), Tone: "warning"}
		}
		n += len(failed)
	}
	row.Title = i18n.T("srv.today.failures_n", n)
	return row, n
}

// reviewCard: 맞는지 볼 것 of the app's 오늘 (atlas.md §9-4, 결정 15) — a
// group per section in order, at most 3 judge rows in all (근거 어긋남 2,
// 근거 바뀜 1, 새 규칙 1 + "같은 파일 … 규칙 n개 더"), the term pairs as one
// summary row, and the auto-checked sentences as one line. Rows repeats the
// judge rows for readers of the plain card shape.
func (t *todayAPI) reviewCard(ctx context.Context, ws *workspace.Workspace, asOf string) (TodayCard, error) {
	today, err := review.TodayJudges(ctx, ws.DB(), t.readOnly)
	if err != nil {
		return TodayCard{}, err
	}
	c := today.Counts
	card := TodayCard{ID: "review", Kind: "todo", Title: i18n.T("srv.today.review"), Count: intp(c.Total), Rows: []TodayRow{},
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href("/knowledge?tab=review")}, AsOf: asOf, Groups: []TodayGroup{}}
	if c.Auto.Total > 0 {
		card.Auto = &TodayAuto{Count: c.Auto.Total, Href: t.href("/knowledge?tab=review&why=auto")}
	}
	for _, sec := range review.Sections {
		g := TodayGroup{ID: sec, Title: review.SectionTitleOf(sec), Desc: review.SectionDescOf(sec), Count: c.Of(sec),
			Href: t.href("/knowledge?tab=review&why=" + sec), Rows: []TodayRow{}}
		for _, it := range today.Judges[sec] {
			row := t.judgeRow(it)
			g.Rows = append(g.Rows, row)
			card.Rows = append(card.Rows, row)
		}
		switch {
		case sec == review.SecRule && today.RuleMore > 0:
			g.More = &TodayLink{Label: i18n.T("srv.today.rule_more", fileName(today.RuleFile), today.RuleMore), Href: g.Href}
		case sec == review.SecTerm && g.Count > 0 && today.FirstTerm != "":
			title := today.FirstTerm
			if g.Count > 1 {
				title = i18n.T("srv.today.term_more", title, g.Count-1)
			}
			g.Rows = append(g.Rows, TodayRow{Title: title, Meta: i18n.T("srv.today.term_meta"), Href: g.Href})
		}
		if g.Count == 0 {
			g.Empty = i18n.T("srv.today.none")
		}
		card.Groups = append(card.Groups, g)
	}
	if t.readOnly {
		card.Reason = i18n.T("srv.today.verdict")
	}
	return card, nil
}

// fileName: the last part of "repo · path".
func fileName(file string) string {
	if i := strings.LastIndex(file, "/"); i >= 0 {
		return file[i+1:]
	}
	return file
}

// judgeRow: a judge item as a today row — title, a one-line meta for
// readers that do not draw judge rows, and the judge block (hrefs full paths).
func (t *todayAPI) judgeRow(it review.JudgeItem) TodayRow {
	row := TodayRow{Title: it.Title, Href: t.href(it.Href), Badge: badgeOf(it.Section)}
	if len(it.Evidence) > 0 {
		row.Meta = it.Evidence[0].Label + " " + it.Evidence[0].Quote
	}
	switch it.Section {
	case review.SecConflict:
		row.Tone = "danger"
	case review.SecChanged:
		row.Tone = "warning"
	}
	it.Href = row.Href
	for i := range it.Actions {
		if it.Actions[i].Href != "" {
			it.Actions[i].Href = t.href(it.Actions[i].Href)
		}
	}
	row.Judge = &it
	return row
}

// badgeOf: the row badge (≤ 4 characters of the shell contract) of a tag.
func badgeOf(section string) string {
	switch section {
	case review.SecConflict:
		return i18n.T("srv.today.badge.conflict")
	case review.SecChanged:
		return i18n.T("srv.today.badge.changed")
	}
	return ""
}

// collectCard: one row per workspace, failures first (always kept).
func (t *todayAPI) collectCard(states []wsState, asOf string, now time.Time) TodayCard {
	sorted := append([]wsState{}, states...)
	sort.SliceStable(sorted, func(i, j int) bool { return len(sorted[i].failed()) > 0 && len(sorted[j].failed()) == 0 })
	rows := []TodayRow{}
	for _, s := range sorted {
		if len(rows) == maxRows {
			break
		}
		rows = append(rows, t.collectRow(s, now))
	}
	return TodayCard{ID: "collect", Kind: "todo", Title: i18n.T("srv.today.collect"), Count: intp(len(states)), Rows: rows,
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href("/settings/collect")}, AsOf: asOf}
}

func (t *todayAPI) collectRow(s wsState, now time.Time) TodayRow {
	last := i18n.T("srv.today.never_collected")
	meta := last
	if !s.lastAt.IsZero() {
		last = i18n.T("srv.today.last_collected", whenText(s.lastAt, now))
		meta = i18n.T("srv.today.collect_ok", last)
	}
	row := TodayRow{Title: s.info.Name, Meta: meta, Href: t.href("/settings/collect/" + url.PathEscape(s.info.ID))}
	if failed := s.failed(); len(failed) > 0 {
		reason := failed[0].Name + " " + clipRunes(oneLine(*failed[0].LastError), 40)
		row.Meta, row.Tone = i18n.T("srv.today.collect_failed", last, len(failed), reason), "warning"
	}
	return row
}

// askCard: the top 3 questions for colleagues.
func (t *todayAPI) askCard(ctx context.Context, ws *workspace.Workspace, asOf string) (TodayCard, error) {
	items, err := review.Queue(ctx, ws.DB(), review.TabQuestions)
	if err != nil {
		return TodayCard{}, err
	}
	rows := []TodayRow{}
	for _, it := range items {
		if len(rows) == maxRows {
			break
		}
		row := TodayRow{Title: review.QuestionTitle(it.Card.Title), Href: t.href("/knowledge?tab=ask")}
		if q := it.Question; q != nil {
			if strings.TrimSpace(q.Question) != "" {
				row.Title = oneLine(q.Question)
			}
			if len(q.SuggestedPeople) > 0 {
				row.Meta = i18n.T("srv.today.ask_people", strings.Join(q.SuggestedPeople, ", "))
			}
		}
		rows = append(rows, row)
	}
	return TodayCard{ID: "ask", Kind: "todo", Title: i18n.T("srv.today.ask"), Count: intp(len(items)), Rows: rows,
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href("/knowledge?tab=ask")}, AsOf: asOf}, nil
}

// impactKindText names an analysis input for the resume row.
func impactKindText(kind string) string {
	switch kind {
	case impact.KindSymbols, impact.KindDiff, impact.KindPR:
		return i18n.T("srv.today.kind." + kind)
	}
	return ""
}

// resumeCard: the 2 latest conversations, the latest impact analysis and
// the 3 code targets opened last (최근 본 코드, meta "코드 · 어제 15:04 봄").
func (t *todayAPI) resumeCard(ctx context.Context, ws *workspace.Workspace, asOf string, now time.Time) (TodayCard, error) {
	threads, err := ask.ListThreads(ctx, ws.DB(), ws.ID)
	if err != nil {
		return TodayCard{}, err
	}
	rows := []TodayRow{}
	for _, th := range threads {
		if len(rows) == 2 {
			break
		}
		title, repo := review.CodeName(oneLine(th.Title)) // every 이어 보기 row: "repo:src/a/b.ts" → "a › b.ts", the repository in the meta
		if title == "" {
			title = i18n.T("srv.today.untitled")
		}
		rows = append(rows, TodayRow{Title: title, Meta: joinMeta(i18n.T("srv.today.conversation"), repo, whenString(th.LastAt, now)), Href: t.href("/ask/" + url.PathEscape(th.ID))})
	}
	runs, err := impact.List(ctx, ws.DB(), 1)
	if err != nil {
		return TodayCard{}, err
	}
	for _, r := range runs[:min(1, len(runs))] {
		label := r.Label
		if label == "" {
			label = r.Input.Label()
		}
		name, repo := review.CodeName(oneLine(label))
		rows = append(rows, TodayRow{Title: name, Meta: joinMeta(i18n.T("srv.today.impact"), impactKindText(r.Input.Kind), repo, whenString(r.CreatedAt, now)),
			Href: t.href("/map/change/" + url.PathEscape(r.ID) + "?tab=impact")})
	}
	views, err := codeview.List(ctx, ws.DB(), maxRows)
	if err != nil {
		return TodayCard{}, err
	}
	for _, v := range views {
		seen := whenString(v.ViewedAt, now)
		if seen != "" {
			seen = i18n.T("srv.today.viewed", seen)
		}
		name, repo := review.CodeName(oneLine(v.Name))
		rows = append(rows, TodayRow{Title: name, Meta: joinMeta(i18n.T("srv.today.code"), repo, seen), Href: t.href("/map/" + v.Kind + "/" + url.PathEscape(v.ID))})
	}
	return TodayCard{ID: "resume", Kind: "read", Title: i18n.T("srv.today.resume"), Rows: rows,
		More: TodayLink{Label: i18n.T("srv.today.see_all"), Href: t.href("/ask")}, AsOf: asOf}, nil
}
