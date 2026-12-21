package ask

import (
	"sort"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// resolveParallel is how many calls one resolving round is split into. The
// call's time follows what the model writes (one answer per open question),
// so two halves come back in about half the time; the local claude CLI runs
// two at once by default (llm.Config.CLIConcurrency).
const resolveParallel = 2

// maxSplitOverhead bounds what splitting may add to what is sent: evidence
// two halves both cite goes out twice. A round past it goes out whole.
const maxSplitOverhead = 1.25

// resolvePart is one call of a round: its questions, prompt and result.
type resolvePart struct {
	tasks []resolveTask
	user  string
	sent  []string
	res   llm.Result
	out   resolveOutput
	err   error
}

// splitTasks splits a round's tasks into at most n groups of about the same
// size (the evidence text each sends), keeping tasks that cite the same
// evidence together where that sends less in all, so little goes out twice. Each
// group keeps the tasks' order. One task, or a split that would send more
// than maxSplitOverhead times the whole, stays one group.
func splitTasks(pack Pack, tasks []resolveTask, n int) [][]resolveTask {
	if n < 2 || len(tasks) < 2 {
		return [][]resolveTask{tasks}
	}
	size := map[string]int{}
	weight := func(ref string) int {
		if w, ok := size[ref]; ok {
			return w
		}
		w := 0
		if it, ok := pack.Find(ref); ok {
			w = len(verify.FormatItem(verify.Item{Ref: it.Ref, Evidence: it.Evidence}))
		}
		size[ref] = w
		return w
	}
	whole := map[string]bool{}
	total := 0
	own := make([]int, len(tasks)) // what each task sends on its own
	for i, t := range tasks {
		seen := map[string]bool{}
		for _, ref := range t.refs {
			if !seen[ref] {
				seen[ref] = true
				own[i] += weight(ref)
			}
			if !whole[ref] {
				whole[ref] = true
				total += weight(ref)
			}
		}
	}
	order := make([]int, len(tasks))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool { return own[order[x]] > own[order[y]] })
	type group struct {
		refs map[string]bool
		load int
		idx  []int
	}
	groups := make([]*group, n)
	for g := range groups {
		groups[g] = &group{refs: map[string]bool{}}
	}
	// each task goes where what is sent in all (cost) plus the largest group
	// (time) grows least
	sum := 0
	for _, i := range order {
		best, bestScore, bestAdd := 0, -1, 0
		for g, gr := range groups {
			add := 0
			for _, ref := range tasks[i].refs {
				if !gr.refs[ref] {
					add += weight(ref)
				}
			}
			largest := gr.load + add
			for h, other := range groups {
				if h != g && other.load > largest {
					largest = other.load
				}
			}
			if score := sum + add + largest; bestScore < 0 || score < bestScore {
				best, bestScore, bestAdd = g, score, add
			}
		}
		gr := groups[best]
		for _, ref := range tasks[i].refs {
			gr.refs[ref] = true
		}
		gr.load += bestAdd
		sum += bestAdd
		gr.idx = append(gr.idx, i)
	}
	sent := 0
	var out [][]resolveTask
	for _, gr := range groups {
		if len(gr.idx) == 0 {
			continue
		}
		sent += gr.load
		sort.Ints(gr.idx)
		g := make([]resolveTask, len(gr.idx))
		for k, i := range gr.idx {
			g[k] = tasks[i]
		}
		out = append(out, g)
	}
	if len(out) < 2 || float64(sent) > maxSplitOverhead*float64(total) {
		return [][]resolveTask{tasks}
	}
	return out
}
