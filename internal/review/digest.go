package review

// digest.go: 규칙 바뀜 — the weekly digest of checked cards whose evidence
// changed. A card a person confirmed (확정됨) or the machine checked (자동
// 확인) whose code or document evidence the re-anchoring found changed in the
// week: what changed (before → now, commit · PR · author) and where it stands
// now (다시 볼 것 · 자동 재확인됨 · 다시 확인함 · 버림 · 근거 사라짐).
//
// It is computed on each read from recheck_events (append-only history with
// created_at) — no stored weekly snapshot: the "now" state follows the queue
// as people judge, a Witems copy is read-only, and a week is a few rows on an
// index (recheck_events_created). Deterministic: no LLM.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
)

// Settings keys of the digest (workspace settings table).
const (
	// SettingTimeZone is the workspace's IANA time zone; weeks start on its
	// Monday 00:00. Empty or unknown → DefaultTimeZone.
	SettingTimeZone = "workspace.timezone"
	// SettingDigestNotify is where the weekly digest will be sent (DigestNotify
	// JSON). Reserved: nothing sends it yet.
	SettingDigestNotify = "digest.notify"
	DefaultTimeZone     = "Asia/Seoul"
)

// DigestNotify is the reserved shape of SettingDigestNotify. The Slack
// webhook URL is a secret: the setting names the environment variable that
// holds it, never the URL.
type DigestNotify struct {
	Email           []string `json:"email,omitempty"`
	SlackWebhookEnv string   `json:"slackWebhookEnv,omitempty"`
}

// DigestSender delivers a weekly digest (mail, Slack webhook — later; no
// implementation yet).
type DigestSender interface {
	Send(ctx context.Context, d Digest) error
}

// Digest states of a card now.
const (
	StateRecheck       = "recheck"        // 다시 볼 것: needs_recheck, waiting for a person
	StateAutoRechecked = "auto_rechecked" // 자동 재확인됨: the machine re-checked it (rechecked_auto)
	StateReconfirmed   = "reconfirmed"    // 다시 확인함: a person confirmed it after the change
	StateRejected      = "rejected"       // 버림
	StateOrphaned      = "orphaned"       // 근거 사라짐
)

// StateLabel names a state on screen, in the server language ("" for an unknown state).
func StateLabel(state string) string {
	if _, ok := stateRank[state]; !ok {
		return ""
	}
	return i18n.T("review.state." + state)
}

// stateRank orders cards: what needs a person first.
var stateRank = map[string]int{StateRecheck: 0, StateOrphaned: 1, StateReconfirmed: 2, StateRejected: 3, StateAutoRechecked: 4}

// Was: how the card stood before the change.
const (
	WasConfirmed = "confirmed"      // 확정됨 (a person)
	WasAuto      = "auto_confirmed" // 자동 확인
)

// WasLabel names Was on screen, in the server language ("" for an unknown value).
func WasLabel(was string) string {
	switch was {
	case WasConfirmed:
		return i18n.T("review.was.confirmed")
	case WasAuto:
		return i18n.T("review.was.auto")
	}
	return ""
}

// Digest is one week.
type Digest struct {
	Week     string       `json:"week"` // the Monday, YYYY-MM-DD in TimeZone
	From     string       `json:"from"` // RFC 3339, inclusive
	To       string       `json:"to"`   // RFC 3339, exclusive
	TimeZone string       `json:"timeZone"`
	Prev     string       `json:"prev"`           // the Monday before
	Next     string       `json:"next,omitempty"` // the Monday after, unless Week is the current week
	Current  bool         `json:"current"`
	Count    int          `json:"count"`   // cards
	Changes  int          `json:"changes"` // changes (events) of those cards
	Recheck  int          `json:"recheck"` // cards 다시 볼 것
	Auto     int          `json:"autoRechecked"`
	Items    []DigestItem `json:"items"`
}

