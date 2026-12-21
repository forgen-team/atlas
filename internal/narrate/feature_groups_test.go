package narrate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/outlang"
)

type outGroup = struct {
	Name  string   `json:"name"`
	Line  string   `json:"line"`
	Order []string `json:"order"`
	Other []string `json:"other"`
}

func TestGroupsFromOutputKeepsEachFeatureOnce(t *testing.T) {
	list := []flow.Feature{{ID: "order", AreaName: "shop"}, {ID: "pay", AreaName: "shop"}, {ID: "login", AreaName: "auth"}, {ID: "cart", AreaName: "shop"},
		{ID: "stray", AreaName: "misc", Sources: []string{"api"}}}
	refs := map[string]string{"F1": "order", "F2": "pay", "F3": "login", "F4": "cart", "F5": "stray"}
	var out featureGroupsOutput
	out.Groups = append(out.Groups,
		outGroup{Name: "주문·결제", Order: []string{"F1", "F2", "F9"}},
		outGroup{Name: "로그인", Order: []string{"F3"}, Other: []string{"F1"}},
	)
	d := groupsFromOutput(out, refs, list, outlang.KO)
	if len(d.Groups) != 3 || d.Groups[0].ID != "g1" || d.Groups[1].ID != "g2" {
		t.Fatalf("groups %+v", d.Groups)
	}
	if got := d.Groups[0].Order; len(got) != 2 || got[0] != "order" || got[1] != "pay" {
		t.Errorf("g1 order %v", got)
	}
	if got := d.Groups[1].Other; len(got) != 0 {
		t.Errorf("order is already in g1, got g2 other %v", got)
	}
	// left out by the model: goes where its area's features went
	if got := d.Groups[0].Other; len(got) != 1 || got[0] != "cart" {
		t.Errorf("g1 other %v", got)
	}
	// no group shares its area or repository: the unsorted group, not the last group
	if u := d.Groups[2]; u.ID != UnsortedGroupID || u.Name != "미분류" || len(u.Other) != 1 || u.Other[0] != "stray" {
		t.Errorf("unsorted %+v", u)
	}
}

func TestApplyGroupsEdits(t *testing.T) {
	list := []flow.Feature{{ID: "order"}, {ID: "pay"}, {ID: "login"}, {ID: "new"}}
	d := FeatureGroupsDraft{Groups: []draftGroup{
		{ID: "g1", Name: "주문", Order: []string{"order", "pay"}, Other: []string{}},
		{ID: "g2", Name: "로그인", Order: []string{"login"}, Other: []string{}},
	}}
	e := FeatureGroupEdits{Names: map[string]string{"g2": "계정"}, Moves: map[string]string{"pay": "g2", "login": "gone"}}
	got := applyGroups(d, e, list, outlang.KO)
	if got[1].Name != "계정" || !got[1].Renamed {
		t.Errorf("rename: %+v", got[1])
	}
	if len(got[0].Steps) != 1 || got[0].Steps[0].ID != "order" {
		t.Errorf("g1 steps %+v", got[0].Steps)
	}
	if len(got[1].Steps) != 1 || got[1].Steps[0].ID != "login" {
		t.Errorf("a move to an unknown group is ignored: %+v", got[1].Steps)
	}
	if o := got[1].Other; len(o) != 1 || o[0] != "pay" {
		t.Errorf("g2 other %v (moved in)", o)
	}
	// found after grouping, sharing no area or repository: not the last group but "미분류"
	if len(got) != 3 || got[2].ID != UnsortedGroupID || got[2].Name != "미분류" || len(got[2].Other) != 1 || got[2].Other[0] != "new" {
		t.Errorf("unsorted %+v", got)
	}
}

