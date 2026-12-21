package ask

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

func splitPack(sizes map[string]int) Pack {
	var p Pack
	for ref, n := range sizes {
		p.Items = append(p.Items, Item{Ref: ref, Evidence: evidence.Evidence{Quote: strings.Repeat("x", n)}})
	}
	return p
}

func groupIdx(groups [][]resolveTask) [][]int {
	var out [][]int
	for _, g := range groups {
		var ids []int
		for _, t := range g {
			ids = append(ids, t.idx)
		}
		out = append(out, ids)
	}
	return out
}

// A round's tasks split into two groups of about the same size, each in the
// tasks' order; tasks citing the same evidence stay together.
func TestSplitTasksBalancesAndKeepsSharedTogether(t *testing.T) {
	p := splitPack(map[string]int{"E1": 4000, "E2": 3000, "E3": 3000, "E4": 1000, "E5": 1000})
	tasks := []resolveTask{
		{idx: 0, refs: []string{"E1"}},
		{idx: 1, refs: []string{"E2", "E4"}},
		{idx: 2, refs: []string{"E3"}},
		{idx: 3, refs: []string{"E2", "E5"}},
	}
	got := groupIdx(splitTasks(p, tasks, 2))
	if len(got) != 2 {
		t.Fatalf("two groups, got %v", got)
	}
	for _, g := range got {
		for k := 1; k < len(g); k++ {
			if g[k] < g[k-1] {
				t.Errorf("a group keeps the tasks' order: %v", got)
			}
		}
	}
	together := false
	for _, g := range got {
		has := map[int]bool{}
		for _, i := range g {
			has[i] = true
		}
		together = together || has[1] && has[3]
	}
	if !together {
		t.Errorf("tasks 1 and 3 share E2 and go together: %v", got)
	}
}

// One task, or tasks that all lean on the same large evidence, go out whole.
func TestSplitTasksStaysWhole(t *testing.T) {
	p := splitPack(map[string]int{"E1": 9000, "E2": 100, "E3": 100})
	one := []resolveTask{{idx: 0, refs: []string{"E1"}}}
	if got := splitTasks(p, one, 2); len(got) != 1 {
		t.Errorf("one task: one group, got %v", groupIdx(got))
	}
	shared := []resolveTask{{idx: 0, refs: []string{"E1", "E2"}}, {idx: 1, refs: []string{"E1", "E3"}}}
	if got := splitTasks(p, shared, 2); len(got) != 1 {
		t.Errorf("splitting would send E1 twice: one group, got %v", groupIdx(got))
	}
	if got := splitTasks(p, shared, 1); len(got) != 1 {
		t.Errorf("n=1: one group, got %v", groupIdx(got))
	}
}

// Two code unknowns of one round go out as two calls at once, each with
// only its own question; both are settled, and a sentence citing evidence
// only the other call was sent is removed by the check.
func TestResolveRoundSplitsIntoParallelCalls(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	var mu sync.Mutex
	var prompts []string
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			b, _ := json.Marshal(map[string]any{
				"answer": []any{claim("`createAuthToken` 이 토큰을 만든다.", refIn(user, "token.ts"))},
				"unknowns": []any{
					map[string]any{"question": "`refreshToken` 의 만료 일수는 얼마인가요?", "missing": "`refreshToken` 의 만료 값"},
					map[string]any{"question": "`rotateKeys` 는 무엇을 돌려주나요?", "missing": "`rotateKeys` 의 반환 값"},
					map[string]any{"question": "운영에서 하루 몇 번 토큰이 발급되나요?", "missing": "운영 데이터"},
				},
				"unseen": []string{},
			})
			return string(b)
		}
		mu.Lock()
		prompts = append(prompts, user)
		mu.Unlock()
		var resolved []any
		if id := openID(user, "`refreshToken` 의 만료 일수는 얼마인가요?"); id != "" {
			resolved = append(resolved, map[string]any{"id": id, "answer": []any{
				map[string]any{"role": "behavior", "text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refWith(user, "maxAgeDays = 14")}},
			}})
		}
		if id := openID(user, "`rotateKeys` 는 무엇을 돌려주나요?"); id != "" {
			resolved = append(resolved, map[string]any{"id": id, "answer": []any{
				map[string]any{"role": "behavior", "text": "`rotateKeys` 는 `null` 을 돌려준다.", "evidenceIds": []string{refWith(user, "return null")}},
			}})
		}
		b, _ := json.Marshal(map[string]any{"resolved": resolved})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if f.Hits.Load() != 3 || len(prompts) != 2 {
		t.Fatalf("one answer call and the round in two calls, got hits %d prompts %d", f.Hits.Load(), len(prompts))
	}
	for _, p := range prompts {
		if strings.Contains(p, "refreshToken` 의 만료") == strings.Contains(p, "rotateKeys` 는 무엇") {
			t.Errorf("each call holds one of the two questions:\n%s", p)
		}
	}
	for _, u := range turn.Answer.Unknowns {
		if strings.Contains(u.Question, "rotateKeys") || strings.Contains(u.Question, "refreshToken") {
			t.Errorf("settled in a part of the round, still asked: %q", u.Question)
		}
	}
	var texts []string
	for _, c := range turn.Answer.Claims {
		texts = append(texts, c.Text)
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "maxAgeDays") || !strings.Contains(all, "`null`") {
		t.Errorf("both parts' sentences become claims:\n%s", all)
	}
}