// DigestItem is one card of the week.
type DigestItem struct {
	CardID     string         `json:"cardId"`
	Kind       string         `json:"kind"`
	Title      string         `json:"title"` // Headline (business words)
	Area       string         `json:"area,omitempty"`
	Was        string         `json:"was"`
	WasLabel   string         `json:"wasLabel"`
	State      string         `json:"state"`
	StateLabel string         `json:"stateLabel"`
	LastAt     string         `json:"lastAt"`
	Changes    []DigestChange `json:"changes"`
}

// DigestChange is one recheck event: a claim whose evidence changed.
type DigestChange struct {
	ClaimID string        `json:"claimId"`
	Claim   string        `json:"claim"`
	Reason  string        `json:"reason"`
	Why     string        `json:"why"`  // recheckWhy
	What    string        `json:"what"` // "이전 「…」 → 지금 「…」" (recheckWhat)
	Where   string        `json:"where,omitempty"`
	URL     string        `json:"url,omitempty"`
	Commit  *DigestCommit `json:"commit,omitempty"`
	At      string        `json:"at"`
}

// DigestCommit is the commit that changed a code span (the newest commit
// touching the file between the old and the new pinned commit), or the
// document version's author for a document.
type DigestCommit struct {
	SHA    string `json:"sha,omitempty"` // 7 characters
	Title  string `json:"title,omitempty"`
	Author string `json:"author,omitempty"`
	At     string `json:"at,omitempty"`
	PR     int    `json:"pr,omitempty"` // from the commit message "(#n)" / "pull request #n"
}

// digestReasons: events of checked claims (reextract is an unreviewed claim's).
var digestReasons = []string{cards.ReasonSpanChanged, cards.ReasonDocChanged, cards.ReasonGradeDropped,
	cards.ReasonEvidenceOrphaned, cards.ReasonOrphaned, cards.ReasonRecheckedAuto}

// WorkspaceLocation reads SettingTimeZone (DefaultTimeZone when unset or unknown).
func WorkspaceLocation(ctx context.Context, db evidence.DB) *time.Location {
	var name string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, SettingTimeZone).Scan(&name)
	if err == nil {
		if loc, err := time.LoadLocation(strings.Trim(strings.TrimSpace(name), `"`)); err == nil && name != "" {
			return loc
		}
	}
	if loc, err := time.LoadLocation(DefaultTimeZone); err == nil {
		return loc
	}
	return time.FixedZone("KST", 9*60*60)
}

// WeekStart is the Monday 00:00 (in loc) of t's week.
func WeekStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	y, m, d := t.Date()
	return time.Date(y, m, d-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc)
}

// ParseWeek reads ?week= (any date, YYYY-MM-DD; "" = now's week) as its Monday.
func ParseWeek(raw string, now time.Time, loc *time.Location) (time.Time, error) {
	if raw == "" {
		return WeekStart(now, loc), nil
	}
	t, err := time.ParseInLocation("2006-01-02", raw, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: week %q is not YYYY-MM-DD", cards.ErrInvalid, raw)
	}
	return WeekStart(t, loc), nil
}

// WeekCount counts the cards of the week starting at start (the 오늘 bundle and the Witems home).
func WeekCount(ctx context.Context, db evidence.DB, start time.Time) (int, error) {
	evs, err := weekEvents(ctx, db, start)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, e := range evs {
		seen[e.cardID] = true
	}
	return len(seen), nil
}

