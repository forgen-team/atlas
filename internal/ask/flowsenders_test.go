package ask

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/internal/flow"
)

// 다른 입구 라우트를 부르는 화면은 질문 낱말이 붙은 것만, 체인 화면과 같은 앱의 것을 먼저,
// 체인 자신의 화면은 빼고, 페이지 폴더를 앞에 두고 senderScreens 개까지만 고른다.
func TestSenderRoots(t *testing.T) {
	s := searcher{concepts: []Concept{{Key: "coupon", Terms: []string{"coupon"}}}}
	callers := []flow.Step{{Source: "web"}, {Source: "admin"}}
	roots := []*screen{
		{id: 1, path: "src/components/CouponPanel.vue", caller: 0},
		{id: 2, path: "src/views/coupon/CouponView.vue", caller: 0},
		{id: 3, path: "src/views/order/OrderView.vue", caller: 0},    // 질문 낱말 없음
		{id: 4, path: "src/views/coupon/CouponAdmin.vue", caller: 1}, // 다른 앱
		{id: 5, path: "src/views/coupon/CouponList.vue", caller: 0},  // 체인 자신의 화면
	}
	paths := func(rs []*screen) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.path)
		}
		return strings.Join(out, ",")
	}
	got := paths(s.senderRoots(roots, callers, "web", map[int64]bool{5: true}))
	if want := "src/views/coupon/CouponView.vue,src/components/CouponPanel.vue"; got != want {
		t.Fatalf("senderRoots = %s, want %s", got, want)
	}
	// 같은 앱에 화면이 없으면 다른 앱의 것을 쓴다
	if got := paths(s.senderRoots(roots[3:4], callers, "web", nil)); got != "src/views/coupon/CouponAdmin.vue" {
		t.Fatalf("other app = %s", got)
	}
	// 질문 낱말이 붙은 화면이 없으면 없다
	if got := s.senderRoots(roots[2:3], callers, "web", nil); len(got) != 0 {
		t.Fatalf("unnamed = %v", paths(got))
	}
	if len(roots) != 5 || roots[2].id != 3 {
		t.Fatal("senderRoots changed its input")
	}
}

// 다른 레포 코드에서 경로 문자열로 찾을 라우트는 두 마디 이상이고 파라미터가 없는 것뿐이다.
func TestSenderPath(t *testing.T) {
	for route, want := range map[string]string{
		"be:POST /private/coupons":         "/private/coupons",
		"be:POST /coupons":                 "",
		"be:POST /private/coupons/:id":     "",
		"be:GET /private/{id}/coupons":     "",
		"be:POST /private/coupons/issue/*": "",
	} {
		if got := senderPath(route); got != want {
			t.Errorf("senderPath(%q) = %q, want %q", route, got, want)
		}
	}
}

