package review

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// event inserts a recheck event the way re-anchoring does (fromStatus "" = an event from before from_status).
func event(t *testing.T, db *sql.DB, claimID, evID, reason, fromStatus, at, diff string) {
	t.Helper()
	var from, resolved any
	if fromStatus != "" {
		from = fromStatus
	}
	if reason == cards.ReasonRecheckedAuto {
		resolved = at
	}
	mustExec(t, db, `INSERT INTO recheck_events (claim_id, evidence_id, reason, before_ref, after_ref, diff, created_at, resolved_at, from_status)
		VALUES (?, ?, ?, 'orbit-api:src/session.ts:2-2@aaa', 'orbit-api:src/session.ts:2-2@bbb', ?, ?, ?, ?)`, claimID, evID, reason, diff, at, resolved, from)
}

func TestWeekStartAndParse(t *testing.T) {
	seoul, _ := time.LoadLocation("Asia/Seoul")
	// Sunday 23:30 in Seoul is still the week of Monday 11/24; Monday 00:00 starts the next.
	sun := time.Date(2026, 11, 29, 23, 30, 0, 0, seoul)
	if got := WeekStart(sun, seoul).Format("2006-01-02"); got != "2026-11-23" {
		t.Errorf("sunday's week %s", got)
	}
	if got := WeekStart(sun.Add(30*time.Minute), seoul); got.Format(time.RFC3339) != "2026-11-30T00:00:00+09:00" {
		t.Errorf("monday's week %s", got)
	}
	// the same instant in UTC is Sunday 14:30 → the week before in UTC
	if got := WeekStart(sun, time.UTC).Format("2006-01-02"); got != "2026-11-23" {
		t.Errorf("utc week %s", got)
	}
	if w, err := ParseWeek("2026-12-03", sun, seoul); err != nil || w.Format("2006-01-02") != "2026-11-30" {
		t.Errorf("parse a Thursday: %v %v", w, err)
	}
	if _, err := ParseWeek("12/03", sun, seoul); !errors.Is(err, cards.ErrInvalid) {
		t.Errorf("bad week: %v", err)
	}
}

func TestWorkspaceLocation(t *testing.T) {
	db := openDB(t)
	if loc := WorkspaceLocation(ctx, db); loc.String() != "Asia/Seoul" {
		t.Errorf("default %s", loc)
	}
	mustExec(t, db, `INSERT INTO settings (key, value) VALUES (?, 'Europe/Berlin')`, SettingTimeZone)
	if loc := WorkspaceLocation(ctx, db); loc.String() != "Europe/Berlin" {
		t.Errorf("set %s", loc)
	}
	mustExec(t, db, `UPDATE settings SET value = 'Mars/Base' WHERE key = ?`, SettingTimeZone)
	if loc := WorkspaceLocation(ctx, db); loc.String() != "Asia/Seoul" {
		t.Errorf("unknown zone falls back: %s", loc)
	}
}