// BuildDigest builds the week starting at start (a WeekStart).
func BuildDigest(ctx context.Context, db evidence.DB, start, now time.Time) (Digest, error) {
	loc := start.Location()
	end := start.AddDate(0, 0, 7)
	d := Digest{Week: start.Format("2006-01-02"), From: start.Format(time.RFC3339), To: end.Format(time.RFC3339),
		TimeZone: loc.String(), Prev: start.AddDate(0, 0, -7).Format("2006-01-02"), Items: []DigestItem{}}
	d.Current = !now.Before(start) && now.Before(end)
	if !now.Before(end) {
		d.Next = end.Format("2006-01-02")
	}
	evs, err := weekEvents(ctx, db, start)
	if err != nil {
		return Digest{}, err
	}
	j := newJudger(db, true)
	if err := j.loadAreas(ctx); err != nil {
		return Digest{}, err
	}
	commits := commitFinder{db: db, cache: map[string]*DigestCommit{}}
	byCard := map[string]*DigestItem{}
	var order []string
	claimEvents := map[string][]digestEvent{}
	for _, e := range evs {
		it, ok := byCard[e.cardID]
		if !ok {
			card, err := j.card(ctx, e.cardID)
			if err != nil {
				return Digest{}, err
			}
			title, _ := Headline(card)
			_, area := j.areaOf(card)
			it = &DigestItem{CardID: card.ID, Kind: card.Kind, Title: title, Area: area, Changes: []DigestChange{}}
			byCard[e.cardID] = it
			order = append(order, e.cardID)
		}
		ch, err := commits.change(ctx, e)
		if err != nil {
			return Digest{}, err
		}
		it.Changes = append(it.Changes, ch)
		it.LastAt = max(it.LastAt, e.createdAt)
		if e.was() == WasConfirmed || it.Was == "" {
			it.Was = e.was()
		}
		claimEvents[e.cardID+"\x00"+e.claimID] = append(claimEvents[e.cardID+"\x00"+e.claimID], e)
	}
	for key, list := range claimEvents {
		it := byCard[strings.SplitN(key, "\x00", 2)[0]]
		if s := claimState(list); it.State == "" || stateRank[s] < stateRank[it.State] {
			it.State = s
		}
	}
	for _, cid := range order {
		it := byCard[cid]
		it.WasLabel, it.StateLabel = WasLabel(it.Was), StateLabel(it.State)
		sort.SliceStable(it.Changes, func(a, b int) bool { return it.Changes[a].At > it.Changes[b].At })
		d.Items = append(d.Items, *it)
		d.Changes += len(it.Changes)
		switch it.State {
		case StateRecheck:
			d.Recheck++
		case StateAutoRechecked:
			d.Auto++
		}
	}
	sort.SliceStable(d.Items, func(a, b int) bool {
		x, y := d.Items[a], d.Items[b]
		if stateRank[x.State] != stateRank[y.State] {
			return stateRank[x.State] < stateRank[y.State]
		}
		if (x.Was == WasConfirmed) != (y.Was == WasConfirmed) {
			return x.Was == WasConfirmed
		}
		if kindRank[x.Kind] != kindRank[y.Kind] {
			return kindRank[x.Kind] < kindRank[y.Kind]
		}
		if x.LastAt != y.LastAt {
			return x.LastAt > y.LastAt
		}
		return x.CardID < y.CardID
	})
	d.Count = len(d.Items)
	return d, nil
}

// digestEvent is one recheck_events row of the week with its claim.
type digestEvent struct {
	id                                   int64
	claimID, evidenceID, reason          string
	beforeRef, afterRef, diff, createdAt string
	resolvedAt, fromStatus               string
	cardID, claimText, claimStatus       string
	reviewedBefore                       bool // a person confirmed the claim before the event
}

// was: 확정됨 when a person had confirmed the claim, else 자동 확인 (events
// made before from_status existed fall back on the reviews).
func (e digestEvent) was() string {
	if e.fromStatus == cards.Confirmed || e.reviewedBefore {
		return WasConfirmed
	}
	return WasAuto
}

