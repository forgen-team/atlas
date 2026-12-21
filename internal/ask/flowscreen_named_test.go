package ask

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestScreenRootsNamedChain: a client called by a mutation hook that many
// panels use directly reaches, past the usual hops and roots, the page that
// sends it through a function named with the question's words (use저장요청 →
// use저장 → Board.vue), with those functions as its chain; the page
// reached so scores over the shortcuts, and the places named with the
// question's words come first of one priority.
func TestScreenRootsNamedChain(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'fe', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	sym := map[string]int64{}
	id := int64(0)
	add := func(path, name string) {
		id++
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'N', ?, 'ts', 20, ?)`, id, path, fmt.Sprint("h", id))
		exec(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, ?, 'function', ?, ?, 1, 20, 'x')`, 100+id, id, name, path+"#"+name)
		sym[name] = 100 + id
	}
	call := func(from, to string) {
		exec(`INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'call_resolved', 'static', 5, '{}')`,
			sym[from], sym[from]-100, sym[to], sym[to]-100)
	}
	add("src/apis/pay.ts", "postPay")
	add("src/queries/mutations.ts", "usePayMutation")
	call("usePayMutation", "postPay")
	for i := range screenRoots + 1 {
		name := fmt.Sprintf("Panel%d", i)
		add(fmt.Sprintf("src/a/%s.vue", name), name)
		call(name, "usePayMutation")
	}
	add("src/views/board/save/use저장요청.ts", "use저장요청")
	add("src/views/board/save/use저장.ts", "use저장")
	add("src/views/board/Board.vue", "Board")
	call("use저장요청", "usePayMutation")
	call("use저장", "use저장요청")
	call("Board", "use저장")

	s := searcher{db: db, concepts: []Concept{{Key: "저장", Terms: []string{"save", "저장"}}}}
	snaps := map[string]string{"fe": "N"}
	callers := []flow.Step{{Source: "fe", Sub: "src/apis/pay.ts:3"}}
	roots, err := s.screenRoots(ctx, snaps, callers)
	if err != nil {
		t.Fatal(err)
	}
	var board *screen
	for _, r := range roots {
		if r.path == "src/views/board/Board.vue" {
			board = r
		} else if r.via != 0 {
			t.Errorf("a shortcut %s is reached through a named function", r.path)
		}
	}
	if board == nil {
		t.Fatalf("the page sending it through use저장 is not a root: %d roots", len(roots))
	}
	if board.via == 0 || len(board.chain) != 2 || board.chain[0].name != "use저장요청" || board.chain[1].name != "use저장" {
		t.Errorf("board via %d chain %+v", board.via, board.chain)
	}
	if !board.far {
		t.Errorf("the page found past the usual roots is not far")
	}
	for _, r := range roots {
		if r != board && r.far {
			t.Errorf("a usual root %s is far", r.path)
		}
	}
	// with no question word on the way, only the usual roots
	s.concepts = []Concept{{Key: "결제", Terms: []string{"결제"}}}
	if roots, err = s.screenRoots(ctx, snaps, callers); err != nil {
		t.Fatal(err)
	}
	if len(roots) != screenRoots {
		t.Errorf("roots %d, want %d", len(roots), screenRoots)
	}
}

// TestPlacesNamedFirst: of one priority, the places named with the
// question's words are listed first, so a kind's bound keeps them.
func TestPlacesNamedFirst(t *testing.T) {
	a := &around{s: searcher{concepts: []Concept{{Key: "견적", Terms: []string{"quotation", "견적"}}}}, snaps: map[string]string{}, known: map[string]bool{}, cands: map[string]*aroundCand{}}
	for i := range aroundCaps["part"] {
		a.add(prioForm, "part", aroundFile{int64(i + 1), "N", fmt.Sprintf("src/board/Part%d.vue", i)}, 0, "", "")
	}
	a.add(prioForm, "part", aroundFile{99, "N", "src/board/QuotationTable.vue"}, 0, "", "")
	a.add(prioDeep, "part", aroundFile{98, "N", "src/board/QuotationRow.vue"}, 0, "", "")
	got := a.places()
	if len(got) != aroundCaps["part"] || got[0].Path != "src/board/QuotationTable.vue" {
		t.Fatalf("places %d, first %+v", len(got), got[0])
	}
	for _, p := range got {
		if p.Path == "src/board/QuotationRow.vue" {
			t.Errorf("a named place of a later priority went before the earlier ones")
		}
	}
}

