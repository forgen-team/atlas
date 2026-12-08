package flow

import (
	"testing"
	"time"
)

// 기능 페이지의 "알릴 사람"·최근 커밋 수는 영향 분석과 같은 기간(RecentDays)으로 센다.
// 그 기간 안 커밋은 세고, 그 밖의 커밋은 세지 않으며, 기간을 같이 내보낸다(화면이 같은 문구를 쓰게).
func TestFeaturePeopleUseRecentWindow(t *testing.T) {
	db := fixture(t)
	run(t, db, `INSERT INTO identities (id, workspace_id, display_name) VALUES ('I1', 'WS', 'Erin'), ('I2', 'WS', 'Frank')`)
	at := func(days int) string { return time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02T15:04:05Z") }
	for _, c := range []struct {
		sha, who string
		days     int
	}{{"c1", "I1", 60}, {"c2", "I2", RecentDays + 30}} {
		run(t, db, `INSERT INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed) VALUES (?, ?, ?, ?, 'fix', 0, 1)`, c.sha, srcBE, c.who, at(c.days))
		run(t, db, `INSERT INTO commit_files (source_id, sha, path, added, deleted) VALUES (?, ?, 'src/pay/service.ts', 1, 0)`, srcBE, c.sha)
	}
	list, err := Features(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pay *Feature
	for i := range list {
		for _, f := range list[i].Files {
			if f == "shop-backend:src/pay/service.ts" {
				pay = &list[i]
			}
		}
	}
	if pay == nil {
		t.Fatalf("no feature has the service file: %+v", list)
	}
	if pay.Window != "90d" || pay.Changes != 1 {
		t.Errorf("window %q changes %d, want 90d and 1 (60 days ago counts, %d days ago does not)", pay.Window, pay.Changes, RecentDays+30)
	}
	if len(pay.People) != 1 || pay.People[0].Name != "Erin" || pay.People[0].Commits != 1 {
		t.Errorf("people %+v, want Erin with 1 commit", pay.People)
	}
}