// weekEvents: events of checked claims (from_status confirmed ·
// auto_confirmed · needs_recheck; before from_status existed, any reason but
// orphaned, or orphaned with a person's confirm before it) of live,
// non-question cards in [start, start+7d).
func weekEvents(ctx context.Context, db evidence.DB, start time.Time) ([]digestEvent, error) {
	from, to := id.Time(start), id.Time(start.AddDate(0, 0, 7))
	args := []any{from, to}
	marks := make([]string, len(digestReasons))
	for i, r := range digestReasons {
		marks[i] = "?"
		args = append(args, r)
	}
	args = append(args, cards.Confirmed, cards.AutoConfirmed, cards.NeedsRecheck, cards.ReasonOrphaned, cards.ReasonOrphaned)
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.claim_id, e.evidence_id, e.reason, COALESCE(e.before_ref,''), COALESCE(e.after_ref,''),
		COALESCE(e.diff,''), e.created_at, COALESCE(e.resolved_at,''), COALESCE(e.from_status,''), cl.card_id, cl.text, cl.status,
		EXISTS (SELECT 1 FROM reviews r WHERE r.target_kind = 'claim' AND r.target_id = cl.id AND r.verdict = 'confirmed' AND r.at <= e.created_at)
		FROM recheck_events e JOIN claims cl ON cl.id = e.claim_id JOIN cards c ON c.id = cl.card_id
		WHERE e.created_at >= ? AND e.created_at < ? AND c.archived_at IS NULL AND c.kind != 'question'
		  AND e.reason IN (`+strings.Join(marks, ",")+`)
		  AND (e.from_status IN (?, ?, ?) OR (e.from_status IS NULL AND (e.reason != ? OR (e.reason = ? AND EXISTS (
		    SELECT 1 FROM reviews r WHERE r.target_kind = 'claim' AND r.target_id = cl.id AND r.verdict = 'confirmed' AND r.at <= e.created_at)))))
		ORDER BY e.created_at, e.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("digest events: %w", err)
	}
	defer rows.Close()
	var out []digestEvent
	for rows.Next() {
		var e digestEvent
		if err := rows.Scan(&e.id, &e.claimID, &e.evidenceID, &e.reason, &e.beforeRef, &e.afterRef, &e.diff, &e.createdAt,
			&e.resolvedAt, &e.fromStatus, &e.cardID, &e.claimText, &e.claimStatus, &e.reviewedBefore); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// claimState: where a claim of the week stands now (its status; a checked
// claim whose events were all machine re-checks is 자동 재확인됨).
func claimState(list []digestEvent) string {
	auto := true
	for _, e := range list {
		auto = auto && e.reason == cards.ReasonRecheckedAuto
	}
	switch list[0].claimStatus {
	case cards.NeedsRecheck:
		return StateRecheck
	case cards.Rejected:
		return StateRejected
	case cards.Orphaned:
		return StateOrphaned
	case cards.Confirmed:
		if !auto {
			return StateReconfirmed
		}
	}
	return StateAutoRechecked
}

// commitFinder looks up the commit (or document version) of a change.
type commitFinder struct {
	db    evidence.DB
	cache map[string]*DigestCommit
}

func (f *commitFinder) change(ctx context.Context, e digestEvent) (DigestChange, error) {
	ev := &Recheck{EventID: e.id, Reason: e.reason, BeforeRef: e.beforeRef, AfterRef: e.afterRef, Diff: e.diff, CreatedAt: e.createdAt}
	ch := DigestChange{ClaimID: e.claimID, Claim: clipText(oneLine(e.claimText), 120), Reason: e.reason, Why: digestWhy(e.reason),
		What: recheckWhat(ev), At: e.createdAt}
	cur, err := evidence.Get(ctx, f.db, e.evidenceID)
	if errors.Is(err, evidence.ErrNotFound) {
		return ch, nil
	}
	if err != nil {
		return ch, err
	}
	ch.Where, ch.URL = whereOf(cur, 0), cur.Locator.URL
	if cur.Kind == evidence.KindCodeSpan {
		ch.Commit, err = f.codeCommit(ctx, cur.SourceID, refPath(e.afterRef, e.beforeRef), refCommit(e.beforeRef), refCommit(e.afterRef))
	} else {
		ch.Commit, err = f.itemVersion(ctx, cur.Locator.ItemID)
	}
	return ch, err
}

func digestWhy(reason string) string {
	if reason == cards.ReasonRecheckedAuto {
		return i18n.T("review.recheck.auto")
	}
	return recheckWhy(&Recheck{Reason: reason})
}

// refCommit: "repo:path:12-14@<commit>" → commit ("" for item refs or none).
func refCommit(ref string) string {
	if strings.HasPrefix(ref, "item:") {
		return ""
	}
	if i := strings.LastIndex(ref, "@"); i >= 0 {
		return ref[i+1:]
	}
	return ""
}

// refPath: the path of the first code ref ("repo:path:12-14@commit").
func refPath(refs ...string) string {
	for _, ref := range refs {
		if ref == "" || strings.HasPrefix(ref, "item:") {
			continue
		}
		if i := strings.LastIndex(ref, "@"); i >= 0 {
			ref = ref[:i]
		}
		if i := strings.LastIndex(ref, ":"); i >= 0 {
			ref = ref[:i]
		}
		if i := strings.Index(ref, ":"); i >= 0 {
			return ref[i+1:]
		}
	}
	return ""
}

var rePRMessage = regexp.MustCompile(`\(#(\d+)\)|(?i)pull request #(\d+)`)

func prOf(message string) int {
	m := rePRMessage.FindStringSubmatch(message)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return n
}

// codeCommit: the newest non-merge commit touching path after the old pinned
// commit and up to the new one; else the new pinned commit itself; nil when
// neither is in the history.
func (f *commitFinder) codeCommit(ctx context.Context, sourceID, path, before, after string) (*DigestCommit, error) {
	if after == "" {
		return nil, nil
	}
	key := sourceID + "\x00" + path + "\x00" + before + "\x00" + after
	if c, ok := f.cache[key]; ok {
		return c, nil
	}
	const cols = `SELECT c.sha, c.message, COALESCE(i.display_name, c.author_identity, ''), c.authored_at`
	// commit_files first (CROSS JOIN keeps the order) on its (source_id, path) index (migration 350): without
	// it the planner walks every commit of the source.
	row := f.db.QueryRowContext(ctx, cols+` FROM commit_files cf INDEXED BY commit_files_path CROSS JOIN commits c ON c.source_id = cf.source_id AND c.sha = cf.sha
		LEFT JOIN identities i ON i.id = c.author_identity
		WHERE cf.source_id = ? AND cf.path = ? AND c.is_merge = 0
		  AND c.authored_at <= (SELECT a.authored_at FROM commits a WHERE a.source_id = ? AND a.sha = ?)
		  AND c.authored_at > COALESCE((SELECT b.authored_at FROM commits b WHERE b.source_id = ? AND b.sha = ?), '')
		ORDER BY c.authored_at DESC, c.sha LIMIT 1`, sourceID, path, sourceID, after, sourceID, before)
	c, err := scanCommit(row)
	if err == nil && c == nil {
		c, err = scanCommit(f.db.QueryRowContext(ctx, cols+` FROM commits c LEFT JOIN identities i ON i.id = c.author_identity WHERE c.source_id = ? AND c.sha = ?`, sourceID, after))
	}
	if err == nil && c == nil {
		c = &DigestCommit{SHA: short(after)}
	}
	if err == nil {
		f.cache[key] = c
	}
	return c, err
}

func scanCommit(row *sql.Row) (*DigestCommit, error) {
	var sha, message, author, at string
	err := row.Scan(&sha, &message, &author, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	title, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	return &DigestCommit{SHA: short(sha), Title: clipText(oneLine(title), 80), Author: author, At: at, PR: prOf(message)}, nil
}

// itemVersion: a document / ticket / PR's author and update time.
func (f *commitFinder) itemVersion(ctx context.Context, itemID string) (*DigestCommit, error) {
	if itemID == "" {
		return nil, nil
	}
	var author, at string
	err := f.db.QueryRowContext(ctx, `SELECT COALESCE(author,''), COALESCE(updated_at, created_at, '') FROM raw_items WHERE id = ?`, itemID).Scan(&author, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if author == "" && at == "" {
		return nil, nil
	}
	return &DigestCommit{Author: author, At: at}, nil
}