// 라우터가 동적으로 여는 페이지는 화면 자신이거나, 화면을 템플릿에 쓰는 파일을 따라 올라가 찾는다.
func TestRoutedPage(t *testing.T) {
	d, snap := repoWorkspace(t, fstest.MapFS{
		"src/router.ts":                   {Data: []byte("export const routes = [\n  { path: '/coupons', component: () => import('./views/coupon/CouponView.vue') },\n]\n")},
		"src/views/coupon/CouponView.vue": {Data: []byte("<template>\n  <CouponPanel />\n</template>\n<script setup lang=\"ts\">\nimport CouponPanel from '../../components/CouponPanel.vue'\n</script>\n")},
		"src/components/CouponPanel.vue":  {Data: []byte("<template>\n  <button @click=\"issue\">issue</button>\n</template>\n<script setup lang=\"ts\">\nconst issue = () => {}\n</script>\n")},
		"src/components/Orphan.vue":       {Data: []byte("<template>\n  <p>x</p>\n</template>\n")},
	})
	s := searcher{db: d, ws: ws}
	page := func(path string) string {
		id, err := s.fileID(ctx, snap, path)
		if err != nil || id == 0 {
			t.Fatalf("file %s: %v", path, err)
		}
		got, err := s.routedPage(ctx, id, map[int64]bool{id: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := page("src/views/coupon/CouponView.vue"); got != "src/views/coupon/CouponView.vue" {
		t.Errorf("routed screen = %q", got)
	}
	if got := page("src/components/CouponPanel.vue"); got != "src/views/coupon/CouponView.vue" {
		t.Errorf("panel = %q, want the page holding it", got)
	}
	if got := page("src/components/Orphan.vue"); got != "" {
		t.Errorf("orphan = %q, want none", got)
	}
}

// 같은 라우트를 부르는 화면 여럿 중, 다른 화면이 템플릿에 그리는 화면은 빼고 바깥 화면만 남긴다.
func TestOutermost(t *testing.T) {
	d, snap := repoWorkspace(t, fstest.MapFS{
		"src/views/claim/ClaimView.vue":   {Data: []byte("<template>\n  <ClaimList />\n</template>\n<script setup lang=\"ts\">\nimport ClaimList from './ClaimList.vue'\n</script>\n")},
		"src/views/claim/ClaimList.vue":   {Data: []byte("<template>\n  <ClaimRow />\n</template>\n<script setup lang=\"ts\">\nimport ClaimRow from './ClaimRow.vue'\n</script>\n")},
		"src/views/claim/ClaimRow.vue":    {Data: []byte("<template>\n  <p>row</p>\n</template>\n")},
		"src/views/result/ResultView.vue": {Data: []byte("<template>\n  <p>result</p>\n</template>\n")},
	})
	s := searcher{db: d, ws: ws}
	scr := func(path string) *screen {
		id, err := s.fileID(ctx, snap, path)
		if err != nil || id == 0 {
			t.Fatalf("file %s: %v", path, err)
		}
		return &screen{id: id, path: path, snap: snap}
	}
	names := func(roots []*screen) string {
		var out []string
		for _, r := range roots {
			out = append(out, fileBase(r.path))
		}
		return strings.Join(out, ",")
	}
	// the row is drawn two levels under the page: only the page and the
	// screen nothing draws are left
	roots := []*screen{scr("src/views/claim/ClaimRow.vue"), scr("src/views/claim/ClaimView.vue"), scr("src/views/result/ResultView.vue")}
	got, err := s.outermost(ctx, roots)
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "ClaimView.vue,ResultView.vue" {
		t.Fatalf("outermost = %q", names(got))
	}
	// alone, a drawn screen stays
	got, err = s.outermost(ctx, roots[:1])
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "ClaimRow.vue" {
		t.Fatalf("alone = %q", names(got))
	}
}

// A route called only by another repository's server code has no screen
// above its callers: screenSenders says so (the senders then come from the
// code naming the route's path). A route a screen calls reports the screen
// even when none is named like the question (no senders listed, no fallback).
func TestScreenSendersNoScreen(t *testing.T) {
	d := openDB(t)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	run(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('SRCS', ?, 'git', 'svc', '{}')`, ws)
	run(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('SNAPS', 'SRCS', 'abc', '2026-01-02T00:00:00Z', '1', 'done')`)
	run(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (801, 'SNAPS', 'src/lib/partner-client.ts', 'ts', 10, 'hs801'), (802, 'SNAPS', 'src/views/orders/OrdersPage.vue', 'vue', 10, 'hs802')`)
	run(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (8011, 801, 'function', 'postOrder', 'src/lib/partner-client.ts#postOrder', 1, 9, 1, 'x')`)
	s := searcher{db: d, ws: ws}
	snaps := map[string]string{"svc": "SNAPS"}
	server := []flow.Step{{Kind: "function", Source: "svc", Sub: "src/lib/partner-client.ts:3"}}
	if got, screens, err := s.screenSenders(ctx, snaps, server, "", nil); err != nil || screens || len(got) != 0 {
		t.Fatalf("server caller: %v screens=%v err=%v", got, screens, err)
	}
	screen := []flow.Step{{Kind: "screen", Source: "svc", Sub: "src/views/orders/OrdersPage.vue:4"}}
	if got, screens, err := s.screenSenders(ctx, snaps, screen, "", nil); err != nil || !screens || len(got) != 0 {
		t.Fatalf("screen caller (not named like the question): %v screens=%v err=%v", got, screens, err)
	}
}