// A feature found after the grouping goes to the group with most features of its
// code area, else to the group holding at least half of its repository's features.
func TestApplyGroupsNewFeatureFindsItsHome(t *testing.T) {
	list := []flow.Feature{
		{ID: "order", AreaName: "shop", Sources: []string{"api"}}, {ID: "pay", AreaName: "shop", Sources: []string{"api"}},
		{ID: "login", AreaName: "auth", Sources: []string{"api"}},
		{ID: "chat", AreaName: "chat", Sources: []string{"chat-api"}}, {ID: "room", Sources: []string{"chat-api"}},
		{ID: "refund", AreaName: "shop", Sources: []string{"api"}}, // new: area shop → g1
		{ID: "notice", Sources: []string{"chat-api"}},              // new: no area, repo chat-api all in g3 → g3
		{ID: "misc", Sources: []string{"api"}},                     // new: repo api split 2:1 → g1 holds half or more → g1
		{ID: "lost", Sources: []string{"other"}},                   // new: nothing shared → unsorted
	}
	d := FeatureGroupsDraft{Groups: []draftGroup{
		{ID: "g1", Name: "주문", Order: []string{"order", "pay"}, Other: []string{}},
		{ID: "g2", Name: "계정", Order: []string{"login"}, Other: []string{}},
		{ID: "g3", Name: "채팅", Order: []string{"chat"}, Other: []string{"room"}},
	}}
	got := applyGroups(d, FeatureGroupEdits{}, list, outlang.EN)
	want := map[string][]string{"g1": {"refund", "misc"}, "g2": nil, "g3": {"room", "notice"}, UnsortedGroupID: {"lost"}}
	if len(got) != 4 {
		t.Fatalf("groups %+v", got)
	}
	for _, g := range got {
		if fmt.Sprint(g.Other) != fmt.Sprint(nonNil(want[g.ID])) {
			t.Errorf("%s other %v, want %v", g.ID, g.Other, want[g.ID])
		}
	}
	if got[3].Name != "Unsorted" {
		t.Errorf("unsorted name %q", got[3].Name)
	}
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

var (
	featureRefLine = regexp.MustCompile(`(?m)^(F\d+) · ([^·]+) · `)
	groupRefLine   = regexp.MustCompile(`(?m)^(G\d+) · ([^·\n]+)`)
)

// fakeGrouping answers the grouping prompts: groups are named after the first
// word of feature names ("shop-12" → "shop"); assign puts each feature into the
// group of its word; drop leaves features out of assign answers.
func fakeGrouping(words []string, drop func(name string) bool) func(int, string, string) string {
	return func(_ int, system, user string) string {
		word := func(name string) string { return strings.SplitN(strings.TrimSpace(name), "-", 2)[0] }
		switch {
		case strings.Contains(system, "Task: name"):
			var gs []map[string]string
			for _, w := range words {
				gs = append(gs, map[string]string{"name": w, "line": w + " 일"})
			}
			b, _ := json.Marshal(map[string]any{"groups": gs})
			return string(b)
		case strings.Contains(system, "Task: put each feature"):
			gid := map[string]string{}
			for _, m := range groupRefLine.FindAllStringSubmatch(user, -1) {
				gid[strings.TrimSpace(m[2])] = m[1]
			}
			by := map[string][]string{}
			for _, m := range featureRefLine.FindAllStringSubmatch(user, -1) {
				if drop != nil && drop(strings.TrimSpace(m[2])) {
					continue
				}
				if g, ok := gid[word(m[2])]; ok {
					by[g] = append(by[g], m[1])
				}
			}
			var gs []map[string]any
			for g, refs := range by {
				gs = append(gs, map[string]any{"id": g, "order": []string{}, "other": refs})
			}
			b, _ := json.Marshal(map[string]any{"groups": gs})
			return string(b)
		case strings.Contains(system, "Task: split"):
			var a, b []string
			for i, m := range featureRefLine.FindAllStringSubmatch(user, -1) {
				if i%2 == 0 {
					a = append(a, m[1])
				} else {
					b = append(b, m[1])
				}
			}
			out, _ := json.Marshal(map[string]any{"groups": []map[string]any{
				{"name": "앞쪽", "line": "앞", "order": []string{}, "other": a},
				{"name": "뒤쪽", "line": "뒤", "order": []string{}, "other": b},
			}})
			return string(out)
		}
		return `{}`
	}
}

func manyFeatures(counts map[string]int, order []string) []flow.Feature {
	var list []flow.Feature
	for _, w := range order {
		for i := 0; i < counts[w]; i++ {
			list = append(list, flow.Feature{ID: fmt.Sprintf("%s-%d", w, i), Name: fmt.Sprintf("%s-%d", w, i), AreaName: w, Sources: []string{"api"}})
		}
	}
	return list
}

func groupSizes(d FeatureGroupsDraft) map[string]int {
	out := map[string]int{}
	for _, g := range d.Groups {
		out[g.Name] = len(g.Order) + len(g.Other)
	}
	return out
}

// Past featureGroupsOneCall features the groups are made first and the
// features handed out featureGroupsBatch at a time; the ones a batch leaves out
// go to their area's group, never to the last group.
func TestGroupFeaturesInBatches(t *testing.T) {
	db := openDB(t)
	words := []string{"shop", "auth", "chat", "stock", "admin", "report"}
	counts := map[string]int{"shop": 30, "auth": 25, "chat": 25, "stock": 20, "admin": 20, "report": 20}
	list := manyFeatures(counts, words)
	f := newFake(t, fakeGrouping(words, func(name string) bool { return strings.HasSuffix(name, "-3") }))
	c := client(t, db, f, nil)
	d, err := GroupFeatures(ctx, db, c, list)
	if err != nil {
		t.Fatal(err)
	}
	// 1 define + ceil(140/80)=2 assign calls; no group over 40%: no split
	if f.count() != 3 {
		t.Errorf("calls %d, want 3", f.count())
	}
	got := groupSizes(d)
	for _, w := range words {
		if got[w] != counts[w] {
			t.Errorf("%s holds %d, want %d (%v)", w, got[w], counts[w], got)
		}
	}
	if _, ok := got["미분류"]; ok {
		t.Errorf("every left-out feature shares an area with a group: %v", got)
	}
}

// A group holding more than 40% of the features is split by the model; a
// group a person renamed is kept.
func TestGroupFeaturesSplitsASkewedGroup(t *testing.T) {
	db := openDB(t)
	words := []string{"shop", "auth", "chat", "stock", "admin", "report"}
	counts := map[string]int{"shop": 80, "auth": 10, "chat": 10, "stock": 10, "admin": 10, "report": 10}
	list := manyFeatures(counts, words)
	f := newFake(t, fakeGrouping(words, nil))
	c := client(t, db, f, nil)
	d, err := GroupFeatures(ctx, db, c, list)
	if err != nil {
		t.Fatal(err)
	}
	got := groupSizes(d)
	if got["앞쪽"] != 40 || got["뒤쪽"] != 40 || got["shop"] != 0 {
		t.Errorf("shop (80 of 130) not split: %v", got)
	}
	if d.Groups[0].ID != "g1" || d.Groups[0].Name != "앞쪽" || d.Groups[1].ID != "g7" {
		t.Errorf("the first part keeps the id, the rest get new ones: %+v %+v", d.Groups[0].ID, d.Groups[1].ID)
	}
	// renamed by a person: kept whole
	db2 := openDB(t)
	exec(t, db2, `INSERT INTO settings (key, value) VALUES (?, ?)`, KeyFeatureGroupEdits, `{"names":{"g1":"가게"},"moves":{}}`)
	f2 := newFake(t, fakeGrouping(words, nil))
	d2, err := GroupFeatures(ctx, db2, client(t, db2, f2, nil), list)
	if err != nil {
		t.Fatal(err)
	}
	if got := groupSizes(d2); got["shop"] != 80 {
		t.Errorf("renamed group split: %v", got)
	}
}

// Features found after the grouping are handed out to the stored groups (names,
// ids and people's edits kept), only the new ones are sent, and a second run
// sends nothing.
func TestAssignNewFeatures(t *testing.T) {
	db := openDB(t)
	stored := FeatureGroupsDraft{GeneratedAt: "t0", Model: "m", Groups: []draftGroup{
		{ID: "g1", Name: "shop", Line: "주문", Order: []string{"shop-0"}, Other: []string{"shop-1"}},
		{ID: "g2", Name: "auth", Line: "계정", Order: []string{"auth-0"}, Other: []string{}},
		{ID: "g3", Name: "chat", Line: "채팅", Order: []string{"chat-0"}, Other: []string{}},
	}}
	if err := saveFeatureGroups(ctx, db, "old-hash", "m", nil, stored); err != nil {
		t.Fatal(err)
	}
	edits := `{"names":{"g3":"사내 채팅"},"moves":{"auth-9":"g3","shop-1":"g2"}}`
	exec(t, db, `INSERT INTO settings (key, value) VALUES (?, ?)`, KeyFeatureGroupEdits, edits)
	list := manyFeatures(map[string]int{"shop": 6, "auth": 4, "chat": 3}, []string{"shop", "auth", "chat"})
	list = append(list, flow.Feature{ID: "auth-9", Name: "auth-9", AreaName: "auth"}, flow.Feature{ID: "lost", Name: "zzz-lost", Sources: []string{"elsewhere"}})
	var sent []string
	f := newFake(t, func(n int, system, user string) string {
		sent = append(sent, user)
		return fakeGrouping([]string{"shop", "auth", "chat"}, func(name string) bool { return name == "shop-5" })(n, system, user)
	})
	c := client(t, db, f, nil)
	res, err := AssignNewFeatures(ctx, db, c, list)
	if err != nil {
		t.Fatal(err)
	}
	// new: shop-2..5, auth-1..3, chat-1..2, lost (auth-9 was moved by a person)
	if res.New != 10 || f.count() != 1 {
		t.Fatalf("result %+v, calls %d", res, f.count())
	}
	if strings.Contains(sent[0], "auth-9") || strings.Contains(sent[0], "shop-0") {
		t.Errorf("only new features are sent: %s", sent[0])
	}
	d, hash, err := loadFeatureGroups(ctx, db)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if hash != "old-hash" || d.GeneratedAt != "t0" {
		t.Errorf("stored hash/time changed: %s %s", hash, d.GeneratedAt)
	}
	got := groupSizes(*d)
	if got["shop"] != 6 || got["auth"] != 4 || got["chat"] != 3 || got["미분류"] != 1 {
		t.Errorf("sizes %v (shop-5 left out by the model goes to its area's group)", got)
	}
	if d.Groups[0].ID != "g1" || d.Groups[1].ID != "g2" || d.Groups[2].ID != "g3" || d.Groups[3].ID != UnsortedGroupID {
		t.Errorf("ids %+v", d.Groups)
	}
	e, err := LoadFeatureGroupEdits(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(e); string(b) != edits {
		t.Errorf("edits changed: %s", b)
	}
	shown := applyGroups(*d, e, list, outlang.KO)
	if shown[2].Name != "사내 채팅" || !strings.Contains(fmt.Sprint(shown[2].Other), "auth-9") || !strings.Contains(fmt.Sprint(shown[1].Other), "shop-1") {
		t.Errorf("edits not laid over: %+v", shown)
	}
	// nothing new: nothing sent
	if res, err := AssignNewFeatures(ctx, db, c, list); err != nil || res.New != 0 || f.count() != 1 {
		t.Errorf("second run %+v %v, calls %d", res, err, f.count())
	}
}

// The names and groups job is queued where the model may be called, once at a time.
func TestQueueFeatureGroups(t *testing.T) {
	db := openDB(t)
	f := newFake(t, func(int, string, string) string { return `{}` })
	client(t, db, f, nil)
	// without groups too: the job names the features sharing a name
	for range 2 {
		if err := QueueFeatureGroups(ctx, db, "ws1"); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND state = 'queued'`, FeatureGroupsJobKind); n != 1 {
		t.Errorf("queued %d, want 1", n)
	}
}