// TestSortTraced: a chain storing the question's subject goes first, the
// rest by score.
func TestSortTraced(t *testing.T) {
	bare := []traced{{key: "GET /a", score: 300}, {key: "POST /n", score: 100, bare: true}, {key: "POST /s", score: 50, stores: true}}
	sortTraced(bare)
	if bare[0].key != "POST /s" || bare[1].key != "POST /n" {
		t.Errorf("stores, then a name saying a code-less word, then score: %v", bare)
	}
	list := []traced{{key: "GET /a", score: 300}, {key: "POST /save", score: 200, stores: true}, {key: "GET /b", score: 250}}
	sortTraced(list)
	var got []string
	for _, l := range list {
		got = append(got, l.key)
	}
	if fmt.Sprint(got) != "[POST /save GET /a GET /b]" {
		t.Errorf("order %v", got)
	}
}

// TestFocusNums: of a far page's lines, those naming the question's words
// are kept first, the rest fill up in order, all in line order.
func TestFocusNums(t *testing.T) {
	s := searcher{concepts: []Concept{{Key: "견적", Terms: []string{"quotation", "견적"}}}}
	lines := []string{"a", "b", "<Quotation />", "c", "d", "견적 저장", "e"}
	got := s.focusNums(lines, []int{1, 2, 3, 4, 5, 6, 7}, 4)
	if fmt.Sprint(got) != "[1 2 3 6]" {
		t.Errorf("focus %v", got)
	}
	if got := s.focusNums(lines, []int{1, 3}, 4); fmt.Sprint(got) != "[1 3]" {
		t.Errorf("under the bound %v", got)
	}
}

// TestAroundFocus: under focus the far page's own parts, logic and form
// are kept only when named with the question's words; the named steps'
// helpers (keep) and other kinds stay.
func TestAroundFocus(t *testing.T) {
	a := &around{s: searcher{concepts: []Concept{{Key: "견적", Terms: []string{"quotation", "견적"}}}}, snaps: map[string]string{}, known: map[string]bool{}, cands: map[string]*aroundCand{}, focus: true}
	a.add(prioForm, "part", aroundFile{1, "N", "src/board/Memo.vue"}, 0, "", "")
	a.add(prioForm, "part", aroundFile{2, "N", "src/board/QuotationTable.vue"}, 0, "", "")
	a.add(prioOther, "logic", aroundFile{3, "N", "src/board/useMemo.ts"}, 0, "", "")
	a.add(prioClient, "client", aroundFile{4, "N", "src/apis/record.ts"}, 0, "", "")
	a.keep = true
	a.add(prioClient, "build", aroundFile{5, "N", "src/save/payload.ts"}, 0, "", "")
	a.keep = false
	var got []string
	for _, p := range a.places() {
		got = append(got, filepath.Base(p.Path))
	}
	sort.Strings(got)
	if fmt.Sprint(got) != "[QuotationTable.vue payload.ts record.ts]" {
		t.Errorf("places %v", got)
	}
	a.focus = false
	a.add(prioForm, "part", aroundFile{1, "N", "src/board/Memo.vue"}, 0, "", "")
	if len(a.places()) != 4 {
		t.Errorf("without focus the page's parts stay")
	}
}

// TestTreeKid: a page's parts are its form when it binds values into them;
// under a far root only the parts named with the question's words are.
func TestTreeKid(t *testing.T) {
	s := searcher{concepts: []Concept{{Key: "견적", Terms: []string{"quotation", "견적"}}}}
	memo := &screen{path: "src/board/MemoInput.vue", vmods: 2}
	rx := &screen{path: "src/board/QuotationV2.vue"}
	near, far := &screen{}, &screen{far: true}
	if !s.treeKid(near, memo) || s.treeKid(near, rx) {
		t.Errorf("near root: a bound part is the form, an unbound one is not")
	}
	if s.treeKid(far, memo) || !s.treeKid(far, rx) || rx.named == 0 {
		t.Errorf("far root: only the named part (named %d)", rx.named)
	}
}
