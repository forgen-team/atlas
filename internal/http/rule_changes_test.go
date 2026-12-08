package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/review"
)

func TestRuleChangesDigestAndToday(t *testing.T) {
	before := i18n.Current()
	i18n.SetLang(i18n.Korean) // the review package's screen text is checked in Korean
	t.Cleanup(func() { i18n.SetLang(before) })
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	src := addGit(t, ws)
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), src)
	seedKnowledge(t, ws) // "결제 금액 계산" is needs_recheck
	var claimID, evID string
	if err := ws.DB().QueryRow(`SELECT cl.id, ce.evidence_id FROM claims cl JOIN cards c ON c.id = cl.card_id JOIN claim_evidence ce ON ce.claim_id = cl.id
		WHERE c.title = '결제 금액 계산'`).Scan(&claimID, &evID); err != nil {
		t.Fatal(err)
	}
	dbExec(t, ws, `INSERT INTO recheck_events (claim_id, evidence_id, reason, diff, created_at, from_status) VALUES (?, ?, ?, ?, ?, ?)`,
		claimID, evID, cards.ReasonDocChanged, "- 세션은 30분 후 만료\n+ 세션은 60분 후 만료", id.Now(), cards.Confirmed)
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var d review.Digest
	if code := send(t, h, "GET", "/v1/workspaces/"+ws.ID+"/rule-changes", "", &d); code != http.StatusOK {
		t.Fatalf("digest: %d", code)
	}
	if !d.Current || d.Count != 1 || d.Recheck != 1 || d.Items[0].Title != "결제 금액 계산" || d.Items[0].StateLabel != "다시 볼 것" ||
		d.Items[0].Changes[0].What != "이전 「세션은 30분 후 만료」 → 지금 「세션은 60분 후 만료」" {
		t.Fatalf("digest %+v", d)
	}
	var prev review.Digest
	if code := send(t, h, "GET", "/v1/workspaces/"+ws.ID+"/rule-changes?week="+d.Prev, "", &prev); code != http.StatusOK || prev.Count != 0 || prev.Next != d.Week {
		t.Fatalf("last week %d %+v", code, prev)
	}
	if code := send(t, h, "GET", "/v1/workspaces/"+ws.ID+"/rule-changes?week=nope", "", nil); code != http.StatusBadRequest {
		t.Fatalf("bad week: %d", code)
	}

	// the app's 오늘: 규칙 바뀜 with this week's count and the top rows
	list, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	c := list[len(list)-1]
	if c.ID != "changes" || c.Kind != "read" || c.Title != "규칙 바뀜" || *c.Count != 1 || len(c.Rows) != 1 || c.More.Href != "/knowledge?tab=changes" {
		t.Fatalf("changes card %+v", c)
	}
	if r := c.Rows[0]; r.Title != "결제 금액 계산" || r.Tone != "warning" || !strings.HasPrefix(r.Href, "/knowledge?tab=changes&card=") || !strings.HasSuffix(r.Meta, "다시 볼 것") {
		t.Fatalf("changes row %+v", r)
	}

	// the Witems home: the count and workspace names only
	shell, raw := getCards(t, h, "/v1/today-cards")
	if ids(shell) != "review,changes" || *shell[1].Count != 1 || shell[1].Rows[0].Title != "이번 주 규칙 바뀜 1건" || shell[1].Rows[0].Meta != "Orbit 주문" {
		t.Fatalf("shell %s %+v", ids(shell), shell)
	}
	for _, private := range []string{"결제 금액", "세션", "다시 볼 것"} {
		if strings.Contains(raw, private) {
			t.Fatalf("shell carries %q: %s", private, raw)
		}
	}

	// next week the bundle stays, empty
	later := &todayAPI{m: m, now: func() time.Time { return time.Now().AddDate(0, 0, 7) }}
	empty, err := later.changesCard(t.Context(), ws, "", later.now())
	if err != nil || *empty.Count != 0 || len(empty.Rows) != 0 {
		t.Fatalf("next week %+v err %v", empty, err)
	}
}
