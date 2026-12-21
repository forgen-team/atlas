package ask

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
)

func seedText(t *testing.T, d *sql.DB, files map[string]string) string {
	t.Helper()
	exec := func(q string, args ...any) {
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	src, snap := id.New(), id.New()
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', 'text-web', '{}')`, src, ws)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'c0ffee', ?, 't', 'done')`, snap, src, id.Now())
	for _, p := range sortedKeys(files) {
		sum := sha256.Sum256([]byte(files[p]))
		hash := hex.EncodeToString(sum[:])
		exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, files[p])
		exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', 1, ?)`, snap, p, hash)
	}
	return snap
}

func TestTextPieces(t *testing.T) {
	var got []string
	textPieces("알림을 key=휴무 a가b나다", func(p string) { got = append(got, p) })
	if want := []string{"알림", "림을", "휴무", "나다"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestTextRank: the file whose screen says the question's words goes first,
// whatever ending they carry; tests, prose and files saying none stay out.
func TestTextRank(t *testing.T) {
	d := openDB(t)
	snap := seedText(t, d, map[string]string{
		"src/Marking.vue":      `<button>표시 추가</button> <!-- 학회·휴진 표시를 캘린더에 남긴다 -->`,
		"src/Patient.vue":      `<h1>환자 목록</h1><p>캘린더</p>`,
		"src/util.ts":          `export const add = (a, b) => a + b`,
		"src/Marking.test.ts":  `it('학회 휴진 표시를 캘린더에 남긴다')`,
		"docs/README.md":       `학회 휴진 표시를 캘린더에 남긴다`,
		"src/components/A.vue": `<p>저장</p>`,
	})
	s := searcher{db: d, ws: ws, snapshots: []string{snap}, question: "캘린더에 휴진 표시는 어떻게 남겨?"}
	order, score, err := s.textRank(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"text-web:src/Marking.vue", "text-web:src/Patient.vue"}; !slices.Equal(order, want) {
		t.Errorf("got %v, want %v", order, want)
	}
	if score[order[0]] <= score[order[1]] {
		t.Errorf("scores %v", score)
	}
	// another snapshot group reads its own files
	other := seedOther(t, d)
	s.snapshots = []string{other}
	if order, _, err = s.textRank(ctx); err != nil || len(order) != 0 {
		t.Errorf("other group: %v, %v", order, err)
	}
}

func seedOther(t *testing.T, d *sql.DB) string {
	t.Helper()
	var src string
	if err := d.QueryRow(`SELECT id FROM sources WHERE name = 'text-web'`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	snap := id.New()
	if _, err := d.Exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'beef', ?, 't', 'done')`, snap, src, id.Now()); err != nil {
		t.Fatal(err)
	}
	return snap
}

func textFeature(id string, files ...string) flow.Feature {
	return flow.Feature{ID: id, Files: files, Routes: []flow.FeatureRoute{{Key: "api:GET /" + id, Label: "GET /" + id, Target: "api:" + id + ".ts#get"}}}
}

// TestTextLeader: another feature leads only when its files say clearly more
// of the question than the picked start's; a short question's thin text
// never moves the pick the names and paths made.
func TestTextLeader(t *testing.T) {
	list := []flow.Feature{textFeature("room", "a"), textFeature("tv", "b", "c", "d")}
	best := &traced{key: "api:GET /room"}
	strong := map[string]float64{"a": 12, "b": 40, "c": 40, "d": 40}
	if f, ok := textLeader(list, strong, best); !ok || f.ID != "tv" {
		t.Errorf("strong text: %v %v", f.ID, ok)
	}
	if _, ok := textLeader(list, map[string]float64{"a": 5, "b": 12, "c": 12, "d": 12}, best); ok {
		t.Error("a short question's text moved the pick")
	}
	// one file saying the words in passing is a third of a feature's say
	if _, ok := textLeader(list, map[string]float64{"b": 33}, best); ok {
		t.Error("one file moved the pick")
	}
	// the picked chain's own files count though its feature lists none
	best.tr = flow.Trace{Steps: []flow.Step{{Impact: "e"}, {Impact: "f"}, {Impact: "g"}}}
	strong["e"], strong["f"], strong["g"] = 35, 35, 35
	if _, ok := textLeader(list, strong, best); ok {
		t.Error("the picked chain says as much")
	}
	if f, ok := textLeader(list, strong, nil); !ok || f.ID != "tv" {
		t.Errorf("no pick: %v %v", f.ID, ok)
	}
	if _, ok := textLeader(list, nil, nil); ok {
		t.Error("no text led")
	}
}

// TestTextRoutes: of the feature's APIs, the one whose screen says the
// question's words, then the one doing what it asks.
func TestTextRoutes(t *testing.T) {
	f := flow.Feature{
		Routes: []flow.FeatureRoute{
			{Key: "api:GET /tv", Label: "GET /tv", Target: "api:tv.ts#get"},
			{Key: "api:PUT /tv", Label: "PUT /tv", Target: "api:tv.ts#put"},
			{Key: "api:GET /tv/presence", Label: "GET /tv/presence", Target: "api:tv.ts#presence"},
		},
		Journeys: []flow.FeatureJourney{{File: "web:Setting.vue", Routes: []string{"api:GET /tv", "api:PUT /tv"}}},
	}
	got := textRoutes(f, map[string]float64{"web:Setting.vue": 20, "api:tv.ts": 3}, intentOf("TV 화면 칸을 수정하면 어떻게 돼?"))
	var keys []string
	for _, r := range got {
		keys = append(keys, r.Key)
	}
	if want := []string{"api:PUT /tv", "api:GET /tv", "api:GET /tv/presence"}; !slices.Equal(keys, want) {
		t.Errorf("got %v, want %v", keys, want)
	}
}

// TestTextAround: files the pack shows already are not listed again, and the
// list stops at textPlaces of the ranking.
func TestTextAround(t *testing.T) {
	order := []string{"web:a.vue", "web:dir/b.vue"}
	for range textPlaces {
		order = append(order, "web:dir/b.vue")
	}
	order = append(order, "web:late.vue")
	got := textAround(order, map[string]string{"web": "S"}, map[string]bool{"S:a.vue": true})
	if len(got) != 1 || got[0].Path != "dir/b.vue" || got[0].Label != "b.vue" || got[0].Kind != "text" {
		t.Errorf("got %+v", got)
	}
}

// TestTextNames: the names the files saying the question's words share lead
// to code with no Korean of its own; a name one file alone holds does not.
func TestTextNames(t *testing.T) {
	d := openDB(t)
	snap := seedText(t, d, map[string]string{
		"src/Form.vue":    `<p>휴진 표시</p> closedDayMark`,
		"src/List.vue":    `<p>휴진 표시 목록</p> closedDayMark onlyInList`,
		"src/query.ts":    `export const read = () => db.from(closedDayMark)`,
		"src/alone.ts":    `export const onlyInList = 1`,
		"src/Patient.vue": `<p>환자</p>`,
	})
	s := searcher{db: d, ws: ws, snapshots: []string{snap}, question: "휴진 표시를 바꾸면?"}
	order, score, err := s.textRank(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 || order[2] != "text-web:src/query.ts" {
		t.Errorf("got %v", order)
	}
	if _, ok := score["text-web:src/query.ts"]; ok {
		t.Error("a file only led to says nothing of the question itself")
	}
}

// TestSaid: the lines saying most of the question, without the files skipped.
func TestSaid(t *testing.T) {
	d := openDB(t)
	seedText(t, d, map[string]string{
		"src/Form.vue": strings.Repeat("// 표시\n", 40) + "// 휴진 표시를 캘린더에 남긴다\n" + strings.Repeat("x\n", 40),
		"src/Seen.vue": "// 휴진 표시 캘린더\n",
	})
	got, err := Said(ctx, d, ws, "캘린더 휴진 표시를 바꾸면?", func(_, path string) bool { return path == "src/Seen.vue" })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Locator.Path != "src/Form.vue" || got[0].Locator.Repo != "text-web" || !strings.Contains(got[0].Quote, "캘린더에 남긴다") {
		t.Errorf("got %+v", got)
	}
}