func TestDigestWeek(t *testing.T) {
	db := openDB(t)
	seoul, _ := time.LoadLocation("Asia/Seoul")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, seoul) // Wednesday
	start := WeekStart(now, seoul)                    // 11/30 00:00 KST = 11/29 15:00Z

	mustExec(t, db, `INSERT INTO identities (id, workspace_id, display_name) VALUES ('i1', ?, '김결제')`, ws)
	mustExec(t, db, `INSERT INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed) VALUES
		('aaa1111', 's1', 'i1', '2026-11-20T01:00:00.000Z', 'feat: 세션', 0, 1),
		('ccc3333', 's1', 'i1', '2026-11-28T01:00:00.000Z', 'fix: 세션 30분 → 60분 (#42)'||char(10)||'본문', 0, 1),
		('ddd4444', 's1', 'i1', '2026-11-28T02:00:00.000Z', 'docs: 다른 파일', 0, 1),
		('bbb2222', 's1', 'i1', '2026-11-29T01:00:00.000Z', 'Merged in fix (pull request #7)', 1, 0)`)
	mustExec(t, db, `INSERT INTO commit_files (source_id, sha, path) VALUES ('s1', 'aaa1111', 'src/session.ts'), ('s1', 'ccc3333', 'src/session.ts'), ('s1', 'ddd4444', 'README.md')`)
	code := func(quote string) string {
		ev := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindCodeSpan, SourceID: "s1", Quote: quote,
			Locator: evidence.Locator{Repo: "orbit-api", Path: "src/session.ts", StartLine: 2, EndLine: 2}, Anchor: evidence.Anchor{ContentVersion: "bbb2222"}}
		if err := evidence.Save(ctx, db, &ev); err != nil {
			t.Fatal(err)
		}
		return ev.ID
	}
	refs := func(claimID string) {
		mustExec(t, db, `UPDATE recheck_events SET before_ref = 'orbit-api:src/session.ts:2-2@aaa1111', after_ref = 'orbit-api:src/session.ts:2-2@bbb2222' WHERE claim_id = ?`, claimID)
	}

	// 1. a person confirmed it; the value changed this week → 다시 볼 것 (확정됨)
	ev1 := code("export const SESSION_TIMEOUT_MIN = 60")
	recheck := newCard(t, db, "policy", "세션 만료", "", cards.NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{ev1}})
	doReview(t, db, recheck.Claims[0].ID, cards.VerdictConfirmed, "")
	mustExec(t, db, `UPDATE claims SET status = ? WHERE id = ?`, cards.NeedsRecheck, recheck.Claims[0].ID)
	event(t, db, recheck.Claims[0].ID, ev1, cards.ReasonSpanChanged, cards.Confirmed, "2026-11-29T15:30:00.000Z",
		"- export const SESSION_TIMEOUT_MIN = 30\n+ export const SESSION_TIMEOUT_MIN = 60")
	refs(recheck.Claims[0].ID)

	// 2. machine-checked; the text moved but still holds → 자동 재확인됨 (자동 확인)
	ev2 := code("export const sessionTimeoutMin = 30")
	auto := newCard(t, db, "system", "orbit-api/src/session", "", cards.NewClaim{Text: "오류 문구: '세션이 끝났어요'", EvidenceIDs: []string{ev2}})
	mustExec(t, db, `UPDATE claims SET status = ? WHERE id = ?`, cards.AutoConfirmed, auto.Claims[0].ID)
	event(t, db, auto.Claims[0].ID, ev2, cards.ReasonRecheckedAuto, cards.AutoConfirmed, "2026-12-01T03:00:00.000Z", "")

	// 3. an event from before from_status, then a person confirmed it again → 다시 확인함 (확정됨, from the reviews)
	ev3 := code("export const LIMIT = 5")
	again := newCard(t, db, "decision", "한도 5", "", cards.NewClaim{Text: "한도는 5다.", EvidenceIDs: []string{ev3}})
	doReview(t, db, again.Claims[0].ID, cards.VerdictConfirmed, "")
	mustExec(t, db, `UPDATE reviews SET at = '2026-11-25T00:00:00.000Z' WHERE target_id = ?`, again.Claims[0].ID)
	mustExec(t, db, `UPDATE claims SET status = ? WHERE id = ?`, cards.NeedsRecheck, again.Claims[0].ID)
	event(t, db, again.Claims[0].ID, ev3, cards.ReasonSpanChanged, "", "2026-12-01T04:00:00.000Z", "")
	doReview(t, db, again.Claims[0].ID, cards.VerdictConfirmed, "")

	// left out: an unreviewed claim's reextract, an orphaned claim nobody had checked, last week's change, an archived card
	ev4 := code("x")
	draft := newCard(t, db, "policy", "초안", "", cards.NewClaim{Text: "초안 문장", EvidenceIDs: []string{ev4}})
	event(t, db, draft.Claims[0].ID, ev4, cards.ReasonReextract, cards.Unreviewed, "2026-12-01T05:00:00.000Z", "")
	event(t, db, draft.Claims[0].ID, ev4, cards.ReasonOrphaned, cards.Unreviewed, "2026-12-01T05:00:00.000Z", "")
	event(t, db, draft.Claims[0].ID, ev4, cards.ReasonOrphaned, "", "2026-12-01T05:00:00.000Z", "")
	ev5 := code("y")
	last := newCard(t, db, "policy", "지난주 규칙", "", cards.NewClaim{Text: "지난주 문장", EvidenceIDs: []string{ev5}})
	mustExec(t, db, `UPDATE claims SET status = ? WHERE id = ?`, cards.NeedsRecheck, last.Claims[0].ID)
	event(t, db, last.Claims[0].ID, ev5, cards.ReasonSpanChanged, cards.Confirmed, "2026-11-29T14:59:59.000Z", "") // Sunday 23:59 KST
	ev6 := code("z")
	gone := newCard(t, db, "policy", "보관한 규칙", "", cards.NewClaim{Text: "보관 문장", EvidenceIDs: []string{ev6}})
	event(t, db, gone.Claims[0].ID, ev6, cards.ReasonSpanChanged, cards.Confirmed, "2026-12-01T06:00:00.000Z", "")
	mustExec(t, db, `UPDATE cards SET archived_at = '2026-12-01T07:00:00.000Z' WHERE id = ?`, gone.ID)

	d, err := BuildDigest(ctx, db, start, now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Week != "2026-11-30" || d.Prev != "2026-11-23" || d.Next != "" || !d.Current || d.TimeZone != "Asia/Seoul" ||
		d.Count != 3 || d.Changes != 3 || d.Recheck != 1 || d.Auto != 1 {
		t.Fatalf("digest %+v", d)
	}
	got := []string{}
	for _, it := range d.Items {
		got = append(got, it.Title+"|"+it.WasLabel+"|"+it.StateLabel)
	}
	want := []string{"세션 만료|확정됨|다시 볼 것", "한도 5|확정됨|다시 확인함", "세션이 끝났어요|자동 확인|자동 재확인됨"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("items %q, want %q", got, want)
		}
	}
	first := d.Items[0].Changes[0]
	if first.What != "이전 「export const SESSION_TIMEOUT_MIN = 30」 → 지금 「export const SESSION_TIMEOUT_MIN = 60」" ||
		first.Where != "orbit-api · src/session.ts:2" || first.Why != "확정했던 규칙의 코드가 바뀌었어요" {
		t.Errorf("change %+v", first)
	}
	// the newest commit touching the file between the pins (not the merge, not another file)
	if c := first.Commit; c == nil || c.SHA != "ccc3333" || c.Title != "fix: 세션 30분 → 60분 (#42)" || c.Author != "김결제" || c.PR != 42 {
		t.Errorf("commit %+v", first.Commit)
	}
	if ch := d.Items[2].Changes[0]; ch.Why != "코드가 바뀌었지만 같은 값이라 자동으로 다시 확인했어요" {
		t.Errorf("auto change %+v", ch)
	}

	// last week: only the Sunday-night change
	prev, err := BuildDigest(ctx, db, start.AddDate(0, 0, -7), now)
	if err != nil || prev.Count != 1 || prev.Items[0].Title != "지난주 규칙" || prev.Next != "2026-11-30" || prev.Current {
		t.Fatalf("last week %+v err %v", prev, err)
	}
	if n, err := WeekCount(ctx, db, start); err != nil || n != 3 {
		t.Fatalf("week count %d err %v", n, err)
	}
}

func TestDigestPROf(t *testing.T) {
	for msg, want := range map[string]int{"fix: x (#42)": 42, "Merged in a (pull request #349)\n\nbody": 349, "issue #3 mentioned": 0, "": 0} {
		if got := prOf(msg); got != want {
			t.Errorf("prOf(%q) = %d, want %d", msg, got, want)
		}
	}
	if p := refPath("item:x@1", "orbit-api:src/a/b.ts:12-14@abc"); p != "src/a/b.ts" {
		t.Errorf("refPath %q", p)
	}
	if c := refCommit("orbit-api:src/a/b.ts:12-14@abc"); c != "abc" {
		t.Errorf("refCommit %q", c)
	}
}
